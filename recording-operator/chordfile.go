package main

// What passes between the operator and the program that names the chords of a session in the
// archive, in chords.yaml beside session.yaml. The program is a command of the recorder's image, in
// recorder/, and chordsjob.go runs it. The tests of both sides read the examples in
// recorder/testdata/: name-chords-arguments.json, name-chords-report.jsonl, and
// chords-of-a-session.yaml.

import "strings"

const (
	nameChordsCommand = "name-chords"

	chordFileName = "chords.yaml"
)

// chordInput is a name of spec.chords.inputs with the tracks that have its sound.
type chordInput struct {
	name   string
	tracks []string
}

type chordFileWish struct {
	directory, uid string
	// model is the directory of another net than the program's own, or empty.
	model  string
	inputs []chordInput
}

func (w chordFileWish) arguments() []string {
	arguments := []string{nameChordsCommand, "--directory", w.directory, "--uid", w.uid}
	for _, each := range w.inputs {
		arguments = append(arguments, "--input", each.name+"="+strings.Join(each.tracks, ","))
	}
	if w.model != "" {
		arguments = append(arguments, "--model", w.model)
	}
	return arguments
}

// chordReport is the termination message. Its failures have the form and the reasons of the
// recorder's report.
type chordReport struct {
	// Model is the name of the net that named the chords, and ModelFailure why it isn't the one
	// of the image.
	Model        string       `json:"model,omitempty"`
	ModelFailure string       `json:"modelFailure,omitempty"`
	Failed       []failedFile `json:"failed,omitempty"`
}
