package tui

import (
	"bufio"
	"context"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/phspagiari/onair/internal/runner"
	"github.com/phspagiari/onair/internal/sensors"
)

const maxStreamLine = 1 << 20

// streamItem is what the reader goroutine sends to Update, through a channel.
type streamItem struct {
	ev        sensors.Event
	hasEvent  bool
	malformed int   // sensor lines that did not parse
	down      bool  // the reader ended; err says why, when it is known
	err       error // only with down
}

type streamRestartMsg struct{}

var backoffSteps = []time.Duration{time.Second, 2 * time.Second, 5 * time.Second, 30 * time.Second}

// backoff is the wait before restart number failures (1-based): 1s, 2s, 5s, then 30s.
func backoff(failures int) time.Duration {
	i := min(max(failures-1, 0), len(backoffSteps)-1)
	return backoffSteps[i]
}

// readStream runs one `log stream` session. It forwards every parsed sensor line to
// out and ends with a down item. It returns early when ctx is cancelled, which also
// kills the child process.
func readStream(ctx context.Context, r runner.Runner, out chan<- streamItem) {
	send := func(it streamItem) bool {
		select {
		case out <- it:
			return true
		case <-ctx.Done():
			return false
		}
	}
	rc, err := r.Stream(ctx, sensors.LogPath, sensors.StreamArgs()...)
	if err != nil {
		send(streamItem{down: true, err: err})
		return
	}
	defer rc.Close()
	sc := bufio.NewScanner(rc)
	sc.Buffer(make([]byte, 0, 64*1024), maxStreamLine)
	for sc.Scan() {
		ev, st := sensors.ParseLine(sc.Bytes())
		var it streamItem
		switch st {
		case sensors.OK:
			it = streamItem{ev: ev, hasEvent: true}
			if ev.Repaired { // kept, but an odd bundle id is a format failure
				it.malformed = 1
			}
		case sensors.Malformed:
			it = streamItem{malformed: 1}
		default:
			continue // the header line, or anything that is not a sensor line
		}
		if !send(it) {
			return
		}
	}
	// Why it ended: a read error first, else the process's own exit status (`exit
	// status 1` for a `log stream` that died). Close also reaps the child.
	err = sc.Err()
	if cerr := rc.Close(); err == nil {
		err = cerr
	}
	send(streamItem{down: true, err: err})
}

// startStream launches one reader goroutine. It has no message of its own. The reader
// is counted before the goroutine starts, so stopReaders cannot miss it; once shutdown
// began, no reader starts (a restart timer can fire after the program has returned).
func startStream(ctx context.Context, r runner.Runner, out chan<- streamItem, readers *readerSet) tea.Cmd {
	return func() tea.Msg {
		if !readers.start() {
			return nil
		}
		go func() {
			defer readers.done()
			readStream(ctx, r, out)
		}()
		return nil
	}
}

// readerSet counts the running stream readers. A reader is done only after its
// deferred Close returned, which waits for the child process, so "no readers" means
// "no child". It is a mutex-guarded count rather than a WaitGroup because start can
// race wait: a restart command may fire while the program is shutting down.
type readerSet struct {
	mu     sync.Mutex
	n      int
	closed bool          // wait was called: no more readers
	zero   chan struct{} // closed when n reaches 0, while a waiter is blocked
}

func (s *readerSet) start() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false
	}
	s.n++
	return true
}

func (s *readerSet) done() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.n--; s.n == 0 && s.zero != nil {
		close(s.zero)
		s.zero = nil
	}
}

// wait refuses further readers, then waits up to timeout for the running ones. It
// reports whether none is left.
func (s *readerSet) wait(timeout time.Duration) bool {
	s.mu.Lock()
	s.closed = true
	if s.n == 0 {
		s.mu.Unlock()
		return true
	}
	if s.zero == nil {
		s.zero = make(chan struct{})
	}
	zero := s.zero
	s.mu.Unlock()
	select {
	case <-zero:
		return true
	case <-time.After(timeout):
		return false
	}
}

// waitStream delivers the next item from the reader. Update re-arms it after each one.
func waitStream(ctx context.Context, in <-chan streamItem) tea.Cmd {
	return func() tea.Msg {
		select {
		case it := <-in:
			return it
		case <-ctx.Done():
			return nil
		}
	}
}
