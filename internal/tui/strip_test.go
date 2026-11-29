package tui

import (
	"strings"
	"testing"

	"github.com/phspagiari/onair/internal/model"
	"github.com/phspagiari/onair/internal/runner"
)

// The Selected strip distinguishes "lsof has not answered" from "no listeners".
func TestSelectedStripListenersLoading(t *testing.T) {
	m := newTest(&runner.Fake{})
	m.focus = panelListeners
	if got := m.selection().l1; got != "Listeners · loading…" {
		t.Errorf("l1 = %q while lsof has not answered", got)
	}
	m, _ = send(m, listenersMsg{ls: []model.Listener{}})
	if got := m.selection().l1; got != "No listeners" {
		t.Errorf("l1 = %q after an empty answer", got)
	}
}

// A log that answered but parsed to nothing is flagged, not reported as unread.
func TestFormatDriftWithNoEventsIsVisible(t *testing.T) {
	m := newTest(&runner.Fake{})
	m, _ = send(m, backfillMsg{tag: tagHistory, malformed: 2}) // the log answered, nothing parsed
	if m.state.Known {
		t.Fatal("no events must stay unknown")
	}
	if !strings.Contains(m.View(), "log format changed?") {
		t.Errorf("the Sensors footer must warn:\n%s", m.View())
	}
	sel := m.selection()
	if strings.Contains(sel.l2, "has not been read yet") || !strings.Contains(sel.l2, "log format changed?") {
		t.Errorf("Selected strip l2 = %q", sel.l2)
	}
	// And with nothing wrong at all, the honest message stays.
	fresh := newTest(&runner.Fake{})
	if got := fresh.selection().l2; !strings.Contains(got, "has not been read yet") {
		t.Errorf("fresh model l2 = %q", got)
	}
}
