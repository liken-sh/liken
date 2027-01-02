package main

// run.go is the order of a comparison.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// both runs two functions together, and returns the first error.
func both(one, other func() error) error {
	var wait sync.WaitGroup
	var first, second error
	wait.Go(func() { first = one() })
	wait.Go(func() { second = other() })
	wait.Wait()
	if first != nil {
		return first
	}
	return second
}

func (s *settings) compare(ctx context.Context, out io.Writer) (same bool, err error) {
	if err := s.prepare(); err != nil {
		return false, err
	}
	began := time.Now()
	start, err := s.library()
	if err != nil {
		return false, err
	}
	if s.ported == "present" && s.candidate != "" {
		if err := s.askCandidates(ctx, out); err != nil {
			return false, err
		}
	}
	fmt.Fprintf(out, "the %s library is in %s (%s)\n", s.size, start, time.Since(began).Round(time.Millisecond))
	if s.plant && s.recording == "" {
		same, err = s.plantFaults(ctx, out, start)
		return same, err
	}
	if s.recording != "" {
		reference, candidate, err := s.programs()
		if err != nil {
			return false, err
		}
		if s.write {
			made, err := s.record(ctx, out, start, reference, nil)
			if err != nil {
				return false, err
			}
			return true, writeRecording(s.recording, made)
		}
		return s.check(ctx, out, start, candidate)
	}
	if s.only == "" {
		same, err = s.compareFrom(ctx, out, start, s.steps, "")
	} else {
		same = true
		names := strings.Split(s.only, ",")
		var wanted []step
		for _, name := range names {
			one, err := s.single(name)
			if err != nil {
				return false, err
			}
			wanted = append(wanted, one)
		}
		before, err := s.statesBefore(ctx, out, start, wanted)
		if err != nil {
			return false, err
		}
		for at, one := range wanted {
			equal, err := s.compareFrom(ctx, out, before(one), []step{one}, strings.NewReplacer("/", "-", ":", "-").Replace(names[at])+" ")
			if err != nil {
				return false, err
			}
			same = same && equal
		}
	}
	if err := errors.Join(err, s.writeLeft()); err != nil {
		return false, err
	}
	fmt.Fprintf(out, "%s in %s; the logs and the volumes are in %s\n", map[bool]string{true: "no differences", false: "THERE ARE DIFFERENCES"}[same],
		time.Since(began).Round(time.Millisecond), s.run)
	return same, nil
}

// single finds the container of a name such as films/nfo, and limits it to the
// facts after a colon.
func (s *settings) single(name string) (step, error) {
	name, facts, some := strings.Cut(name, ":")
	all := slices.Concat(s.steps, s.last)
	for _, one := range all {
		if one.name() != name {
			continue
		}
		if some {
			limited := map[string]string{}
			for key, value := range one.Env {
				limited[key] = value
			}
			limited["LIBRARY_FACTS"] = strings.ReplaceAll(facts, "+", ",")
			one.Env = limited
		}
		return one, nil
	}
	var names []string
	for _, one := range all {
		names = append(names, one.name())
	}
	return step{}, fmt.Errorf("no container %q: give one of %s", name, strings.Join(names, ", "))
}

// statesBefore gives the state that each of the containers starts from: what
// the reference leaves after all the containers before it. The first
// comparison of one container makes them, and later ones use them again.
func (s *settings) statesBefore(ctx context.Context, out io.Writer, start string, wanted []step) (func(step) string, error) {
	path := func(one step) string {
		return filepath.Join(filepath.Dir(start), strings.ReplaceAll(one.name(), "/", "-"))
	}
	all := slices.Concat(s.steps, s.last)
	missing := map[string]bool{}
	last := -1
	for at, one := range all {
		// A state of the small library takes a moment, so it is made for every
		// container. A large one is made only for the containers asked for.
		asked := slices.ContainsFunc(wanted, func(other step) bool { return other.name() == one.name() })
		if _, err := os.Stat(path(one)); err != nil && (asked || s.size != "large") {
			missing[one.name()] = true
		}
		if asked && missing[one.name()] {
			last = at
		}
	}
	if last < 0 {
		return path, nil
	}
	if s.size != "large" {
		last = len(all) - 1
	}
	began := time.Now()
	maker, err := newSide(ctx, s, "states", start)
	if err != nil {
		return nil, err
	}
	reference, _, err := s.programs()
	if err != nil {
		return nil, err
	}
	keep := func(one step) error {
		if !missing[one.name()] {
			return nil
		}
		if one.First {
			if err := maker.emptyJobVolumes(); err != nil {
				return err
			}
		}
		return maker.save(path(one))
	}
	if _, err := maker.do(ctx, all[:last], reference, keep); err != nil {
		return nil, err
	}
	if err := errors.Join(keep(all[last]), maker.close()); err != nil {
		return nil, err
	}
	fmt.Fprintf(out, "made the states before %d containers in %s\n", len(missing), time.Since(began).Round(time.Millisecond))
	return path, nil
}

// again is the same steps as a later Job would run them.
func again(todo []step) []step {
	later := make([]step, len(todo))
	for at, one := range todo {
		env := map[string]string{}
		for name, value := range one.Env {
			env[name] = value
		}
		if _, held := env["LIBRARY_WALKED_BEFORE"]; held {
			env["LIBRARY_WALKED_BEFORE"] = "true"
		}
		env["JOB_NAME"] += "-again"
		one.Env = env
		later[at] = one
	}
	return later
}

// compareFrom runs the steps on two copies of a state and compares them. Then
// it runs them again, each side with each program.
func (s *settings) compareFrom(ctx context.Context, out io.Writer, from string, todo []step, prefix string) (bool, error) {
	reference, candidate, err := s.programs()
	if err != nil {
		return false, err
	}
	allow, err := s.allowedFor(todo, candidate)
	if err != nil {
		return false, err
	}
	var want, got outcome
	var right, other *side
	first := func(name string, into **side, result *outcome, choose func(step) program) func() error {
		return func() error {
			one, err := newSide(ctx, s, prefix+name, from)
			if err != nil {
				return err
			}
			*into = one
			done, err := one.do(ctx, todo, choose, nil)
			if err != nil {
				return err
			}
			*result, err = one.outcome(done)
			return err
		}
	}
	if err := both(first("reference", &right, &want, reference), first("candidate", &other, &got, candidate)); err != nil {
		return false, err
	}
	printUsage(out, want.Steps, got.Steps, candidate, todo)
	all := compare(want, got)
	found := withoutUnfinished(out, want, got, allow.in("").rest(all))
	fmt.Fprintf(out, "%sfirst run: %d differences (%d rows, %d files)%s\n", prefix, len(found), rowCount(want), len(want.Files), besides(all, found))
	if reportStopped(out, want.Steps, got.Steps) {
		report(out, found, 0)
	} else {
		report(out, found, s.examples)
	}
	same := len(found) == 0 && allow.in("").gone(out, all) == 0
	s.left = append(s.left, intended{In: "", Differences: found})
	if s.second && todo[0].mode() != "cleanup" {
		equal, err := s.compareSecond(ctx, out, prefix, todo, [2]*side{right, other}, reference, candidate, allow)
		if err != nil {
			return false, err
		}
		same = same && equal
		if len(todo) > 1 {
			if equal, err = s.compareAlone(ctx, out, filepath.Join(s.run, strings.TrimSpace(prefix)+"after-0"), todo, reference, candidate); err != nil {
				return false, err
			}
			same = same && equal
		}
	}
	if len(s.last) > 0 && len(todo) > 1 {
		equal, err := s.compareCleanup(ctx, out, [2]*side{right, other}, reference, candidate)
		if err != nil {
			return false, err
		}
		same = same && equal
	}
	return same, both(right.close, other.close)
}

// compareCleanup deletes the libraries from both catalogs. It comes after the
// other comparisons, because it leaves nothing to compare.
func (s *settings) compareCleanup(ctx context.Context, out io.Writer, sides [2]*side, reference, candidate func(step) program) (bool, error) {
	var results [2]outcome
	run := func(at int, choose func(step) program) func() error {
		return func() error {
			done, err := sides[at].do(ctx, s.last, choose, nil)
			if err != nil {
				return err
			}
			results[at], err = sides[at].outcome(done)
			return err
		}
	}
	if err := both(run(0, reference), run(1, candidate)); err != nil {
		return false, err
	}
	// What the steps before it left in the volumes is still there.
	allow, err := s.allowedFor(slices.Concat(s.steps, s.last), candidate)
	if err != nil {
		return false, err
	}
	allow = allow.in("cleanup")
	all := compare(results[0], results[1])
	found := allow.rest(all)
	fmt.Fprintf(out, "cleanup: %d differences (%d rows are left)%s\n", len(found), rowCount(results[0]), besides(all, found))
	report(out, found, s.examples)
	s.left = append(s.left, intended{In: "cleanup", Differences: found})
	return len(found) == 0, nil
}

// changedOnlyIn returns the changes whose place is not one of other's.
func changedOnlyIn(changes, other []difference) []difference {
	held := map[[2]string]bool{}
	for _, one := range other {
		held[[2]string{one.Kind, one.Where}] = true
	}
	return slices.DeleteFunc(slices.Clone(changes), func(one difference) bool { return held[[2]string{one.Kind, one.Where}] })
}

func besides(all, rest []difference) string {
	if len(all) == len(rest) {
		return ""
	}
	return fmt.Sprintf(", and %d that are intended", len(all)-len(rest))
}

func rowCount(o outcome) int {
	count := 0
	for _, rows := range o.Tables {
		count += len(rows)
	}
	return count
}

// compareSecond runs the steps a second time: each program after itself, and
// each after the other one. The reference after itself says what a second run
// does, and the other three must do the same.
func (s *settings) compareSecond(ctx context.Context, out io.Writer, prefix string, todo []step, sides [2]*side,
	reference, candidate func(step) program, allow allowed) (bool, error) {
	todo = again(todo)
	type second struct {
		name   string
		of     int
		choose func(step) program
		result outcome
		change []difference
	}
	runs := []*second{{name: "reference after reference", of: 0, choose: reference}, {name: "candidate after candidate", of: 1, choose: candidate},
		{name: "candidate after reference", of: 0, choose: candidate}, {name: "reference after candidate", of: 1, choose: reference}}
	for at, one := range sides {
		if err := one.save(filepath.Join(s.run, fmt.Sprintf("%safter-%d", strings.TrimSpace(prefix), at))); err != nil {
			return false, err
		}
	}
	run := func(one *second) func() error {
		return func() error {
			its, err := newSide(ctx, s, prefix+one.name, filepath.Join(s.run, fmt.Sprintf("%safter-%d", strings.TrimSpace(prefix), one.of)))
			if err != nil {
				return err
			}
			done, err := its.do(ctx, todo, one.choose, nil)
			if err != nil {
				return err
			}
			if one.result, err = its.outcome(done); err != nil {
				return err
			}
			// The times of the files before the run, as this run calls them.
			earlier, err := sides[one.of].seenFrom(its.began)
			if err != nil {
				return err
			}
			one.change = changes(earlier, one.result)
			return its.close()
		}
	}
	if err := both(run(runs[0]), run(runs[1])); err != nil {
		return false, err
	}
	if err := both(run(runs[2]), run(runs[3])); err != nil {
		return false, err
	}
	same := true
	// A later run also works: it reads what the one before it found, and asks
	// again where a provider failed. The same program does the same.
	fmt.Fprintf(out, "%sa second run of the reference changes %d things\n", prefix, len(runs[0].change))
	for _, one := range runs[1:] {
		allow := allow.in(one.name)
		all := compare(runs[0].result, one.result)
		found := allow.rest(all)
		fmt.Fprintf(out, "%s%s: %d differences, and it changes %d things%s\n", prefix, one.name, len(found), len(one.change), besides(all, found))
		report(out, found, s.examples)
		more, fewer := allow.rest(changedOnlyIn(one.change, runs[0].change)), allow.rest(changedOnlyIn(runs[0].change, one.change))
		if len(more)+len(fewer) > 0 {
			fmt.Fprintf(out, "  it changes %d things that the reference doesn't, and leaves %d that the reference changes\n", len(more), len(fewer))
			report(out, append(more, fewer...), s.examples)
		}
		s.left = append(s.left, intended{In: one.name, Differences: slices.Concat(found, more, fewer)})
		same = same && len(found)+len(more)+len(fewer) == 0 && allow.gone(out, all) == 0
	}
	return same, nil
}

// seenFrom reads the state of a side again, as a run that began later sees it.
func (s *side) seenFrom(began time.Time) (outcome, error) {
	moved := *s
	moved.began = began
	return moved.outcome(nil)
}
