package main

// intended.go holds the differences that the candidate has on purpose.
// testdata/intended.json lists each one with the exact row or file and the
// reason. Everything else is a failure, and so is an entry that the candidate
// no longer has, so the list can't hide more than it says.

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"slices"
)

//go:embed testdata/intended.json
var intendedText []byte

type intended struct {
	Kind  string `json:"kind"`
	Where string `json:"where"`
	// What the two sides have, or nothing where any value is as good.
	Reference string `json:"reference,omitempty"`
	Candidate string `json:"candidate,omitempty"`
	// The containers that make the difference, as JOB/CONTAINER. The entry
	// counts in a run where the candidate ran one of them, and the difference
	// has to be there where it ran all of them.
	Containers []string `json:"containers"`
	Reason     string   `json:"reason"`
}

func readIntended(text []byte) ([]intended, error) {
	var list []intended
	if err := json.Unmarshal(text, &list); err != nil {
		return nil, fmt.Errorf("reading the intended differences: %w", err)
	}
	for _, one := range list {
		if one.Kind == "" || one.Where == "" || one.Reason == "" || len(one.Containers) == 0 {
			return nil, fmt.Errorf("an intended difference needs a kind, a place, its containers, and a reason: %+v", one)
		}
	}
	return list, nil
}

func (i intended) is(one difference) bool {
	return i.Kind == one.Kind && i.Where == one.Where && (i.Reference == "" || i.Reference == one.Want) && (i.Candidate == "" || i.Candidate == one.Got)
}

// allowed is the part of the list that counts for a run.
type allowed struct {
	list     []intended
	required []intended
}

// allowedFor returns what counts where the candidate ran these containers. A
// Go program has no intended differences, because it is the reference.
func (s *settings) allowedFor(steps []step, choose func(step) program) (allowed, error) {
	list, err := readIntended(intendedText)
	if err != nil {
		return allowed{}, err
	}
	var ran []string
	for _, one := range steps {
		if p := choose(one); p.Name == "candidate" && p.Preload != "" {
			ran = append(ran, one.name())
		}
	}
	return allowedBy(list, ran, s.size == "small" && s.seed == 1), nil
}

func allowedBy(list []intended, ran []string, complete bool) allowed {
	var a allowed
	for _, one := range list {
		held := func(container string) bool { return slices.Contains(ran, container) }
		if slices.ContainsFunc(one.Containers, held) {
			a.list = append(a.list, one)
			if complete && !slices.ContainsFunc(one.Containers, func(container string) bool { return !held(container) }) {
				a.required = append(a.required, one)
			}
		}
	}
	return a
}

// rest returns the differences that nobody intended.
func (a allowed) rest(found []difference) []difference {
	return slices.DeleteFunc(slices.Clone(found), func(one difference) bool {
		return slices.ContainsFunc(a.list, func(entry intended) bool { return entry.is(one) })
	})
}

// gone prints the entries that the candidate no longer has, and returns how
// many there are.
func (a allowed) gone(out io.Writer, found []difference) int {
	count := 0
	for _, entry := range a.required {
		if !slices.ContainsFunc(found, entry.is) {
			count++
			fmt.Fprintf(out, "  an intended difference is not there, so delete it from testdata/intended.json: %s: %s\n", entry.Kind, entry.Where)
		}
	}
	return count
}
