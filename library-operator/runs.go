package main

// The runs table is the record of what each worker last did to a library, and
// the row a Job hands off on. Every worker writes one runs row per library as
// its last catalog write, and then waits until it is safe on other machines.

import (
	"time"
)

// The workers that write a runs row today. The word is the row's
// second key column, so one library holds one row per worker.
//
// A folder scan is its own worker, because it reads one folder
// and its counts do not describe the whole volume, so its row must
// never overwrite the full walk's row.
const (
	workerScan    = "scan"
	workerRescan  = "rescan"
	workerCleanup = "cleanup"
)

// The worker name the close container of a library Job writes its runs row
// under, and the worker every phase counts its tallies under. One row per
// Library, whatever the Job's mode, so the operator reads one entry to know
// whether a Job is in flight after its walk.
const workerEnrich = "enrich"

// One worker's last run of one library, as the runs table holds it
// and as the reporter publishes it. Finished is zero while the run is
// in progress. Unidentified and Removed are the scan worker's counts,
// and zero for every other worker.
type libraryRun struct {
	Worker       string    `json:"worker"`
	Job          string    `json:"job"`
	Started      time.Time `json:"started"`
	Finished     time.Time `json:"finished,omitempty"`
	Unidentified int       `json:"unidentified,omitempty"`
	Removed      int       `json:"removed,omitempty"`
	// Failure is why that run failed, and empty for a run that finished
	// its work. status.phase reads Failed while the scan run carries one.
	Failure string `json:"failure,omitempty"`
}

// One run as status.runs reports it.
type libraryStatusRun struct {
	Worker       string    `json:"worker"`
	Job          string    `json:"job"`
	Started      time.Time `json:"started"`
	Finished     time.Time `json:"finished,omitempty"`
	Unidentified int       `json:"unidentified,omitempty"`
	Removed      int       `json:"removed,omitempty"`
	Failure      string    `json:"failure,omitempty"`
}

// statusRuns is the reported runs in the shape status.runs holds.
func statusRuns(runs []libraryRun) []libraryStatusRun {
	var reported []libraryStatusRun
	for _, run := range runs {
		reported = append(reported, libraryStatusRun{
			Worker: run.Worker, Job: run.Job, Started: run.Started, Finished: run.Finished,
			Unidentified: run.Unidentified, Removed: run.Removed, Failure: run.Failure,
		})
	}
	return reported
}

// An open run row whose Job is absent from the pass's Job list is a run whose
// pod died before it wrote its finish. Only a pod of a Job that exists writes
// a row, so a row that names a missing Job is always dead. Without this rule,
// one node reboot mid-run left a library in phase Enriching for ever, with
// every condition True and no Job ever scheduled again.
func runAbandoned(run libraryRun, jobs []Job, namespace, library string) bool {
	if !run.Finished.IsZero() {
		return false
	}
	for index := range jobs {
		job := &jobs[index]
		if job.Metadata.Namespace != namespace || job.Metadata.Labels[libraryLabelKey] != library {
			continue
		}
		if job.Metadata.Name == run.Job {
			return false
		}
	}
	return true
}

// runOf reads one worker's run out of a library's runs.
func runOf(runs []libraryRun, worker string) (libraryRun, bool) {
	for _, run := range runs {
		if run.Worker == worker {
			return run, true
		}
	}
	return libraryRun{}, false
}
