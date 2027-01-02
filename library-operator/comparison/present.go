package main

// present.go asks a program which modes and facts it has, so a run can give
// it those and the reference the others.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// What a program says of a fact in LIBRARY_FACTS that it doesn't have.
const unknownFact = "which this image does not run"

// partsOf returns every mode and fact that the containers need, in order.
func partsOf(steps []step) []string {
	var parts []string
	for _, one := range steps {
		for _, part := range one.parts() {
			if !slices.Contains(parts, part) {
				parts = append(parts, part)
			}
		}
	}
	return parts
}

// keepCandidates copies the programs into the directory of the run, and runs
// the copies. A program of another checkout can be built again meanwhile.
func (s *settings) keepCandidates() error {
	var kept []string
	for at, path := range s.candidates() {
		to := filepath.Join(s.run, "programs", candidateName(at))
		if err := errors.Join(os.MkdirAll(filepath.Dir(to), 0o755), copyFile(path, to, 0o755)); err != nil {
			return err
		}
		kept = append(kept, to)
	}
	s.candidate = strings.Join(kept, ",")
	return nil
}

// askCandidates asks each program of -candidate what it has. There are
// several where each of them has a part of what the reference does, and
// the first that has all of a container's parts runs it. What none has is
// printed, because a container that the
// reference ran on both sides proves nothing.
func (s *settings) askCandidates(ctx context.Context, out io.Writer) error {
	all := slices.Concat(s.steps, s.last)
	built := s.candidates()
	if err := s.keepCandidates(); err != nil {
		return err
	}
	var found []string
	for at, path := range s.candidates() {
		parts, err := present(ctx, path, all)
		if err != nil {
			return err
		}
		s.has = append(s.has, parts)
		found = append(found, parts...)
		fmt.Fprintf(out, "%s is %s and has: %s\n", candidateName(at), built[at], strings.Join(parts, " "))
	}
	lacking := slices.DeleteFunc(partsOf(all), func(part string) bool { return slices.Contains(found, part) })
	if len(lacking) > 0 {
		fmt.Fprintf(out, "THE CANDIDATE LACKS: %s. The reference runs every container that needs one of them.\n", strings.Join(lacking, " "))
	}
	return nil
}

func (s *settings) candidates() []string {
	return strings.FieldsFunc(s.candidate, func(r rune) bool { return r == ',' || r == ' ' })
}

func candidateName(at int) string {
	if at == 0 {
		return "candidate"
	}
	return fmt.Sprintf("candidate-%d", at+1)
}

// hasAll is whether the list has every mode and fact of a container.
func hasAll(list []string, one step) bool {
	return !slices.ContainsFunc(one.parts(), func(part string) bool { return !slices.Contains(list, part) })
}

// present returns the modes and facts of the containers that the program has.
// It reads the modes from the program's help. For a fact it starts the mode
// "facts" with nothing but the name, which ends at once.
func present(ctx context.Context, path string, steps []step) ([]string, error) {
	help, err := exec.CommandContext(ctx, path, "--help").Output()
	if err != nil {
		return nil, fmt.Errorf("asking %s for its modes: %w", path, err)
	}
	modes := modesIn(string(help))
	var found []string
	for _, one := range steps {
		if one.mode() != "facts" {
			if slices.Contains(modes, one.mode()) {
				found = append(found, one.mode())
			}
			continue
		}
		if !slices.Contains(modes, "facts") {
			continue
		}
		for _, fact := range one.parts() {
			if slices.Contains(found, fact) {
				continue
			}
			limited, stop := context.WithTimeout(ctx, 5*time.Second)
			asked := exec.CommandContext(limited, path, "facts")
			asked.Env = []string{"LIBRARY_FACTS=" + fact}
			said, _ := asked.CombinedOutput()
			stop()
			if !strings.Contains(string(said), unknownFact) {
				found = append(found, fact)
			}
		}
	}
	slices.Sort(found)
	return slices.Compact(found), nil
}

// modesIn reads the lines "  MODE  what it does" of a help text.
func modesIn(help string) []string {
	var modes []string
	for line := range strings.Lines(help) {
		if rest, indented := strings.CutPrefix(line, "  "); indented {
			if name, does, held := strings.Cut(rest, "  "); held && name != "" && does != "" {
				modes = append(modes, name)
			}
		}
	}
	return modes
}
