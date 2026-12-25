package main

// databasetrial.go is the trial of the catalog in a Database of
// sqlite-operator. An annotation on the Catalog starts it, and the Catalog's
// Jobs and screens then use the Database. A second reporter reports it. The
// Corrosion catalog and its own reporter go on as before, so a person ends the
// trial when they remove the annotation, and nothing is lost but the rows that
// only the Database has.
//
// The two reporters publish on topics of their own. One base for both would
// mix their reports, and the operator would start Jobs for one catalog by the
// runs of the other.
//
// This file, databasetrialpods.go, databasetrialmedia.go, and the calls to them
// go when the catalog has moved (plan 122).

import (
	"strings"
	"sync"
	"time"
)

// databaseTrialAnnotation on a Catalog has the name of a Database in its
// namespace. The Database has the tables of corrosion/schema/catalog.sql.
const databaseTrialAnnotation = "library.liken.sh/catalog-database-trial"

// trialDatabase is empty for a Catalog without a trial, and for no Catalog.
func (c *NamespaceCatalog) trialDatabase() string {
	if c == nil {
		return ""
	}
	return c.Metadata.Annotations[databaseTrialAnnotation]
}

// trialDesk is what the reporters of one Database say.
type trialDesk struct {
	database string
	// The topics of the trial begin with this. The name of the Database is in
	// it, because the broker keeps the reports of an earlier trial.
	base      string
	reports   *reports
	reporters *reporters
}

type databaseTrials struct {
	base string
	wake chan<- struct{}

	// The desks by the name of the Database. The bus handler reads them on a
	// goroutine of its own. A desk stays until the operator restarts.
	mutex sync.Mutex
	desks map[string]*trialDesk

	// The desk of each namespace that has a trial, as of the pass in flight.
	// Only the pass uses it.
	now map[string]*trialDesk
	// The namespaces of them whose Jobs must not write to the media
	// (databasetrialmedia.go).
	mediaReadOnly map[string]bool
}

func newDatabaseTrials(topicBase string, wake chan<- struct{}) *databaseTrials {
	return &databaseTrials{base: topicBase + "-database-trial/", wake: wake, desks: map[string]*trialDesk{}}
}

// followDatabaseTrials reads which namespaces have a trial in this pass, and
// subscribes to the reports of each.
func (o *operator) followDatabaseTrials(catalogs map[string][]*NamespaceCatalog) {
	o.trials.now = map[string]*trialDesk{}
	o.trials.mediaReadOnly = map[string]bool{}
	for namespace, held := range catalogs {
		catalog := singleCatalog(held).catalog
		database := catalog.trialDatabase()
		if database == "" {
			continue
		}
		desk, made := o.trials.deskFor(database)
		if made {
			o.bus.Subscribe(libraryStatusFilter(desk.base))
			o.bus.Subscribe(catalogAvailabilityFilter(desk.base))
		}
		o.trials.now[namespace] = desk
		o.trials.mediaReadOnly[namespace] = catalog.trialReadsMediaOnly()
	}
}

func (t *databaseTrials) deskFor(database string) (desk *trialDesk, made bool) {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	if desk, held := t.desks[database]; held {
		return desk, false
	}
	desk = &trialDesk{database: database, base: t.base + database,
		reports: newReports(t.wake), reporters: newReporters(t.wake)}
	t.desks[database] = desk
	return desk, true
}

// deskOfTopic is nil for a topic of no trial.
func (t *databaseTrials) deskOfTopic(topic string) *trialDesk {
	if !strings.HasPrefix(topic, t.base) {
		return nil
	}
	t.mutex.Lock()
	defer t.mutex.Unlock()
	for _, desk := range t.desks {
		if strings.HasPrefix(topic, desk.base+"/") {
			return desk
		}
	}
	return nil
}

// trialIn is nil for a namespace without a trial.
func (o *operator) trialIn(namespace string) *trialDesk { return o.trials.now[namespace] }

// name is the Database, and is empty without a trial.
func (d *trialDesk) name() string {
	if d == nil {
		return ""
	}
	return d.database
}

// reportOf is the newest report of the catalog that the Jobs of the namespace
// use.
func (o *operator) reportOf(namespace, name string) *libraryReport {
	if desk := o.trialIn(namespace); desk != nil {
		return desk.reports.latestFor(namespace, name)
	}
	return o.reports.latestFor(namespace, name)
}

func (o *operator) reporterOnline(namespace string) bool {
	if desk := o.trialIn(namespace); desk != nil {
		return desk.reporters.onlineFor(namespace)
	}
	return o.reporters.onlineFor(namespace)
}

// foldTrialMessage says whether the topic is one of a trial.
func (o *operator) foldTrialMessage(topic string, payload []byte) bool {
	desk := o.trials.deskOfTopic(topic)
	if desk == nil {
		return false
	}
	if len(payload) == 0 {
		return true
	}
	if namespace, ok := parseCatalogAvailabilityTopic(desk.base, topic); ok {
		desk.reporters.mark(namespace, string(payload) == availabilityOnline)
		return true
	}
	if namespace, name, kind, ok := parseLibraryTopic(desk.base, topic); ok && kind == libraryStatusKind {
		o.foldReport(desk.reports, topic, namespace, name, payload)
	}
	return true
}

// trialSyncActor stands in a Job's syncTarget for a write that no run of a
// Database names. What matters is that it is not empty: an empty target means
// the first walk of a library, which posts no webhook and removes no file.
const trialSyncActor = "database"

// trialSync is the target of a Job on a Database. The library has been walked
// when a full walk ended well and a hand-off ended after it, because a
// hand-off says that the rows of the walk are safe on other machines. Without
// both, a Job on another machine can lack them, and a walk that compares the
// volume with that copy posts every video as added.
func trialSync(runs []libraryRun) syncTarget {
	walk, walked := runOf(runs, workerScan)
	closed, handedOff := runOf(runs, workerEnrich)
	if !walked || !handedOff || walk.Finished.IsZero() || walk.Failure != "" || closed.Finished.Before(walk.Finished) {
		return syncTarget{}
	}
	return syncTarget{actor: trialSyncActor}
}

// catalogDatabaseAnnotation has the name of the Database that a Job or a pod of
// a trial uses.
const catalogDatabaseAnnotation = "library.liken.sh/catalog-database"

// jobsOn leaves out the ended Jobs of the other catalog, because a walk of the
// one says nothing of the rows of the other. An unfinished Job stays: the Jobs
// of both catalogs write the ledgers of one volume, so only one of them runs at
// a time. The worker of a heavy fact uses no catalog, and it stays too.
func (d *trialDesk) jobsOn(jobs []Job) []Job {
	var held []Job
	for _, job := range jobs {
		if job.Metadata.Annotations[catalogDatabaseAnnotation] == d.name() || !job.finished() ||
			isFactWorker(job.Metadata.Labels[workerLabelKey]) {
			held = append(held, job)
		}
	}
	return held
}

// trialHoldsJobs says whether the Jobs that use the catalog wait: a trial
// starts none before the Database's reporter has said something of the library.
func (o *operator) trialHoldsJobs(namespace string, report *libraryReport) bool {
	return o.trialIn(namespace) != nil && report == nil
}

// trialHoldsGaps says whether a Job that only fills gaps waits for the next
// walk. After a walk that failed, titles can lack the attempts that their
// ledgers have, and the Job would ask the providers for them again.
func (o *operator) trialHoldsGaps(namespace string, plan libraryJob) bool {
	return o.trialIn(namespace) != nil && plan.mode == jobModeGaps && plan.sync.actor == ""
}

// trialHandoffTimeout is how long a Job waits until its rows are safe on
// another machine. The first walk of a library makes all of its rows at once,
// and the agent sends them more slowly than the walk writes them.
const trialHandoffTimeout = 30 * time.Minute
