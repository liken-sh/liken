package main

// catalogjobs.go is what the Jobs that use the catalog wait for, and which of
// the Jobs a pass read count for the Database that the Catalog has now.

// reportOf is the newest report of the Database that the Catalog has. A report
// of another one says nothing of its rows.
func (o *operator) reportOf(namespace, name string) *libraryReport {
	report := o.reports.latestFor(namespace, name)
	if databases, held := o.databases[namespace]; held && report != nil && report.Database != databases.catalog.name {
		return nil
	}
	return report
}

// walkedBefore says whether the Database has the rows of a walk: a full walk
// ended well and a hand-off ended after it, because a hand-off says that the
// rows of the walk are safe on other machines. Without both, a Job on another
// machine can lack them, and a walk that compares the volume with that copy
// posts every video as added.
func walkedBefore(runs []libraryRun) bool {
	walk, walked := runOf(runs, workerScan)
	closed, handedOff := runOf(runs, workerEnrich)
	return walked && handedOff && !walk.Finished.IsZero() && walk.Failure == "" && !closed.Finished.Before(walk.Finished)
}

// jobsOn leaves out the ended Jobs of another Database, or of an earlier
// release, because their walks say nothing of the rows of this one. An
// unfinished Job stays: two Jobs would write the ledgers of one volume. The
// worker of a heavy fact uses no catalog, and it stays too.
func jobsOn(database string, jobs []Job) []Job {
	var held []Job
	for _, job := range jobs {
		if job.Metadata.Annotations[catalogDatabaseAnnotation] == database || !job.finished() ||
			isFactWorker(job.Metadata.Labels[workerLabelKey]) {
			held = append(held, job)
		}
	}
	return held
}

// waitsForWalk says whether a Job that only fills gaps waits for the next walk.
// After a walk that failed, titles can lack the attempts that their ledgers
// have, and the Job would ask the providers for them again.
func (plan libraryJob) waitsForWalk() bool { return plan.mode == jobModeGaps && !plan.walked }
