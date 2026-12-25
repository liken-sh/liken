package main

import (
	"slices"
	"strings"
	"time"
)

// opening is what the log said about the present opening of a copy. Two lines show why
// a start is slow, and the conditions have only the last state.
type opening struct {
	at             time.Time
	linked, caught bool
}

// logOpening writes each line once. A peer that is away delays the first one, so the
// second one names it.
func (l *live) logOpening() {
	o := &l.opening
	caught := !o.caught && l.catching.caught
	if o.linked && !caught {
		return
	}
	var missing []string
	for peer := range l.wants.facts.Peers {
		if _, up := l.linked[peer]; !up {
			missing = append(missing, peer)
		}
	}
	after := time.Since(o.at).Round(100 * time.Millisecond)
	if n := len(l.wants.facts.Peers); !o.linked && n > 0 && len(missing) == 0 {
		o.linked = true
		l.d.log.Info("Linked the copy to every other node with a copy", "after", after, "peers", n)
	}
	if caught {
		o.caught = true
		slices.Sort(missing)
		l.d.log.Info("The copy caught up with the durable copies", "after", after, "notLinked", strings.Join(missing, ", "))
	}
}
