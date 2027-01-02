package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

const fakeProgram = `#!/bin/sh
if [ "$1" = --help ]; then
	printf 'usage: programs MODE\n\nSomebody writes the mode.\n\n  facts  Fills what the catalog lacks.\n  scan   Walks the library.\n'
	exit 0
fi
case "$LIBRARY_FACTS" in
arrival) echo "the catalog can't be read"; exit 1 ;;
*) echo "LIBRARY_FACTS names $LIBRARY_FACTS, which this image does not run"; exit 1 ;;
esac
`

func TestAProgramSaysWhatItHas(t *testing.T) {
	path := filepath.Join(t.TempDir(), "programs")
	if err := os.WriteFile(path, []byte(fakeProgram), 0o755); err != nil {
		t.Fatal(err)
	}
	one := func(mode, facts string) step {
		return step{Job: "films", container: container{Command: []string{"/program", mode}, Env: map[string]string{"LIBRARY_FACTS": facts}}}
	}
	steps := []step{one("scan", ""), one("facts", "arrival"), one("facts", "overview,tagline"), one("close", "")}
	found, err := present(t.Context(), path, steps)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"arrival", "scan"}; !slices.Equal(found, want) {
		t.Errorf("present = %v, want %v", found, want)
	}
	if got, want := partsOf(steps), []string{"scan", "arrival", "overview", "tagline", "close"}; !slices.Equal(got, want) {
		t.Errorf("partsOf = %v, want %v", got, want)
	}
}

func TestTheFirstCandidateWithAllPartsRunsAContainer(t *testing.T) {
	s := settings{work: t.TempDir(), reference: "/reference", candidate: os.Args[0] + "," + os.Args[0], ported: "present", has: [][]string{{"overview"}, {"overview", "tagline"}}}
	_, candidate, err := s.programs()
	if err != nil {
		t.Fatal(err)
	}
	for facts, want := range map[string]string{"overview": "candidate", "overview,tagline": "candidate-2", "overview,poster": "reference"} {
		one := step{container: container{Command: []string{"/program", "facts"}, Env: map[string]string{"LIBRARY_FACTS": facts}}}
		if got := candidate(one).Name; got != want {
			t.Errorf("%s runs on %s, want %s", facts, got, want)
		}
	}
}
