package main

// The Synthesizer kind of midi-operator, with only the fields that this
// program reads. midi-operator's own types are in its main package, which
// no other program can import.

import (
	"fmt"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
)

// conditionReachable is the condition of a Synthesizer that answers. While
// it doesn't, its status has what it said last.
const conditionReachable = "Reachable"

type synthesizer struct {
	Metadata struct {
		Name string `json:"name"`
	} `json:"metadata"`
	Status struct {
		// Selection is the Performance or, when the instrument plays one
		// patch, that patch.
		Selection *sound `json:"selection,omitempty"`
		// Parts is empty when the instrument plays one patch.
		Parts      []synthesizerPart      `json:"parts,omitempty"`
		Conditions []conditions.Condition `json:"conditions,omitempty"`
	} `json:"status,omitempty"`
}

// sound is a place in the memory of a synthesizer and what is there.
type sound struct {
	Group   string `json:"group"`
	Number  int    `json:"number"`
	Name    string `json:"name"`
	Channel int    `json:"channel,omitempty"`
}

// bank returns the place as the instrument's display has it, such as
// PR-A 3. It is empty for a group that midi-operator doesn't know.
func (s sound) bank() string {
	if s.Group == "" {
		return ""
	}
	return fmt.Sprintf("%s %d", s.Group, s.Number)
}

type synthesizerPart struct {
	Number    int    `json:"number"`
	Channel   int    `json:"channel"`
	Patch     *sound `json:"patch,omitempty"`
	RhythmSet *sound `json:"rhythmSet,omitempty"`
	Level     *int   `json:"level,omitempty"`
	Pan       *int   `json:"pan,omitempty"`
}

// plays returns the part's sound, and whether it is a rhythm set. The sound
// is empty when the instrument hasn't told it.
func (p synthesizerPart) plays() (sound, bool) {
	switch {
	case p.RhythmSet != nil:
		return *p.RhythmSet, true
	case p.Patch != nil:
		return *p.Patch, false
	}
	return sound{}, false
}

func (s synthesizer) answers() bool {
	reachable, _ := conditions.Find(s.Status.Conditions, conditionReachable)
	return reachable.Status == conditions.True
}

// parts returns what each MIDI channel plays now, for the names in a MIDI
// file. A synthesizer that plays one patch has no parts, and that patch
// counts as part 1.
func (s synthesizer) parts() []recording.Part {
	if !s.answers() {
		return nil
	}
	var parts []recording.Part
	for _, each := range s.Status.Parts {
		if plays, _ := each.plays(); plays.Name != "" {
			parts = append(parts, recording.Part{Number: each.Number, Channel: each.Channel, Patch: plays.Name})
		}
	}
	if one := s.Status.Selection; len(s.Status.Parts) == 0 && one != nil && one.Channel > 0 && one.Name != "" {
		parts = append(parts, recording.Part{Number: 1, Channel: one.Channel, Patch: one.Name})
	}
	return parts
}
