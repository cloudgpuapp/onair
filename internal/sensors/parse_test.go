package sensors

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/phspagiari/onair/internal/model"
)

func TestParseMessage(t *testing.T) {
	tests := []struct {
		name string
		text string // after Prefix
		ok   bool
		want []Entry
	}{
		{"empty list", `[]`, true, nil},
		{"two entries", `[[cam] Google Chrome (com.google.Chrome), [mic] Example (com.example.rec)]`, true, []Entry{
			{model.KindCamera, "Google Chrome", "com.google.Chrome"},
			{model.KindMic, "Example", "com.example.rec"},
		}},
		{"parens in name", `[[cam] Foo (Beta) (com.foo.beta)]`, true, []Entry{
			{model.KindCamera, "Foo (Beta)", "com.foo.beta"},
		}},
		{"comma in name", `[[mic] Acme, Inc. Recorder (com.acme.rec), [cam] Zoom (us.zoom.xos)]`, true, []Entry{
			{model.KindMic, "Acme, Inc. Recorder", "com.acme.rec"},
			{model.KindCamera, "Zoom", "us.zoom.xos"},
		}},
		{"unknown kind", `[[loc] Maps (com.apple.Maps)]`, true, []Entry{
			{model.Kind("loc"), "Maps", "com.apple.Maps"},
		}},
		{"unterminated", `[[cam] Google Chrome`, false, nil},
		{"no bundle id", `[[cam] Foo]`, false, nil},
		{"garbage", `garbage`, false, nil},
		// An entry whose bundle id is empty or outside [A-Za-z0-9._-] is kept, with every
		// other character shown as "?": a holder must not vanish because its id is odd.
		{"empty bundle id", `[[cam] Foo ()]`, true, []Entry{{model.KindCamera, "Foo", "?"}}},
		{"bundle id with a newline", "[[cam] Foo (a.b\nc.d)]", true, []Entry{{model.KindCamera, "Foo", "a.b?c.d"}}},
		{"bundle id with a space", `[[cam] Foo (a.b c.d)]`, true, []Entry{{model.KindCamera, "Foo", "a.b?c.d"}}},
		{"bundle id with a semicolon", `[[cam] Foo (a.b;c.d)]`, true, []Entry{{model.KindCamera, "Foo", "a.b?c.d"}}},
		{"bundle id with a control character", "[[cam] Foo (a.b\x1b[0mc)]", true, []Entry{{model.KindCamera, "Foo", "a.b??0mc"}}},
		{"bundle id with a multibyte rune is one question mark", "[[cam] Foo (caf\u00e9)]", true, []Entry{{model.KindCamera, "Foo", "caf?"}}},
		{"bundle id with invalid UTF-8", "[[cam] Foo (a\xffb)]", true, []Entry{{model.KindCamera, "Foo", "a?b"}}},
		{"one odd bundle id leaves the others alone", `[[cam] Foo (a.b), [mic] Bar (c d)]`, true, []Entry{
			{model.KindCamera, "Foo", "a.b"},
			{model.KindMic, "Bar", "c?d"},
		}},
		{"bundle id alphabet", `[[cam] Foo (A-z_0.9)]`, true, []Entry{{model.KindCamera, "Foo", "A-z_0.9"}}},
		{"C1 control in the name becomes a space", "[[mic] A\u009b31m (a.b)]", true, []Entry{
			{model.KindMic, "A 31m", "a.b"},
		}},
		{"newline and escape in the name become spaces", "[[mic] Fo\no\x1bX (a.b)]", true, []Entry{
			{model.KindMic, "Fo o X", "a.b"},
		}},
		{"DEL and a low control character in the name", "[[mic] A\x7fB\x01C (a.b)]", true, []Entry{
			{model.KindMic, "A B C", "a.b"},
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := ParseMessage(Prefix + tc.text)
			if ok != tc.ok {
				t.Fatalf("ok = %v, want %v (entries %v)", ok, tc.ok, got)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("got %d entries %v, want %d %v", len(got), got, len(tc.want), tc.want)
			}
			for i := range tc.want {
				if got[i] != tc.want[i] {
					t.Errorf("entry %d = %+v, want %+v", i, got[i], tc.want[i])
				}
			}
		})
	}
}

// An entry with an odd bundle id is kept, with "?" in place of every disallowed
// character, and its line is flagged: the event is OK and Repaired, so the collectors
// count one format failure and `log format changed?` still shows.
func TestParseLineRepairsAnOddBundleID(t *testing.T) {
	for _, tc := range []struct{ id, want string }{
		{"a.b\nrm -rf ~", "a.b?rm?-rf??"},
		{"a.b c.d", "a.b?c.d"},
		{"a.b;c.d", "a.b?c.d"},
		{"a.b$(x)", "a.b??x?"},
		{"", "?"},
	} {
		line := jsonLine(t, "2026-01-15 10:00:00.123456-0700", Prefix+"[[cam] Foo ("+tc.id+")]")
		ev, st := ParseLine(line)
		if st != OK || !ev.Repaired {
			t.Errorf("bundle id %q: status = %v, repaired = %v; want OK and repaired", tc.id, st, ev.Repaired)
			continue
		}
		if len(ev.Entries) != 1 || ev.Entries[0].BundleID != tc.want {
			t.Errorf("bundle id %q: entries = %+v, want bundle id %q", tc.id, ev.Entries, tc.want)
		}
	}
	// A clean line is not flagged.
	ev, st := ParseLine(jsonLine(t, "2026-01-15 10:00:00.123456-0700", Prefix+"[[cam] Foo (a.b)]"))
	if st != OK || ev.Repaired {
		t.Errorf("clean line: status = %v, repaired = %v", st, ev.Repaired)
	}
}

// ParseAll keeps the repaired event and counts its line in malformed, which is what
// reaches model.SensorState.FormatFailures through Backfill.
func TestParseAllCountsARepairedLineAndKeepsItsHolder(t *testing.T) {
	in := string(jsonLine(t, "2026-01-15 10:00:00.123456-0700", Prefix+"[[cam] Foo (a.b), [mic] Bar (c d)]")) + "\n" +
		string(jsonLine(t, "2026-01-15 10:00:01.000000-0700", Prefix+"[[cam] Foo (a.b)]")) + "\n"
	events, malformed, err := ParseAll(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || malformed != 1 {
		t.Fatalf("events = %d, malformed = %d; want 2, 1", len(events), malformed)
	}
	if got := events[0].Entries; len(got) != 2 || got[1].BundleID != "c?d" {
		t.Errorf("entries = %+v", got)
	}
}

func TestParseMessageWithoutPrefix(t *testing.T) {
	if _, ok := ParseMessage(`[[cam] Foo (a.b)]`); ok {
		t.Error("message without Prefix parsed as ok")
	}
}

func jsonLine(t *testing.T, ts, msg string) []byte {
	t.Helper()
	b, err := json.Marshal(map[string]string{"timestamp": ts, "eventMessage": msg})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseLine(t *testing.T) {
	showLine := bytes.SplitN(readFixture(t, "show_sample.ndjson"), []byte("\n"), 2)[0]
	tests := []struct {
		name string
		line []byte
		want ParseStatus
	}{
		{"stream banner", bytes.TrimSpace(readFixture(t, "stream_sample.ndjson")), Skip},
		{"log show trailer", []byte(`{"count":60,"finished":1}`), Skip},
		{"empty line", []byte(``), Skip},
		{"json without eventMessage", []byte(`{"timestamp":"2026-01-15 10:00:00.123456-0700"}`), Skip},
		{"message without prefix", jsonLine(t, "2026-01-15 10:00:00.123456-0700", "something else"), Skip},
		{"show sample line", showLine, OK},
		{"prefix plus garbage", jsonLine(t, "2026-01-15 10:00:00.123456-0700", Prefix+"garbage"), Malformed},
		{"bad timestamp", jsonLine(t, "not-a-time", Prefix+"[[cam] Foo (a.b)]"), Malformed},
		// Format drift: the predicate still matches, so these must raise the warning, not vanish.
		{"reworded prefix", jsonLine(t, "2026-01-15 10:00:00.123456-0700", attributionsPrefix+" changed: [[cam] Foo (a.b)]"), Malformed},
		{"numeric timestamp", []byte(`{"timestamp":1700000000,"eventMessage":"` + Prefix + `[[cam] Foo (a.b)]"}`), Malformed},
		{"truncated json with prefix", []byte(`{"timestamp":"2026-01-15 10:00:00.123456-0700","eventMessage":"` + Prefix + `[[cam] Foo (a.b)]`), Malformed},
		{"truncated json without prefix", []byte(`{"timestamp":"2026-01-15 10:00:00.123456-0700","eventMessage":"something`), Skip},
		{"non-json line with the full prefix", []byte("noise " + Prefix + "[]"), Malformed},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, got := ParseLine(tc.line); got != tc.want {
				t.Errorf("status = %v, want %v", got, tc.want)
			}
		})
	}
}

// Prefix and Predicate are built from one constant; their values are part of the
// contract with `log` and must not move.
func TestPrefixAndPredicateValues(t *testing.T) {
	if Prefix != "Sorted active attributions from SystemStatus update: " {
		t.Errorf("Prefix = %q", Prefix)
	}
	const want = `process == "ControlCenter" AND subsystem == "com.apple.controlcenter" AND category == "sensor-indicators" AND eventMessage BEGINSWITH "Sorted active attributions"`
	if Predicate != want {
		t.Errorf("Predicate = %q", Predicate)
	}
}

func TestParseLineFields(t *testing.T) {
	line := jsonLine(t, "2026-01-15 10:00:00.123456-0700", Prefix+"[[cam] Zoom (us.zoom.xos)]")
	ev, st := ParseLine(line)
	if st != OK {
		t.Fatalf("status = %v", st)
	}
	_, off := ev.At.Zone()
	if off != -7*3600 {
		t.Errorf("offset = %d, want -25200", off)
	}
	want := time.Date(2026, 1, 15, 10, 0, 0, 123456000, time.FixedZone("", -7*3600))
	if !ev.At.Equal(want) {
		t.Errorf("At = %v, want %v", ev.At, want)
	}
	if ev.Message != Prefix+"[[cam] Zoom (us.zoom.xos)]" {
		t.Errorf("Message = %q", ev.Message)
	}
	if len(ev.Entries) != 1 || ev.Entries[0] != (Entry{model.KindCamera, "Zoom", "us.zoom.xos"}) {
		t.Errorf("Entries = %+v", ev.Entries)
	}
}

func TestParseAllFixture(t *testing.T) {
	events, malformed, err := ParseAll(bytes.NewReader(readFixture(t, "show_sample.ndjson")))
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 60 || malformed != 0 {
		t.Fatalf("events = %d, malformed = %d; want 60, 0", len(events), malformed)
	}
	first := time.Date(2026, 1, 15, 10, 0, 0, 0, time.UTC)
	last := time.Date(2026, 1, 15, 10, 10, 19, 500000000, time.UTC)
	if !events[0].At.Equal(first) {
		t.Errorf("first At = %v, want %v", events[0].At, first)
	}
	if !events[59].At.Equal(last) {
		t.Errorf("last At = %v, want %v", events[59].At, last)
	}
}

func TestParseAllCountsMalformed(t *testing.T) {
	in := string(jsonLine(t, "2026-01-15 10:00:00.123456-0700", Prefix+"[]")) + "\n" +
		string(jsonLine(t, "2026-01-15 10:00:01.000000-0700", Prefix+"garbage")) + "\n" +
		`{"count":1,"finished":1}` + "\n"
	events, malformed, err := ParseAll(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || malformed != 1 {
		t.Errorf("events = %d, malformed = %d; want 1, 1", len(events), malformed)
	}
}

func TestParseAllLineTooLong(t *testing.T) {
	long := strings.Repeat("x", 1<<20+10)
	_, _, err := ParseAll(strings.NewReader(long + "\n"))
	if err == nil {
		t.Error("expected error for a line over 1 MiB")
	}
}
