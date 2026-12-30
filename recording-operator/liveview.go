package main

// What the live view of one screen is made of: which input of a mixer has
// the level of each channel, and which ports play each instrument.

import (
	"slices"

	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/behringer"
	"github.com/liken-sh/liken/studio-operator/studio"
)

// liveView is empty for a Recorder without spec.live.
type liveView struct {
	shows recording.Live
	// inputs has the channels of the Studio whose mixer measures them, by
	// their names. It is empty when the levels aren't asked for.
	inputs      map[string]meteredInput
	instruments []viewedInstrument
}

// meteredInput is a place in the levels of the mixer at an address.
type meteredInput struct {
	address string
	place   int
}

type viewedInstrument struct {
	name string
	// tracks are the channels that carry the instrument's sound.
	tracks []string
	// playedFrom has the names of the ports in the Studio, requests has the
	// names that the listener has for them, and devices has what selects
	// them, because the recorder has names of its own.
	playedFrom, requests []string
	devices              []device
	// unplugged is true when no port that plays it has a device.
	unplugged   bool
	synthesizer *synthesizer
}

// seeLive finds what the screen of a Studio can show. A mixer or a
// synthesizer that isn't known is left out.
func seeLive(shows recording.Live, from *studio.Studio, mixers []studio.Mixer, synthesizers []synthesizer) liveView {
	view := liveView{shows: shows, inputs: map[string]meteredInput{}}
	if shows == (recording.Live{}) || from == nil {
		return view
	}
	if shows.Levels {
		view.inputs = meteredInputs(from, mixers)
	}
	current, err := from.CurrentInstruments()
	if err != nil {
		// The tracks of an instrument also decide what lights the screen, and
		// they are in the status only.
		return view
	}
	ports := heardPorts(current)
	for _, each := range current {
		held := viewedInstrument{name: each.Name, unplugged: true}
		for _, channel := range each.Returns {
			held.tracks = append(held.tracks, channel.Channel)
		}
		for _, port := range ports {
			for index, plays := range port.plays {
				if plays == each.Name {
					held.playedFrom = append(held.playedFrom, port.names[index])
					held.requests = append(held.requests, port.request)
					held.devices = append(held.devices, device{port.class, port.selector})
					held.unplugged = held.unplugged && port.node == ""
				}
			}
		}
		at := slices.IndexFunc(synthesizers, func(s synthesizer) bool { return s.Metadata.Name == each.Synthesizer })
		if at >= 0 && synthesizers[at].answers() {
			held.synthesizer = &synthesizers[at]
		}
		view.instruments = append(view.instruments, held)
	}
	return view
}

func meteredInputs(from *studio.Studio, mixers []studio.Mixer) map[string]meteredInput {
	inputs := map[string]meteredInput{}
	for _, entry := range from.Spec.Sources {
		at := slices.IndexFunc(mixers, func(m studio.Mixer) bool { return entry.Mixer != "" && m.Metadata.Name == entry.Mixer })
		resolved, found := from.Status.SourceFor(entry.EntryName())
		if at < 0 || !found || mixers[at].Spec.Address() == "" {
			continue
		}
		for _, channel := range resolved.Channels {
			if place, measured := behringer.MeterPlace(channel.Signal); measured {
				inputs[channel.Name] = meteredInput{mixers[at].Spec.Address(), place}
			}
		}
	}
	return inputs
}

// addresses returns the mixers to follow.
func (v liveView) addresses() []string {
	var list []string
	for _, input := range v.inputs {
		if !slices.Contains(list, input.address) {
			list = append(list, input.address)
		}
	}
	return list
}

// returns reports whether a channel carries the sound of an instrument.
func (v liveView) returns(channel string) bool {
	return slices.ContainsFunc(v.instruments, func(i viewedInstrument) bool { return slices.Contains(i.tracks, channel) })
}

// picturedInstrument is an instrument in a line of GET /screen.
type picturedInstrument struct {
	Name       string   `json:"name"`
	Tracks     []string `json:"tracks,omitempty"`
	PlayedFrom []string `json:"playedFrom,omitempty"`
	// Connected is absent while nobody knows.
	Connected *bool `json:"connected,omitempty"`
	// Saving is whether the recorder of the shown session saves the notes of
	// this instrument now.
	Saving bool `json:"saving"`
	// Selection is the sound or the set of sounds that the instrument plays.
	// It is absent while the synthesizer doesn't answer.
	Selection string `json:"selection,omitempty"`
	// Bank is where the instrument has the sound. A set of sounds has none.
	Bank     string         `json:"bank,omitempty"`
	Parts    []picturedPart `json:"parts,omitempty"`
	Channels []heardChannel `json:"channels,omitempty"`
}

type picturedPart struct {
	Number  int    `json:"number"`
	Channel int    `json:"channel"`
	Patch   string `json:"patch,omitempty"`
	Bank    string `json:"bank,omitempty"`
	Drums   bool   `json:"drums,omitempty"`
	Level   *int   `json:"level,omitempty"`
	Pan     *int   `json:"pan,omitempty"`
	// Idle means that nothing plays the part, and that the instrument has too many
	// parts to show them all (playedparts.go).
	Idle bool `json:"idle,omitempty"`
}

// draw returns the instrument with its notes. book is nil when no listener
// has an address.
func (i viewedInstrument) draw(book *notebook) picturedInstrument {
	drawn := picturedInstrument{Name: i.name, Tracks: i.tracks, PlayedFrom: i.playedFrom}
	if i.unplugged {
		drawn.Connected = new(false)
	}
	if book != nil {
		drawn.Channels = book.view(i.requests)
		if yes, known := book.connected(i.requests); known && !i.unplugged {
			drawn.Connected = &yes
		}
	}
	if i.synthesizer == nil {
		return drawn
	}
	status := i.synthesizer.Status
	if status.Selection != nil {
		drawn.Selection = status.Selection.Name
		if len(status.Parts) == 0 {
			drawn.Bank = status.Selection.bank()
		}
	}
	for _, part := range status.Parts {
		held := picturedPart{Number: part.Number, Channel: part.Channel, Level: part.Level, Pan: part.Pan}
		if plays, drums := part.plays(); plays.Name != "" {
			held.Patch, held.Bank, held.Drums = plays.Name, plays.bank(), drums
		}
		drawn.Parts = append(drawn.Parts, held)
	}
	return drawn
}
