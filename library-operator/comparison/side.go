package main

// side.go is one side of a comparison: a root directory with the volumes, a
// catalog, and the providers and the broker that its programs reach.

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync/atomic"
	"time"
)

type side struct {
	*sandbox
	name      string
	settings  *settings
	providers *providers
	broker    *broker
	agent     *agent
	began     time.Time
}

// Each side has a loopback address of its own, so two sides, and two
// comparisons on one machine, don't meet.
var sidesMade atomic.Int32

func loopback() string {
	pid := os.Getpid()
	return fmt.Sprintf("127.%d.%d.%d", 1+pid/250%250, 1+pid%250, sidesMade.Add(1))
}

// newSide copies the state at from, and starts what its programs need.
func newSide(ctx context.Context, set *settings, name, from string) (*side, error) {
	dir := filepath.Join(set.run, strings.ReplaceAll(name, " ", "-"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	// cp keeps the owners, the modes, and the times.
	if out, err := exec.Command("cp", "-a", "--reflink=auto", from+"/.", dir).CombinedOutput(); err != nil {
		return nil, fmt.Errorf("copying %s: %w: %s", from, err, out)
	}
	s := &side{name: name, settings: set}
	address := loopback()
	s.providers = newProviders(set.world, filepath.Join(set.component, "testdata"))
	err := s.providers.serve(address + ":443")
	if err != nil {
		return nil, err
	}
	if s.broker, err = startBroker(address+":1883", retainedMessages); err != nil {
		return nil, err
	}
	if s.sandbox, err = newSandbox(dir, resolver(address+":443"), s.providers.authority); err != nil {
		return nil, err
	}
	s.agent, err = startAgent(ctx, s.catalogDirectory(), filepath.Join(set.component, "schema", "catalog.sql"))
	if err != nil {
		return nil, err
	}
	// The time when a file changed is when it arrived, in whole seconds, and
	// the lists of work are in that order. So all files of the copy change in
	// one second.
	if err := s.arriveTogether(nextSecond()); err != nil {
		return nil, err
	}
	// A program can keep the time of a file in whole seconds. The run begins
	// with a second, so such a time also says whether the file is older.
	s.began = nextSecond()
	return s, nil
}

// nextSecond waits for the next whole second. The clock that the kernel gives
// the files is up to one tick late, which is 10 ms at most.
func nextSecond() time.Time {
	next := time.Now().Truncate(time.Second).Add(time.Second)
	time.Sleep(time.Until(next.Add(10 * time.Millisecond)))
	return next
}

// arriveTogether gives each file its own mode again, which the kernel counts
// as a change. It tries again when it did not end in the second that began.
func (s *side) arriveTogether(second time.Time) error {
	var files []string
	modes := map[string]fs.FileMode{}
	err := filepath.WalkDir(s.claim("media"), func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		info, err := entry.Info()
		files, modes[path] = append(files, path), info.Mode()
		return err
	})
	for range 10 {
		if err != nil {
			return err
		}
		for _, path := range files {
			if err := os.Chmod(path, modes[path]); err != nil {
				return err
			}
		}
		if time.Since(second) < time.Second {
			return nil
		}
		second = nextSecond()
	}
	return fmt.Errorf("the %d files of %s can't change in one second", len(files), s.name)
}

// What the operator has on the bus before a run.
var retainedMessages = map[string]string{}

func (s *side) close() error {
	_ = s.providers.server.Close()
	_ = s.broker.listener.Close()
	return s.agent.close()
}

// save copies the state of the side, for a later run to start from.
func (s *side) save(to string) error {
	if err := s.agent.close(); err != nil {
		return err
	}
	staged := to + ".partial"
	if err := os.MkdirAll(staged, 0o755); err != nil {
		return err
	}
	for _, path := range statePaths {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(staged, path)), 0o755); err != nil {
			return err
		}
		if out, err := exec.Command("cp", "-a", "--reflink=auto", filepath.Join(s.dir, path), filepath.Join(staged, path)).CombinedOutput(); err != nil {
			return fmt.Errorf("saving %s: %w: %s", path, err, out)
		}
	}
	if err := os.Rename(staged, to); err != nil {
		return err
	}
	var err error
	s.agent, err = startAgent(context.Background(), s.catalogDirectory(), filepath.Join(s.settings.component, "schema", "catalog.sql"))
	return err
}

// What a state is, in the directory of a side.
var statePaths = []string{"claims", "root/phases", "root/var"}

// do runs the steps with the program that choose gives for each. A step that
// ends badly does not stop the others, because the comparison is about how it
// ends.
func (s *side) do(ctx context.Context, todo []step, choose func(step) program, before func(step) error) ([]stepOutcome, error) {
	var done []stepOutcome
	for _, one := range todo {
		if before != nil {
			if err := before(one); err != nil {
				return done, err
			}
		}
		if one.First {
			if err := s.emptyJobVolumes(); err != nil {
				return done, err
			}
		}
		result, err := s.step(ctx, one, choose(one))
		if err != nil {
			return done, fmt.Errorf("%s of %s: %w", one.name(), s.name, err)
		}
		if result.Code != 0 {
			// Kubernetes would start the container again. Here it stays as it is,
			// and the containers that wait for it have to go on all the same.
			if err := s.endPhase(one.Name); err != nil {
				return done, err
			}
		}
		// The walk reads many folders at once and writes the rows as it gets
		// them, so the phases after it take the titles in another order in each
		// run. The order counts where one container starts from a saved state.
		// A trailer phase asks for several titles at once, so it has no order.
		if len(todo) > 1 || one.Name == "trailer" || one.Name == "trailer-files" {
			slices.Sort(result.Requests)
			slices.Sort(result.Tools)
		}
		done = append(done, result)
	}
	return done, nil
}

// endPhase writes the mark that the containers after a phase wait for.
func (s *side) endPhase(phase string) error {
	return os.WriteFile(filepath.Join(s.at("/phases"), phase+".done"), nil, 0o644)
}

// emptyJobVolumes gives a Job new volumes of the kind that lives as long as
// its pod.
func (s *side) emptyJobVolumes() error {
	for _, path := range []string{"/phases", "/var/cache/titles-place"} {
		if err := os.RemoveAll(s.at(path)); err != nil {
			return err
		}
		if err := os.MkdirAll(s.at(path), 0o777); err != nil {
			return err
		}
	}
	return nil
}

func (s *side) step(ctx context.Context, one step, p program) (stepOutcome, error) {
	s.providers.begin(one.name())
	s.providers.take()
	s.broker.take()
	if err := os.WriteFile(s.toolCalls(), nil, 0o666); err != nil {
		return stepOutcome{}, err
	}
	var finished func(context.Context)
	if one.mode() == "report" {
		finished = s.reported
	}
	before := s.failures()
	limited, stop := context.WithTimeout(ctx, s.settings.limit)
	defer stop()
	used, err := s.run(limited, one.container, p, s.settings.speedOf(one), finished)
	log := filepath.Join(s.dir, strings.ReplaceAll(one.name(), "/", "-")+".log")
	if writing := os.WriteFile(log, []byte(used.Output), 0o644); writing != nil {
		return stepOutcome{}, writing
	}
	if err != nil {
		return stepOutcome{}, fmt.Errorf("%w; its log is %s", err, log)
	}
	result := stepOutcome{Name: one.name(), Code: used.Code, used: used}
	for phase, failure := range s.failures() {
		if _, held := before[phase]; !held {
			result.Failure = failure
		}
	}
	asked := s.providers.take()
	for at := range asked {
		if body, isJSON := jsonByValue([]byte(asked[at].Body), s.began); isJSON {
			asked[at].Body = body
		}
	}
	result.Requests = inOrder(asked)
	result.Messages = messagesOf(one.mode(), s.broker.take(), s.began)
	calls, err := os.ReadFile(s.toolCalls())
	if err != nil {
		return stepOutcome{}, err
	}
	for line := range bytes.Lines(calls) {
		result.Tools = append(result.Tools, callText(line))
	}
	return result, nil
}

// A program can add a number to the name of a temporary file, so that two
// writers never have the same one. The file is gone when the program ends.
var temporaryName = regexp.MustCompile(`\.liken-tmp-[^"/.]*`)

// callText is the call of a tool, as a list of its arguments.
func callText(line []byte) string {
	return string(temporaryName.ReplaceAll(bytes.TrimSpace(line), []byte(".liken-tmp-NAME")))
}

// failures reads the marks of the phases that failed.
func (s *side) failures() map[string]string {
	held := map[string]string{}
	marks, _ := filepath.Glob(filepath.Join(s.at("/phases"), "*.failed"))
	for _, path := range marks {
		text, _ := os.ReadFile(path)
		held[filepath.Base(path)] = string(text)
	}
	return held
}

// inOrder writes the requests to one provider after another, each in the order
// that they came. A program can ask two providers at the same time, and then
// which of them hears it first says nothing. The datasets of IMDb are files
// that a program can fetch together, so they are in the order of their names.
func inOrder(asked []request) []string {
	slices.SortStableFunc(asked, func(one, other request) int {
		if order := strings.Compare(one.Host, other.Host); order != 0 || one.Host != "datasets.imdbws.com" {
			return order
		}
		return strings.Compare(one.Path, other.Path)
	})
	var lines []string
	for _, r := range asked {
		lines = append(lines, r.String())
	}
	return lines
}

// reported returns when the reporter has said all it has to say about a
// catalog that does not change. In a large library it has the real clock, and
// then its messages come up to 10 seconds apart.
func (s *side) reported(ctx context.Context) {
	enough := time.Second
	if s.settings.size == "large" {
		enough = 20 * time.Second
	}
	for ctx.Err() == nil {
		if count, last := s.broker.quiet(); count > 1 && time.Since(last) > enough {
			return
		}
		select {
		case <-ctx.Done():
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// messagesOf writes the messages of a container. The reporter sends a topic
// again when it reads the catalog again, so for it the last message of each
// topic counts, and each field of it is a line, because one message has the
// counts of a whole library.
func messagesOf(mode string, sent []message, began time.Time) []string {
	var lines []string
	last := map[string][]string{}
	for _, m := range sent {
		value, isJSON := jsonValue([]byte(m.Payload))
		retained := fmt.Sprintf("retained=%v", m.Retained)
		switch {
		case !isJSON:
			lines = append(lines, m.Topic+" "+retained+" "+m.Payload)
			last[m.Topic] = lines[len(lines)-1:]
		case mode == "report":
			last[m.Topic] = fieldsOf(nil, m.Topic+"#", retained, value, began)
		default:
			lines = append(lines, m.Topic+" "+retained+" "+plainText(value, began))
		}
	}
	if mode != "report" {
		return lines
	}
	lines = slices.Concat(slices.Collect(maps.Values(last))...)
	sort.Strings(lines)
	return lines
}

// fieldsOf adds a line for each value of a document that is no object, and
// for each object of a list.
func fieldsOf(lines []string, path, retained string, value any, began time.Time) []string {
	if list, isList := value.([]any); isList && len(list) > 0 {
		if _, ofObjects := list[0].(map[string]any); ofObjects {
			for _, one := range list {
				lines = append(lines, path+" "+retained+" "+plainText(one, began))
			}
			return lines
		}
	}
	held, isObject := value.(map[string]any)
	if !isObject || len(held) == 0 {
		return append(lines, path+" "+retained+" "+plainText(value, began))
	}
	for name, one := range held {
		lines = fieldsOf(lines, path+"."+name, retained, one, began)
	}
	return lines
}

// outcome reads the state that the side is in.
func (s *side) outcome(steps []stepOutcome) (outcome, error) { return s.outcomeWith(s.agent.db, steps) }

func (s *side) outcomeWith(catalog reader, steps []stepOutcome) (outcome, error) {
	result := outcome{Steps: steps, Files: map[string]file{}}
	var err error
	if result.Tables, err = readTables(catalog, s.began); err != nil {
		return result, err
	}
	names := namesOf(result.Tables)
	for at := range steps {
		steps[at].Named = linesWith(names, steps[at].used.Output)
	}
	for _, claim := range []string{"media", "art"} {
		if err := readFiles(result.Files, claim, s.claim(claim), s.began); err != nil {
			return result, err
		}
	}
	// The cache of the datasets, and not the files that only live as long as
	// a pod.
	return result, readFiles(result.Files, "cache", s.at("/var/cache/liken"), s.began)
}
