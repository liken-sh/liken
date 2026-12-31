package main

// The arguments of the tuner, a command of the recorder's image, in recorder/. recorder/TUNER.md
// is the contract, and the tests of both sides read recorder/testdata/tuner-arguments.json. What
// the tuner hears is only for control, which reads its GET /state.

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/liken-sh/liken/studio-operator/studio"
)

const tunerCommand = "tuner"

// tunerInput is a channel of a Source. Its number counts from 1.
type tunerInput struct {
	Number int    `json:"number"`
	Name   string `json:"name"`
}

// tunerWish is the sound that a tuner or a chord finder hears. The channels are all of one
// Source. A tuner has the channels, and a chord finder the inputs.
type tunerWish struct {
	source string
	// sourceNode is the PipeWire node of the Source.
	sourceNode string
	channels   []tunerInput
	inputs     []chordsInput
	// model is the directory with a net for the chord finder. A tuner has none.
	model string
	// outbox is the claim of the outbox that a chord finder has. It's empty without spec.layers.
	outbox string
}

// chordsInput is what a chord finder hears as one sound.
type chordsInput struct {
	name    string
	numbers []int
	// splits means that people hear it when it comes out of the splitter.
	splits bool
}

func (w tunerWish) empty() bool { return len(w.channels) == 0 && len(w.inputs) == 0 }

func newTunerWish(source string, channels []studio.WiredChannel) tunerWish {
	wish := tunerWish{source: source}
	for _, each := range channels {
		wish.channels = append(wish.channels, tunerInput{each.Number, each.Name})
	}
	return wish
}

// tunerArguments are the arguments of a tuner for a sound, and readTunerArguments reads them.
func tunerArguments(wish tunerWish) []string {
	arguments := []string{tunerCommand, "--source", wish.source, "--source-node", wish.sourceNode}
	for _, each := range wish.channels {
		arguments = append(arguments, "--channel", fmt.Sprintf("%d=%s", each.Number, each.Name))
	}
	return arguments
}

func readTunerArguments(arguments []string) (tunerWish, error) {
	var wish tunerWish
	flags := flag.NewFlagSet(tunerCommand, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&wish.source, "source", "", "the name of the Source")
	flags.StringVar(&wish.sourceNode, "source-node", "", "its PipeWire node")
	flags.Func("channel", "a channel of the Source, such as 4=trumpet", func(text string) error {
		number, name, _ := strings.Cut(text, "=")
		place, err := strconv.Atoi(number)
		if err != nil || place < 1 || name == "" {
			return errors.New("want a number from 1 on, an equals sign, and a name, such as 4=trumpet")
		}
		wish.channels = append(wish.channels, tunerInput{place, name})
		return nil
	})
	if len(arguments) == 0 || arguments[0] != tunerCommand {
		return tunerWish{}, fmt.Errorf("the arguments %q aren't the ones of a tuner", arguments)
	}
	if err := flags.Parse(arguments[1:]); err != nil {
		return tunerWish{}, fmt.Errorf("reading the arguments of the tuner: %w", err)
	}
	if wish.source == "" || wish.sourceNode == "" || len(wish.channels) == 0 || flags.NArg() > 0 {
		return tunerWish{}, fmt.Errorf("the arguments of the tuner are %q, want --source and --source-node once, and --channel for each channel", arguments)
	}
	return wish, nil
}
