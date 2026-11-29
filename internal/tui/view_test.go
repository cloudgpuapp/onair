package tui

import (
	"context"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/phspagiari/onair/internal/model"
	"github.com/phspagiari/onair/internal/procs"
	"github.com/phspagiari/onair/internal/runner"
	"github.com/phspagiari/onair/internal/services"
)

var update = flag.Bool("update", false, "rewrite the golden files")

func TestMain(m *testing.M) {
	lipgloss.SetColorProfile(termenv.Ascii)
	os.Exit(m.Run())
}

// fixture is a model with known data and a fixed clock: 10:00:00 ZZT.
func fixture(w, h int) Model {
	m := New(&runner.Fake{}, procs.NewResolver(), Options{
		Now:      func() time.Time { return t0 },
		Host:     "mbp",
		Backfill: 12 * time.Hour,
	})
	m, _ = send(m, tea.WindowSizeMsg{Width: w, Height: h})

	m.state = model.SensorState{
		Known: true,
		AsOf:  t0,
		Active: []model.Hold{
			{Kind: model.KindCamera, BundleID: "com.example.camera-extension", Name: "Example Camera Extension", Since: t0.Add(-84*time.Minute - 10*time.Second), SinceKnown: true, PIDs: []int{24680}},
			{Kind: model.KindMic, BundleID: "com.google.Chrome", Name: "Google Chrome", Since: t0.Add(-12 * time.Second), SinceKnown: true, PIDs: []int{105, 81230}},
			{Kind: model.KindMic, BundleID: "us.zoom.xos", Name: "Zoom 会議", Since: t0.Add(-4 * time.Minute), SinceKnown: true, PIDs: []int{}},
			{Kind: model.KindAudio, BundleID: "com.example.rec", Name: "Example", Since: t0.Add(-12 * time.Hour), SinceKnown: false, PIDs: []int{4410}},
		},
		History: []model.Interval{
			{Kind: model.KindMic, BundleID: "com.example.rec", Name: "Example", Start: t0.Add(-5 * time.Hour), StartKnown: true, End: t0.Add(-4*time.Hour - 40*time.Minute)},
			{Kind: model.KindScreen, BundleID: "com.apple.screencaptureui", Name: "Screenshot", Start: t0.Add(-9 * time.Hour), StartKnown: true, End: t0.Add(-8*time.Hour - 58*time.Minute)},
			{Kind: model.KindCamera, BundleID: "com.apple.PhotoBooth", Name: "Photo Booth", Start: t0.Add(-30 * time.Hour), StartKnown: true, End: t0.Add(-29*time.Hour - 55*time.Minute)},
			{Kind: model.KindAudio, BundleID: "com.example.early", Name: "Early Bird", Start: t0.Add(-12 * time.Hour), StartKnown: false, End: t0.Add(-11*time.Hour - 30*time.Minute)},
		},
	}
	for _, h := range m.state.Active {
		m.pidMap[h.BundleID] = h.PIDs
	}
	m.keys = activeKeys(m.state.Active)

	m.listenersLoaded = true
	m.listeners = []model.Listener{
		{Port: 5000, Bind: "*", Scope: "all", Command: "ControlCenter", PID: 1240, User: "alex"},
		{Port: 7000, Bind: "*", Scope: "all", Command: "ControlCenter", PID: 1240, User: "alex"},
		{Port: 49152, Bind: "*", Scope: "all", Command: "rapportd", PID: 612, User: "alex"},
		{Port: 54321, Bind: "192.168.1.5", Scope: "address", Command: "someapp", PID: 9001, User: "alex"},
		{Port: 3000, Bind: "127.0.0.1", Scope: "loopback", Command: "node", PID: 23450, User: "alex"},
		{Port: 5432, Bind: "[::1]", Scope: "loopback", Command: "postgres", PID: 710, User: "alex"},
		{Port: 6379, Bind: "127.0.0.1", Scope: "loopback", Command: "redis-server", PID: 711, User: "alex"},
		{Port: 8000, Bind: "127.0.0.1", Scope: "loopback", Command: "node", PID: 23450, User: "alex"},
		{Port: 9229, Bind: "127.0.0.1", Scope: "loopback", Command: "node", PID: 23450, User: "alex"},
		{Port: 11434, Bind: "127.0.0.1", Scope: "loopback", Command: "ollama", PID: 702, User: "alex"},
	}
	air := services.AirPlay(m.listeners, nil)
	m.airplay = &air
	hint := func(s string) string { return "System Settings → General → Sharing → " + s }
	m.launchctl = []model.Service{
		{ID: "remote_login", Label: "Remote Login", State: model.On, Hint: hint("Remote Login")},
		{ID: "screen_sharing", Label: "Screen Sharing", State: model.Off, Hint: hint("Screen Sharing")},
		{ID: "file_sharing", Label: "File Sharing", State: model.On, Hint: hint("File Sharing")},
		{ID: "remote_apple_events", Label: "Remote Apple Events", State: model.Off, Hint: hint("Remote Application Scripting")},
	}
	m.bluetooth = &model.Service{ID: "bluetooth", Label: "Bluetooth", State: model.On, Detail: "discoverable", Hint: "System Settings → Bluetooth"}
	m.fixup()
	return m
}

// unknownFixture is the state when every collector failed.
func unknownFixture(w, h int) Model {
	f := &runner.Fake{} // every command fails
	m := New(f, procs.NewResolver(), Options{Now: func() time.Time { return t0 }, Host: "mbp"})
	m, _ = send(m, tea.WindowSizeMsg{Width: w, Height: h})
	ctx := context.Background()
	m, _ = send(m, backfillMsg{tag: tagRecent, err: errors.New("log show: exit code 1")})
	m, _ = send(m, backfillMsg{tag: tagHistory, err: errors.New("log show: exit code 1")})
	m, _ = send(m, listenersMsg{err: errors.New("lsof: exit status 1")})
	m, _ = send(m, launchctlMsg{svcs: services.Launchctl(ctx, f)})
	m, _ = send(m, bluetoothMsg{svc: services.Bluetooth(ctx, f)})
	m, _ = send(m, streamItem{down: true})
	return m
}

func checkGolden(t *testing.T, name, got string, w, h int) {
	t.Helper()
	lines := strings.Split(got, "\n")
	if len(lines) > h {
		t.Errorf("%d lines exceed the terminal height %d", len(lines), h)
	}
	for i, l := range lines {
		lw := lipgloss.Width(l)
		if lw > w {
			t.Errorf("line %d is %d wide, terminal is %d: %q", i+1, lw, w, l)
		}
		if strings.ContainsAny(l[:min(len(l), 3)], "╭│╰") && lw != w {
			t.Errorf("border line %d is %d wide, want exactly %d (a border does not close): %q", i+1, lw, w, l)
		}
	}
	path := filepath.Join("testdata", name+".golden")
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update to create it)", err)
	}
	if got+"\n" != string(want) {
		t.Errorf("%s differs from the golden file; run with -update and review the diff.\n--- got ---\n%s\n--- want ---\n%s", name, got, want)
	}
}

func TestViewGolden100x30(t *testing.T) {
	m := fixture(100, 30)
	m.loadingHistory = true
	got := m.View()
	checkGolden(t, "view_100x30", got, 100, 30)
	if n := len(strings.Split(got, "\n")); n != 30 {
		t.Errorf("the view should fill the terminal: %d lines of 30", n)
	}
}

func TestViewGolden70x24(t *testing.T) {
	m := fixture(70, 24)
	got := m.View()
	checkGolden(t, "view_70x24", got, 70, 24)
	if n := len(strings.Split(got, "\n")); n != 24 {
		t.Errorf("the view should fill the terminal: %d lines of 24", n)
	}
}

func TestViewGoldenHistory(t *testing.T) {
	m := fixture(100, 30)
	m, _ = press(m, runes("h"))
	m, _ = press(m, runes("j"))
	checkGolden(t, "view_history", m.View(), 100, 30)
}

func TestViewGoldenAllUnknown(t *testing.T) {
	m := unknownFixture(100, 30)
	got := m.View()
	checkGolden(t, "view_unknown", got, 100, 30)
	for _, s := range m.serviceRows() {
		if s.State != model.Unknown {
			t.Errorf("%s = %s, want unknown", s.ID, s.State)
		}
	}
	if strings.Contains(got, "○") {
		t.Error("an unknown source must never render as idle or off")
	}
}

func TestViewGoldenFocusedListenersScrolled(t *testing.T) {
	m := fixture(100, 30)
	m.focus = panelListeners
	for range 8 {
		m, _ = press(m, runes("j"))
	}
	checkGolden(t, "view_listeners_scrolled", m.View(), 100, 30)
}

func TestViewFitsEverySize(t *testing.T) {
	for _, sz := range [][2]int{{40, 16}, {41, 17}, {55, 20}, {79, 23}, {80, 24}, {120, 40}, {200, 60}} {
		w, h := sz[0], sz[1]
		for _, m := range []Model{fixture(w, h), unknownFixture(w, h)} {
			m.focus = panelListeners
			for range 4 {
				m, _ = press(m, runes("j"))
			}
			lines := strings.Split(m.View(), "\n")
			if len(lines) > h {
				t.Errorf("%dx%d: %d lines", w, h, len(lines))
			}
			for i, l := range lines {
				if lipgloss.Width(l) > w {
					t.Errorf("%dx%d: line %d is %d wide: %q", w, h, i+1, lipgloss.Width(l), l)
				}
			}
		}
	}
}

// contentRows are the visible content rows of the Sensors, Sharing and Listeners panels.
func contentRows(m Model) [3]int {
	sH, shH, lH := m.layout()
	return [3]int{sH - 2, shH - 2, lH - 2}
}

func TestLayoutContentRows(t *testing.T) {
	cases := []struct {
		name string
		m    Model
		want [3]int // Sensors, Sharing, Listeners
	}{
		{"100x30, 5 sensor rows", fixture(100, 30), [3]int{5, 6, 6}},
		{"80x24, 4 sensor rows: Sharing gives up rows first", unknownFixture(80, 24), [3]int{4, 4, 3}},
		{"70x24, 5 sensor rows", fixture(70, 24), [3]int{5, 3, 3}},
		{"80x20: Sharing and Sensors at 3, then Listeners gives up", unknownFixture(80, 20), [3]int{3, 3, 1}},
		{"80x18: Sharing drops below 3 before Sensors", unknownFixture(80, 18), [3]int{3, 1, 1}},
		{"40x16: everything at 1", fixture(40, 16), [3]int{1, 1, 1}},
	}
	for _, c := range cases {
		got := contentRows(c.m)
		if got != c.want {
			t.Errorf("%s: content rows = %v, want %v", c.name, got, c.want)
		}
		sH, shH, lH := c.m.layout()
		if total := 2 + 5 + sH + shH + lH; total > c.m.height {
			t.Errorf("%s: panels total %d rows, terminal has %d", c.name, total, c.m.height)
		}
	}
}

func TestListenersKeepThreeRowsAtOrdinarySizes(t *testing.T) {
	for _, sz := range [][2]int{{80, 24}, {70, 24}, {100, 30}, {120, 40}} {
		for _, m := range []Model{fixture(sz[0], sz[1]), unknownFixture(sz[0], sz[1])} {
			if got := contentRows(m)[panelListeners]; got < 3 {
				t.Errorf("%dx%d: Listeners has %d content rows, want at least 3", sz[0], sz[1], got)
			}
		}
	}
}

func TestTruncKeepsWidth(t *testing.T) {
	cases := []struct {
		in   string
		w    int
		want string
	}{
		{"hello", 5, "hello"},
		{"hello world", 5, "hell…"},
		{"hello world", 1, "…"},
		{"hello", 0, ""},
		{"会議会議", 8, "会議会議"},
		{"会議会議", 5, "会議…"},
		{"会議会議", 4, "会…"}, // the cut would split a wide character: one column short
	}
	for _, c := range cases {
		got := trunc(c.in, c.w)
		if got != c.want {
			t.Errorf("trunc(%q, %d) = %q, want %q", c.in, c.w, got, c.want)
		}
		if lipgloss.Width(got) > c.w {
			t.Errorf("trunc(%q, %d) is %d wide", c.in, c.w, lipgloss.Width(got))
		}
		if p := padTo(c.in, c.w); lipgloss.Width(p) != c.w {
			t.Errorf("padTo(%q, %d) is %d wide, want exactly %d", c.in, c.w, lipgloss.Width(p), c.w)
		}
	}
	if got := padTo("\x1b[31mhello world\x1b[0m", 5); lipgloss.Width(got) != 5 || !strings.Contains(got, "…") {
		t.Errorf("styled input: %q", got)
	}
}

func TestViewSelectedStrip(t *testing.T) {
	cases := []struct {
		name  string
		focus panelID
		down  int
		want  []string
	}{
		{"camera", panelSensors, 0, []string{"Camera · com.example.camera-extension", "pid 24680 · held since 08:35:50", "to drop: kill 24680"}},
		{"shared bundle id", panelSensors, 1, []string{"Microphone · com.google.Chrome", "pids 105, 81230", "to drop: 2 processes share com.google.Chrome: 105, 81230 — kill the one you mean"}},
		{"no process", panelSensors, 2, []string{"Microphone · us.zoom.xos", "no process found", "to drop: no running process found for us.zoom.xos"}},
		{"predates the window", panelSensors, 3, []string{"System audio · com.example.rec", "held ≥ 12h 0m"}},
		{"idle", panelSensors, 4, []string{"Screen · idle", "nothing holding it"}},
		{"service", panelSharing, 0, []string{"Remote Login · on", "to drop: System Settings → General → Sharing → Remote Login"}},
		{"bluetooth", panelSharing, 5, []string{"Bluetooth · on (discoverable)", "to drop: System Settings → Bluetooth"}},
		{"listener", panelListeners, 1, []string{"7000 * · ControlCenter", "pid 1240 · alex · scope all", "to drop: kill 1240"}},
	}
	for _, c := range cases {
		m := fixture(100, 30)
		m.focus = c.focus
		for range c.down {
			m, _ = press(m, runes("j"))
		}
		v := m.View()
		for _, want := range c.want {
			if !strings.Contains(v, want) {
				t.Errorf("%s: view lacks %q\n%s", c.name, want, v)
			}
		}
		if c.name == "idle" && strings.Contains(v, "to drop:") {
			t.Errorf("%s: an idle row has nothing to drop", c.name)
		}
	}
}

func TestViewCursorOnlyInFocusedPanel(t *testing.T) {
	m := fixture(100, 30)
	for _, p := range []panelID{panelSensors, panelSharing, panelListeners} {
		m.focus = p
		if n := strings.Count(m.View(), cursor); n != 1 {
			t.Errorf("focus %d: %d cursors, want 1", p, n)
		}
	}
}

func TestViewBeforeFirstSizeIsEmpty(t *testing.T) {
	m := New(&runner.Fake{}, procs.NewResolver(), Options{})
	if v := m.View(); v != "" {
		t.Errorf("View before a window size = %q", v)
	}
}
