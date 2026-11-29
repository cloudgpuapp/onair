package format

import (
	"testing"
	"time"

	"github.com/phspagiari/onair/internal/model"
)

func TestDuration(t *testing.T) {
	cases := []struct {
		in   time.Duration
		want string
	}{
		{0, "0s"},
		{12 * time.Second, "12s"},
		{59900 * time.Millisecond, "59s"},
		{60 * time.Second, "1m"},
		{4*time.Minute + 5*time.Second, "4m"},
		{time.Hour + 24*time.Minute + 10*time.Second, "1h 24m"},
		{3 * time.Hour, "3h 0m"},
		{25 * time.Hour, "1d 1h"},
		{-5 * time.Second, "0s"},
	}
	for _, c := range cases {
		if got := Duration(c.in); got != c.want {
			t.Errorf("Duration(%v) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestHoldAge(t *testing.T) {
	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	since := now.Add(-(time.Hour + 24*time.Minute + 10*time.Second))
	h := model.Hold{Since: since, SinceKnown: true}
	if got := HoldAge(h, now); got != "1h 24m" {
		t.Errorf("known: got %q", got)
	}
	h.SinceKnown = false
	if got := HoldAge(h, now); got != "≥ 1h 24m" {
		t.Errorf("unknown: got %q", got)
	}
}

func TestDropSensor(t *testing.T) {
	cases := []struct {
		pids []int
		want string
	}{
		{[]int{105}, "kill 105"},
		{[]int{105, 2001}, "2 processes share com.example.app: 105, 2001 — kill the one you mean"},
		{[]int{1, 2, 3}, "3 processes share com.example.app: 1, 2, 3 — kill the one you mean"},
		{nil, "no running process found for com.example.app"},
	}
	for _, c := range cases {
		h := model.Hold{BundleID: "com.example.app", PIDs: c.pids}
		if got := DropSensor(h); got != c.want {
			t.Errorf("DropSensor(%v) = %q, want %q", c.pids, got, c.want)
		}
	}
}

func TestDropSensorHolder(t *testing.T) {
	share2 := "2 processes share com.example.app: 105, 2001 — kill the one you mean"
	likely := &model.Via{Confidence: model.ConfLikely, PID: 2001}
	cases := []struct {
		name   string
		pids   []int
		holder int
		via    *model.Via
		want   string
	}{
		{"holder among several", []int{105, 2001}, 2001, nil, "kill 2001"},
		{"holder is the first", []int{105, 2001}, 105, nil, "kill 105"},
		{"holder not among the PIDs", []int{105, 2001}, 999, nil, share2},
		{"no holder", []int{105, 2001}, 0, nil, share2},
		{"likely Via without a holder names nothing", []int{105, 2001}, 0, likely, share2},
		{"holder wins over a Via naming another process", []int{105, 2001}, 105, likely, "kill 105"},
		{"one PID ignores the holder", []int{105}, 999, nil, "kill 105"},
		{"no PIDs ignores the holder", nil, 105, nil, "no running process found for com.example.app"},
	}
	for _, c := range cases {
		h := model.Hold{BundleID: "com.example.app", PIDs: c.pids, HolderPID: c.holder, Via: c.via}
		if got := DropSensor(h); got != c.want {
			t.Errorf("%s: DropSensor = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestViaText(t *testing.T) {
	zzt := time.FixedZone("ZZT", -7*3600)
	used := time.Date(2026, 1, 15, 19, 41, 30, 0, time.UTC) // 12:41 in ZZT
	cases := []struct {
		name string
		v    *model.Via
		want string
	}{
		{"nil", nil, ""},
		{"likely", &model.Via{Origin: "https://meet.example.com", Profile: "Person 1", LastUsed: used, Confidence: model.ConfLikely},
			"likely meet.example.com · profile Person 1"},
		{"last_used", &model.Via{Origin: "https://meet.example.com", Profile: "Person 1", LastUsed: used, Confidence: model.ConfLastUsed},
			"last site to use it: meet.example.com at 12:41 · profile Person 1"},
		{"http origin keeps its scheme", &model.Via{Origin: "http://plain.example.com", Profile: "Default", LastUsed: used, Confidence: model.ConfLikely},
			"likely http://plain.example.com · profile Default"},
		{"non-default port kept", &model.Via{Origin: "https://dev.example.com:8443", Profile: "Default", LastUsed: used, Confidence: model.ConfLastUsed},
			"last site to use it: dev.example.com:8443 at 12:41 · profile Default"},
	}
	now := time.Date(2026, 1, 15, 20, 0, 0, 0, time.UTC) // the same day in ZZT
	for _, c := range cases {
		if got := ViaText(c.v, zzt, now); got != c.want {
			t.Errorf("%s: ViaText = %q, want %q", c.name, got, c.want)
		}
	}
}

// A last_used record can be days old: unless it is from today it carries its date.
func TestViaTextDatesAnOldRecord(t *testing.T) {
	zzt := time.FixedZone("ZZT", -7*3600)
	used := time.Date(2026, 1, 15, 19, 41, 30, 0, time.UTC) // 2026-01-15 12:41 in ZZT
	v := &model.Via{Origin: "https://meet.example.com", Profile: "Person 1", LastUsed: used, Confidence: model.ConfLastUsed}
	cases := []struct {
		name string
		now  time.Time
		want string
	}{
		{"same day", time.Date(2026, 1, 15, 22, 0, 0, 0, time.UTC), "last site to use it: meet.example.com at 12:41 · profile Person 1"},
		{"same local day, next UTC day", time.Date(2026, 1, 16, 1, 0, 0, 0, time.UTC), "last site to use it: meet.example.com at 12:41 · profile Person 1"},
		{"the next day", time.Date(2026, 1, 16, 12, 0, 0, 0, time.UTC), "last site to use it: meet.example.com at 2026-01-15 12:41 · profile Person 1"},
		{"a week on", time.Date(2026, 1, 22, 12, 0, 0, 0, time.UTC), "last site to use it: meet.example.com at 2026-01-15 12:41 · profile Person 1"},
		{"a year on, same day of the year", time.Date(2027, 1, 15, 12, 0, 0, 0, time.UTC), "last site to use it: meet.example.com at 2026-01-15 12:41 · profile Person 1"},
	}
	for _, c := range cases {
		if got := ViaText(v, zzt, c.now); got != c.want {
			t.Errorf("%s: ViaText = %q, want %q", c.name, got, c.want)
		}
	}
	// "likely" has no time, so there is nothing to date.
	likely := &model.Via{Origin: "https://meet.example.com", LastUsed: used, Confidence: model.ConfLikely}
	if got := ViaText(likely, zzt, time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)); got != "likely meet.example.com" {
		t.Errorf("likely = %q", got)
	}
}

func TestViaTextNilLocation(t *testing.T) {
	v := &model.Via{Origin: "https://meet.example.com", Profile: "Default",
		LastUsed: time.Date(2026, 1, 15, 19, 41, 0, 0, time.UTC), Confidence: model.ConfLastUsed}
	now := time.Date(2026, 1, 15, 23, 0, 0, 0, time.UTC)
	if got, want := ViaText(v, nil, now), "last site to use it: meet.example.com at 19:41 · profile Default"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestPIDs(t *testing.T) {
	cases := []struct {
		pids   []int
		holder int
		want   string
	}{
		{nil, 0, "no process found"},
		{nil, 5, "no process found"},
		{[]int{24680}, 0, "pid 24680"},
		{[]int{24680}, 24680, "pid 24680"},
		{[]int{24680}, 7, "pid 24680"},
		{[]int{105, 81230}, 0, "pids 105, 81230"},
		{[]int{105, 81230}, 999, "pids 105, 81230"},
		{[]int{105, 81230}, 81230, "pid 81230 (also: 105)"},
		{[]int{105, 81230, 90001}, 105, "pid 105 (also: 81230, 90001)"},
		{[]int{105, 81230, 90001}, 81230, "pid 81230 (also: 105, 90001)"},
	}
	for _, c := range cases {
		if got := PIDs(c.pids, c.holder); got != c.want {
			t.Errorf("PIDs(%v, %d) = %q, want %q", c.pids, c.holder, got, c.want)
		}
	}
}

func TestServiceState(t *testing.T) {
	cases := []struct {
		name string
		s    model.Service
		want string
	}{
		{"on", model.Service{State: model.On}, "on"},
		{"on discoverable", model.Service{State: model.On, Detail: "discoverable"}, "on (discoverable)"},
		{"off", model.Service{State: model.Off}, "off"},
		{"off inferred", model.Service{State: model.Off, Inferred: true}, "off (inferred)"},
		{"unknown", model.Service{State: model.Unknown, Err: "boom"}, "unknown"},
		{"empty state", model.Service{}, "unknown"},
	}
	for _, c := range cases {
		if got := ServiceState(c.s); got != c.want {
			t.Errorf("%s: ServiceState = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestDropListener(t *testing.T) {
	if got := DropListener(model.Listener{PID: 23450}); got != "kill 23450" {
		t.Errorf("got %q", got)
	}
}

func TestDropService(t *testing.T) {
	s := model.Service{Hint: "System Settings → General → Sharing"}
	if got := DropService(s); got != s.Hint {
		t.Errorf("got %q", got)
	}
}
