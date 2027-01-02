package main

// plant.go proves that the comparison finds what it has to find. It runs the
// same program on both sides, which gives no difference. Then it makes one
// fault at a time on the candidate's side, and each must be found as the kind
// of difference that it is. With a recording, the faults are found against the
// recording, so it can't lose what the comparison has to find.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// fault is one thing that a wrong program could do. do makes it in the state
// of the side or in the record of its containers, and returns what takes a
// change of a file back. A change of the catalog ends with its transaction.
type fault struct {
	name string
	kind string // the kind of difference that must be found
	do   func(plot) (undo func(), err error)
}

type plot struct {
	db    *sql.Tx
	media string
	steps []stepOutcome // of this fault only
}

// The end of the name of a file that a writer did not rename.
const leftBehind = ".liken-tmp-x"

func statement(text string) func(plot) (func(), error) {
	return func(p plot) (func(), error) {
		result, err := p.db.Exec(text)
		if err != nil {
			return nil, err
		}
		if count, _ := result.RowsAffected(); count != 1 {
			return nil, fmt.Errorf("the statement changed %d rows, want 1: %s", count, text)
		}
		return func() {}, nil
	}
}

// onFile changes the first file of the films with a suffix, and keeps its
// time unless the fault is about the time.
func onFile(suffix string, change func(path string) error) func(plot) (func(), error) {
	return func(p plot) (func(), error) {
		var path string
		_ = filepath.WalkDir(filepath.Join(p.media, "films"), func(at string, entry os.DirEntry, err error) error {
			if path == "" && err == nil && !entry.IsDir() && strings.HasSuffix(at, suffix) {
				path = at
			}
			return nil
		})
		if path == "" {
			return nil, fmt.Errorf("no file ends with %s", suffix)
		}
		info, err := os.Stat(path)
		if err != nil {
			return nil, err
		}
		folder, err := os.Stat(filepath.Dir(path))
		if err != nil {
			return nil, err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		user, group := ownerOf(info)
		undo := func() {
			_ = os.RemoveAll(path + leftBehind)
			_ = os.WriteFile(path, data, 0o644)
			_ = os.Chown(path, user, group)
			_ = os.Chmod(path, info.Mode())
			_ = os.Chtimes(path, info.ModTime(), info.ModTime())
			_ = os.Chtimes(filepath.Dir(path), folder.ModTime(), folder.ModTime())
		}
		return undo, change(path)
	}
}

func replaced(old, with string) func(string) error {
	return func(path string) error {
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		changed := strings.Replace(string(data), old, with, 1)
		if changed == string(data) {
			return fmt.Errorf("%s does not have %q", path, old)
		}
		if err := os.WriteFile(path, []byte(changed), info.Mode()); err != nil {
			return err
		}
		return os.Chtimes(path, info.ModTime(), info.ModTime())
	}
}

// onStep changes the record of the first container that the fault fits.
func onStep(change func(*stepOutcome) bool) func(plot) (func(), error) {
	return func(p plot) (func(), error) {
		for at := range p.steps {
			if change(&p.steps[at]) {
				return func() {}, nil
			}
		}
		return nil, fmt.Errorf("no container fits")
	}
}

var faults = []fault{
	{"a row is missing", "rows of movies", statement(`DELETE FROM movies WHERE rowid = (SELECT min(rowid) FROM movies)`)},
	{"a row is there that should not be", "rows of sets", statement(`INSERT INTO sets (library, id) VALUES ('media/films', 'set:other')`)},
	{"a title is in another case", "movies.title", statement(`UPDATE movies SET title = lower(title) || 'x' WHERE rowid = (SELECT min(rowid) FROM movies)`)},
	{"a value has another type", "movies.path", statement(`UPDATE movies SET path = CAST(path AS BLOB) WHERE rowid = (SELECT min(rowid) FROM movies)`)},
	{"a value in a JSON column is another one", "movies.body", statement(`UPDATE movies SET body = json_set(body, '$.added', 1) WHERE rowid = (SELECT min(rowid) FROM movies)`)},
	{"the JSON of a row has another form", "form of JSON in movies.body", statement(`UPDATE movies SET body = '{ ' || substr(body, 2) WHERE rowid = (SELECT min(rowid) FROM movies)`)},
	{"a file of the volume is missing", "files", onFile(".nfo", os.Remove)},
	{"a file is left behind", "files", onFile(".nfo", func(path string) error { return os.WriteFile(path+leftBehind, nil, 0o644) })},
	{"one byte of an .nfo file is another one", "bytes of files", onFile("movie.nfo", replaced("title", "titlE"))},
	{"a ledger has another result", "bytes of files", onFile("poster.yaml", replaced("result", "Result"))},
	{"a file has another mode", "modes of files", onFile(".nfo", func(path string) error { return os.Chmod(path, 0o600) })},
	{"a file has another owner", "owners of files", onFile(".nfo", func(path string) error { return os.Chown(path, 1234, 1234) })},
	{"a file is written again with the same bytes", "times of files", onFile(".mkv", func(path string) error { return os.Chtimes(path, time.Now(), time.Now()) })},
	{"a request is missing", "requests", onStep(func(s *stepOutcome) bool {
		if len(s.Requests) < 2 {
			return false
		}
		s.Requests = s.Requests[1:]
		return true
	})},
	{"two requests are in another order", "order of requests", onStep(func(s *stepOutcome) bool {
		if len(s.Requests) < 2 || s.Requests[0] == s.Requests[1] {
			return false
		}
		s.Requests[0], s.Requests[1] = s.Requests[1], s.Requests[0]
		return true
	})},
	{"a request has another header", "requests", onStep(func(s *stepOutcome) bool {
		if len(s.Requests) == 0 || !strings.Contains(s.Requests[0], "Accept") {
			return false
		}
		s.Requests[0] = strings.Replace(s.Requests[0], "Accept", "Accepts", 1)
		return true
	})},
	{"a container ends with another code", "exit codes", onStep(func(s *stepOutcome) bool { s.Code = 1; return true })},
	{"a tool gets another argument", "calls of a tool", onStep(func(s *stepOutcome) bool {
		if len(s.Tools) == 0 {
			return false
		}
		s.Tools[0] += " -y"
		return true
	})},
}

// What a walk can do to a finished catalog that the end of its Job doesn't
// show, because a later container makes it again.
var faultsOfAWalk = []fault{
	{"a walk deletes a mark that close estimates", "rows of marks", statement(`DELETE FROM marks WHERE rowid = (SELECT min(rowid) FROM marks WHERE ordinal < 0)`)},
}

func (s *settings) plantFaults(ctx context.Context, out io.Writer, start string) (bool, error) {
	todo := slices.DeleteFunc(slices.Clone(s.steps), func(one step) bool {
		return !slices.Contains([]string{"films/scan", "films/probe", "films/identity"}, one.name())
	})
	reference, _, err := s.programs()
	if err != nil {
		return false, err
	}
	right, err := newSide(ctx, s, "planted", start)
	if err != nil {
		return false, err
	}
	done, err := right.do(ctx, todo, reference, nil)
	if err != nil {
		return false, err
	}
	want, err := right.outcome(done)
	if err != nil {
		return false, err
	}
	found, err := right.plantOn(ctx, out, faults, done, func(seen outcome) []difference { return compare(want, seen) })
	return found, errors.Join(err, right.close())
}

// plantOn makes each fault in the state of a side and takes it back. find is
// the comparison that has to find it.
func (s *side) plantOn(ctx context.Context, out io.Writer, faults []fault, done []stepOutcome, find func(outcome) []difference) (bool, error) {
	writer, err := sql.Open("sqlite", "file:"+filepath.Join(s.catalogDirectory(), "database.sqlite")+"?_pragma=busy_timeout(30000)")
	if err != nil {
		return false, err
	}
	defer writer.Close()
	// With no fault there is no difference, also after every fault is undone.
	all := slices.Concat(faults, []fault{{"nothing", "", func(plot) (func(), error) { return func() {}, nil }}})
	same := true
	for _, one := range all {
		got, err := s.withFault(ctx, writer, one, done)
		if err != nil {
			return false, fmt.Errorf("%s: %w", one.name, err)
		}
		found := find(got)
		held := slices.ContainsFunc(found, func(d difference) bool {
			// A recording says "removed" of a file that is gone, and leaves out a
			// file that the right program didn't change. So the kind can be another
			// one for a file.
			return d.Kind == one.kind || s.settings.recording != "" && strings.HasSuffix(one.kind, "files") && strings.HasSuffix(d.Kind, "files")
		})
		if one.kind == "" {
			held = len(found) == 0
		}
		fmt.Fprintf(out, "%-50s %s\n", one.name, map[bool]string{true: fmt.Sprintf("found, with %d differences", len(found)), false: "NOT FOUND"}[held])
		if !held {
			same = false
			report(out, found, s.settings.examples)
		}
	}
	return same, nil
}

func (s *side) withFault(ctx context.Context, writer *sql.DB, one fault, done []stepOutcome) (outcome, error) {
	change, err := writer.BeginTx(ctx, nil)
	if err != nil {
		return outcome{}, err
	}
	defer func() { _ = change.Rollback() }()
	steps := make([]stepOutcome, len(done))
	for at, held := range done {
		held.Requests, held.Tools, held.Messages = slices.Clone(held.Requests), slices.Clone(held.Tools), slices.Clone(held.Messages)
		steps[at] = held
	}
	undo, err := one.do(plot{db: change, media: s.claim("media"), steps: steps})
	if undo != nil {
		defer undo()
	}
	if err != nil {
		return outcome{}, err
	}
	return s.outcomeWith(change, steps)
}
