package tui

import (
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/phspagiari/onair/internal/model"
	"github.com/phspagiari/onair/internal/procs"
	"github.com/phspagiari/onair/internal/runner"
)

const chromeID = "com.google.Chrome"

var chromeMic = holdKey{model.KindMic, chromeID}

func likelyVia() *model.Via {
	return &model.Via{Origin: "https://meet.example.com", Profile: "Person 1", PID: 81230, LastUsed: t0.Add(-10 * time.Second), Confidence: model.ConfLikely}
}

// viaFixture is the Live fixture with a site attributed to Chrome's microphone hold and
// the Chrome row selected.
func viaFixture(w, h int, via *model.Via, holder int) Model {
	m := fixture(w, h)
	m.viaMap = map[holdKey]viaInfo{chromeMic: {via, holder}}
	m.applyPIDs()
	m.sel[panelSensors] = 1
	return m
}

func TestLiveRowShowsALikelySiteAfterTheName(t *testing.T) {
	m := viaFixture(100, 30, likelyVia(), 81230)
	v := m.View()
	if !strings.Contains(v, "Google Chrome → meet.example.com") {
		t.Errorf("the row lacks the site:\n%s", v)
	}
	if strings.Contains(v, "https://") {
		t.Errorf("the scheme must not show:\n%s", v)
	}
}

func TestLiveRowShowsTheLastSiteWhenNotLikely(t *testing.T) {
	via := likelyVia()
	via.Confidence = model.ConfLastUsed
	v := viaFixture(100, 30, via, 0).View()
	if !strings.Contains(v, "Google Chrome · last: meet.example.com") || strings.Contains(v, "→ meet") {
		t.Errorf("view:\n%s", v)
	}
}

func TestLiveStripStartsWithTheSiteAndNamesTheHolder(t *testing.T) {
	m := viaFixture(100, 30, likelyVia(), 81230)
	sel := m.selection()
	want := "likely meet.example.com · profile Person 1 · pid 81230 (also: 105) · held since 09:59:48"
	if sel.l2 != want {
		t.Errorf("l2 = %q, want %q", sel.l2, want)
	}
	if sel.drop != "kill 81230" {
		t.Errorf("drop = %q", sel.drop)
	}
	// A site alone does not name a process to kill.
	m = viaFixture(100, 30, likelyVia(), 0)
	if got := m.selection().drop; !strings.Contains(got, "2 processes share") {
		t.Errorf("drop = %q, want the list of processes that share the bundle id", got)
	}
	// And without an attribution the strip lists the PIDs only.
	m = viaFixture(100, 30, nil, 0)
	if got := m.selection().l2; got != "pids 105, 81230 · held since 09:59:48" {
		t.Errorf("l2 = %q", got)
	}
}

// A record from a few days ago must not read as today at that time.
func TestLiveStripDatesAnOldLastSite(t *testing.T) {
	via := likelyVia()
	via.Confidence = model.ConfLastUsed
	via.LastUsed = t0.Add(-3*24*time.Hour - 2*time.Hour)
	l2 := viaFixture(100, 30, via, 0).selection().l2
	if want := "last site to use it: meet.example.com at 2026-01-12 08:00 · profile Person 1"; !strings.HasPrefix(l2, want) {
		t.Errorf("l2 = %q, want it to start with %q", l2, want)
	}
	via.LastUsed = t0.Add(-2 * time.Hour)
	if l2 := viaFixture(100, 30, via, 0).selection().l2; !strings.HasPrefix(l2, "last site to use it: meet.example.com at 08:00 · ") {
		t.Errorf("a record from today needs no date: %q", l2)
	}
}

func TestLongNamesGiveWayToTheSite(t *testing.T) {
	m := viaFixture(70, 24, likelyVia(), 0)
	m.state.Active[1].Name = strings.Repeat("Long Name ", 5)
	if v := m.View(); !strings.Contains(v, "→ meet.example.com") {
		t.Errorf("the site was cut before the name:\n%s", v)
	}
}

func TestViewGoldenLiveWithALikelySite(t *testing.T) {
	m := viaFixture(100, 30, likelyVia(), 81230)
	checkGolden(t, "live_via_100x30", m.View(), 100, 30)
}

// ---- results by message, sequenced like pidsMsg

func TestPIDsResultCarriesTheAttribution(t *testing.T) {
	m := newTest(&runner.Fake{})
	m, _ = send(m, streamItem{hasEvent: true, ev: mkEvent(t, t0.Add(-time.Hour), "[mic] Google Chrome (com.google.Chrome)")})
	m, _ = send(m, pidsMsg{seq: m.pidSeq, pids: map[string][]int{chromeID: {105, 81230}},
		via: map[holdKey]viaInfo{chromeMic: {likelyVia(), 81230}}})
	h := m.state.Active[0]
	if h.Via == nil || h.Via.Origin != "https://meet.example.com" || h.HolderPID != 81230 {
		t.Errorf("hold = %+v", h)
	}
}

func TestPIDsResultsReplaceAndSequenceTheAttribution(t *testing.T) {
	m := viaFixture(100, 30, likelyVia(), 105)
	pids := map[string][]int{chromeID: {105, 81230}}
	// An older resolution finishing late changes nothing.
	m.pidSeq = 5
	m, _ = send(m, pidsMsg{seq: 4, pids: pids, via: map[holdKey]viaInfo{}})
	if m.state.Active[1].Via == nil || m.state.Active[1].HolderPID != 105 {
		t.Errorf("a stale result cleared the attribution: %+v", m.state.Active[1])
	}
	// The current one that finds nothing clears the old answer.
	m, _ = send(m, pidsMsg{seq: 5, pids: pids, via: map[holdKey]viaInfo{}})
	if m.state.Active[1].Via != nil || m.state.Active[1].HolderPID != 0 {
		t.Errorf("an attribution that is gone stayed: %+v", m.state.Active[1])
	}
}

func TestAttributionDropsWithItsHolder(t *testing.T) {
	m := viaFixture(100, 30, likelyVia(), 81230)
	m, _ = send(m, streamItem{hasEvent: true, ev: mkEvent(t, t0, "[mic] Google Chrome (com.google.Chrome)")})
	m, _ = send(m, streamItem{hasEvent: true, ev: mkEvent(t, t0.Add(time.Second))}) // released
	m, _ = send(m, streamItem{hasEvent: true, ev: mkEvent(t, t0.Add(2*time.Second), "[mic] Google Chrome (com.google.Chrome)")})
	for _, h := range m.state.Active {
		if h.BundleID == chromeID && (h.Via != nil || h.HolderPID != 0) {
			t.Errorf("a new hold inherited the old site: %+v", h)
		}
	}
}

// ---- periodic run

func TestAttributionReRunsEvery30sWhileABrowserHoldsASensor(t *testing.T) {
	clock := t0
	m := New(&runner.Fake{}, procs.NewResolver(), Options{Now: func() time.Time { return clock }})
	m, _ = send(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m = withBrowserHold(m, chromeID, 105)
	m.viaLast = clock
	seq := m.pidSeq
	step := func(d time.Duration) {
		clock = clock.Add(d)
		m, _ = send(m, tickMsg(clock))
	}
	step(29 * time.Second)
	if m.pidSeq != seq {
		t.Fatal("ran before 30s")
	}
	step(time.Second)
	if m.pidSeq != seq+1 || !m.viaInflight {
		t.Fatalf("no PID resolution at 30s: seq %d inflight %v", m.pidSeq, m.viaInflight)
	}
	step(time.Minute)
	if m.pidSeq != seq+1 {
		t.Error("a run is in flight: another must not start")
	}
	m, _ = send(m, pidsMsg{seq: m.pidSeq, pids: map[string][]int{chromeID: {105}}, via: map[holdKey]viaInfo{}})
	if m.viaInflight {
		t.Error("the result did not clear the in-flight flag")
	}
	step(30 * time.Second)
	if m.pidSeq != seq+2 {
		t.Error("no run 30s after the last one")
	}
}

// The periodic run must see instances that started after the hold began: elimination
// over the PIDs from the start of the hold could name a process that is not capturing.
func TestPeriodicRunResolvesPIDsAgainBeforeChoosingTheHolder(t *testing.T) {
	const (
		chromeExe = "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
		helper    = "/Applications/Google Chrome.app/Contents/Frameworks/Google Chrome Framework.framework/Helpers/Google Chrome Helper.app/Contents/MacOS/Google Chrome Helper"
		video     = "--type=utility --utility-sub-type=video_capture.mojom.VideoCaptureService"
		network   = "--type=utility --utility-sub-type=network.mojom.NetworkService"
	)
	chromeLines := func(pids ...string) runner.FakeResponse {
		var b strings.Builder
		for _, p := range pids {
			b.WriteString(p + " " + chromeExe + "\n")
		}
		return runner.FakeResponse{Stdout: []byte(b.String())}
	}
	f := &runner.Fake{Responses: map[string]runner.FakeResponse{
		runner.Key(procs.PSPath, "-axo", "pid=,comm="): chromeLines("105", "2001", "3001"), // 3001 started after the hold
		"/bin/ps -o pid=,command= -p 105,2001":         chromeLines("105", "2001"),
		"/bin/ps -o pid=,command= -p 105,2001,3001":    chromeLines("105", "2001", "3001"),
		"/bin/ps -axo pid=,ppid=,command=": {Stdout: []byte(strings.Join([]string{
			"106 105 " + helper + " " + video,     // 105's capture helper lingers
			"2002 2001 " + helper + " " + network, // 2001 is not capturing
			"3002 3001 " + helper + " " + video,   // 3001 is capturing now
		}, "\n") + "\n")},
	}}
	res := procs.NewResolver()
	res.ReadFile = func(string) ([]byte, error) {
		return []byte(`<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict><key>CFBundleIdentifier</key><string>com.google.Chrome</string></dict></plist>`), nil
	}
	clock := t0
	m := New(f, res, Options{Now: func() time.Time { return clock }})
	m, _ = send(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m.state = model.SensorState{Known: true, Active: []model.Hold{{Kind: model.KindCamera, BundleID: chromeID, Name: "Google Chrome", Since: t0.Add(-time.Hour), SinceKnown: true, PIDs: []int{105, 2001}}}}
	m.pidMap[chromeID] = []int{105, 2001}
	m.viaLast = t0

	clock = clock.Add(viaEvery)
	m, cmd := send(m, tickMsg(clock))
	m = settle(m, cmd, 3)
	h := m.state.Active[0]
	if want := []int{105, 2001, 3001}; !slices.Equal(h.PIDs, want) {
		t.Fatalf("PIDs = %v, want %v: the periodic run used the list from the start of the hold", h.PIDs, want)
	}
	if h.HolderPID != 0 {
		t.Errorf("HolderPID = %d, want 0: two instances (105 and 3001) have a capture helper", h.HolderPID)
	}
	if m.viaInflight {
		t.Error("the result did not clear the in-flight flag")
	}
}

func TestAttributionDoesNotRunForOtherAppsOrWithoutPIDs(t *testing.T) {
	clock := t0.Add(time.Hour)
	m := New(&runner.Fake{}, procs.NewResolver(), Options{Now: func() time.Time { return clock }})
	m, _ = send(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m = withBrowserHold(m, "com.example.rec", 35100)
	seq := m.pidSeq
	m, _ = send(m, tickMsg(clock))
	if m.pidSeq != seq || m.viaInflight {
		t.Error("ran for an app that is not a browser")
	}
	m = withBrowserHold(m, chromeID)
	m, _ = send(m, tickMsg(clock))
	if m.pidSeq != seq || m.viaInflight {
		t.Error("ran for a browser whose PIDs are not resolved")
	}
}

func withBrowserHold(m Model, bundleID string, pids ...int) Model {
	m.state = model.SensorState{Known: true, Active: []model.Hold{{Kind: model.KindMic, BundleID: bundleID, Name: "App", Since: t0.Add(-time.Hour), SinceKnown: true, PIDs: pids}}}
	return m
}

// ---- the commands run collect.AttachVia

func chromeMicros(at time.Time) string {
	return strconv.FormatInt((at.Unix()+11644473600)*1_000_000, 10)
}

const (
	chromeUD = "/Users/example/Library/Application Support/Google/Chrome"
	psChrome = "/bin/ps -o pid=,command= -p 105"
)

func viaRunner() (*runner.Fake, func(string) ([]byte, error)) {
	f := &runner.Fake{Responses: map[string]runner.FakeResponse{
		psChrome: {Stdout: []byte("105 /Applications/Google Chrome.app/Contents/MacOS/Google Chrome\n")},
	}}
	prefs := fmt.Sprintf(`{"profile":{"content_settings":{"exceptions":{"media_stream_mic":{"https://meet.example.com:443,*":{"last_used":%q,"setting":1}}}}}}`,
		chromeMicros(t0.Add(-59*time.Minute)))
	read := func(p string) ([]byte, error) {
		if p == chromeUD+"/Default/Preferences" {
			return []byte(prefs), nil
		}
		return nil, os.ErrNotExist
	}
	return f, read
}

func TestPIDsCommandRunsTheAttributionAfterThePIDs(t *testing.T) {
	f, read := viaRunner()
	f.Responses[runner.Key(procs.PSPath, "-axo", "pid=,comm=")] = runner.FakeResponse{
		Stdout: []byte("105 /Applications/Google Chrome.app/Contents/MacOS/Google Chrome\n"),
	}
	res := procs.NewResolver()
	res.ReadFile = func(string) ([]byte, error) {
		return []byte(`<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict><key>CFBundleIdentifier</key><string>com.google.Chrome</string></dict></plist>`), nil
	}
	m := New(f, res, Options{Now: func() time.Time { return t0 }, Home: "/Users/example", ReadFile: read})
	m, _ = send(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m, cmd := send(m, streamItem{hasEvent: true, ev: mkEvent(t, t0.Add(-time.Hour), "[mic] Google Chrome (com.google.Chrome)")})
	if cmd == nil {
		t.Fatal("no command")
	}
	msg := m.pidsCmd()()
	pm, ok := msg.(pidsMsg)
	if !ok {
		t.Fatalf("cmd returned %T", msg)
	}
	if m.state.Active[0].Via != nil {
		t.Fatal("the command wrote to the model's own holds")
	}
	if got := pm.via[chromeMic]; got.via == nil || got.via.Origin != "https://meet.example.com" {
		t.Fatalf("pidsMsg.via = %+v (pids %v, err %v)", pm.via, pm.pids, pm.err)
	}
	m, _ = send(m, pm)
	// The hold began before the log window, so its start is unknown and the site is
	// only the last one to use the microphone, never "likely".
	if v := m.View(); !strings.Contains(v, "Google Chrome · last: meet.example.com") {
		t.Errorf("the Live row lacks the site:\n%s", v)
	}
}

func TestPIDsCommandSkipsTheAttributionWhenPSFailed(t *testing.T) {
	f, read := viaRunner() // no `ps -axo` response: the process list is unreadable
	m := New(f, procs.NewResolver(), Options{Now: func() time.Time { return t0 }, Home: "/Users/example", ReadFile: read})
	m = withBrowserHold(m, chromeID, 105)
	pm := m.pidsCmd()().(pidsMsg)
	if pm.err == nil || len(pm.via) != 0 {
		t.Errorf("err %v via %v", pm.err, pm.via)
	}
	for _, c := range f.Calls {
		if c == psChrome {
			t.Error("the browser ps ran with the PIDs unknown")
		}
	}
}
