package main

// reportercopy.go is how the reporter of a Database keeps out of a report the
// gaps that only its own copy has.
//
// A finished run says that the rows of its Job are safe on other machines. They
// can arrive here after the run does, because another machine can bring each. A
// report in between would name facts as missing that are not, and the operator
// would start a Job for them.

import (
	"context"
	"time"
)

// endedRun is one finished run of one library.
type endedRun struct {
	library, worker, job string
	finished             time.Time
}

// awaitCopy waits until the copy has the edits of the other machines, and keeps
// the runs that had finished before that. The bound is the one of copyReached,
// for the same reason.
func (r *reporter) awaitCopy(ctx context.Context) {
	runs, err := r.catalog.Runs(ctx)
	if err != nil && ctx.Err() == nil {
		r.logf("could not read which runs have finished: %v", err)
	}
	if _, err := awaitEditsOfOthers(ctx, r.catalog, reportSyncBound); err != nil && ctx.Err() == nil {
		r.logf("reporting from a copy that can lack rows: %v", err)
	}
	complete := map[endedRun]bool{}
	for library, held := range runs {
		for _, run := range held {
			complete[endedRunOf(library, run)] = true
		}
	}
	r.mutex.Lock()
	defer r.mutex.Unlock()
	r.complete = complete
}

func endedRunOf(library string, run libraryRun) endedRun {
	return endedRun{library: library, worker: run.Worker, job: run.Job, finished: run.Finished}
}

// lacksRowsOf says whether a run finished since the copy last caught up.
func (r *reporter) lacksRowsOf(library string, runs []libraryRun) bool {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	for _, run := range runs {
		if !run.Finished.IsZero() && !r.complete[endedRunOf(library, run)] {
			return true
		}
	}
	return false
}

// completeReport builds the report of one library. In a Database it builds the
// report again after the copy caught up, when the first one names a run that
// finished since.
func (r *reporter) completeReport(ctx context.Context, library string) (libraryReport, error) {
	for {
		read, cancel := context.WithTimeout(ctx, reportReadTimeout)
		report, err := r.buildReport(read, library)
		cancel()
		if err != nil || !r.inDatabase || !r.lacksRowsOf(library, report.Runs) {
			return report, err
		}
		r.awaitCopy(ctx)
		if ctx.Err() != nil {
			return libraryReport{}, ctx.Err()
		}
	}
}
