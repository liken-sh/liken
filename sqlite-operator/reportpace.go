package main

import (
	"maps"
	"slices"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/sqlite-operator/sqlite"
)

// The status of a DatabaseCopy changes all the time while programs write, so Pace.Status
// is between two writes. A person or a drain can act on a True of SafeToRemove or
// SafeToEvict at any moment, so a write that takes one back does not wait. A new True
// waits for the pause, also when it is there at that moment. So a link that goes up and
// down causes at most one early write for each True.

// refusedLongest is the longest pause after a write that failed. A True can be wrong
// meanwhile.
const refusedLongest = 10 * time.Second

// promises are the conditions that somebody acts on when they are True.
var promises = []string{sqlite.SafeToRemove, sqlite.SafeToEvict}

// lastWrite is what the DatabaseCopy says after the last write of this agent. The watch can be
// behind that write.
type lastWrite struct {
	class string          // what class returned then, or empty when the status has to be written
	made  map[string]bool // which promises are True there, or nil when only the object knows
}

func (s *lastWrite) forget() { *s = lastWrite{} }

// promised are the promises that the object makes. held is the object in the watch.
func (s *lastWrite) promised(held *sqlite.DatabaseCopy) map[string]bool {
	if s.made != nil {
		return s.made
	}
	known := map[string]bool{}
	for _, kind := range promises {
		c, _ := conditions.Find(held.Status.Conditions, kind)
		known[kind] = c.Status == conditions.True
	}
	return known
}

// anything reports whether the object makes a promise at all.
func (s *lastWrite) anything(held *sqlite.DatabaseCopy) bool {
	for _, yes := range s.promised(held) {
		if yes {
			return true
		}
	}
	return false
}

// takesBack reports whether a promise in the object is not true any more.
func (s *lastWrite) takesBack(held *sqlite.DatabaseCopy, list []sqlite.Condition) bool {
	promised := s.promised(held)
	return slices.ContainsFunc(list, func(c sqlite.Condition) bool { return promised[c.Type] && c.Status != conditions.True })
}

// without leaves out the promises that the object does not make yet.
func (s *lastWrite) without(held *sqlite.DatabaseCopy, list []sqlite.Condition) []sqlite.Condition {
	promised := s.promised(held)
	return slices.DeleteFunc(slices.Clone(list), func(c sqlite.Condition) bool {
		return slices.Contains(promises, c.Type) && c.Status == conditions.True && !promised[c.Type]
	})
}

// wrote notes a write that the API server took.
func (s *lastWrite) wrote(held *sqlite.DatabaseCopy, class string, list []sqlite.Condition) {
	next := maps.Clone(s.promised(held))
	for _, c := range list {
		if slices.Contains(promises, c.Type) {
			next[c.Type] = c.Status == conditions.True
		}
	}
	s.class, s.made = class, next
}

// took notes that another write took a promise back.
func (s *lastWrite) took(kind string) {
	if s.made != nil {
		s.made[kind] = false
	}
}
