package main

// recording.go keeps what the right program did, in testdata/small.json.gz. A
// program is then compared with the file, and the right program is not needed
// any more.

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strings"
)

// recording is a complete run of the small library: the Jobs, the same Jobs a
// second time, and the cleanup after the first run.
type recording struct {
	First, Again, Cleanup outcome
	library               outcome // the state before the first run
}

// stored is a recording as the file has it. The second run and the cleanup
// leave most things as the first run does, so the file has only what they
// change.
type stored struct {
	First   outcome `json:"first"`
	Again   changed `json:"again"`
	Cleanup changed `json:"cleanup"`
}

type changed struct {
	outcome
	GoneRows  map[string][]string `json:"goneRows,omitempty"` // the keys by table
	GoneFiles []string            `json:"goneFiles,omitempty"`
}

// later is the same state as a later run sees it.
func (o outcome) later() outcome {
	return o.with(func(text string) string { return strings.ReplaceAll(text, inThisRun, beforeThisRun) })
}

func (o outcome) copied() outcome { return o.with(func(text string) string { return text }) }

// with copies the rows and the files, with each text changed.
func (o outcome) with(earlier func(string) string) outcome {
	seen := outcome{Tables: map[string]map[string]map[string]string{}, Files: map[string]file{}}
	for table, rows := range o.Tables {
		seen.Tables[table] = map[string]map[string]string{}
		for key, row := range rows {
			columns := map[string]string{}
			for name, value := range row {
				columns[name] = earlier(value)
			}
			seen.Tables[table][key] = columns
		}
	}
	for path, one := range o.Files {
		one.Time, one.Content = earlier(one.Time), earlier(one.Content)
		seen.Files[path] = one
	}
	return seen
}

// from returns what is another thing in o than in base.
func (o outcome) from(base outcome) changed {
	c := changed{outcome: outcome{Steps: o.Steps, Tables: map[string]map[string]map[string]string{}, Files: map[string]file{}}, GoneRows: map[string][]string{}}
	for _, table := range union(base.Tables, o.Tables) {
		for _, key := range union(base.Tables[table], o.Tables[table]) {
			row, held := o.Tables[table][key]
			if !held {
				c.GoneRows[table] = append(c.GoneRows[table], key)
			} else if before, known := base.Tables[table][key]; !known || !maps.Equal(before, row) {
				if c.Tables[table] == nil {
					c.Tables[table] = map[string]map[string]string{}
				}
				c.Tables[table][key] = row
			}
		}
	}
	for _, path := range union(base.Files, o.Files) {
		one, held := o.Files[path]
		if !held {
			c.GoneFiles = append(c.GoneFiles, path)
		} else if before, known := base.Files[path]; !known || compareFile(path, base.Files, o.Files) != nil || before.Kind != one.Kind {
			c.Files[path] = one
		}
	}
	return c
}

// on puts the changes into base, which has to be a copy.
func (c changed) on(base outcome) outcome {
	base.Steps = c.Steps
	for table, keys := range c.GoneRows {
		for _, key := range keys {
			delete(base.Tables[table], key)
		}
	}
	for table, rows := range c.Tables {
		if base.Tables[table] == nil {
			base.Tables[table] = map[string]map[string]string{}
		}
		maps.Copy(base.Tables[table], rows)
	}
	for _, path := range c.GoneFiles {
		delete(base.Files, path)
	}
	maps.Copy(base.Files, c.Files)
	return base
}

// The longest text of a file that a recording has in full. Of a longer one it
// has the start and the SHA-256, which finds the same differences. The text
// itself is in the volumes of the run that differs.
const recordedText = 400

func (o outcome) shortened() outcome {
	files := map[string]file{}
	for path, one := range o.Files {
		if len(one.Content) > recordedText {
			one.Content = fmt.Sprintf("sha256 %x of %s...", sha256.Sum256([]byte(one.Content)), strings.ToValidUTF8(one.Content[:60], "?"))
		}
		files[path] = one
	}
	o.Files = files
	return o
}

// record runs one program through everything. afterFirst, where it is set, gets
// the side after the first run, with what a recording keeps of a state.
func (s *settings) record(ctx context.Context, out io.Writer, start string, choose func(step) program,
	afterFirst func(one *side, done []stepOutcome, library outcome, kept func(outcome) outcome) error) (recording, error) {
	var made recording
	one, err := newSide(ctx, s, "first", start)
	if err != nil {
		return made, err
	}
	library, err := one.outcome(nil)
	if err != nil {
		return made, err
	}
	made.library = library.shortened()
	kept := func(state outcome) outcome { return state.since(library).shortened() }
	run := func(its *side, todo []step) (outcome, error) {
		done, err := its.do(ctx, todo, choose, nil)
		if err != nil {
			return outcome{}, err
		}
		result, err := its.outcome(done)
		return kept(result), err
	}
	if made.First, err = run(one, s.steps); err != nil {
		return made, err
	}
	printUsage(out, made.First.Steps, made.First.Steps, choose, s.steps)
	if afterFirst != nil {
		if err := afterFirst(one, made.First.Steps, made.library, kept); err != nil {
			return made, err
		}
	}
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

// unchangedIn adds the files that the recorded program changed and this one
// didn't, as the library has them, so the two contents are compared.
func (o outcome) unchangedIn(library, want outcome) outcome {
	o.Files = maps.Clone(o.Files)
	for path := range want.Files {
		if one, held := library.Files[path]; held && o.Files[path] == (file{}) {
			o.Files[path] = one
		}
	}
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
	return errors.Join(encoder.Encode(stored{First: made.First, Again: made.Again.from(made.First.later()), Cleanup: made.Cleanup.from(made.First)}), packed.Close(), to.Close())
}

func readRecording(path string) (recording, error) {
	var made recording
	var held stored
	from, err := os.Open(path)
	if err != nil {
		return made, err
	}
	defer from.Close()
	packed, err := gzip.NewReader(from)
	if err != nil {
		return made, err
	}
	if err := json.NewDecoder(packed).Decode(&held); err != nil {
		return made, err
	}
	return recording{First: held.First, Again: held.Again.on(held.First.later()), Cleanup: held.Cleanup.on(held.First.copied())}, nil
}

// check compares a program with the recording.
func (s *settings) check(ctx context.Context, out io.Writer, start string, choose func(step) program) (bool, error) {
	want, err := readRecording(s.recording)
	if err != nil {
		return false, err
	}
	allow, err := s.allowedFor(s.steps, choose)
	if err != nil {
		return false, err
	}
	same := true
	var plant func(*side, []stepOutcome, outcome, func(outcome) outcome) error
	if s.plant {
		plant = func(one *side, done []stepOutcome, library outcome, kept func(outcome) outcome) (err error) {
			same, err = one.plantOn(ctx, out, done, func(state outcome) []difference {
				return allow.in("").rest(compare(want.First, kept(state).unchangedIn(library, want.First)))
			})
			return err
		}
	}
	got, err := s.record(ctx, out, start, choose, plant)
	if err != nil {
		return false, err
	}
	for _, part := range []struct {
		name      string
		in        string
		want, got outcome
	}{{"first run", "", want.First, got.First}, {"second run", "candidate after candidate", want.Again, got.Again}, {"cleanup", "cleanup", want.Cleanup, got.Cleanup}} {
		allow := allow.in(part.in)
		all := compare(part.want, part.got.unchangedIn(got.library, part.want))
		found := allow.rest(all)
		fmt.Fprintf(out, "%s: %d differences (%d rows, %d files)%s\n", part.name, len(found), rowCount(part.want), len(part.want.Files), besides(all, found))
		report(out, found, s.examples)
		same = same && len(found) == 0 && allow.gone(out, all) == 0
	}
	return same, nil
}
