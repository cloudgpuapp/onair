package browser

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/phspagiari/onair/internal/format"
	"github.com/phspagiari/onair/internal/model"
	"github.com/phspagiari/onair/internal/runner"
)

const home = "/Users/test"

var chrome = Family{"com.google.Chrome", "Google/Chrome"}

func psKey(pids string) string {
	return runner.Key("/bin/ps", "-o", "pid=,command=", "-p", pids)
}

func TestFamilyFor(t *testing.T) {
	for _, f := range Families {
		got, ok := FamilyFor(f.BundleID)
		if !ok || got != f {
			t.Errorf("FamilyFor(%q) = %v, %v", f.BundleID, got, ok)
		}
	}
	if _, ok := FamilyFor("com.example.notabrowser"); ok {
		t.Error("unknown bundle id must not match")
	}
	if len(Families) != 5 {
		t.Errorf("Families has %d entries, want 5", len(Families))
	}
}

func TestInstances(t *testing.T) {
	const app = "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
	defaultDir := filepath.Join(home, "Library/Application Support", "Google/Chrome")

	cases := []struct {
		name string
		pids []int
		out  string
		want []Instance
	}{
		{
			name: "default dir",
			pids: []int{100},
			out:  "  100 " + app + "\n",
			want: []Instance{{100, defaultDir}},
		},
		{
			name: "user-data-dir with spaces followed by another flag",
			pids: []int{200},
			out:  "  200 " + app + " --user-data-dir=/path with spaces/x --other-flag\n",
			want: []Instance{{200, "/path with spaces/x"}},
		},
		{
			name: "user-data-dir with spaces as the last argument",
			pids: []int{201},
			out:  "  201 " + app + " --remote-debugging-port=9222 --user-data-dir=/tmp/my profile/dir\n",
			want: []Instance{{201, "/tmp/my profile/dir"}},
		},
		{
			name: "user-data-dir without spaces",
			pids: []int{202},
			out:  "202 " + app + " --user-data-dir=/tmp/auto --no-first-run\n",
			want: []Instance{{202, "/tmp/auto"}},
		},
		{
			name: "two instances, one default and one custom",
			pids: []int{100, 200},
			out:  "  100 " + app + "\n  200 " + app + " --user-data-dir=/tmp/auto\n",
			want: []Instance{{100, defaultDir}, {200, "/tmp/auto"}},
		},
		{
			name: "pid missing from the output is absent",
			pids: []int{100, 999},
			out:  "  100 " + app + "\n",
			want: []Instance{{100, defaultDir}},
		},
		{
			name: "no pid in the output",
			pids: []int{999},
			out:  "",
			want: nil,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			parts := make([]string, len(c.pids))
			for i, p := range c.pids {
				parts[i] = strconv.Itoa(p)
			}
			joined := ""
			for i, p := range parts {
				if i > 0 {
					joined += ","
				}
				joined += p
			}
			f := &runner.Fake{Responses: map[string]runner.FakeResponse{
				psKey(joined): {Stdout: []byte(c.out)},
			}}
			got, err := Instances(context.Background(), f, chrome, c.pids, home)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != len(c.want) {
				t.Fatalf("got %v, want %v", got, c.want)
			}
			for i := range got {
				if got[i] != c.want[i] {
					t.Errorf("[%d] got %v, want %v", i, got[i], c.want[i])
				}
			}
		})
	}
}

func TestInstancesPsFailure(t *testing.T) {
	f := &runner.Fake{Responses: map[string]runner.FakeResponse{
		psKey("100"): {Err: errors.New("exec failed")},
	}}
	got, err := Instances(context.Background(), f, chrome, []int{100}, home)
	if err == nil {
		t.Fatalf("want an error, got %v", got)
	}
}

func TestInstancesNoPIDs(t *testing.T) {
	f := &runner.Fake{}
	got, err := Instances(context.Background(), f, chrome, nil, home)
	if err != nil || len(got) != 0 {
		t.Errorf("got %v, %v", got, err)
	}
	if len(f.Calls) != 0 {
		t.Errorf("ps must not run without PIDs, calls: %v", f.Calls)
	}
}

// chromeMicros builds a last_used string independently of the package: microseconds
// since 1601-01-01 are microseconds since 1970 plus 11,644,473,600 seconds.
func chromeMicros(t time.Time) string {
	const offsetSeconds = 11644473600
	return strconv.FormatInt((t.Unix()+offsetSeconds)*1_000_000+int64(t.Nanosecond()/1000), 10)
}

func prefs(section string, entries ...string) []byte {
	body := ""
	for i, e := range entries {
		if i > 0 {
			body += ","
		}
		body += e
	}
	return []byte(fmt.Sprintf(`{"profile":{"content_settings":{"exceptions":{%q:{%s}}}}}`, section, body))
}

func entry(key string, setting int, lastUsed string) string {
	if lastUsed == "" {
		return fmt.Sprintf(`%q:{"setting":%d}`, key, setting)
	}
	return fmt.Sprintf(`%q:{"setting":%d,"last_used":%q}`, key, setting, lastUsed)
}

func localState(profiles map[string]string) []byte {
	body := ""
	first := true
	for dir, name := range profiles {
		if !first {
			body += ","
		}
		first = false
		body += fmt.Sprintf(`%q:{"name":%q}`, dir, name)
	}
	return []byte(fmt.Sprintf(`{"profile":{"info_cache":{%s}}}`, body))
}

func reader(files map[string][]byte) ReadFile {
	return func(path string) ([]byte, error) {
		if b, ok := files[path]; ok {
			return b, nil
		}
		return nil, errors.New("not found: " + path)
	}
}

var t0 = time.Date(2026, 1, 15, 16, 41, 0, 0, time.UTC)

func TestAttributeTwoInstancesNewerWins(t *testing.T) {
	older := t0.Add(-10 * time.Minute)
	newer := t0.Add(-1 * time.Minute)
	files := map[string][]byte{
		"/a/Local State":         localState(map[string]string{"Default": "Person 1"}),
		"/a/Default/Preferences": prefs("media_stream_camera", entry("https://old.example.com:443,*", 1, chromeMicros(older))),
		"/b/Local State":         localState(map[string]string{"Profile 2": "Automation"}),
		"/b/Profile 2/Preferences": prefs("media_stream_camera",
			entry("https://meet.example.com:443,*", 1, chromeMicros(newer))),
	}
	inst := []Instance{{PID: 10, DataDir: "/a"}, {PID: 20, DataDir: "/b"}}
	v := Attribute(model.KindCamera, inst, t0.Add(-5*time.Minute), true, reader(files))
	if v == nil {
		t.Fatal("nil Via")
	}
	if v.PID != 20 || v.Profile != "Automation" || v.Origin != "https://meet.example.com" {
		t.Errorf("got %+v", v)
	}
	if !v.LastUsed.Equal(newer) {
		t.Errorf("LastUsed = %v, want %v", v.LastUsed, newer)
	}
	if v.Confidence != model.ConfLikely {
		t.Errorf("Confidence = %q", v.Confidence)
	}
}

func TestAttributeMicUsesMicSection(t *testing.T) {
	files := map[string][]byte{
		"/a/Local State": localState(map[string]string{"Default": "Person 1"}),
		"/a/Default/Preferences": []byte(fmt.Sprintf(
			`{"profile":{"content_settings":{"exceptions":{"media_stream_camera":{%s},"media_stream_mic":{%s}}}}}`,
			entry("https://cam.example.com:443,*", 1, chromeMicros(t0)),
			entry("https://mic.example.com:443,*", 1, chromeMicros(t0.Add(-time.Hour))))),
	}
	inst := []Instance{{PID: 10, DataDir: "/a"}}
	if v := Attribute(model.KindMic, inst, t0, true, reader(files)); v == nil || v.Origin != "https://mic.example.com" {
		t.Errorf("mic: %+v", v)
	}
	if v := Attribute(model.KindCamera, inst, t0, true, reader(files)); v == nil || v.Origin != "https://cam.example.com" {
		t.Errorf("cam: %+v", v)
	}
}

func TestAttributeConfidenceBoundary(t *testing.T) {
	since := t0
	cases := []struct {
		name       string
		lastUsed   time.Time
		sinceKnown bool
		want       string
	}{
		{"exactly two minutes before since", since.Add(-2 * time.Minute), true, model.ConfLikely},
		{"one second older than the boundary", since.Add(-2*time.Minute - time.Second), true, model.ConfLastUsed},
		{"after since", since.Add(30 * time.Second), true, model.ConfLikely},
		{"since unknown", since.Add(30 * time.Second), false, model.ConfLastUsed},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			files := map[string][]byte{
				"/a/Local State":         localState(map[string]string{"Default": "Person 1"}),
				"/a/Default/Preferences": prefs("media_stream_camera", entry("https://meet.example.com:443,*", 1, chromeMicros(c.lastUsed))),
			}
			v := Attribute(model.KindCamera, []Instance{{PID: 10, DataDir: "/a"}}, since, c.sinceKnown, reader(files))
			if v == nil {
				t.Fatal("nil Via")
			}
			if v.Confidence != c.want {
				t.Errorf("Confidence = %q, want %q", v.Confidence, c.want)
			}
		})
	}
}

func TestAttributeIgnoredEntries(t *testing.T) {
	files := map[string][]byte{
		"/a/Local State": localState(map[string]string{"Default": "Person 1"}),
		"/a/Default/Preferences": prefs("media_stream_camera",
			entry("https://blocked.example.com:443,*", 2, chromeMicros(t0)),
			entry("https://never.example.com:443,*", 1, ""),
			entry("https://asked.example.com:443,*", 0, chromeMicros(t0)),
			entry("https://ok.example.com:443,*", 1, chromeMicros(t0.Add(-time.Hour)))),
	}
	v := Attribute(model.KindCamera, []Instance{{PID: 10, DataDir: "/a"}}, t0, true, reader(files))
	if v == nil || v.Origin != "https://ok.example.com" {
		t.Fatalf("got %+v", v)
	}
}

func TestAttributeNoUsableEntry(t *testing.T) {
	files := map[string][]byte{
		"/a/Local State": localState(map[string]string{"Default": "Person 1"}),
		"/a/Default/Preferences": prefs("media_stream_camera",
			entry("https://blocked.example.com:443,*", 2, chromeMicros(t0)),
			entry("https://never.example.com:443,*", 1, "")),
	}
	if v := Attribute(model.KindCamera, []Instance{{PID: 10, DataDir: "/a"}}, t0, true, reader(files)); v != nil {
		t.Errorf("want nil, got %+v", v)
	}
}

func TestAttributeLocalStateUnreadableFallsBackToDefault(t *testing.T) {
	files := map[string][]byte{
		"/a/Default/Preferences": prefs("media_stream_camera", entry("https://meet.example.com:443,*", 1, chromeMicros(t0))),
	}
	v := Attribute(model.KindCamera, []Instance{{PID: 10, DataDir: "/a"}}, t0, true, reader(files))
	if v == nil || v.Profile != "Default" {
		t.Fatalf("got %+v", v)
	}
}

func TestAttributeLocalStateInvalidFallsBackToDefault(t *testing.T) {
	files := map[string][]byte{
		"/a/Local State":         []byte("{not json"),
		"/a/Default/Preferences": prefs("media_stream_camera", entry("https://meet.example.com:443,*", 1, chromeMicros(t0))),
	}
	v := Attribute(model.KindCamera, []Instance{{PID: 10, DataDir: "/a"}}, t0, true, reader(files))
	if v == nil || v.Profile != "Default" {
		t.Fatalf("got %+v", v)
	}
}

func TestAttributePreferencesUnreadableSkipped(t *testing.T) {
	files := map[string][]byte{
		"/a/Local State":           localState(map[string]string{"Default": "Person 1", "Profile 1": "Person 2"}),
		"/a/Profile 1/Preferences": prefs("media_stream_camera", entry("https://meet.example.com:443,*", 1, chromeMicros(t0))),
		// /a/Default/Preferences missing
	}
	v := Attribute(model.KindCamera, []Instance{{PID: 10, DataDir: "/a"}}, t0, true, reader(files))
	if v == nil || v.Profile != "Person 2" {
		t.Fatalf("got %+v", v)
	}
}

func TestAttributeScreenKindIsNil(t *testing.T) {
	files := map[string][]byte{
		"/a/Local State":         localState(map[string]string{"Default": "Person 1"}),
		"/a/Default/Preferences": prefs("media_stream_camera", entry("https://meet.example.com:443,*", 1, chromeMicros(t0))),
	}
	for _, k := range []model.Kind{model.KindScreen, model.KindAudio, "other"} {
		if v := Attribute(k, []Instance{{PID: 10, DataDir: "/a"}}, t0, true, reader(files)); v != nil {
			t.Errorf("kind %q: want nil, got %+v", k, v)
		}
	}
}

func TestAttributeNothingReadable(t *testing.T) {
	if v := Attribute(model.KindCamera, []Instance{{PID: 10, DataDir: "/a"}}, t0, true, reader(nil)); v != nil {
		t.Errorf("got %+v", v)
	}
	if v := Attribute(model.KindCamera, nil, t0, true, reader(nil)); v != nil {
		t.Errorf("no instances: got %+v", v)
	}
}

func TestAttributeOriginPorts(t *testing.T) {
	cases := []struct{ key, want string }{
		{"https://meet.example.com:443,*", "https://meet.example.com"},
		{"http://plain.example.com:80,*", "http://plain.example.com"},
		{"https://dev.example.com:8443,*", "https://dev.example.com:8443"},
		{"http://dev.example.com:8080,*", "http://dev.example.com:8080"},
		{"https://meet.example.com,*", "https://meet.example.com"},
		{"http://other.example.com:443,*", "http://other.example.com:443"},
		{"https://other.example.com:80,*", "https://other.example.com:80"},
	}
	for _, c := range cases {
		files := map[string][]byte{
			"/a/Local State":         localState(map[string]string{"Default": "Person 1"}),
			"/a/Default/Preferences": prefs("media_stream_mic", entry(c.key, 1, chromeMicros(t0))),
		}
		v := Attribute(model.KindMic, []Instance{{PID: 10, DataDir: "/a"}}, t0, true, reader(files))
		if v == nil || v.Origin != c.want {
			t.Errorf("%s: got %+v, want origin %q", c.key, v, c.want)
		}
	}
}

func TestAttributeEpochConversion(t *testing.T) {
	want := time.Date(2026, 1, 15, 16, 41, 9, 123456000, time.UTC)
	s := chromeMicros(want)
	// Independent checks of the helper itself: the Unix epoch is 11,644,473,600 s after 1601.
	if got := chromeMicros(time.Unix(0, 0)); got != "11644473600000000" {
		t.Fatalf("helper: epoch = %s", got)
	}
	files := map[string][]byte{
		"/a/Local State":         localState(map[string]string{"Default": "Person 1"}),
		"/a/Default/Preferences": prefs("media_stream_camera", entry("https://meet.example.com:443,*", 1, s)),
	}
	v := Attribute(model.KindCamera, []Instance{{PID: 10, DataDir: "/a"}}, want, true, reader(files))
	if v == nil {
		t.Fatal("nil Via")
	}
	if !v.LastUsed.Equal(want) {
		t.Errorf("LastUsed = %v, want %v", v.LastUsed, want)
	}
	// Round trip back to the Chrome representation.
	if got := chromeMicros(v.LastUsed); got != s {
		t.Errorf("round trip = %s, want %s", got, s)
	}
}

func TestAttributeNeverReturnsErrorOnGarbage(t *testing.T) {
	files := map[string][]byte{
		"/a/Local State":         localState(map[string]string{"Default": "Person 1"}),
		"/a/Default/Preferences": []byte(`{"profile":{"content_settings":{"exceptions":{"media_stream_camera":{"https://x.example.com:443,*":{"setting":1,"last_used":"abc"},"https://y.example.com:443,*":"junk"}}}}}`),
	}
	if v := Attribute(model.KindCamera, []Instance{{PID: 10, DataDir: "/a"}}, t0, true, reader(files)); v != nil {
		t.Errorf("got %+v", v)
	}
}

func TestAttributeNewerEntryEncounteredFirst(t *testing.T) {
	older := t0.Add(-30 * time.Minute)
	newer := t0.Add(-20 * time.Minute)
	files := map[string][]byte{
		"/a/Local State":         localState(map[string]string{"Default": "First"}),
		"/a/Default/Preferences": prefs("media_stream_camera", entry("https://newer.example.com:443,*", 1, chromeMicros(newer))),
		"/b/Local State":         localState(map[string]string{"Default": "Second"}),
		"/b/Default/Preferences": prefs("media_stream_camera", entry("https://older.example.com:443,*", 1, chromeMicros(older))),
	}
	inst := []Instance{{PID: 10, DataDir: "/a"}, {PID: 20, DataDir: "/b"}}
	v := Attribute(model.KindCamera, inst, t0, true, reader(files))
	if v == nil || v.PID != 10 || v.Origin != "https://newer.example.com" || v.Profile != "First" {
		t.Errorf("first instance newer: got %+v", v)
	}

	// First profile of one instance holds the newest entry.
	files = map[string][]byte{
		"/a/Local State":           localState(map[string]string{"Default": "First", "Profile 1": "Second"}),
		"/a/Default/Preferences":   prefs("media_stream_camera", entry("https://newer.example.com:443,*", 1, chromeMicros(newer))),
		"/a/Profile 1/Preferences": prefs("media_stream_camera", entry("https://older.example.com:443,*", 1, chromeMicros(older))),
	}
	v = Attribute(model.KindCamera, []Instance{{PID: 10, DataDir: "/a"}}, t0, true, reader(files))
	if v == nil || v.Origin != "https://newer.example.com" || v.Profile != "First" {
		t.Errorf("first profile newer: got %+v", v)
	}
}

func TestAttributeGreatestLastUsedWithinOnePreferences(t *testing.T) {
	older := t0.Add(-30 * time.Minute)
	newer := t0.Add(-20 * time.Minute)
	// Map iteration order is random, so exercise both key orders in the alphabet.
	for _, keys := range [][2]string{
		{"https://a.example.com:443,*", "https://z.example.com:443,*"}, // [0] newer
		{"https://z.example.com:443,*", "https://a.example.com:443,*"}, // [0] newer
	} {
		files := map[string][]byte{
			"/a/Local State": localState(map[string]string{"Default": "Person 1"}),
			"/a/Default/Preferences": prefs("media_stream_camera",
				entry(keys[0], 1, chromeMicros(newer)),
				entry(keys[1], 1, chromeMicros(older))),
		}
		v := Attribute(model.KindCamera, []Instance{{PID: 10, DataDir: "/a"}}, t0, true, reader(files))
		if want := origin(keys[0]); v == nil || v.Origin != want {
			t.Errorf("keys %v: got %+v, want origin %q", keys, v, want)
		}
	}
}

func TestAttributeTwoInstancesInWindowIsNotLikely(t *testing.T) {
	since := t0
	files := map[string][]byte{
		"/a/Local State":         localState(map[string]string{"Default": "Person 1"}),
		"/a/Default/Preferences": prefs("media_stream_camera", entry("https://meet.example.com:443,*", 1, chromeMicros(since.Add(-time.Minute)))),
		"/b/Local State":         localState(map[string]string{"Default": "Automation"}),
		"/b/Default/Preferences": prefs("media_stream_camera", entry("https://test.example.com:443,*", 1, chromeMicros(since.Add(time.Minute)))),
	}
	inst := []Instance{{PID: 10, DataDir: "/a"}, {PID: 20, DataDir: "/b"}}
	v := Attribute(model.KindCamera, inst, since, true, reader(files))
	if v == nil {
		t.Fatal("nil Via")
	}
	if v.Confidence != model.ConfLastUsed {
		t.Errorf("Confidence = %q, want %q", v.Confidence, model.ConfLastUsed)
	}
	if v.Origin != "https://test.example.com" {
		t.Errorf("the overall newest entry is still reported, got %+v", v)
	}
	h := model.Hold{BundleID: "com.google.Chrome", PIDs: []int{10, 20}, Via: v}
	if got, want := format.DropSensor(h), "2 processes share com.google.Chrome: 10, 20 — kill the one you mean"; got != want {
		t.Errorf("DropSensor = %q, want %q", got, want)
	}
}

func TestAttributeTwoProfilesOfOneInstanceInWindowIsLikely(t *testing.T) {
	files := map[string][]byte{
		"/a/Local State":           localState(map[string]string{"Default": "Person 1", "Profile 1": "Person 2"}),
		"/a/Default/Preferences":   prefs("media_stream_camera", entry("https://meet.example.com:443,*", 1, chromeMicros(t0.Add(-time.Minute)))),
		"/a/Profile 1/Preferences": prefs("media_stream_camera", entry("https://test.example.com:443,*", 1, chromeMicros(t0.Add(time.Minute)))),
	}
	inst := []Instance{{PID: 10, DataDir: "/a"}, {PID: 20, DataDir: "/b"}}
	v := Attribute(model.KindCamera, inst, t0, true, reader(files))
	if v == nil || v.Confidence != model.ConfLikely || v.PID != 10 || v.Profile != "Person 2" {
		t.Errorf("got %+v", v)
	}
}

func TestAttributeOneInstanceInWindowOtherOldIsLikely(t *testing.T) {
	files := map[string][]byte{
		"/a/Local State":         localState(map[string]string{"Default": "Person 1"}),
		"/a/Default/Preferences": prefs("media_stream_camera", entry("https://old.example.com:443,*", 1, chromeMicros(t0.Add(-time.Hour)))),
		"/b/Local State":         localState(map[string]string{"Default": "Automation"}),
		"/b/Default/Preferences": prefs("media_stream_camera", entry("https://meet.example.com:443,*", 1, chromeMicros(t0.Add(-time.Minute)))),
	}
	inst := []Instance{{PID: 10, DataDir: "/a"}, {PID: 20, DataDir: "/b"}}
	v := Attribute(model.KindCamera, inst, t0, true, reader(files))
	if v == nil || v.Confidence != model.ConfLikely || v.PID != 20 || v.Origin != "https://meet.example.com" {
		t.Errorf("got %+v", v)
	}
	// Same instances, other order.
	inst = []Instance{{PID: 20, DataDir: "/b"}, {PID: 10, DataDir: "/a"}}
	v = Attribute(model.KindCamera, inst, t0, true, reader(files))
	if v == nil || v.Confidence != model.ConfLikely || v.PID != 20 {
		t.Errorf("swapped: got %+v", v)
	}
}

// A Preferences shaped like a real one: many exception categories whose entries do not
// look like media_stream_* ones, and one category that is not an object at all.
func TestAttributeToleratesRealisticPreferences(t *testing.T) {
	used := chromeMicros(t0.Add(-time.Minute))
	doc := `{
  "profile": {
    "name": "ignored",
    "content_settings": {
      "exceptions": {
        "cookies": {
          "https://a.example.com:443,*": {"setting": {"nested": [1, 2]}, "last_modified": "13400000000000000"},
          "[*.]example.org,*": {"setting": 2, "last_visit": "13400000000000000", "expiration": "0"}
        },
        "notifications": {
          "https://b.example.com:443,*": {"setting": {"anything": true}}
        },
        "flag_like_category": true,
        "null_category": null,
        "list_category": [1, 2, 3],
        "string_category": "x",
        "media_stream_camera": {
          "https://object-setting.example.com:443,*": {"setting": {"v": 1}, "last_used": "` + chromeMicros(t0) + `"},
          "https://string-setting.example.com:443,*": {"setting": "1", "last_used": "` + chromeMicros(t0) + `"},
          "https://junk.example.com:443,*": "not an object",
          "https://meet.example.com:443,*": {
            "setting": 1,
            "last_modified": "13409184000000000",
            "last_visit": "13409184000000000",
            "expiration": "0",
            "model": "0",
            "last_used": "` + used + `"
          }
        },
        "media_stream_mic": {
          "https://number.example.com:443,*": {"setting": 1, "last_used": ` + used + `}
        }
      }
    }
  }
}`
	files := map[string][]byte{
		"/a/Local State":         localState(map[string]string{"Default": "Person 1"}),
		"/a/Default/Preferences": []byte(doc),
	}
	inst := []Instance{{PID: 10, DataDir: "/a"}}

	v := Attribute(model.KindCamera, inst, t0, true, reader(files))
	if v == nil || v.Origin != "https://meet.example.com" || v.Confidence != model.ConfLikely {
		t.Errorf("camera: got %+v", v)
	}
	// last_used as a JSON number.
	v = Attribute(model.KindMic, inst, t0, true, reader(files))
	if v == nil || v.Origin != "https://number.example.com" {
		t.Errorf("mic with numeric last_used: got %+v", v)
	}
}

func TestAttributeLocalStateWithOddProfileEntry(t *testing.T) {
	files := map[string][]byte{
		"/a/Local State": []byte(`{"profile":{"last_active":["x"],"info_cache":{"Default":{"name":7},"Profile 1":true}}}`),
		"/a/Default/Preferences": prefs("media_stream_camera",
			entry("https://meet.example.com:443,*", 1, chromeMicros(t0))),
	}
	v := Attribute(model.KindCamera, []Instance{{PID: 10, DataDir: "/a"}}, t0, true, reader(files))
	if v == nil || v.Profile != "Default" {
		t.Errorf("got %+v", v)
	}
}

func TestAttributeMissingBranchesMeanNoEntries(t *testing.T) {
	docs := map[string]string{
		"no profile":          `{}`,
		"no content_settings": `{"profile":{"name":"x"}}`,
		"no exceptions":       `{"profile":{"content_settings":{}}}`,
		"no category":         `{"profile":{"content_settings":{"exceptions":{"cookies":{}}}}}`,
		"profile not object":  `{"profile":true}`,
		"settings not object": `{"profile":{"content_settings":[]}}`,
		"exceptions is bool":  `{"profile":{"content_settings":{"exceptions":false}}}`,
		"category is bool":    `{"profile":{"content_settings":{"exceptions":{"media_stream_camera":true}}}}`,
	}
	for name, doc := range docs {
		files := map[string][]byte{
			"/a/Local State":         localState(map[string]string{"Default": "Person 1"}),
			"/a/Default/Preferences": []byte(doc),
		}
		if v := Attribute(model.KindCamera, []Instance{{PID: 10, DataDir: "/a"}}, t0, true, reader(files)); v != nil {
			t.Errorf("%s: got %+v", name, v)
		}
	}
}

const (
	psAll    = "/bin/ps"
	mainCmd  = "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
	helper   = "/Applications/Google Chrome.app/Contents/Frameworks/Google Chrome Framework.framework/Helpers/Google Chrome Helper.app/Contents/MacOS/Google Chrome Helper"
	videoSvc = "--type=utility --utility-sub-type=video_capture.mojom.VideoCaptureService --lang=en-US"
	audioSvc = "--type=utility --utility-sub-type=audio.mojom.AudioService --lang=en-US"
	netSvc   = "--type=utility --utility-sub-type=network.mojom.NetworkService --lang=en-US"
)

func psAllKey() string { return runner.Key(psAll, "-axo", "pid=,ppid=,command=") }

func psAllFake(out string) *runner.Fake {
	return &runner.Fake{Responses: map[string]runner.FakeResponse{psAllKey(): {Stdout: []byte(out)}}}
}

func TestCaptureCandidates(t *testing.T) {
	cases := []struct {
		name string
		kind model.Kind
		pids []int
		out  string
		want []int
	}{
		{
			name: "only one of two mains has the video capture child",
			kind: model.KindCamera, pids: []int{100, 200},
			out: "    1     0 /sbin/launchd\n" +
				"  100     1 " + mainCmd + "\n" +
				"  101   100 " + helper + " " + videoSvc + "\n" +
				"  102   100 " + helper + " " + netSvc + "\n" +
				"  200     1 " + mainCmd + " --user-data-dir=/tmp/auto\n" +
				"  201   200 " + helper + " " + netSvc + "\n",
			want: []int{100},
		},
		{
			name: "both have it, returned ascending",
			kind: model.KindCamera, pids: []int{200, 100},
			out: "  200     1 " + mainCmd + "\n" +
				"  201   200 " + helper + " " + videoSvc + "\n" +
				"  100     1 " + mainCmd + "\n" +
				"  101   100 " + helper + " " + videoSvc + "\n",
			want: []int{100, 200},
		},
		{
			name: "neither has it",
			kind: model.KindCamera, pids: []int{100, 200},
			out: "  100     1 " + mainCmd + "\n" +
				"  101   100 " + helper + " " + netSvc + "\n" +
				"  200     1 " + mainCmd + "\n",
			want: nil,
		},
		{
			name: "a helper whose parent is some other process is ignored",
			kind: model.KindCamera, pids: []int{100, 200},
			out: "  100     1 " + mainCmd + "\n" +
				"  200     1 " + mainCmd + "\n" +
				"  900     1 " + mainCmd + " --user-data-dir=/tmp/other\n" +
				"  901   900 " + helper + " " + videoSvc + "\n",
			want: nil,
		},
		{
			name: "a helper is not a candidate through a grandparent",
			kind: model.KindCamera, pids: []int{100},
			out: "  100     1 " + mainCmd + "\n" +
				"  150   100 " + helper + " " + netSvc + "\n" +
				"  151   150 " + helper + " " + videoSvc + "\n",
			want: nil,
		},
		{
			name: "microphone uses the audio service",
			kind: model.KindMic, pids: []int{100, 200},
			out: "  100     1 " + mainCmd + "\n" +
				"  101   100 " + helper + " " + videoSvc + "\n" +
				"  200     1 " + mainCmd + "\n" +
				"  201   200 " + helper + " " + audioSvc + "\n",
			want: []int{200},
		},
		{
			name: "camera ignores the audio service",
			kind: model.KindCamera, pids: []int{100},
			out:  "  100     1 " + mainCmd + "\n  101   100 " + helper + " " + audioSvc + "\n",
			want: nil,
		},
		{
			name: "two helpers of one main count once",
			kind: model.KindCamera, pids: []int{100},
			out: "  100     1 " + mainCmd + "\n" +
				"  101   100 " + helper + " " + videoSvc + "\n" +
				"  102   100 " + helper + " " + videoSvc + "\n",
			want: []int{100},
		},
		{
			name: "malformed lines are skipped",
			kind: model.KindCamera, pids: []int{100},
			out:  "garbage\n\n  x y z\n  100 1\n  101   100 " + helper + " " + videoSvc + "\n",
			want: []int{100},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := CaptureCandidates(context.Background(), psAllFake(c.out), c.kind, c.pids)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}
}

func TestCaptureCandidatesOtherKindsRunNothing(t *testing.T) {
	for _, k := range []model.Kind{model.KindScreen, model.KindAudio, "other"} {
		f := &runner.Fake{}
		got, err := CaptureCandidates(context.Background(), f, k, []int{100})
		if got != nil || err != nil || len(f.Calls) != 0 {
			t.Errorf("kind %q: got %v, %v, calls %v", k, got, err, f.Calls)
		}
	}
	f := &runner.Fake{}
	if got, err := CaptureCandidates(context.Background(), f, model.KindCamera, nil); got != nil || err != nil || len(f.Calls) != 0 {
		t.Errorf("no pids: got %v, %v, calls %v", got, err, f.Calls)
	}
}

func TestCaptureCandidatesRunnerError(t *testing.T) {
	f := &runner.Fake{Responses: map[string]runner.FakeResponse{psAllKey(): {Err: errors.New("exec failed")}}}
	if got, err := CaptureCandidates(context.Background(), f, model.KindCamera, []int{100}); err == nil {
		t.Errorf("want an error, got %v", got)
	}
}

func TestCaptureCandidatesNonZeroExitIsNotAFailure(t *testing.T) {
	f := &runner.Fake{Responses: map[string]runner.FakeResponse{
		psAllKey(): {Stdout: []byte("  101   100 " + helper + " " + videoSvc + "\n"), ExitCode: 1},
	}}
	got, err := CaptureCandidates(context.Background(), f, model.KindCamera, []int{100})
	if err != nil || !slices.Equal(got, []int{100}) {
		t.Errorf("got %v, %v", got, err)
	}
}

func TestInstancesNonZeroExitIsNotAFailure(t *testing.T) {
	f := &runner.Fake{Responses: map[string]runner.FakeResponse{
		psKey("100,999"): {Stdout: []byte("  100 /Applications/Google Chrome.app/Contents/MacOS/Google Chrome\n"), ExitCode: 1},
	}}
	got, err := Instances(context.Background(), f, chrome, []int{100, 999}, home)
	if err != nil || len(got) != 1 || got[0].PID != 100 {
		t.Errorf("got %v, %v", got, err)
	}
}
