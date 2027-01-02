package main

// intended.go holds the differences that the candidate has on purpose.
// testdata/intended.json lists each one with the exact row or file and the
// reason. Everything else is a failure, and so is an entry that the candidate
// no longer has, so the list can't hide more than it says.

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
)

//go:embed testdata/intended.json
var intendedText []byte

// intended is one reason with the differences that it makes.
type intended struct {
	Reason string `json:"reason"`
	// The size of the library that has the differences. Empty is the small one.
	// Only the library with the seed 1 has what the list describes.
	Library string `json:"library,omitempty"`
	// The containers that make the differences, as JOB/CONTAINER. They count
	// in a run where the candidate ran one of them, and they have to be there
	// where it ran all of them.
	Containers []string `json:"containers"`
	// The differences don't show where the candidate ran one of these, because
	// then they have another value, or an entry of their own.
	Without []string `json:"without,omitempty"`
	// The comparison that has the differences, such as "candidate after
	// reference", or nothing for one that has them from the first run on.
	In string `json:"in,omitempty"`
	// Names of titles that the candidate leaves out, as the output writes them.
	// Each difference that has one of them in it is intended.
	Names       []string     `json:"names,omitempty"`
	Differences []difference `json:"differences,omitempty"`
}

func readIntended(text []byte) ([]intended, error) {
	var list []intended
	if err := json.Unmarshal(text, &list); err != nil {
		return nil, fmt.Errorf("reading the intended differences: %w", err)
	}
	for _, entry := range list {
		if entry.Reason == "" || len(entry.Containers) == 0 || len(entry.Names)+len(entry.Differences) == 0 || slices.Contains(entry.Names, "") {
			return nil, fmt.Errorf("an intended difference needs a reason, its containers, and the names or the differences: %+v", entry)
		}
		for _, one := range entry.Differences {
			if one.Kind == "" || one.Where == "" {
				return nil, fmt.Errorf("an intended difference needs a kind and a place: %+v", one)
			}
		}
	}
	return list, nil
}

// has returns the difference of the entry that this one is. Where the entry
// doesn't say what a side has, any value is as good.
func (i intended) has(found difference) bool {
	return slices.ContainsFunc(i.Differences, func(one difference) bool { return one.covers(found) }) || slices.ContainsFunc(i.Names, found.names)
}

// names is whether the difference has the name of a title in it.
func (d difference) names(title string) bool {
	return strings.Contains(d.Where, title) || strings.Contains(listed(d.Want), title) || strings.Contains(listed(d.Got), title)
}

// listed is a text as the JSON of the list can have it. A request and a
// message can have bytes that are no text.
func listed(text string) string { return strings.ToValidUTF8(text, "\uFFFD") }

func (d difference) covers(found difference) bool {
	return d.Kind == found.Kind && d.Where == found.Where && (d.Want == "" || d.Want == listed(found.Want)) && (d.Got == "" || d.Got == listed(found.Got))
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
		if p := choose(one); p.Candidate && p.Preload != "" {
			ran = append(ran, one.name())
		}
	}
	if s.seed != 1 {
		return allowed{}, nil
	}
	return allowedBy(list, s.size, ran), nil
}

func allowedBy(list []intended, library string, ran []string) allowed {
	var a allowed
	for _, one := range list {
		if cmp.Or(one.Library, "small") != library {
			continue
		}
		held := func(container string) bool { return slices.Contains(ran, container) }
		if slices.ContainsFunc(one.Containers, held) && !slices.ContainsFunc(one.Without, held) {
			a.list = append(a.list, one)
			if !slices.ContainsFunc(one.Containers, func(container string) bool { return !held(container) }) {
				a.required = append(a.required, one)
			}
		}
	}
	return a
}

// in returns what counts in a later comparison of a run. An entry of the
// first run can still show there, and doesn't have to.
func (a allowed) in(name string) allowed {
	elsewhere := func(entry intended) bool { return entry.In != name }
	return allowed{
		list:     slices.DeleteFunc(slices.Clone(a.list), func(entry intended) bool { return entry.In != "" && elsewhere(entry) }),
		required: slices.DeleteFunc(slices.Clone(a.required), elsewhere),
	}
}

// rest returns the differences that nobody intended.
func (a allowed) rest(found []difference) []difference {
	return slices.DeleteFunc(slices.Clone(found), func(one difference) bool {
		return slices.ContainsFunc(a.list, func(entry intended) bool { return entry.has(one) })
	})
}

// gone prints the entries that the candidate no longer has, and returns how
// many there are.
func (a allowed) gone(out io.Writer, found []difference) int {
	count := 0
	for _, entry := range a.required {
		for _, title := range entry.Names {
			if !slices.ContainsFunc(found, func(one difference) bool { return one.names(title) }) {
				count++
				fmt.Fprintf(out, "  no difference has this name, so delete it from testdata/intended.json: %s\n", title)
			}
		}
		for _, one := range entry.Differences {
			if !slices.ContainsFunc(found, one.covers) {
				count++
				fmt.Fprintf(out, "  an intended difference is not there, so delete it from testdata/intended.json: %s: %s\n", one.Kind, one.Where)
			}
		}
	}
	return count
}

// writeLeft writes the differences that nobody intended, as entries with no
// reason and no containers. The list takes them only with both.
func (s *settings) writeLeft() error {
	if s.differences == "" {
		return nil
	}
	left := slices.DeleteFunc(s.left, func(entry intended) bool { return len(entry.Differences) == 0 })
	text, err := json.MarshalIndent(left, "", "  ")
	return errors.Join(err, os.WriteFile(s.differences, text, 0o644))
}
