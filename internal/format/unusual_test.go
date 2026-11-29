package format

import (
	"strings"
	"testing"

	"github.com/phspagiari/onair/internal/model"
)

func TestBundleIDUnusual(t *testing.T) {
	for id, want := range map[string]bool{
		"com.google.Chrome": false,
		"us.zoom.xos":       false,
		"A-z_0.9":           false,
		"odd?app":           true,
		"?":                 true,
		"a.b?c.d":           true,
	} {
		if got := BundleIDUnusual(id); got != want {
			t.Errorf("BundleIDUnusual(%q) = %v, want %v", id, got, want)
		}
	}
}

// A repaired bundle id names no process and suggests none, whatever PIDs are known.
func TestDropSensorForAnUnusualBundleID(t *testing.T) {
	for _, h := range []model.Hold{
		{BundleID: "odd?app"},
		{BundleID: "odd?app", PIDs: []int{42}},
		{BundleID: "odd?app", PIDs: []int{42, 43}, HolderPID: 42},
	} {
		got := DropSensor(h)
		if got != DropUnusualBundleID {
			t.Errorf("DropSensor(%+v) = %q, want %q", h, got, DropUnusualBundleID)
		}
		if strings.Contains(got, "kill") && !strings.Contains(got, "no process is suggested") {
			t.Errorf("the text must not suggest killing anything: %q", got)
		}
	}
	if !strings.Contains(DropUnusualBundleID, "unusual characters") {
		t.Errorf("DropUnusualBundleID = %q", DropUnusualBundleID)
	}
}
