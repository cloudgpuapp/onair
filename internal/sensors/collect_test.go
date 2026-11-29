package sensors

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/phspagiari/onair/internal/runner"
)

func TestShowArgs(t *testing.T) {
	tests := []struct {
		d       time.Duration
		minutes string
	}{
		{12 * time.Hour, "720m"},
		{10 * time.Second, "1m"},
		{0, "1m"},
		{90 * time.Second, "1m"},
		{150 * time.Second, "2m"},
	}
	for _, tc := range tests {
		want := []string{"show", "--last", tc.minutes, "--style", "ndjson", "--predicate", Predicate}
		if got := ShowArgs(tc.d); !slices.Equal(got, want) {
			t.Errorf("ShowArgs(%v) = %v, want %v", tc.d, got, want)
		}
	}
}

func TestStreamArgs(t *testing.T) {
	want := []string{"stream", "--style", "ndjson", "--predicate", Predicate}
	if got := StreamArgs(); !slices.Equal(got, want) {
		t.Errorf("StreamArgs() = %v, want %v", got, want)
	}
}

func fakeShow(d time.Duration, resp runner.FakeResponse) *runner.Fake {
	return &runner.Fake{Responses: map[string]runner.FakeResponse{
		runner.Key(LogPath, ShowArgs(d)...): resp,
	}}
}

func TestBackfill(t *testing.T) {
	d := 12 * time.Hour
	f := fakeShow(d, runner.FakeResponse{Stdout: readFixture(t, "show_sample.ndjson")})
	events, malformed, err := Backfill(context.Background(), f, d)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 60 || malformed != 0 {
		t.Errorf("events = %d, malformed = %d; want 60, 0", len(events), malformed)
	}
	if len(f.Calls) != 1 {
		t.Errorf("calls = %v", f.Calls)
	}
}

func TestBackfillNonZeroExit(t *testing.T) {
	d := time.Hour
	f := fakeShow(d, runner.FakeResponse{Stdout: readFixture(t, "show_sample.ndjson"), ExitCode: 1})
	events, _, err := Backfill(context.Background(), f, d)
	if err == nil {
		t.Fatal("expected an error for exit code 1")
	}
	if len(events) != 0 {
		t.Errorf("events = %d on failure, want 0", len(events))
	}
}

func TestBackfillRunnerError(t *testing.T) {
	d := time.Hour
	boom := errors.New("boom")
	f := fakeShow(d, runner.FakeResponse{Err: boom})
	if _, _, err := Backfill(context.Background(), f, d); !errors.Is(err, boom) {
		t.Errorf("err = %v, want it to wrap %v", err, boom)
	}
}

func TestBackfillCountsMalformed(t *testing.T) {
	d := time.Hour
	out := append(jsonLine(t, "2026-01-15 10:00:00.123456-0700", Prefix+"garbage"), '\n')
	f := fakeShow(d, runner.FakeResponse{Stdout: out})
	events, malformed, err := Backfill(context.Background(), f, d)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 0 || malformed != 1 {
		t.Errorf("events = %d, malformed = %d; want 0, 1", len(events), malformed)
	}
}

// An odd bundle id reaches the caller as one format failure and a kept holder.
func TestBackfillKeepsARepairedLineAndCountsIt(t *testing.T) {
	d := time.Hour
	out := append(jsonLine(t, "2026-01-15 10:00:00.123456-0700", Prefix+"[[cam] Foo (a b)]"), '\n')
	f := fakeShow(d, runner.FakeResponse{Stdout: out})
	events, malformed, err := Backfill(context.Background(), f, d)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || malformed != 1 {
		t.Fatalf("events = %d, malformed = %d; want 1, 1", len(events), malformed)
	}
	st := Reduce(events)
	if len(st.Active) != 1 || st.Active[0].BundleID != "a?b" {
		t.Errorf("active = %+v, want the holder kept with bundle id a?b", st.Active)
	}
}
