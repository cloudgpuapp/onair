package sensors

import (
	"slices"
	"sort"
)

// MaxEvents bounds the log; the oldest events are dropped first.
const MaxEvents = 20000

type eventKey struct {
	at  int64 // UnixNano: the instant, regardless of zone
	msg string
}

// Log is an ordered, de-duplicated event log. The zero value is ready to use.
type Log struct {
	events []Event
	seen   map[eventKey]struct{}
}

func keyOf(e Event) eventKey { return eventKey{e.At.UnixNano(), e.Message} }

// Merge adds events, keeping the log sorted by At and unique on (At, Message),
// and drops the oldest events beyond MaxEvents.
func (l *Log) Merge(events []Event) {
	if l.seen == nil {
		l.seen = map[eventKey]struct{}{}
	}
	for _, e := range events {
		k := keyOf(e)
		if _, dup := l.seen[k]; dup {
			continue
		}
		l.seen[k] = struct{}{}
		l.events = append(l.events, e)
	}
	if !sort.SliceIsSorted(l.events, func(i, j int) bool { return l.events[i].At.Before(l.events[j].At) }) {
		sort.SliceStable(l.events, func(i, j int) bool { return l.events[i].At.Before(l.events[j].At) })
	}
	if drop := len(l.events) - MaxEvents; drop > 0 {
		for _, e := range l.events[:drop] {
			delete(l.seen, keyOf(e))
		}
		l.events = slices.Clone(l.events[drop:])
	}
}

// Events returns a copy of the log, ascending by At.
func (l *Log) Events() []Event { return slices.Clone(l.events) }

func (l *Log) Len() int { return len(l.events) }
