package tui

import (
	"bufio"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/phspagiari/onair/internal/runner"
	"github.com/phspagiari/onair/internal/sensors"
)

// A line with an odd bundle id keeps its holder and still counts as one format failure,
// so the Sensors panel shows the holder and `log format changed?`.
func TestStreamKeepsARepairedLineAndWarns(t *testing.T) {
	line := `{"timestamp":"2026-01-15 09:59:00.000000-0700","eventMessage":"` + sensors.Prefix + `[[cam] Odd App (odd app)]"}` + "\n"
	f := &runner.Fake{Responses: map[string]runner.FakeResponse{streamKey: {Stdout: []byte(line)}}}
	ch := make(chan streamItem, 4)
	readStream(context.Background(), f, ch)
	close(ch)
	var items []streamItem
	for it := range ch {
		items = append(items, it)
	}
	if len(items) != 2 || !items[0].hasEvent || items[0].malformed != 1 {
		t.Fatalf("items = %+v, want the event with one format failure, then down", items)
	}

	m := newTest(&runner.Fake{})
	m, _ = send(m, items[0])
	if !m.state.Known || len(m.state.Active) != 1 || m.state.Active[0].BundleID != "odd?app" {
		t.Fatalf("state = %+v, want the holder kept as odd?app", m.state)
	}
	if m.state.FormatFailures != 1 {
		t.Errorf("FormatFailures = %d, want 1", m.state.FormatFailures)
	}
	if v := m.View(); !strings.Contains(v, "log format changed?") || !strings.Contains(v, "Odd App") {
		t.Errorf("the view must show the holder and the warning:\n%s", v)
	}
}

// The footer says why the stream went down: the first line of the reason, nothing else.
func TestStreamDownShowsReason(t *testing.T) {
	m := newTest(&runner.Fake{})
	m, _ = send(m, streamItem{down: true, err: errors.New("exit status 1\nsecond line")})
	v := m.View()
	if !strings.Contains(v, "stream down: exit status 1, retrying") || strings.Contains(v, "second line") {
		t.Errorf("footer must carry the first line of the reason:\n%s", v)
	}
	m, _ = send(m, streamItem{down: true})
	if v := m.View(); !strings.Contains(v, "stream down, retrying") || strings.Contains(v, "stream down:") {
		t.Errorf("without a reason the footer says only stream down, retrying:\n%s", v)
	}
	m, _ = send(m, streamItem{down: true, err: errors.New("exit status 1")})
	m, _ = send(m, streamItem{hasEvent: true, ev: mkEvent(t, t0)})
	if v := m.View(); strings.Contains(v, "stream down") {
		t.Errorf("a good line must clear the note and the reason:\n%s", v)
	}
}

func TestReadStreamReportsWhyItEnded(t *testing.T) {
	t.Run("start error", func(t *testing.T) {
		ch := make(chan streamItem, 1)
		readStream(context.Background(), &runner.Fake{}, ch) // no response: Stream fails to start
		if it := <-ch; !it.down || it.err == nil || !strings.Contains(it.err.Error(), "unexpected command") {
			t.Errorf("item = %+v", it)
		}
	})
	t.Run("the process ended on its own", func(t *testing.T) {
		f := &runner.Fake{Responses: map[string]runner.FakeResponse{streamKey: {StreamErr: errors.New("exit status 1")}}}
		ch := make(chan streamItem, 1)
		readStream(context.Background(), f, ch)
		if it := <-ch; !it.down || it.err == nil || it.err.Error() != "exit status 1" {
			t.Errorf("item = %+v, want down with exit status 1", it)
		}
		if f.OpenStreams() != 0 {
			t.Error("the stream was not closed")
		}
	})
	t.Run("a read error wins over the close error", func(t *testing.T) {
		f := &runner.Fake{Responses: map[string]runner.FakeResponse{streamKey: {
			Stdout:    []byte(strings.Repeat("x", maxStreamLine+10)),
			StreamErr: errors.New("exit status 1"),
		}}}
		ch := make(chan streamItem, 1)
		readStream(context.Background(), f, ch)
		if it := <-ch; !errors.Is(it.err, bufio.ErrTooLong) {
			t.Errorf("err = %v, want bufio.ErrTooLong", it.err)
		}
	})
	t.Run("a clean end has no reason", func(t *testing.T) {
		f := &runner.Fake{Responses: map[string]runner.FakeResponse{streamKey: {}}}
		ch := make(chan streamItem, 1)
		readStream(context.Background(), f, ch)
		if it := <-ch; !it.down || it.err != nil {
			t.Errorf("item = %+v", it)
		}
	})
}
