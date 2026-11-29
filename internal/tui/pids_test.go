package tui

import (
	"errors"
	"testing"
	"time"

	"github.com/phspagiari/onair/internal/runner"
)

// Process-list results arrive out of order; only the latest request may apply.
func TestPIDsResultsAreSequenced(t *testing.T) {
	m := newTest(&runner.Fake{})
	m, _ = send(m, streamItem{hasEvent: true, ev: mkEvent(t, t0.Add(-2*time.Hour))})
	m, _ = send(m, streamItem{hasEvent: true, ev: mkEvent(t, t0.Add(-time.Hour), chromeEntry)})
	first := m.pidSeq
	m.pidsCmd() // a second resolution is issued, e.g. by r
	if m.pidSeq != first+1 {
		t.Fatalf("pidSeq = %d, want %d", m.pidSeq, first+1)
	}
	chrome := "com.google.Chrome"

	t.Run("an older success cannot overwrite a newer failure", func(t *testing.T) {
		m := m
		m, _ = send(m, pidsMsg{seq: m.pidSeq, pids: map[string][]int{chrome: {}}, err: errors.New("ps: exit status 1")})
		m, _ = send(m, pidsMsg{seq: first, pids: map[string][]int{chrome: {105}}})
		if m.pidsErr != "ps: exit status 1" {
			t.Errorf("pidsErr = %q: a stale result cleared it", m.pidsErr)
		}
		if got := m.state.Active[0].PIDs; len(got) != 0 {
			t.Errorf("PIDs = %v: a stale result reinstated PIDs", got)
		}
		if sel := m.selection(); sel.drop != "process list unavailable" {
			t.Errorf("drop = %q", sel.drop)
		}
	})
	t.Run("an older failure cannot overwrite a newer success", func(t *testing.T) {
		m := m
		m, _ = send(m, pidsMsg{seq: m.pidSeq, pids: map[string][]int{chrome: {105}}})
		m, _ = send(m, pidsMsg{seq: first, pids: map[string][]int{chrome: {}}, err: errors.New("ps: exit status 1")})
		if m.pidsErr != "" || len(m.state.Active[0].PIDs) != 1 {
			t.Errorf("pidsErr %q, PIDs %v: a stale failure won", m.pidsErr, m.state.Active[0].PIDs)
		}
	})
}

// A hold released while ps is running must not get PIDs from before the release.
func TestReleaseInvalidatesInFlightPIDs(t *testing.T) {
	m := newTest(&runner.Fake{})
	m, _ = send(m, streamItem{hasEvent: true, ev: mkEvent(t, t0.Add(-2*time.Hour))})
	m, _ = send(m, streamItem{hasEvent: true, ev: mkEvent(t, t0.Add(-time.Hour), chromeEntry)})
	inFlight := m.pidSeq
	m, _ = send(m, streamItem{hasEvent: true, ev: mkEvent(t, t0.Add(-30*time.Minute))}) // released
	m, _ = send(m, pidsMsg{seq: inFlight, pids: map[string][]int{"com.google.Chrome": {105}}})
	if _, ok := m.pidMap["com.google.Chrome"]; ok {
		t.Error("PIDs read before the release were applied after it; they may belong to a dead process")
	}
}
