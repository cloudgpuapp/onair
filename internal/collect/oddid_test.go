package collect

import (
	"testing"

	"github.com/phspagiari/onair/internal/runner"
	"github.com/phspagiari/onair/internal/sensors"
)

// An odd bundle id keeps its holder in the snapshot and counts as one format failure.
func TestSnapshotKeepsAHolderWithAnOddBundleID(t *testing.T) {
	m := happyResponses(t)
	m[logKey] = runner.FakeResponse{Stdout: []byte(
		logLine(t, "2026-01-15 13:00:00.000000-0700", sensors.Prefix+"[]") +
			logLine(t, "2026-01-15 13:30:00.000000-0700", sensors.Prefix+"[[cam] Odd App (odd app;x)]"))}
	s, _ := snapshot(t, m, opts())
	if !s.Sensors.Known || len(s.Sensors.Active) != 1 || s.Sensors.Active[0].BundleID != "odd?app?x" {
		t.Fatalf("active = %+v, want the holder kept as odd?app?x", s.Sensors.Active)
	}
	if s.Sensors.FormatFailures != 1 {
		t.Errorf("FormatFailures = %d, want 1", s.Sensors.FormatFailures)
	}
}
