// Package format renders durations and "how to drop it" strings for the UI and status output.
package format

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/phspagiari/onair/internal/model"
)

// Duration renders d compactly: 12s, 4m, 1h 24m, 1d 1h. Negative values clamp to 0s.
func Duration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d/time.Second))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d/time.Minute))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh %dm", int(d/time.Hour), int(d%time.Hour/time.Minute))
	default:
		return fmt.Sprintf("%dd %dh", int(d/(24*time.Hour)), int(d%(24*time.Hour)/time.Hour))
	}
}

// HoldAge is how long h has been held, prefixed "≥ " when the start predates the log window.
func HoldAge(h model.Hold, now time.Time) string {
	s := Duration(now.Sub(h.Since))
	if !h.SinceKnown {
		return "≥ " + s
	}
	return s
}

// joinPIDs renders pids as "1, 2, 3".
func joinPIDs(pids []int) string {
	parts := make([]string, len(pids))
	for i, p := range pids {
		parts[i] = strconv.Itoa(p)
	}
	return strings.Join(parts, ", ")
}

// PIDs renders a holder's processes: "pid 5", "pids 5, 6" or "no process found". With
// several processes and a holder that is one of them (holder != 0) it names the holder
// first: "pid 6 (also: 5, 7)".
func PIDs(pids []int, holder int) string {
	switch len(pids) {
	case 0:
		return "no process found"
	case 1:
		return "pid " + strconv.Itoa(pids[0])
	}
	if holder != 0 && slices.Contains(pids, holder) {
		others := make([]int, 0, len(pids)-1)
		for _, p := range pids {
			if p != holder {
				others = append(others, p)
			}
		}
		return "pid " + strconv.Itoa(holder) + " (also: " + joinPIDs(others) + ")"
	}
	return "pids " + joinPIDs(pids)
}

// ServiceState is the state wording shared by both views: "on", "on (discoverable)",
// "off", "off (inferred)" or "unknown". The service's error text is not included.
func ServiceState(s model.Service) string {
	var state string
	switch s.State {
	case model.On:
		state = "on"
	case model.Off:
		state = "off"
	default:
		return string(model.Unknown)
	}
	switch {
	case s.Inferred:
		state += " (inferred)"
	case s.Detail != "":
		state += " (" + s.Detail + ")"
	}
	return state
}

// BundleIDUnusual reports whether a hold's bundle id was repaired by the log parser: it
// holds a "?" where the log had a character outside letters, digits, dot, underscore and
// hyphen, or had no id at all. Such an id is not looked up as a process, gets no site or
// holder attribution, and suggests no command.
func BundleIDUnusual(id string) bool { return strings.Contains(id, "?") }

const (
	// DropUnusualBundleID is the "to drop" text of a hold with an unusual bundle id.
	DropUnusualBundleID = "bundle id contains unusual characters; no process is suggested"
	// NotLookedUp stands where the processes of such a hold would be listed.
	NotLookedUp = "processes not looked up (unusual bundle id)"
)

// DropSensor is the command that would release a sensor holder. When several
// processes share the bundle id it names them instead: macOS attributes a sensor to
// the app, not the process, so the tool cannot tell which one holds it and must not
// suggest killing a bystander. The one exception is h.HolderPID, set by elimination.
func DropSensor(h model.Hold) string {
	if BundleIDUnusual(h.BundleID) {
		return DropUnusualBundleID
	}
	switch len(h.PIDs) {
	case 0:
		return "no running process found for " + h.BundleID
	case 1:
		return "kill " + strconv.Itoa(h.PIDs[0])
	}
	// Several processes share the bundle id. Only a holder found by elimination (the one
	// instance with a live capture service) is strong enough to name one; a site
	// attribution is not.
	if h.HolderPID != 0 && slices.Contains(h.PIDs, h.HolderPID) {
		return "kill " + strconv.Itoa(h.HolderPID)
	}
	return fmt.Sprintf("%d processes share %s: %s — kill the one you mean", len(h.PIDs), h.BundleID, joinPIDs(h.PIDs))
}

// ViaText says which browser site a sensor hold is attributed to, or "" for nil. The
// origin is shown without its scheme when the scheme is https. The time is in loc (the
// record's own zone when nil). It is "15:04" when the record is from the same local day
// as now and "2006-01-02 15:04" otherwise: last_used can be weeks old.
func ViaText(v *model.Via, loc *time.Location, now time.Time) string {
	if v == nil {
		return ""
	}
	site := Clean(strings.TrimPrefix(v.Origin, "https://")) // chosen by a web page or a profile file
	var text string
	switch v.Confidence {
	case model.ConfLikely:
		text = "likely " + site
	case model.ConfLastUsed:
		at := v.LastUsed
		if loc != nil {
			at = at.In(loc)
		}
		layout := "2006-01-02 15:04"
		if ny, nm, nd := now.In(at.Location()).Date(); at.Year() == ny && at.Month() == nm && at.Day() == nd {
			layout = "15:04"
		}
		text = "last site to use it: " + site + " at " + at.Format(layout)
	default:
		return ""
	}
	if v.Profile != "" {
		text += " · profile " + Clean(v.Profile)
	}
	return text
}

// DropListener is the command that would stop a listener.
func DropListener(l model.Listener) string {
	return "kill " + strconv.Itoa(l.PID)
}

// DropService is where to turn a service off.
func DropService(s model.Service) string {
	return s.Hint
}
