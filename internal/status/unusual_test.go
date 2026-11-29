package status

import (
	"strings"
	"testing"

	"github.com/phspagiari/onair/internal/format"
)

// A repaired bundle id gets no process lookup, so the row must not say "no process
// found", which would claim a lookup that never ran.
func TestTextSaysAnUnusualBundleIDWasNotLookedUp(t *testing.T) {
	s := fixedSnapshot()
	s.Sensors.Active[0].BundleID = "odd?app"
	s.Sensors.Active[0].PIDs = []int{}
	s.Sensors.Active[0].Via = nil
	out := text(t, s)
	var row string
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, "odd?app") {
			row = l
		}
	}
	if !strings.Contains(row, format.NotLookedUp) || strings.Contains(row, "no process found") {
		t.Errorf("row = %q, want %q", row, format.NotLookedUp)
	}
}
