package main

// alone.go runs each container by itself on what a complete run left. A
// container can take something away that a later one of the same Job makes
// again, and then the end of the Job doesn't show it.

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

const aloneOnFinished = "alone on a finished catalog"

// compareAlone runs each container of the candidate, and the reference, on
// two copies of the state at finished, which a complete run of the reference
// left. The phases that a container waits for have ended.
func (s *settings) compareAlone(ctx context.Context, out io.Writer, finished string, todo []step, reference, candidate func(step) program) (bool, error) {
	var asked []step
	for _, one := range again(todo) {
		if s.candidate == "" || candidate(one).Candidate {
			asked = append(asked, one)
		}
	}
	type result struct {
		want, got outcome
		err       error
	}
	results := make([]result, len(asked))
	var wait sync.WaitGroup
	turns := make(chan struct{}, max(1, min(4, runtime.NumCPU()/2)))
	for at, one := range asked {
		wait.Go(func() {
			turns <- struct{}{}
			defer func() { <-turns }()
			run := func(side string, into *outcome, choose func(step) program) func() error {
				return func() (err error) {
					*into, err = s.runAlone(ctx, aloneName(one, side), finished, one, choose)
					return err
				}
			}
			results[at].err = both(run("reference", &results[at].want, reference), run("candidate", &results[at].got, candidate))
		})
	}
	wait.Wait()
	count, same := 0, true
	for at, one := range asked {
		if err := results[at].err; err != nil {
			return false, err
		}
		allow, err := s.allowedFor([]step{one}, candidate)
		if err != nil {
			return false, err
		}
		allow = allow.in(aloneOnFinished)
		all := compare(results[at].want, results[at].got)
		found := allow.rest(all)
		gone := allow.gone(out, all)
		if count += len(found); len(found) > 0 {
			fmt.Fprintf(out, "%s %s: %d differences%s\n", one.name(), aloneOnFinished, len(found), besides(all, found))
			report(out, found, s.examples)
			s.left = append(s.left, intended{In: aloneOnFinished, Containers: []string{one.name()}, Differences: found})
		}
		same = same && len(found)+gone == 0
		if len(found) == 0 {
			for _, side := range []string{"reference", "candidate"} {
				if err := os.RemoveAll(filepath.Join(s.run, aloneName(one, side))); err != nil {
					return false, err
				}
			}
		}
	}
	fmt.Fprintf(out, "each of %d containers %s: %d differences\n", len(asked), aloneOnFinished, count)
	return same, nil
}

func aloneName(one step, side string) string {
	return "alone-" + strings.ReplaceAll(one.name(), "/", "-") + "-" + side
}

func (s *settings) runAlone(ctx context.Context, name, from string, one step, choose func(step) program) (outcome, error) {
	its, err := newSide(ctx, s, name, from)
	if err != nil {
		return outcome{}, err
	}
	if err := its.emptyJobVolumes(); err != nil {
		return outcome{}, err
	}
	for phase := range strings.SplitSeq(one.Env["LIBRARY_PHASE_NEEDS"], ",") {
		if phase != "" {
			if err := os.WriteFile(filepath.Join(its.at("/phases"), phase+".done"), nil, 0o644); err != nil {
				return outcome{}, err
			}
		}
	}
	done, err := its.do(ctx, []step{one}, choose, nil)
	if err != nil {
		return outcome{}, err
	}
	after, err := its.outcome(done)
	if err != nil {
		return outcome{}, err
	}
	return after, its.close()
}
