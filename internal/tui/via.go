package tui

import (
	"context"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/phspagiari/onair/internal/browser"
	"github.com/phspagiari/onair/internal/collect"
	"github.com/phspagiari/onair/internal/format"
	"github.com/phspagiari/onair/internal/model"
	"github.com/phspagiari/onair/internal/runner"
)

// Site attribution for browser holds: collect.AttachVia on a copy of the active holds,
// run by pidsCmd right after the PIDs resolve, and so again every viaEvery while a
// browser holds a sensor. Results come back in pidsMsg, sequenced by pidSeq.

const (
	viaEvery  = 30 * time.Second
	minNameW  = 3 // columns the app name keeps when the site is appended; below that the row is cut at its end
	viaLikely = " → "
	viaLast   = " · last: "
)

// holdKey identifies a hold: the camera and the microphone of one browser are two
// holds with their own site and their own holder.
type holdKey struct {
	kind     model.Kind
	bundleID string
}

// viaInfo is what AttachVia found for one hold.
type viaInfo struct {
	via    *model.Via
	holder int
}

// attachVia runs collect.AttachVia on st, which must be the command's own copy, and
// returns what it found.
func attachVia(ctx context.Context, r runner.Runner, st *model.SensorState, home string, read browser.ReadFile) map[holdKey]viaInfo {
	for i := range st.Active { // the copy may carry an earlier run's answer; only this run counts
		st.Active[i].Via, st.Active[i].HolderPID = nil, 0
	}
	collect.AttachVia(ctx, r, st, home, read)
	out := map[holdKey]viaInfo{}
	for _, h := range st.Active {
		if h.Via != nil || h.HolderPID != 0 {
			out[holdKey{h.Kind, h.BundleID}] = viaInfo{h.Via, h.HolderPID}
		}
	}
	return out
}

// viaTick starts a run when a browser holds a sensor and the last one is old enough.
// The run is the PID resolution itself: elimination must see the instances that exist
// now, not the ones from the start of the hold, or it could name a process that is not
// capturing. Its result (pidsMsg) clears viaInflight.
func (m *Model) viaTick(now time.Time) tea.Cmd {
	if m.viaInflight || now.Sub(m.viaLast) < viaEvery {
		return nil
	}
	for _, h := range m.state.Active {
		if _, ok := browser.FamilyFor(h.BundleID); ok && len(h.PIDs) > 0 {
			cmd := m.pidsCmd()
			m.viaInflight = cmd != nil
			return cmd
		}
	}
	return nil
}

// pruneVia drops the attribution of holds whose PIDs were dropped: it belonged to a
// holder that may be gone.
func (m *Model) pruneVia() {
	for k := range m.viaMap {
		if _, ok := m.pidMap[k.bundleID]; !ok {
			delete(m.viaMap, k)
		}
	}
}

// siteSuffix is what follows the app name in a Live row: "→ site" for a likely site,
// "· last: site" for the last one to use it, nothing otherwise.
func siteSuffix(v *model.Via) string {
	if v == nil {
		return ""
	}
	site := format.Clean(strings.TrimPrefix(v.Origin, "https://")) // a web page chose it
	switch v.Confidence {
	case model.ConfLikely:
		return viaLikely + site
	case model.ConfLastUsed:
		return viaLast + site
	}
	return ""
}

// holdName is the app name with the site after it. When they do not fit in w columns
// the name gives way first.
func holdName(h model.Hold, w int) string {
	suffix := siteSuffix(h.Via)
	hname := format.Clean(h.Name)
	if suffix == "" {
		return hname
	}
	name, room := hname, w-lipgloss.Width(suffix)
	if lipgloss.Width(name) > room && room >= minNameW {
		name = trunc(name, room)
	}
	return name + suffix
}
