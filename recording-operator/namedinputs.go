package main

// The names in spec.tuner.inputs and spec.chords.inputs. One rule finds the channels of a
// name, for the operator, which starts the programs, and for control, which draws what they
// say. What an input is makes no difference to either program.

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

const (
	tunerInputsField  = "spec.tuner.inputs"
	chordsInputsField = "spec.chords.inputs"
)

// namedInput is a name of the Studio with its channels. An instrument without returns has none.
type namedInput struct {
	name     string
	channels []studio.WiredChannel
}

// inputsNamed returns the inputs in the order of the names, and the names that the Studio
// doesn't have. The error is for a Studio with a fault, and for channels on several
// interfaces, because a program hears one stream.
func inputsNamed(from *studio.Studio, names []string) (found []namedInput, unknown []string, err error) {
	wiring, err := studio.Resolve(from.Spec)
	if err != nil {
		return nil, nil, err
	}
	var channels []studio.WiredChannel
	for _, name := range names {
		input, there := inputNamed(from, wiring, name)
		if !there {
			unknown = append(unknown, name)
			continue
		}
		found = append(found, input)
		channels = append(channels, input.channels...)
	}
	return found, unknown, onOneInterface(channels)
}

// inputNamed looks for a channel or a group, then for an instrument, and then for a backing
// track.
func inputNamed(from *studio.Studio, wiring *studio.Wiring, name string) (namedInput, bool) {
	// A name inside the Studio that is wrong is a fault of the Studio, whose condition says it.
	of := func(names []string) namedInput {
		names = slices.DeleteFunc(slices.Clone(names), func(each string) bool {
			_, err := wiring.Select([]string{each}, nil)
			return err != nil
		})
		if len(names) == 0 {
			return namedInput{name: name}
		}
		channels, _ := wiring.Select(names, nil)
		return namedInput{name, channels}
	}
	if input := of([]string{name}); len(input.channels) > 0 {
		return input, true
	}
	for _, each := range from.Spec.Instruments {
		if each.Name == name {
			return of(each.Returns), true
		}
	}
	for _, each := range from.Spec.BackingTracks {
		if each.Name == name {
			return of(each.Channels), true
		}
	}
	return namedInput{}, false
}

func isNamed(channel string) func(studio.WiredChannel) bool {
	return func(w studio.WiredChannel) bool { return w.Name == channel }
}

func onOneInterface(channels []studio.WiredChannel) error {
	other := slices.IndexFunc(channels, func(w studio.WiredChannel) bool { return w.Source != channels[0].Source })
	if other < 0 {
		return nil
	}
	return severalInterfaces(fmt.Sprintf("%s is on %s and %s is on %s, and one program hears one interface", channels[0].Name, channels[0].Source, channels[other].Name, channels[other].Source))
}

type severalInterfaces string

func (s severalInterfaces) Error() string { return string(s) }

// faultOf is what a condition says about an error of inputsNamed, and whether the names cause it.
// Only an edit of the names or of the wiring ends such a fault.
func faultOf(err error) (why waiting, ofNames bool) {
	why = waiting{reasonStudioNotReady, sentence(err.Error())}
	if _, ofNames = errors.AsType[severalInterfaces](err); ofNames {
		why.reason = reasonSeveralSources
	}
	return why, ofNames
}

// unknownInputs is what a condition says about names that the Studio doesn't have.
func unknownInputs(field string, from *studio.Studio, names []string) *waiting {
	return &waiting{reasonInputNotFound, fmt.Sprintf("%s names %s, and the Studio %s has no channel, group, instrument, or backing track with that name. Correct %s in the Recorder, or add the name to the Studio",
		field, strings.Join(names, " and "), from.Metadata.Name, field)}
}

func numbersOf(channels []studio.WiredChannel) string {
	var numbers []string
	for _, each := range channels {
		numbers = append(numbers, strconv.Itoa(each.Number))
	}
	return strings.Join(numbers, ",")
}

// tunedChannels returns the channels that a tuner hears, and what is wrong with a name in its
// inputs. Without inputs these are the channels of a session. The error is for a Recorder or a
// Studio that no session can start with.
func tunedChannels(from *studio.Studio, r *recording.Recorder) ([]studio.WiredChannel, *waiting, error) {
	recorded, err := studio.Select(from.Spec, r.Spec.Channels.Include, r.Spec.Channels.Exclude)
	if err == nil {
		err = onOneInterface(recorded)
	}
	names := r.Spec.Tuner.Inputs
	if err != nil || len(names) == 0 {
		return recorded, nil, err
	}
	inputs, unknown, err := inputsNamed(from, names)
	if err != nil {
		return nil, nil, err
	}
	var wrong *waiting
	if len(unknown) > 0 {
		wrong = unknownInputs(tunerInputsField, from, unknown)
	}
	var tuned []studio.WiredChannel
	for _, input := range inputs {
		if len(input.channels) == 0 && wrong == nil {
			wrong = &waiting{reasonInputNotFound, fmt.Sprintf("The tuner has nothing to hear of %s, because that instrument has no returns in the Studio %s. Take it out of %s, or add its returns", input.name, from.Metadata.Name, tunerInputsField)}
		}
		for _, each := range input.channels {
			switch {
			case slices.Contains(tuned, each):
			case slices.Contains(recorded, each):
				tuned = append(tuned, each)
			case wrong == nil:
				wrong = &waiting{reasonInputNotRecorded, fmt.Sprintf("%s has %s, and spec.channels leaves it out, so the screen has no row for it. Take it out of %s, or record it", tunerInputsField, each.Name, tunerInputsField)}
			}
		}
	}
	return tuned, wrong, nil
}

// wishOn adds the Source of the channels to a wish. While nobody knows it for certain, the wish
// is only for a program that doesn't exist yet: the Studio's status can still name the Source.
func wishOn(from *studio.Studio, channels []studio.WiredChannel, wish tunerWish, wrong *waiting) (tunerWish, *missing) {
	var why *missing
	if wrong != nil {
		why = &missing{waiting: *wrong}
	}
	if len(channels) == 0 {
		return tunerWish{}, why
	}
	source, err := from.ReadySource(channels[0].Source)
	if err != nil {
		source, _ = from.Status.SourceFor(channels[0].Source)
		why = &missing{waiting{reasonStudioNotReady, sentence(err.Error())}, true}
	}
	if wish.source = source.Source; wish.source == "" {
		return tunerWish{}, why
	}
	return wish, why
}
