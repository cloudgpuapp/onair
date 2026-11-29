package sensors

import (
	"fmt"
	"testing"
	"time"
)

var base = time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)

func ev(offsetSec int, msg string) Event {
	return Event{At: base.Add(time.Duration(offsetSec) * time.Second), Message: msg}
}

func TestLogMergeIdempotent(t *testing.T) {
	var l Log
	batch := []Event{ev(1, "a"), ev(2, "b"), ev(3, "c")}
	l.Merge(batch)
	l.Merge(batch)
	if l.Len() != 3 {
		t.Errorf("Len = %d, want 3", l.Len())
	}
}

func TestLogMergeOutOfOrder(t *testing.T) {
	var l Log
	l.Merge([]Event{ev(5, "e"), ev(1, "a")})
	l.Merge([]Event{ev(3, "c"), ev(4, "d"), ev(2, "b")})
	got := l.Events()
	if len(got) != 5 {
		t.Fatalf("Len = %d, want 5", len(got))
	}
	for i := 1; i < len(got); i++ {
		if got[i].At.Before(got[i-1].At) {
			t.Fatalf("not ascending at %d: %v before %v", i, got[i].At, got[i-1].At)
		}
	}
	if got[0].Message != "a" || got[4].Message != "e" {
		t.Errorf("order = %q ... %q", got[0].Message, got[4].Message)
	}
}

func TestLogKeepsSameTimeDifferentMessage(t *testing.T) {
	var l Log
	l.Merge([]Event{ev(1, "a"), ev(1, "b")})
	if l.Len() != 2 {
		t.Errorf("Len = %d, want 2", l.Len())
	}
}

func TestLogDedupAcrossZones(t *testing.T) {
	var l Log
	zzt := time.FixedZone("", -7*3600)
	l.Merge([]Event{{At: base, Message: "a"}})
	l.Merge([]Event{{At: base.In(zzt), Message: "a"}})
	if l.Len() != 1 {
		t.Errorf("Len = %d, want 1 (same instant, different zone)", l.Len())
	}
}

func TestLogCapsAtMaxEvents(t *testing.T) {
	var l Log
	var batch []Event
	for i := 0; i < MaxEvents+10; i++ {
		batch = append(batch, ev(i, fmt.Sprintf("m%d", i)))
	}
	l.Merge(batch)
	if l.Len() != MaxEvents {
		t.Fatalf("Len = %d, want %d", l.Len(), MaxEvents)
	}
	got := l.Events()
	if got[0].Message != "m10" {
		t.Errorf("oldest kept = %q, want m10", got[0].Message)
	}
	if got[len(got)-1].Message != fmt.Sprintf("m%d", MaxEvents+9) {
		t.Errorf("newest = %q", got[len(got)-1].Message)
	}
	// A dropped event is no longer remembered, so it can come back only if still newest.
	l.Merge([]Event{ev(0, "m0")})
	if l.Len() != MaxEvents || l.Events()[0].Message != "m10" {
		t.Error("an event older than the window was kept")
	}
}

func TestLogEventsIsACopy(t *testing.T) {
	var l Log
	l.Merge([]Event{ev(1, "a"), ev(2, "b")})
	got := l.Events()
	got[0].Message = "mutated"
	if l.Events()[0].Message != "a" {
		t.Error("Events() exposes internal storage")
	}
}

func TestLogEmpty(t *testing.T) {
	var l Log
	if l.Len() != 0 || len(l.Events()) != 0 {
		t.Error("zero Log not empty")
	}
}
