package studio

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// The reasons of a WiringError. They are also the reasons of a Studio's
// WiringValid condition, so they are part of the API.
const (
	ReasonRepeatedName   = "RepeatedName"
	ReasonRepeatedNumber = "RepeatedNumber"
	ReasonRepeatedSource = "RepeatedSource"
	ReasonUnknownMember  = "UnknownMember"
	ReasonGroupCycle     = "GroupCycle"
)

// WiringError is a fault in a StudioSpec. Name is the entry, channel, or
// group that has the fault.
type WiringError struct {
	Reason string
	Name   string

	message string
}

func (e *WiringError) Error() string { return e.message }

// UnknownNameError is a name in a list that is neither a channel nor a
// group of the Studio.
type UnknownNameError struct {
	// List is "include" or "exclude", "returns" for an instrument, or
	// "channels" for a backing track.
	List string
	Name string
}

// listChannels is the list that takes channels and no groups.
const listChannels = "channels"

func (e *UnknownNameError) Error() string {
	if e.List == listChannels {
		return fmt.Sprintf("%s names %q, which is not a channel of the Studio", e.List, e.Name)
	}
	return fmt.Sprintf("%s names %q, which is not a channel or a group of the Studio", e.List, e.Name)
}

// ErrNoChannels means that exclude removed every channel that include
// selected.
var ErrNoChannels = errors.New("the selection leaves no channels, because exclude removes every channel that include selects")

// WiredChannel is one named channel and where it is plugged in.
type WiredChannel struct {
	// Source is the name of the entry of spec.sources that has the
	// channel. StudioStatus.SourceFor finds the interface with it.
	Source string
	Number int
	Name   string
}

// Wiring is a StudioSpec whose names have been checked and expanded.
type Wiring struct {
	channels []WiredChannel
	groups   []GroupChannels
	// members has the channels that each name of the Studio selects: a
	// channel selects itself, and a group its channels.
	members map[string]map[string]bool
}

// Resolve checks the names of a StudioSpec and expands its groups. The
// error is a *WiringError for the first fault in the order of the spec.
func Resolve(spec StudioSpec) (*Wiring, error) {
	w := &Wiring{members: map[string]map[string]bool{}}
	// used says what has each name, for the message about a repeat.
	used := map[string]string{}
	claim := func(name, what string) error {
		if earlier, taken := used[name]; taken {
			return &WiringError{Reason: ReasonRepeatedName, Name: name, message: fmt.Sprintf(
				"the name %q is used by %s and by %s, and each channel and group needs a name of its own", name, earlier, what)}
		}
		used[name] = what
		return nil
	}

	entries := map[string]bool{}
	for _, entry := range spec.Sources {
		source := entry.EntryName()
		if entries[source] {
			return nil, &WiringError{Reason: ReasonRepeatedSource, Name: source, message: fmt.Sprintf(
				"spec.sources has more than one entry named %q", source)}
		}
		entries[source] = true
		numbers := map[int]string{}
		for _, channel := range entry.Channels {
			if earlier, taken := numbers[channel.Number]; taken {
				return nil, &WiringError{Reason: ReasonRepeatedNumber, Name: channel.Name, message: fmt.Sprintf(
					"%q and %q are both channel %d of %q", earlier, channel.Name, channel.Number, source)}
			}
			numbers[channel.Number] = channel.Name
			if err := claim(channel.Name, fmt.Sprintf("channel %d of %q", channel.Number, source)); err != nil {
				return nil, err
			}
			w.channels = append(w.channels, WiredChannel{Source: source, Number: channel.Number, Name: channel.Name})
			w.members[channel.Name] = map[string]bool{channel.Name: true}
		}
	}

	groups := map[string]Group{}
	for _, group := range spec.Groups {
		if err := claim(group.Name, "a group"); err != nil {
			return nil, err
		}
		groups[group.Name] = group
	}
	for _, group := range spec.Groups {
		if _, err := w.expand(group, groups, nil); err != nil {
			return nil, err
		}
		expanded := GroupChannels{Name: group.Name}
		for _, channel := range w.ordered(w.members[group.Name]) {
			expanded.Channels = append(expanded.Channels, channel.Name)
		}
		w.groups = append(w.groups, expanded)
	}
	return w, nil
}

// expand returns the channels of a group. path has the groups that led
// to this one, so a group that is already in it contains itself.
func (w *Wiring) expand(group Group, groups map[string]Group, path []string) (map[string]bool, error) {
	if known, done := w.members[group.Name]; done {
		return known, nil
	}
	if start := slices.Index(path, group.Name); start >= 0 {
		loop := append(slices.Clone(path[start:]), group.Name)
		return nil, &WiringError{Reason: ReasonGroupCycle, Name: group.Name, message: fmt.Sprintf(
			"the group %q contains itself: %s", group.Name, strings.Join(loop, " > "))}
	}
	path = append(path, group.Name)
	found := map[string]bool{}
	for _, member := range group.Members {
		channels, known := w.members[member]
		if !known {
			inner, isGroup := groups[member]
			if !isGroup {
				return nil, &WiringError{Reason: ReasonUnknownMember, Name: group.Name, message: fmt.Sprintf(
					"the group %q has the member %q, which is not a channel or a group of the Studio", group.Name, member)}
			}
			var err error
			if channels, err = w.expand(inner, groups, path); err != nil {
				return nil, err
			}
		}
		for channel := range channels {
			found[channel] = true
		}
	}
	w.members[group.Name] = found
	return found, nil
}

// ordered returns the selected channels in the order of spec.sources,
// and of the channels within each entry.
func (w *Wiring) ordered(selected map[string]bool) []WiredChannel {
	var out []WiredChannel
	for _, channel := range w.channels {
		if selected[channel.Name] {
			out = append(out, channel)
		}
	}
	return out
}

// Groups returns each group with its channels, in the order of
// spec.groups.
func (w *Wiring) Groups() []GroupChannels { return w.groups }

// Select returns the channels that include names and exclude does not,
// each once and in the order of the wiring. Both lists can have
// channels and groups. An empty include selects every channel, and
// exclude applies last.
//
// The error is an *UnknownNameError for a name that the Studio doesn't
// have, and ErrNoChannels when no channel remains.
func (w *Wiring) Select(include, exclude []string) ([]WiredChannel, error) {
	selected := map[string]bool{}
	if len(include) == 0 {
		for _, channel := range w.channels {
			selected[channel.Name] = true
		}
	}
	for _, name := range include {
		channels, known := w.members[name]
		if !known {
			return nil, &UnknownNameError{List: "include", Name: name}
		}
		for channel := range channels {
			selected[channel] = true
		}
	}
	for _, name := range exclude {
		channels, known := w.members[name]
		if !known {
			return nil, &UnknownNameError{List: "exclude", Name: name}
		}
		for channel := range channels {
			delete(selected, channel)
		}
	}
	if len(selected) == 0 {
		return nil, ErrNoChannels
	}
	return w.ordered(selected), nil
}

// Select resolves a spec and selects channels from it in one call.
func Select(spec StudioSpec, include, exclude []string) ([]WiredChannel, error) {
	wiring, err := Resolve(spec)
	if err != nil {
		return nil, err
	}
	return wiring.Select(include, exclude)
}
