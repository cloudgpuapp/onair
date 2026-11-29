package tui

import (
	"sync"
	"testing"
	"time"

	"github.com/phspagiari/onair/internal/runner"
	"github.com/phspagiari/onair/internal/sensors"
)

// The log stream child must be reaped before the process exits: readers are
// counted, refused once shutdown begins, and waited for.
var streamKey = runner.Key(sensors.LogPath, sensors.StreamArgs()...)

func TestReaderSetCountsAndRefusesAfterWait(t *testing.T) {
	var s readerSet
	if !s.start() {
		t.Fatal("start before wait must succeed")
	}
	if s.wait(20 * time.Millisecond) {
		t.Fatal("wait returned true with a reader still running")
	}
	if s.start() {
		t.Error("a reader must not start once shutdown began")
	}
	s.done()
	if !s.wait(time.Second) {
		t.Error("wait must return true once the last reader is done")
	}
}

func TestReaderSetIsRaceFree(t *testing.T) {
	var s readerSet
	var wg sync.WaitGroup
	for range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if s.start() {
				time.Sleep(time.Millisecond)
				s.done()
			}
		}()
	}
	if !s.wait(5 * time.Second) {
		t.Fatal("readers still running")
	}
	wg.Wait()
	if s.start() {
		t.Error("start succeeded after wait")
	}
}

func waitOpen(t *testing.T, f *runner.Fake, want int) {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		if f.OpenStreams() == want {
			return
		}
	}
	t.Fatalf("OpenStreams = %d, want %d", f.OpenStreams(), want)
}

func TestStopReadersReapsTheStream(t *testing.T) {
	f := &runner.Fake{Responses: map[string]runner.FakeResponse{streamKey: {Block: true}}}
	m := newTest(f)
	startStream(m.ctx, m.r, m.streamCh, m.readers)()
	waitOpen(t, f, 1) // a live stream that only ends when its context does

	if !m.stopReaders(2 * time.Second) {
		t.Fatal("stopReaders timed out with a reader that should end on cancel")
	}
	if got := f.OpenStreams(); got != 0 {
		t.Errorf("OpenStreams = %d after stopReaders: the child would outlive onair", got)
	}
	if m.ctx.Err() == nil {
		t.Error("stopReaders must cancel the model's context")
	}
}

func TestRestartAfterShutdownStartsNoChild(t *testing.T) {
	f := &runner.Fake{Responses: map[string]runner.FakeResponse{streamKey: {Block: true}}}
	m := newTest(f)
	m.stopReaders(time.Second)
	startStream(m.ctx, m.r, m.streamCh, m.readers)() // a restart timer firing after p.Run returned
	if len(f.Calls) != 0 || f.OpenStreams() != 0 {
		t.Errorf("a stream was started after shutdown: calls %v, open %d", f.Calls, f.OpenStreams())
	}
}

func TestStopReadersWithNoReaders(t *testing.T) {
	m := newTest(&runner.Fake{})
	if !m.stopReaders(time.Second) {
		t.Error("nothing to wait for must return true at once")
	}
}
