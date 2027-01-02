package main

// jobs.go reads the containers that the operator builds for each Job
// (testdata/jobs.json), so a comparison gives a program the command, the
// environment, and the volumes that it gets in a cluster.

import (
	"embed"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

type container struct {
	Name    string
	Image   string
	Command []string
	Env     map[string]string
	Mounts  []struct {
		Name, Path string
		ReadOnly   bool
	}
	Memory string
}

func (c container) mode() string { return c.Command[1] }

//go:embed testdata/jobs.json
var recordedJobs embed.FS

// The order of a complete run. Each Job starts when the one before it has
// ended, and its containers run one after another in the order of the list,
// so the two programs write in one order. A cluster runs them together.
var jobOrder = []string{"films", "shows", "franchises", "titles-place-films", "titles-place-shows", "report"}

// The Jobs that delete a library from the catalog, which run last.
var cleanupOrder = []string{"cleanup-films", "cleanup-shows", "cleanup-franchises"}

func readJobs() (map[string][]container, error) {
	data, err := recordedJobs.ReadFile("testdata/jobs.json")
	if err != nil {
		return nil, err
	}
	jobs := map[string][]container{}
	return jobs, json.Unmarshal(data, &jobs)
}

// step is one container of one Job.
type step struct {
	Job string
	container
	First bool // the first container of its Job, which gets empty volumes for the Job
}

func (s step) name() string { return s.Job + "/" + s.Name }

// steps returns the containers of the Jobs in their order.
func steps(jobs map[string][]container, names []string) ([]step, error) {
	var found []step
	for _, name := range names {
		held, known := jobs[name]
		if !known {
			return nil, fmt.Errorf("no Job %q: give one of %s", name, strings.Join(slices.Concat(jobOrder, cleanupOrder), ", "))
		}
		for at, c := range held {
			found = append(found, step{Job: name, container: c, First: at == 0})
		}
	}
	return found, nil
}

// parts are the names that say which program runs a container: the mode, and
// for a phase each of its facts.
func (c container) parts() []string {
	if c.mode() != "facts" {
		return []string{c.mode()}
	}
	return strings.Split(c.Env["LIBRARY_FACTS"], ",")
}
