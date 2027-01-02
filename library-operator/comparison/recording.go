package main

// recording.go keeps what the right program did, in testdata/small.json.gz. A
// program is then compared with the file, and the right program is not needed
// any more.

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// recording is a complete run of the small library: the Jobs, the same Jobs a
// second time, and the cleanup after the first run.
type recording struct {
	First   outcome `json:"first"`
	Again   outcome `json:"again"`
	Cleanup outcome `json:"cleanup"`
}

// record runs one program through everything.
func (s *settings) record(ctx context.Context, out io.Writer, start string, choose func(step) program) (recording, error) {
	var made recording
	one, err := newSide(ctx, s, "first", start)
	if err != nil {
		return made, err
	}
	library, err := one.outcome(nil)
	if err != nil {
		return made, err
	}
	run := func(its *side, todo []step) (outcome, error) {
		done, err := its.do(ctx, todo, choose, nil)
		if err != nil {
			return outcome{}, err
		}
		result, err := its.outcome(done)
		return result.since(library), err
	}
	if made.First, err = run(one, s.steps); err != nil {
		return made, err
	}
	printUsage(out, made.First.Steps, made.First.Steps, choose, s.steps)
	after := filepath.Join(s.run, "after")
	if err := one.save(after); err != nil {
		return made, err
	}
	later, err := newSide(ctx, s, "again", after)
	if err != nil {
		return made, err
	}
	if made.Again, err = run(later, again(s.steps)); err != nil {
		return made, err
	}
	if made.Cleanup, err = run(one, s.last); err != nil {
		return made, err
	}
	return made, errors.Join(one.close(), later.close())
}

// since leaves out the files that are as the library has them, and names the
// ones that are gone.
func (o outcome) since(library outcome) outcome {
	files := map[string]file{}
	for path, one := range o.Files {
		if before, held := library.Files[path]; !held || before != one {
			files[path] = one
		}
	}
	for path := range library.Files {
		if _, held := o.Files[path]; !held {
			files[path] = file{Kind: "removed"}
		}
	}
	o.Files = files
	return o
}

func writeRecording(path string, made recording) error {
	to, err := os.Create(path)
	if err != nil {
		return err
	}
	packed, err := gzip.NewWriterLevel(to, gzip.BestCompression)
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(packed)
	encoder.SetEscapeHTML(false)
	return errors.Join(encoder.Encode(made), packed.Close(), to.Close())
}

func readRecording(path string) (recording, error) {
	var held recording
	from, err := os.Open(path)
	if err != nil {
		return held, err
	}
	defer from.Close()
	packed, err := gzip.NewReader(from)
	if err != nil {
		return held, err
	}
	return held, json.NewDecoder(packed).Decode(&held)
}

// check compares a program with the recording.
func (s *settings) check(ctx context.Context, out io.Writer, start string, choose func(step) program) (bool, error) {
	want, err := readRecording(s.recording)
	if err != nil {
		return false, err
	}
	got, err := s.record(ctx, out, start, choose)
	if err != nil {
		return false, err
	}
	same := true
	for _, part := range []struct {
		name      string
		want, got outcome
	}{{"first run", want.First, got.First}, {"second run", want.Again, got.Again}, {"cleanup", want.Cleanup, got.Cleanup}} {
		found := compare(part.want, part.got)
		fmt.Fprintf(out, "%s: %d differences (%d rows, %d files)\n", part.name, len(found), rowCount(part.want), len(part.want.Files))
		report(out, found, s.examples)
		same = same && len(found) == 0
	}
	return same, nil
}
