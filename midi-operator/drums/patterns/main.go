// This program makes the MIDI files of the drums from the patterns beside it.
// The build of the image runs it:
//
//	go run ./drums/patterns <from> <to>
package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/liken-sh/liken/midi-operator/drums/notation"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: patterns <from> <to>")
		os.Exit(2)
	}
	if err := convert(os.Args[1], os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// convert writes <to>/<style>/<name>.mid for each <from>/<style>/<name>.txt.
// It tries every pattern, so its error names all that are wrong.
func convert(from, to string) error {
	paths, err := filepath.Glob(filepath.Join(from, "*", "*.txt"))
	if err != nil {
		return err
	}
	if len(paths) == 0 {
		return fmt.Errorf("%s has no patterns, want files such as rock/001-straight-eighths.txt", from)
	}
	var failed []error
	for _, path := range paths {
		if err := convertFile(from, to, path); err != nil {
			failed = append(failed, fmt.Errorf("%s: %w", path, err))
		}
	}
	return errors.Join(failed...)
}

func convertFile(from, to, path string) error {
	text, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	file, err := notation.Parse(string(text))
	if err != nil {
		return err
	}
	name, err := filepath.Rel(from, path)
	if err != nil {
		return err
	}
	target := filepath.Join(to, strings.TrimSuffix(name, ".txt")+".mid")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	return os.WriteFile(target, file.Bytes(), 0o644)
}
