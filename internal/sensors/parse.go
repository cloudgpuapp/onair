// Package sensors turns Control Center's unified-log lines into sensor events,
// keeps them in an ordered log and reduces the log to who holds what since when.
package sensors

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/phspagiari/onair/internal/format"
	"github.com/phspagiari/onair/internal/model"
)

// attributionsPrefix is what the log predicate matches on; Prefix and Predicate are
// both built from it, so the two cannot drift apart.
const attributionsPrefix = "Sorted active attributions"

// Prefix starts the eventMessage of every sensor-indicator line.
const Prefix = attributionsPrefix + " from SystemStatus update: "

const timeLayout = "2006-01-02 15:04:05.000000-0700"

const maxLine = 1 << 20

type Entry struct {
	Kind     model.Kind
	Name     string
	BundleID string
}

type Event struct {
	At      time.Time
	Message string // full eventMessage
	Entries []Entry
	// Repaired is set when an entry's bundle id was empty or held a character outside
	// [A-Za-z0-9._-] and was rewritten (see repairBundleID). The event is kept: a holder
	// must not disappear because its id is odd. The line still counts as one format
	// failure, so the callers add it to the malformed count and `log format changed?`
	// shows.
	Repaired bool
}

type ParseStatus int

const (
	Skip      ParseStatus = iota // not a sensor line: non-JSON, no eventMessage, no Prefix
	OK                           // a sensor line, parsed
	Malformed                    // has Prefix (or is a sensor line) but cannot be parsed
)

// entryStart finds where each "[kind] " entry begins inside the bracketed list.
var entryStart = regexp.MustCompile(`(?:^|, )\[([a-z]+)\] `)

// ParseMessage parses an eventMessage, Prefix included. It reports false when the
// message lacks Prefix or the list is not well formed. A bundle id that is empty or
// holds a disallowed character is repaired, not rejected; ParseLine reports it.
func ParseMessage(msg string) ([]Entry, bool) {
	entries, _, ok := parseEntries(msg)
	return entries, ok
}

// parseEntries is ParseMessage that also says whether any bundle id was repaired.
func parseEntries(msg string) (entries []Entry, repaired, ok bool) {
	rest, found := strings.CutPrefix(msg, Prefix)
	if !found || len(rest) < 2 || rest[0] != '[' || rest[len(rest)-1] != ']' {
		return nil, false, false
	}
	inner := rest[1 : len(rest)-1]
	if inner == "" {
		return nil, false, true
	}
	starts := entryStart.FindAllStringSubmatchIndex(inner, -1)
	if len(starts) == 0 || starts[0][0] != 0 {
		return nil, false, false
	}
	entries = make([]Entry, 0, len(starts))
	for i, m := range starts {
		end := len(inner)
		if i+1 < len(starts) {
			end = starts[i+1][0]
		}
		name, id, ok := splitEntry(inner[m[1]:end])
		if !ok {
			return nil, false, false
		}
		id, fixed := repairBundleID(id)
		repaired = repaired || fixed
		entries = append(entries, Entry{Kind: model.Kind(inner[m[2]:m[3]]), Name: name, BundleID: id})
	}
	return entries, repaired, true
}

// repairBundleID returns id with every character outside letters, digits, dot,
// underscore and hyphen replaced by "?" (one per rune), and an empty id as "?"; fixed
// says whether anything changed. The id reaches the screen and the text the c key
// copies, so a stored bundle id only ever holds those characters and "?": a newline, a
// space or a shell metacharacter cannot get through. The entry is kept, so the holder
// still shows.
func repairBundleID(id string) (repaired string, fixed bool) {
	if id == "" {
		return "?", true
	}
	var b strings.Builder
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('?')
			fixed = true
		}
	}
	return b.String(), fixed
}

// cleanName replaces control characters in a display name (C0, DEL and C1) with a
// space, so an application cannot move the cursor or inject a line.
func cleanName(name string) string { return format.Clean(name) }

// splitEntry splits "name (bundle id)" at the last parenthesised group; the name has
// its control characters replaced by spaces. The id is returned as written (an empty
// one is fine here): parseEntries repairs it.
func splitEntry(s string) (name, id string, ok bool) {
	if !strings.HasSuffix(s, ")") {
		return "", "", false
	}
	i := strings.LastIndex(s, " (")
	if i <= 0 {
		return "", "", false
	}
	name, id = s[:i], s[i+2:len(s)-1]
	return cleanName(name), id, true
}

// ParseLine parses one line of `log show/stream --style ndjson` output.
func ParseLine(line []byte) (Event, ParseStatus) {
	var raw struct {
		Timestamp    string `json:"timestamp"`
		EventMessage string `json:"eventMessage"`
	}
	// The predicate only requires attributionsPrefix, so a line that has it but not the
	// full Prefix, or that is damaged JSON still carrying the Prefix, is the log format
	// drifting: Malformed, which raises the warning, never a silent Skip. The stream
	// banner has attributionsPrefix but is not JSON and lacks the full Prefix: Skip.
	if err := json.Unmarshal(line, &raw); err != nil {
		if strings.HasPrefix(raw.EventMessage, attributionsPrefix) || bytes.Contains(line, []byte(Prefix)) {
			return Event{}, Malformed // a wrong field type fills eventMessage; a syntax error leaves the raw line
		}
		return Event{}, Skip
	}
	if !strings.HasPrefix(raw.EventMessage, attributionsPrefix) {
		return Event{}, Skip
	}
	entries, repaired, ok := parseEntries(raw.EventMessage)
	if !ok {
		return Event{}, Malformed
	}
	at, err := time.Parse(timeLayout, raw.Timestamp)
	if err != nil {
		return Event{}, Malformed
	}
	return Event{At: at, Message: raw.EventMessage, Entries: entries, Repaired: repaired}, OK
}

// ParseAll parses every line of r. Lines that are not sensor lines are ignored;
// malformed counts the sensor lines that could not be parsed, plus the parsed ones
// that needed a bundle id repaired.
func ParseAll(r io.Reader) (events []Event, malformed int, err error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), maxLine)
	for sc.Scan() {
		ev, st := ParseLine(sc.Bytes())
		switch st {
		case OK:
			events = append(events, ev)
			if ev.Repaired {
				malformed++ // kept, but the log format is not what it should be
			}
		case Malformed:
			malformed++
		}
	}
	return events, malformed, sc.Err()
}
