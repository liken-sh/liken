package main

// The arguments of a chord finder. The operator writes them into its Deployment, and the program
// reads them.

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
)

// chordsArguments are the arguments for a sound, and readChordsArguments reads the ones after the
// command.
func chordsArguments(wish tunerWish) []string {
	arguments := []string{chordsCommand, "--source", wish.source}
	for _, each := range wish.inputs {
		var numbers []string
		for _, number := range each.numbers {
			numbers = append(numbers, strconv.Itoa(number))
		}
		arguments = append(arguments, "--input", each.name+"="+strings.Join(numbers, ","))
	}
	for _, each := range wish.inputs {
		if each.splits {
			arguments = append(arguments, "--splitter", each.name)
		}
	}
	if wish.model != "" {
		arguments = append(arguments, "--model", wish.model)
	}
	if wish.mount.claim != "" {
		arguments = append(arguments, "--outbox", outboxPath)
	}
	return arguments
}

func readChordsArguments(arguments []string) (tunerWish, error) {
	var wish tunerWish
	flags := flag.NewFlagSet(chordsCommand, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&wish.source, "source", "", "the name of the Source")
	wish.chordsFlags(flags)
	if err := flags.Parse(arguments); err != nil {
		return tunerWish{}, fmt.Errorf("reading the arguments of %s: %w", chordsCommand, err)
	}
	if wish.source == "" || wish.empty() || flags.NArg() > 0 {
		return tunerWish{}, fmt.Errorf("the arguments of %s are %q, want --source once and --input for each input", chordsCommand, arguments)
	}
	return wish, nil
}

func (w *tunerWish) chordsFlags(flags *flag.FlagSet) {
	flags.StringVar(&w.model, "model", "", "the directory of a net")
	flags.StringVar(&w.outbox, "outbox", "", "where the outbox is mounted")
	flags.Func("input", "an input with its channels of the Source, such as phone=17,18", func(text string) error {
		name, list, _ := strings.Cut(text, "=")
		input := chordsInput{name: name}
		for number := range strings.SplitSeq(list, ",") {
			place, err := strconv.Atoi(number)
			if err != nil || place < 1 || name == "" {
				return errors.New("want a name, an equals sign, and numbers from 1 on, such as phone=17,18")
			}
			input.numbers = append(input.numbers, place)
		}
		w.inputs = append(w.inputs, input)
		return nil
	})
	flags.Func("splitter", "the name of an input before it that people hear through the splitter", func(name string) error {
		at := slices.IndexFunc(w.inputs, func(i chordsInput) bool { return i.name == name })
		if at < 0 {
			return errors.New("no --input before it has that name")
		}
		w.inputs[at].splits = true
		return nil
	})
}
