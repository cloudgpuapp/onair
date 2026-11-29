package tui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/phspagiari/onair/internal/model"
	"github.com/phspagiari/onair/internal/procs"
	"github.com/phspagiari/onair/internal/runner"
	"github.com/phspagiari/onair/internal/sensors"
	"github.com/phspagiari/onair/internal/services"
)

var (
	zzt = time.FixedZone("ZZT", -7*3600)
	t0  = time.Date(2026, 1, 15, 10, 0, 0, 0, zzt)
)

const (
	chromeEntry = "[cam] Google Chrome (com.google.Chrome)"
	grabEntry   = "[mic] Example (com.example.rec)"
)

func newTest(f *runner.Fake) Model {
	m := New(f, procs.NewResolver(), Options{
		Now:      func() time.Time { return t0 },
		Host:     "mbp-test",
		Backfill: 12 * time.Hour,
	})
	m, _ = send(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	return m
}

func send(m Model, msg tea.Msg) (Model, tea.Cmd) {
	nm, cmd := m.Update(msg)
	return nm.(Model), cmd
}

func press(m Model, k tea.KeyMsg) (Model, tea.Cmd) { return send(m, k) }

func runes(s string) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)} }

// mkEvent builds a sensor event the way the parser would: from a real message.
func mkEvent(t *testing.T, at time.Time, entries ...string) sensors.Event {
	t.Helper()
	msg := sensors.Prefix + "[" + strings.Join(entries, ", ") + "]"
	parsed, ok := sensors.ParseMessage(msg)
	if !ok {
		t.Fatalf("bad test message %q", msg)
	}
	return sensors.Event{At: at, Message: msg, Entries: parsed}
}

func listenerRows(n int) []model.Listener {
	rows := make([]model.Listener, n)
	for i := range rows {
		rows[i] = model.Listener{Port: 7000 + i, Bind: "*", Scope: "all", Command: "ControlCenter", PID: 1240 + i, User: "alex"}
	}
	return rows
}

func TestTabCyclesAndWraps(t *testing.T) {
	m := newTest(&runner.Fake{})
	want := []panelID{panelSharing, panelListeners, panelSensors, panelSharing}
	for i, w := range want {
		m, _ = press(m, tea.KeyMsg{Type: tea.KeyTab})
		if m.focus != w {
			t.Fatalf("tab %d: focus = %d, want %d", i+1, m.focus, w)
		}
	}
	// shift+tab walks back, wrapping below the first panel.
	m.focus = panelSensors
	for i, w := range []panelID{panelListeners, panelSharing, panelSensors} {
		m, _ = press(m, tea.KeyMsg{Type: tea.KeyShiftTab})
		if m.focus != w {
			t.Fatalf("shift+tab %d: focus = %d, want %d", i+1, m.focus, w)
		}
	}
}

func TestSelectionClampsAtBothEnds(t *testing.T) {
	m := newTest(&runner.Fake{})
	m, _ = send(m, listenersMsg{ls: listenerRows(3)})
	m.focus = panelListeners

	m, _ = press(m, tea.KeyMsg{Type: tea.KeyUp})
	m, _ = press(m, runes("k"))
	if got := m.sel[panelListeners]; got != 0 {
		t.Fatalf("up at the top: sel = %d, want 0", got)
	}
	for range 6 {
		m, _ = press(m, tea.KeyMsg{Type: tea.KeyDown})
	}
	if got := m.sel[panelListeners]; got != 2 {
		t.Fatalf("down past the end: sel = %d, want 2", got)
	}
	m, _ = press(m, runes("j"))
	m, _ = press(m, runes("k"))
	if got := m.sel[panelListeners]; got != 1 {
		t.Fatalf("j then k: sel = %d, want 1", got)
	}
}

func TestSelectionClampsWhenListenersShrink(t *testing.T) {
	m := newTest(&runner.Fake{})
	m, _ = send(m, listenersMsg{ls: listenerRows(8)})
	m.focus = panelListeners
	for range 7 {
		m, _ = press(m, runes("j"))
	}
	if m.sel[panelListeners] != 7 {
		t.Fatalf("setup: sel = %d, want 7", m.sel[panelListeners])
	}
	m, _ = send(m, listenersMsg{ls: listenerRows(2)})
	if got := m.sel[panelListeners]; got != 1 {
		t.Errorf("after shrink to 2: sel = %d, want 1", got)
	}
	if got := m.top[panelListeners]; got != 0 {
		t.Errorf("after shrink to 2: top = %d, want 0", got)
	}
	m, _ = send(m, listenersMsg{ls: []model.Listener{}})
	if got := m.sel[panelListeners]; got != 0 {
		t.Errorf("after shrink to none: sel = %d, want 0", got)
	}
}

func TestListenersScrollKeepsSelectionVisible(t *testing.T) {
	m := newTest(&runner.Fake{}) // 100x30: the Listeners panel has 7 inner rows
	m, _ = send(m, listenersMsg{ls: listenerRows(20)})
	m.focus = panelListeners
	for range 12 {
		m, _ = press(m, runes("j"))
	}
	_, _, lH := m.layout()
	vis := lH - 2
	if sel, top := m.sel[panelListeners], m.top[panelListeners]; sel < top || sel >= top+vis {
		t.Errorf("sel %d outside window [%d, %d)", sel, top, top+vis)
	}
	for range 12 {
		m, _ = press(m, runes("k"))
	}
	if top := m.top[panelListeners]; top != 0 {
		t.Errorf("back at the top: top = %d, want 0", top)
	}
}

func TestHistoryToggle(t *testing.T) {
	m := newTest(&runner.Fake{})
	m.sel[panelSensors] = 2
	m, _ = press(m, runes("h"))
	if !m.history || m.sel[panelSensors] != 0 {
		t.Fatalf("after h: history=%v sel=%d", m.history, m.sel[panelSensors])
	}
	m, _ = press(m, runes("h"))
	if m.history {
		t.Fatal("second h did not switch back to current holders")
	}
}

func TestStreamEventChangesActiveHolds(t *testing.T) {
	m := newTest(&runner.Fake{})
	if m.state.Known {
		t.Fatal("a fresh model must not know the sensor state")
	}
	m, cmd := send(m, streamItem{hasEvent: true, ev: mkEvent(t, t0.Add(-time.Minute), chromeEntry)})
	if !m.state.Known || len(m.state.Active) != 1 || m.state.Active[0].BundleID != "com.google.Chrome" {
		t.Fatalf("after one event: %+v", m.state)
	}
	if cmd == nil {
		t.Error("a stream item must re-arm the stream wait")
	}
	m, _ = send(m, streamItem{hasEvent: true, ev: mkEvent(t, t0)}) // empty set: released
	if len(m.state.Active) != 0 || len(m.state.History) != 1 {
		t.Errorf("after release: active %d, history %d", len(m.state.Active), len(m.state.History))
	}
}

func TestStreamMalformedCountsAsFormatFailure(t *testing.T) {
	m := newTest(&runner.Fake{})
	m, _ = send(m, streamItem{hasEvent: true, ev: mkEvent(t, t0)})
	m, _ = send(m, streamItem{malformed: 1})
	m, _ = send(m, streamItem{malformed: 1})
	if m.state.FormatFailures != 2 {
		t.Errorf("FormatFailures = %d, want 2", m.state.FormatFailures)
	}
	if !strings.Contains(m.View(), "log format changed?") {
		t.Error("the Sensors footer must warn that the log format changed")
	}
}

func TestBackfillMerges(t *testing.T) {
	m := newTest(&runner.Fake{})
	if !m.loadingHistory {
		t.Fatal("history must be loading at startup")
	}
	m, _ = send(m, backfillMsg{tag: tagRecent, events: []sensors.Event{mkEvent(t, t0.Add(-5*time.Minute), chromeEntry)}})
	if !m.loadingHistory {
		t.Error("the recent backfill must not end the loading note")
	}
	long := []sensors.Event{
		mkEvent(t, t0.Add(-5*time.Minute), chromeEntry), // duplicate of the recent one
		mkEvent(t, t0.Add(-3*time.Hour), grabEntry),
		mkEvent(t, t0.Add(-2*time.Hour)),
	}
	m, _ = send(m, backfillMsg{tag: tagHistory, events: long})
	if m.loadingHistory {
		t.Error("the long backfill must end the loading note")
	}
	if m.log.Len() != 3 {
		t.Errorf("log has %d events, want 3 (de-duplicated)", m.log.Len())
	}
	if len(m.state.Active) != 1 || len(m.state.History) != 1 {
		t.Errorf("active %d, history %d", len(m.state.Active), len(m.state.History))
	}
}

func TestBackfillErrorShowsInSensorsFooter(t *testing.T) {
	m := newTest(&runner.Fake{})
	m, _ = send(m, backfillMsg{tag: tagHistory, err: errors.New("log show: exit code 1\nsecond line")})
	if m.loadingHistory {
		t.Error("a failed long backfill still ends the loading note")
	}
	if m.state.Known {
		t.Error("with no events at all the sensors stay unknown")
	}
	v := m.View()
	if !strings.Contains(v, "log show: exit code 1") || strings.Contains(v, "second line") {
		t.Errorf("footer must carry only the error's first line:\n%s", v)
	}
}

func TestListenersErrorMarksPanelAndAirPlayUnknown(t *testing.T) {
	m := newTest(&runner.Fake{})
	m, _ = send(m, listenersMsg{ls: listenerRows(2)})
	m, _ = send(m, listenersMsg{err: errors.New("lsof: exit status 2\nmore")})
	if m.listenersErr != "lsof: exit status 2" {
		t.Errorf("listenersErr = %q", m.listenersErr)
	}
	if len(m.listeners) != 0 {
		t.Error("a failed collector must not leave stale rows behind")
	}
	var air model.Service
	for _, s := range m.serviceRows() {
		if s.ID == "airplay_receiver" {
			air = s
		}
	}
	if air.State != model.Unknown || air.Err == "" {
		t.Errorf("AirPlay = %+v, want unknown with an error", air)
	}
	if v := m.View(); !strings.Contains(v, "lsof: exit status 2") {
		t.Errorf("Listeners footer lacks the error:\n%s", v)
	}
}

func TestListenersOKInfersAirPlay(t *testing.T) {
	m := newTest(&runner.Fake{})
	m, _ = send(m, listenersMsg{ls: listenerRows(1)}) // ControlCenter on 7000
	for _, s := range m.serviceRows() {
		if s.ID == "airplay_receiver" && s.State != model.On {
			t.Errorf("AirPlay = %+v, want on", s)
		}
	}
	m, _ = send(m, listenersMsg{ls: []model.Listener{}})
	for _, s := range m.serviceRows() {
		if s.ID == "airplay_receiver" && (s.State != model.Off || !s.Inferred) {
			t.Errorf("AirPlay = %+v, want off (inferred)", s)
		}
	}
}

func TestServiceRowsOrderMatchesServicesAll(t *testing.T) {
	m := newTest(&runner.Fake{})
	want := []string{"remote_login", "screen_sharing", "file_sharing", "remote_apple_events", "airplay_receiver", "bluetooth"}
	check := func(stage string) {
		t.Helper()
		rows := m.serviceRows()
		if len(rows) != len(want) {
			t.Fatalf("%s: %d rows, want %d", stage, len(rows), len(want))
		}
		for i, s := range rows {
			if s.ID != want[i] {
				t.Errorf("%s: row %d = %s, want %s", stage, i, s.ID, want[i])
			}
		}
	}
	check("placeholders")
	all := services.All(context.Background(), &runner.Fake{}, nil, errors.New("x"))
	var launchctl []model.Service
	launchctl = append(launchctl, all[:4]...)
	m, _ = send(m, launchctlMsg{svcs: launchctl})
	m, _ = send(m, bluetoothMsg{svc: all[5]})
	m, _ = send(m, listenersMsg{ls: nil})
	check("loaded")
}

func TestCopySendsExactDropText(t *testing.T) {
	f := &runner.Fake{Responses: map[string]runner.FakeResponse{pbcopyPath: {}}}
	m := newTest(f)
	m, _ = send(m, listenersMsg{ls: []model.Listener{{Port: 8000, Bind: "127.0.0.1", Scope: "loopback", Command: "node", PID: 23450, User: "alex"}}})
	m.focus = panelListeners

	m, cmd := press(m, runes("c"))
	if cmd == nil {
		t.Fatal("c returned no command")
	}
	msg := cmd()
	if got := string(f.Stdin[pbcopyPath]); got != "kill 23450" {
		t.Fatalf("pbcopy stdin = %q, want %q", got, "kill 23450")
	}
	m, clear := send(m, msg)
	if m.note != "copied" {
		t.Errorf("note = %q, want copied", m.note)
	}
	if !strings.Contains(m.View(), "copied") {
		t.Error("the footer must show copied")
	}
	if clear == nil {
		t.Fatal("copied must schedule its own removal")
	}
	m, _ = send(m, clearNoteMsg{seq: m.noteSeq})
	if m.note != "" {
		t.Errorf("note after clear = %q", m.note)
	}
}

func TestStaleClearDoesNotEraseNewerNote(t *testing.T) {
	m := newTest(&runner.Fake{})
	m, _ = send(m, copyMsg{})
	old := m.noteSeq
	m, _ = send(m, copyMsg{err: errors.New("pbcopy exit 1")})
	m, _ = send(m, clearNoteMsg{seq: old})
	if !strings.Contains(m.note, "pbcopy exit 1") {
		t.Errorf("note = %q, want the newer error to survive", m.note)
	}
}

func TestCopyOnSharingServiceSendsHint(t *testing.T) {
	f := &runner.Fake{Responses: map[string]runner.FakeResponse{pbcopyPath: {}}}
	m := newTest(f)
	m, _ = send(m, launchctlMsg{svcs: []model.Service{
		{ID: "remote_login", Label: "Remote Login", State: model.On, Hint: "System Settings → General → Sharing → Remote Login"},
	}})
	m.focus = panelSharing
	_, cmd := press(m, runes("c"))
	cmd()
	if got := string(f.Stdin[pbcopyPath]); got != "System Settings → General → Sharing → Remote Login" {
		t.Errorf("pbcopy stdin = %q", got)
	}
}

func TestCopyIdleRowCopiesNothing(t *testing.T) {
	f := &runner.Fake{}
	m := newTest(f)
	m, _ = send(m, streamItem{hasEvent: true, ev: mkEvent(t, t0)}) // known, all idle
	m, _ = press(m, runes("c"))                                    // the returned command is only the note's own timer
	if !strings.Contains(m.note, "nothing to copy") {
		t.Errorf("note = %q", m.note)
	}
	if len(f.Calls) != 0 {
		t.Errorf("unexpected calls %v", f.Calls)
	}
}

func TestCopyFailureShowsError(t *testing.T) {
	f := &runner.Fake{Responses: map[string]runner.FakeResponse{pbcopyPath: {ExitCode: 1}}}
	m := newTest(f)
	m, _ = send(m, listenersMsg{ls: listenerRows(1)})
	m.focus = panelListeners
	_, cmd := press(m, runes("c"))
	m, _ = send(m, cmd())
	if !strings.Contains(m.note, "pbcopy exit 1") {
		t.Errorf("note = %q", m.note)
	}
}

func TestQuit(t *testing.T) {
	for _, k := range []tea.KeyMsg{runes("q"), {Type: tea.KeyCtrlC}} {
		m := newTest(&runner.Fake{})
		_, cmd := press(m, k)
		if cmd == nil {
			t.Fatalf("%v: no command", k)
		}
		if _, ok := cmd().(tea.QuitMsg); !ok {
			t.Errorf("%v: did not quit", k)
		}
		if m.ctx.Err() == nil {
			t.Errorf("%v: quitting must cancel the context so the stream child dies", k)
		}
	}
}

func TestTooSmall(t *testing.T) {
	for _, sz := range []tea.WindowSizeMsg{{Width: 39, Height: 30}, {Width: 100, Height: 15}, {Width: 20, Height: 5}} {
		m := newTest(&runner.Fake{})
		m, _ = send(m, sz)
		if got := m.View(); got != "terminal too small" {
			t.Errorf("%dx%d: View = %q", sz.Width, sz.Height, got)
		}
	}
	m := newTest(&runner.Fake{})
	m, _ = send(m, tea.WindowSizeMsg{Width: 40, Height: 16})
	if strings.Contains(m.View(), "too small") {
		t.Error("40x16 is the minimum and must render")
	}
}

func TestPIDsResolveAndDropText(t *testing.T) {
	m := newTest(&runner.Fake{})
	m, _ = send(m, streamItem{hasEvent: true, ev: mkEvent(t, t0.Add(-time.Hour), chromeEntry)})
	sel := m.selection()
	if sel.drop != "" || !strings.Contains(sel.l2, "resolving") {
		t.Errorf("before PIDs resolve: %+v (must not claim no process was found)", sel)
	}

	m, _ = send(m, pidsMsg{seq: m.pidSeq, pids: map[string][]int{"com.google.Chrome": {105, 81230}}})
	sel = m.selection()
	want := "2 processes share com.google.Chrome: 105, 81230 — kill the one you mean"
	if sel.drop != want {
		t.Errorf("drop = %q, want %q", sel.drop, want)
	}

	m, _ = send(m, pidsMsg{seq: m.pidSeq, pids: map[string][]int{"com.google.Chrome": {105}}})
	if sel = m.selection(); sel.drop != "kill 105" || !strings.Contains(sel.l2, "pid 105") {
		t.Errorf("one pid: %+v", sel)
	}

	m, _ = send(m, pidsMsg{seq: m.pidSeq, pids: map[string][]int{"com.google.Chrome": {}}})
	if sel = m.selection(); sel.drop != "no running process found for com.google.Chrome" {
		t.Errorf("no pid: %+v", sel)
	}
}

func TestFailedPSIsUnknownNotNoProcess(t *testing.T) {
	f := &runner.Fake{Responses: map[string]runner.FakeResponse{pbcopyPath: {}}}
	m := newTest(f)
	m, _ = send(m, streamItem{hasEvent: true, ev: mkEvent(t, t0.Add(-2*time.Hour))}) // so the hold's start is known
	m, _ = send(m, streamItem{hasEvent: true, ev: mkEvent(t, t0.Add(-time.Hour), chromeEntry)})
	m, _ = send(m, pidsMsg{
		seq:  m.pidSeq,
		pids: map[string][]int{"com.google.Chrome": {}},
		err:  errors.New("ps: exit status 1\nsecond line"),
	})
	sel := m.selection()
	if want := "pids unknown (ps: exit status 1) · held since 09:00:00"; sel.l2 != want {
		t.Errorf("l2 = %q, want %q", sel.l2, want)
	}
	if sel.drop != "process list unavailable" {
		t.Errorf("drop = %q, want %q", sel.drop, "process list unavailable")
	}
	if v := m.View(); strings.Contains(v, "no running process") || strings.Contains(v, "no process found") {
		t.Errorf("a failed ps must not read as no process:\n%s", v)
	}

	_, cmd := press(m, runes("c"))
	cmd()
	if got := string(f.Stdin[pbcopyPath]); got != "process list unavailable" {
		t.Errorf("pbcopy stdin = %q", got)
	}

	// A later successful resolution clears the error.
	m, _ = send(m, pidsMsg{seq: m.pidSeq, pids: map[string][]int{"com.google.Chrome": {105}}})
	sel = m.selection()
	if sel.drop != "kill 105" || !strings.Contains(sel.l2, "pid 105") || strings.Contains(sel.l2, "unknown") {
		t.Errorf("after a good ps: %+v", sel)
	}
}

func TestPIDsCmdCarriesPSError(t *testing.T) {
	f := &runner.Fake{Responses: map[string]runner.FakeResponse{
		runner.Key(procs.PSPath, "-axo", "pid=,comm="): {ExitCode: 1},
	}}
	m := newTest(f)
	m.log.Merge([]sensors.Event{mkEvent(t, t0.Add(-time.Hour), chromeEntry)})
	msg, ok := m.recompute()().(pidsMsg)
	if !ok {
		t.Fatal("recompute did not return a pidsMsg command")
	}
	if msg.err == nil || !strings.Contains(msg.err.Error(), "ps") {
		t.Errorf("err = %v, want the ps error", msg.err)
	}
}

func TestRecomputeResolvesPIDsOnlyWhenActiveSetChanges(t *testing.T) {
	f := &runner.Fake{Responses: map[string]runner.FakeResponse{
		runner.Key(procs.PSPath, "-axo", "pid=,comm="): {Stdout: []byte("  42 /nonexistent/Foo.app/Contents/MacOS/Foo\n")},
	}}
	m := newTest(f)
	m.log.Merge([]sensors.Event{mkEvent(t, t0.Add(-time.Hour), chromeEntry)})
	cmd := m.recompute()
	if cmd == nil {
		t.Fatal("a new active key must resolve PIDs")
	}
	msg, ok := cmd().(pidsMsg)
	if !ok {
		t.Fatalf("cmd returned %T, want pidsMsg", cmd())
	}
	if pids, ok := msg.pids["com.google.Chrome"]; !ok || len(pids) != 0 {
		t.Errorf("pids = %v, want an empty resolved entry", msg.pids)
	}
	if again := m.recompute(); again != nil {
		t.Error("an unchanged active set must not re-run ps")
	}
	m.log.Merge([]sensors.Event{mkEvent(t, t0.Add(-time.Minute), chromeEntry, grabEntry)})
	if m.recompute() == nil {
		t.Error("a new key (mic) must resolve PIDs again")
	}
}

func TestStalePIDsDroppedWhenHolderChanges(t *testing.T) {
	m := newTest(&runner.Fake{})
	m, _ = send(m, streamItem{hasEvent: true, ev: mkEvent(t, t0.Add(-time.Hour), chromeEntry)})
	m, _ = send(m, pidsMsg{seq: m.pidSeq, pids: map[string][]int{"com.google.Chrome": {105}}})
	m, _ = send(m, streamItem{hasEvent: true, ev: mkEvent(t, t0.Add(-30*time.Minute))}) // released
	m, _ = send(m, streamItem{hasEvent: true, ev: mkEvent(t, t0.Add(-time.Minute), chromeEntry)})
	if h := m.state.Active[0]; h.PIDs != nil {
		t.Errorf("PIDs %v survived a release; they may belong to a dead process", h.PIDs)
	}
}

func TestRefreshRunsEveryCollector(t *testing.T) {
	m := newTest(&runner.Fake{})
	m, _ = send(m, streamItem{hasEvent: true, ev: mkEvent(t, t0, chromeEntry)})
	for i := range m.timers {
		m.timers[i].inflight = false
	}
	m, cmd := press(m, runes("r"))
	if cmd == nil {
		t.Fatal("r returned no command")
	}
	for i, tm := range m.timers {
		if !tm.inflight || !tm.last.Equal(t0) {
			t.Errorf("collector %d not restarted: %+v", i, tm)
		}
	}
}

func TestTickDispatchesCollectorsOnTheirCadence(t *testing.T) {
	clock := t0
	m := New(&runner.Fake{}, procs.NewResolver(), Options{Now: func() time.Time { return clock }})
	m, _ = send(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	for i := range m.timers { // the startup results have arrived
		m.timers[i].inflight = false
	}
	started := func() (n [numTimers]bool) {
		for i, tm := range m.timers {
			n[i] = tm.inflight
		}
		return n
	}
	step := func(d time.Duration) [numTimers]bool {
		clock = clock.Add(d)
		m, _ = send(m, tickMsg(clock))
		s := started()
		for i := range m.timers {
			m.timers[i].inflight = false
		}
		return s
	}
	if got := step(time.Second); got != [numTimers]bool{} {
		t.Errorf("t+1s: %v, nothing is due yet", got)
	}
	if got := step(4 * time.Second); got != [numTimers]bool{tListeners: true} {
		t.Errorf("t+5s: %v, want only listeners", got)
	}
	if got := step(5 * time.Second); got != [numTimers]bool{tListeners: true, tLaunchctl: true} {
		t.Errorf("t+10s: %v, want listeners and launchctl", got)
	}
	if got := step(20 * time.Second); got != [numTimers]bool{tListeners: true, tLaunchctl: true, tBluetooth: true} {
		t.Errorf("t+30s: %v, want all three", got)
	}
}

func TestTickSkipsACollectorStillInFlight(t *testing.T) {
	clock := t0
	m := New(&runner.Fake{}, procs.NewResolver(), Options{Now: func() time.Time { return clock }})
	clock = clock.Add(time.Minute)
	m, _ = send(m, tickMsg(clock)) // the startup collectors never returned
	if m.timers[tListeners].last.Equal(clock) {
		t.Error("an in-flight collector must not be started again")
	}
}

// --- stream ---

func TestBackoffSequence(t *testing.T) {
	want := []time.Duration{time.Second, 2 * time.Second, 5 * time.Second, 30 * time.Second, 30 * time.Second, 30 * time.Second}
	for i, w := range want {
		if got := backoff(i + 1); got != w {
			t.Errorf("backoff(%d) = %v, want %v", i+1, got, w)
		}
	}
	if backoff(0) != time.Second {
		t.Error("backoff(0) must clamp to the first step")
	}
}

func TestStreamDownCountsAndResets(t *testing.T) {
	m := newTest(&runner.Fake{})
	for n := 1; n <= 3; n++ {
		var cmd tea.Cmd
		m, cmd = send(m, streamItem{down: true})
		if m.streamFailures != n || !m.streamDown || cmd == nil {
			t.Fatalf("failure %d: failures=%d down=%v cmd=%v", n, m.streamFailures, m.streamDown, cmd != nil)
		}
	}
	if !strings.Contains(m.View(), "stream down, retrying") {
		t.Error("the Sensors footer must say the stream is down")
	}
	m, _ = send(m, streamItem{hasEvent: true, ev: mkEvent(t, t0)})
	if m.streamFailures != 0 || m.streamDown {
		t.Errorf("a good line must reset the backoff: failures=%d down=%v", m.streamFailures, m.streamDown)
	}
	if strings.Contains(m.View(), "stream down") {
		t.Error("the note must clear after a good line")
	}
}

func TestHeaderLineDoesNotResetBackoff(t *testing.T) {
	line := "Filtering the log data using \"process == ...\"\n"
	f := &runner.Fake{Responses: map[string]runner.FakeResponse{
		runner.Key(sensors.LogPath, sensors.StreamArgs()...): {Stdout: []byte(line)},
	}}
	ch := make(chan streamItem, 4)
	readStream(context.Background(), f, ch)
	if it := <-ch; !it.down {
		t.Errorf("first item = %+v, want only down (a header is not a sensor line)", it)
	}
}

func TestReadStreamForwardsEventsThenReportsDown(t *testing.T) {
	good := mkEvent(t, t0, chromeEntry)
	body := "Filtering the log data using \"x\"\n" +
		`{"timestamp":"2026-01-15 10:00:00.000000-0700","eventMessage":"` + good.Message + `"}` + "\n" +
		`{"timestamp":"2026-01-15 10:00:01.000000-0700","eventMessage":"` + sensors.Prefix + `garbage"}` + "\n"
	f := &runner.Fake{Responses: map[string]runner.FakeResponse{
		runner.Key(sensors.LogPath, sensors.StreamArgs()...): {Stdout: []byte(body)},
	}}
	ch := make(chan streamItem, 8)
	readStream(context.Background(), f, ch)
	close(ch)
	var got []streamItem
	for it := range ch {
		got = append(got, it)
	}
	if len(got) != 3 || !got[0].hasEvent || got[1].malformed != 1 || !got[2].down {
		t.Fatalf("items = %+v", got)
	}
	if len(got[0].ev.Entries) != 1 || got[0].ev.Entries[0].BundleID != "com.google.Chrome" {
		t.Errorf("event = %+v", got[0].ev)
	}
}

func TestReadStreamStartError(t *testing.T) {
	f := &runner.Fake{} // Stream fails: unexpected command
	ch := make(chan streamItem, 1)
	readStream(context.Background(), f, ch)
	if it := <-ch; !it.down || it.err == nil {
		t.Errorf("item = %+v, want down with the error", it)
	}
}

func TestReadStreamStopsWhenContextCancelled(t *testing.T) {
	good := mkEvent(t, t0, chromeEntry)
	body := `{"timestamp":"2026-01-15 10:00:00.000000-0700","eventMessage":"` + good.Message + `"}` + "\n"
	f := &runner.Fake{Responses: map[string]runner.FakeResponse{
		runner.Key(sensors.LogPath, sensors.StreamArgs()...): {Stdout: []byte(body)},
	}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	done := make(chan struct{})
	go func() { readStream(ctx, f, make(chan streamItem)); close(done) }() // nobody receives
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("reader blocked on send after cancel")
	}
}

func TestStreamRestartsAfterItEnds(t *testing.T) {
	key := runner.Key(sensors.LogPath, sensors.StreamArgs()...)
	f := &runner.Fake{Responses: map[string]runner.FakeResponse{key: {}}} // ends immediately
	m := newTest(f)

	for round := 1; round <= 3; round++ {
		_, cmd := send(m, streamRestartMsg{})
		if cmd == nil {
			t.Fatal("restart returned no command")
		}
		cmd()
		select {
		case it := <-m.streamCh:
			if !it.down {
				t.Fatalf("round %d: %+v", round, it)
			}
			m, _ = send(m, it)
		case <-time.After(2 * time.Second):
			t.Fatalf("round %d: the restarted reader sent nothing", round)
		}
		if m.streamFailures != round {
			t.Errorf("round %d: failures = %d", round, m.streamFailures)
		}
	}
	calls := 0
	for _, c := range f.Calls {
		if c == key {
			calls++
		}
	}
	if calls != 3 {
		t.Errorf("Stream called %d times, want 3", calls)
	}
}
