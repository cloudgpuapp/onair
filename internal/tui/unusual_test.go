package tui

import (
	"strings"
	"testing"

	"github.com/phspagiari/onair/internal/format"
)

// A hold whose bundle id the parser repaired names no process and suggests no kill.
func TestSelectedStripForAnUnusualBundleID(t *testing.T) {
	m := fixture(100, 30)
	m.state.Active[1].BundleID = "odd?app"
	m.state.Active[1].PIDs = []int{}
	m.state.Active[1].Via = nil
	m.pidMap["odd?app"] = []int{}
	m.sel[panelSensors] = 1
	m.fixup()
	sel := m.selection()
	if sel.drop != format.DropUnusualBundleID {
		t.Errorf("drop = %q, want %q", sel.drop, format.DropUnusualBundleID)
	}
	if !strings.Contains(sel.l2, format.NotLookedUp) || strings.Contains(sel.l2, "no process found") {
		t.Errorf("l2 = %q, want it to say %q", sel.l2, format.NotLookedUp)
	}
	if strings.Contains(sel.drop, "kill") && !strings.Contains(sel.drop, "no process is suggested") {
		t.Errorf("drop suggests a kill: %q", sel.drop)
	}
}
