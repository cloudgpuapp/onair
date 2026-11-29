package sensors

import (
	"bytes"
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/phspagiari/onair/internal/runner"
)

const LogPath = "/usr/bin/log"

// Predicate selects Control Center's sensor-indicator updates.
const Predicate = `process == "ControlCenter" AND subsystem == "com.apple.controlcenter" AND category == "sensor-indicators" AND eventMessage BEGINSWITH "` + attributionsPrefix + `"`

const backfillTimeout = 60 * time.Second

// ShowArgs builds the `log show` arguments for a backfill window of whole minutes (minimum 1).
func ShowArgs(backfill time.Duration) []string {
	minutes := max(int(backfill/time.Minute), 1)
	return []string{"show", "--last", strconv.Itoa(minutes) + "m", "--style", "ndjson", "--predicate", Predicate}
}

// StreamArgs builds the `log stream` arguments.
func StreamArgs() []string {
	return []string{"stream", "--style", "ndjson", "--predicate", Predicate}
}

// Backfill reads the sensor events of the last backfill window with `log show`.
// A non-zero exit is an error.
func Backfill(ctx context.Context, r runner.Runner, backfill time.Duration) (events []Event, malformed int, err error) {
	ctx, cancel := context.WithTimeout(ctx, backfillTimeout)
	defer cancel()
	res, err := r.Run(ctx, LogPath, ShowArgs(backfill)...)
	if err != nil {
		return nil, 0, fmt.Errorf("log show: %w", err)
	}
	if res.ExitCode != 0 {
		return nil, 0, fmt.Errorf("log show: exit code %d", res.ExitCode)
	}
	events, malformed, err = ParseAll(bytes.NewReader(res.Stdout))
	if err != nil {
		return nil, 0, fmt.Errorf("log show: parse output: %w", err)
	}
	return events, malformed, nil
}
