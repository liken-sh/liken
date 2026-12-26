package main

// The reporter is the one process in the namespace that reads the catalog and
// publishes what it holds: one retained report per library, rebuilt
// whenever the runs table changes, while any table keeps
// changing, and when the operator publishes new refresh times for a
// library. It holds no Kubernetes credentials, it answers on no
// port, and it never exits on its own, because the operator reads a
// Library's whole status off this process.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

// The argument that selects this role, the way scanMode selects the
// scanner. The operator writes it over the image's entrypoint.
const reportMode = "report"

// reportReadTimeout bounds one read of the catalog, so a stuck disk
// cannot hold the reporter in a query forever.
const reportReadTimeout = 30 * time.Second

// The wait before the reporter opens the run stream again after it
// ends. It doubles up to the ceiling, so a stream that fails does not
// become a tight loop.
const (
	reportMinBackoff = time.Second
	reportMaxBackoff = 30 * time.Second
)

// How long the reporter waits for its copy to have the edits of the other
// machines before it reports what the copy holds. It is shorter than the time a
// Job gives its own copy, because a report that is late leaves the Library's
// status out of date, and a report that is short is corrected by the next one.
const reportSyncBound = 10 * time.Minute

// databaseNameVariable names the Database that the reporter's catalog is, which
// every report carries, so the operator knows what the report is of.
const databaseNameVariable = "LIBRARY_CATALOG_DATABASE_NAME"

// How long the reporter holds the bus open after it publishes the
// closing offline, so the writer goroutine sends it before the process
// exits.
const reportFlushGrace = 500 * time.Millisecond

// One reporter: the namespace it serves, the catalog it reads, the bus
// it publishes on, and the report it last published per library.
type reporter struct {
	namespace         string
	topicBase         string
	availabilityTopic string
	// The catalog, and the name of its Database.
	catalog  *Catalog
	database string
	bus      *Bus
	log      io.Writer

	mutex     sync.Mutex
	published map[string]libraryReport
	// The runs whose rows this copy has (reportercopy.go), and nil until the
	// copy has caught up for the first time. The reporter is online after that.
	complete map[endedRun]bool
	// The refresh and retry times of each Library, by library key, as the
	// operator last published them. A Library with no entry counts its gaps
	// with neither.
	refresh map[string]reopenTimes
	// Whether this process has read which libraries its copy has. Before
	// that, a count of the rows says nothing.
	surveyed bool
	// The rows of every table, which the screens compare their own copies
	// with.
	totals *copyTotals
	// The libraries to report without a rest.
	moved movedLibraries
	// The mark that a Library's refresh times changed, which the bus handler
	// raises and the republish loop answers, because the handler runs on the
	// bus reader and must not wait on a catalog read.
	changed chan struct{}
}

// runReport is the report role's whole program: read the environment,
// publish until the kubelet stops the container, and mark the reporter
// offline on the way out.
func runReport() {
	stopped, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	report, err := newReporter(os.Stdout)
	if err != nil {
		fmt.Fprintf(os.Stderr, "library.liken.sh: %v\n", err)
		stop()
		os.Exit(1)
	}
	report.serve(stopped)
}

// newReporter reads the namespace, the bus, and the place of the catalog
// out of the container's environment, the only place a pod with no API
// credential learns them.
func newReporter(log io.Writer) (*reporter, error) {
	namespace := os.Getenv(libraryNamespaceVariable)
	base := os.Getenv(topicBaseVariable)
	if base == "" {
		base = defaultTopicBase
	}
	catalog, err := openContainerCatalog()
	if err != nil {
		return nil, err
	}

	database := os.Getenv(databaseNameVariable)
	fmt.Fprintf(log, "library.liken.sh: reporting the catalog of %s from the Database %s\n", namespace, database)

	report := &reporter{
		namespace:         namespace,
		topicBase:         base,
		availabilityTopic: catalogAvailabilityTopic(base, namespace),
		catalog:           catalog,
		database:          database,
		log:               log,
		published:         map[string]libraryReport{},
	}
	clientID := busClientID(reportMode, namespace, os.Getenv(catalogNameVariable))
	report.bus = newBus(os.Getenv(busAddressVariable), clientID,
		&busWill{Topic: report.availabilityTopic, Payload: []byte(availabilityOffline), Retained: true},
		report.onConnect, report.handleBusMessage)
	return report, nil
}

// Serve holds the bus, the run stream, and one update stream
// per table open until the context ends, then marks this
// reporter offline and returns. The bus runs on a context of its own,
// so the closing publish has a live connection to go out on.
func (r *reporter) serve(stopped context.Context) {
	r.mutex.Lock()
	if r.changed == nil {
		r.changed = make(chan struct{}, 1)
	}
	changed := r.changed
	r.totals = r.newTotals()
	r.mutex.Unlock()
	r.bus.Subscribe(libraryRefreshFilter(r.topicBase, r.namespace))

	running, stopBus := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.bus.Run(running)
	}()

	r.awaitCopy(stopped)
	if stopped.Err() == nil {
		r.bus.Publish(r.availabilityTopic, []byte(availabilityOnline), true)
	}

	// The runs stream carries the values a report needs. The update
	// streams carry only the fact that a row moved, so they mark a
	// change, and the republish reads the catalog. A refresh time that
	// changes on the bus raises the same mark.
	var streams sync.WaitGroup
	for _, table := range catalogTables {
		streams.Add(1)
		go func() {
			defer streams.Done()
			r.followTable(stopped, table, changed)
		}()
	}
	streams.Add(2)
	go func() {
		defer streams.Done()
		r.republishInTurn(stopped, changed)
	}()
	go func() {
		defer streams.Done()
		r.totals.run(stopped)
	}()

	r.follow(stopped)
	streams.Wait()

	r.bus.Publish(r.availabilityTopic, []byte(availabilityOffline), true)
	time.Sleep(reportFlushGrace)
	stopBus()
	<-done
}

// follow publishes every library the catalog holds, then follows the
// runs table until the stream ends, and starts over after a backoff.
// Nothing the catalog answers ends this loop. Only the context does.
func (r *reporter) follow(ctx context.Context) {
	backoff := reportMinBackoff
	for ctx.Err() == nil {
		r.publishEveryLibrary(ctx)

		reached := false
		err := r.catalog.subscribeRuns(ctx, func() { reached = true }, func(library string) {
			r.publishNow(library)
		})
		if err != nil && ctx.Err() == nil {
			r.logf("the run stream ended: %v", err)
		}
		if reached {
			backoff = reportMinBackoff
		}

		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if !reached {
			backoff = min(backoff*2, reportMaxBackoff)
		}
	}
}

// Follows one table's update stream for the life of the context.
func (r *reporter) followTable(ctx context.Context, table string, changed chan<- struct{}) {
	followTableChanges(ctx, r.catalog, table, changed, r.logf)
}

// The mark never blocks and never queues more than one, because
// the republish that answers it reads every library whole.
func markChanged(changed chan<- struct{}) {
	select {
	case changed <- struct{}{}:
	default:
	}
}

// Publishes a report for every library the reporter has already
// published one for, which is every library the catalog held when the
// reporter started and every library a run has named since.
func (r *reporter) publishKnownLibraries(ctx context.Context) {
	r.mutex.Lock()
	libraries := make([]string, 0, len(r.published))
	for library := range r.published {
		libraries = append(libraries, library)
	}
	r.mutex.Unlock()

	libraries = r.withEmptyLibraries(libraries)
	slices.Sort(libraries)
	for _, library := range libraries {
		r.publishLibrary(ctx, library)
	}
}

// publishEveryLibrary publishes one report for every library the
// catalog holds rows for. This is how a reporter that has just started
// fills the broker before the first run lands.
func (r *reporter) publishEveryLibrary(ctx context.Context) {
	read, cancel := context.WithTimeout(ctx, reportReadTimeout)
	defer cancel()

	libraries, err := r.catalog.LibraryKeys(read)
	if err != nil {
		r.logf("could not read the libraries the catalog holds: %v", err)
		return
	}
	for _, library := range r.withEmptyLibraries(libraries) {
		r.publishNow(library)
	}
	r.mutex.Lock()
	r.surveyed = true
	r.mutex.Unlock()
}

// withEmptyLibraries adds the libraries that have no row in the catalog, which
// this process knows from the refresh times that the operator publishes for
// each. The operator starts no Job of a library before a report of it, so an
// empty report starts the first walk.
func (r *reporter) withEmptyLibraries(libraries []string) []string {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	for library := range r.refresh {
		if !slices.Contains(libraries, library) {
			libraries = append(libraries, library)
		}
	}
	return libraries
}

// newTotals is the publisher of this copy's totals.
func (r *reporter) newTotals() *copyTotals {
	return &copyTotals{
		topic:   catalogTotalsTopic(r.topicBase, r.namespace),
		tables:  catalogTables,
		store:   r.catalog,
		whole:   r.reportedEveryLibrary,
		publish: r.bus.PublishWait,
		logf:    r.logf,
		changed: make(chan struct{}, 1),
	}
}

// Whether every library this copy has is reported. A copy with no library says
// nothing, because a count of no rows would make every screen look complete.
func (r *reporter) reportedEveryLibrary() bool {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	return r.surveyed && len(r.published) > 0
}

// publishLibrary builds one library's report from the catalog and
// publishes it retained. A read that fails leaves the retained report
// where it is, so a store that does not answer never reads as an
// empty library.
func (r *reporter) publishLibrary(ctx context.Context, library string) {
	namespace, name, ok := splitLibraryKey(library)
	if !ok || ctx.Err() != nil {
		return
	}
	topic := libraryStatusTopic(r.topicBase, namespace, name)
	report, err := r.completeReport(ctx, library)
	if err != nil {
		r.logf("could not build the report of %s: %v", library, err)
		return
	}
	r.mutex.Lock()
	r.published[library] = report
	r.mutex.Unlock()

	payload, _ := json.Marshal(report)
	r.bus.Publish(topic, payload, true)
}

// buildReport reads one library's counts, runs, and gaps. The scan run is
// what says when the volume was last walked, how many folders the walk
// could not identify, how many rows its prune took, and whether a walk
// runs now, which is a scan run that started after it last finished. The
// gaps come from the same queries the enricher containers work from, so
// the count the operator schedules on is the count of rows a container
// finds.
//
// The tallies come last. They are in the report because the operator is the
// one process Prometheus scrapes and the containers that wrote them have
// exited.
func (r *reporter) buildReport(ctx context.Context, library string) (libraryReport, error) {
	runs, err := r.catalog.Runs(ctx)
	if err != nil {
		return libraryReport{}, err
	}
	titles, err := r.catalog.countTitles(ctx, library)
	if err != nil {
		return libraryReport{}, err
	}
	items, err := r.catalog.countItems(ctx, library)
	if err != nil {
		return libraryReport{}, err
	}
	files, err := r.catalog.countFiles(ctx, library)
	if err != nil {
		return libraryReport{}, err
	}
	itemsByKind, err := r.catalog.countItemsByKind(ctx, library)
	if err != nil {
		return libraryReport{}, err
	}

	report := libraryReport{Database: r.database, Titles: titles, Items: items, Files: files, ItemsByKind: itemsByKind, Runs: runs[library]}
	if walk, held := runOf(report.Runs, workerScan); held {
		report.LastWalk = walk.Finished
		report.Unidentified = walk.Unidentified
		report.RemovedLastSweep = walk.Removed
		report.Walking = walk.Started.After(walk.Finished)
	}
	report.LastChange = r.lastChange(library, report)

	refresh := r.refreshOf(library)
	gaps, err := r.catalog.gapCounts(ctx, library, time.Now().UTC(), refresh)
	if err != nil {
		return libraryReport{}, err
	}
	report.Gaps = gaps
	report.EpisodeGaps, err = r.catalog.episodeGapCounts(ctx, library, time.Now().UTC(), refresh)
	if err != nil {
		return libraryReport{}, err
	}
	report.OldestAttempts, report.OldestMisses, err = r.catalog.oldestAttempts(ctx, library)
	if err != nil {
		return libraryReport{}, err
	}
	report.Waiting, report.Unresolved, err = r.catalog.identityCounts(ctx, library)
	if err != nil {
		return libraryReport{}, err
	}
	report.Fights, err = r.catalog.fightCount(ctx, library)
	if err != nil {
		return libraryReport{}, err
	}
	report.TitlesMarked, err = r.catalog.titlesMarked(ctx, library)
	if err != nil {
		return libraryReport{}, err
	}
	report.TitlesReadings, err = r.catalog.titlesReadings(ctx, library)
	if err != nil {
		return libraryReport{}, err
	}
	report.Tallies, err = r.catalog.Tallies(ctx, library)
	if err != nil {
		return libraryReport{}, err
	}
	return report, nil
}

// lastChange is the time this library's counts last moved. The
// reporter compares each report with the one it published before, so a
// report that counts the same rows carries the same time. A reporter
// that has just started has no earlier report, and takes the last walk.
func (r *reporter) lastChange(library string, report libraryReport) time.Time {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	previous, held := r.published[library]
	if !held {
		return report.LastWalk
	}
	if previous.Titles == report.Titles && previous.Items == report.Items && previous.Files == report.Files {
		return previous.LastChange
	}
	return time.Now().UTC()
}

// onConnect refills the broker the moment a session connects, because
// a broker that restarts drops its retained messages. The reporter is online
// once its copy has caught up, so nobody takes an older report for a new one.
func (r *reporter) onConnect(bus *Bus) {
	r.mutex.Lock()
	reports := r.complete != nil
	held := make(map[string]libraryReport, len(r.published))
	for library, report := range r.published {
		held[library] = report
	}
	totals := r.totals
	r.mutex.Unlock()
	if reports {
		bus.Publish(r.availabilityTopic, []byte(availabilityOnline), true)
	}
	if totals != nil {
		totals.republish(bus)
	}
	for library, report := range held {
		namespace, name, ok := splitLibraryKey(library)
		if !ok {
			continue
		}
		payload, _ := json.Marshal(report)
		bus.Publish(libraryStatusTopic(r.topicBase, namespace, name), payload, true)
	}
}

// handleBusMessage folds one Library's refresh and retry times, which the operator
// publishes retained. An empty payload clears them, which is what the
// operator publishes when the Library departs. The fold raises the change
// mark, so the republish loop counts the gaps again.
func (r *reporter) handleBusMessage(topic string, payload []byte) {
	namespace, name, kind, ok := parseLibraryTopic(r.topicBase, topic)
	if !ok || kind != libraryRefreshKind || namespace != r.namespace {
		return
	}
	library := libraryKey(namespace, name)
	r.mutex.Lock()
	if r.refresh == nil {
		r.refresh = map[string]reopenTimes{}
	}
	if len(payload) == 0 {
		delete(r.refresh, library)
	} else {
		r.refresh[library] = parseReopenTimes(string(payload))
	}
	changed := r.changed
	r.mutex.Unlock()
	if changed != nil {
		markChanged(changed)
	}
}

// The refresh and retry times of one Library, and none where the operator
// has published none.
func (r *reporter) refreshOf(library string) reopenTimes {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	return r.refresh[library]
}

// splitLibraryKey reads a library key back into the namespace and the
// name that libraryKey joined.
func splitLibraryKey(library string) (namespace, name string, ok bool) {
	namespace, name, found := strings.Cut(library, "/")
	if !found || namespace == "" || name == "" {
		return "", "", false
	}
	return namespace, name, true
}

// logf writes one line under the shared prefix, or nothing when the
// reporter was built without a log.
func (r *reporter) logf(format string, args ...any) {
	if r.log == nil {
		return
	}
	fmt.Fprintf(r.log, "library.liken.sh: "+format+"\n", args...)
}
