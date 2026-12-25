package main

// The scanner is the scan container of a library Job in walk mode. It
// walks one library's volume once, beside a Corrosion agent of its own on
// the Library's claim, and it holds no Kubernetes credentials. It writes the
// catalog only through that agent's transaction API, on the pod's
// loopback. It publishes no report: it writes a runs row first and last.
// In a library Job it then writes its mark on the phases volume, and the
// Job's close container hands the rows off. Run alone, with no phases
// volume, it waits for a catalog pod to confirm its row before it exits,
// because an agent drops unsent broadcasts on SIGTERM.
//
// A Job walks the whole root, or the folders SCAN_PATHS names, which are
// the paths webhooks reported. It does not use inotify, which fires only
// for writes made through the same kernel and never for another client's
// writes to a network volume.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"net/http"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

// scanMode is the argument that selects this role. The operator writes
// it into the scanner container's command, over the image's
// entrypoint, so one image serves the operator and every scanner.
const scanMode = "scan"

// The environment the operator writes into the scanner container. The
// scanner learns which Library it serves from these alone, because the
// pod carries no API credential to look one up with.
const (
	libraryNamespaceVariable = "LIBRARY_NAMESPACE"
	libraryNameVariable      = "LIBRARY_NAME"
	libraryKindVariable      = "LIBRARY_KIND"
	libraryRootVariable      = "LIBRARY_ROOT"
	busAddressVariable       = "LIBRARY_BUS_ADDRESS"
	topicBaseVariable        = "LIBRARY_TOPIC_BASE"
	catalogAPIVariable       = "LIBRARY_CATALOG_API"
	libraryIgnoreVariable    = "LIBRARY_IGNORE"
	// LIBRARY_ART is where the art claim is mounted, for a franchises
	// scanner alone. Every other kind reads it empty and downloads nothing.
	libraryArtVariable = "LIBRARY_ART"
)

// The folders a Job rescans, in the form the webhook handler maps onto the
// volume. SCAN_PATHS is a JSON list of every folder. SCAN_PATH names the one
// folder of a Job that walks one, so a scanner image built before the list
// existed still rescans it, and it is empty for a Job of several folders,
// which such an image reads as a full walk. Both empty is a full walk.
const (
	scanPathVariable  = "SCAN_PATH"
	scanPathsVariable = "SCAN_PATHS"
)

// The folders a container rescans, read from the list where the environment
// holds one and from the one path where it does not. A list this image
// cannot read is no folder, which is the full walk, because a walk of the
// whole library is never less than the folders asked for.
func scanPathsOf(list, single string) []string {
	if list != "" {
		var paths []string
		if err := json.Unmarshal([]byte(list), &paths); err == nil {
			return paths
		}
		return nil
	}
	if single != "" {
		return []string{single}
	}
	return nil
}

// The value SCAN_PATHS carries for a list of folders, and empty for none.
func scanPathsValue(paths []string) string {
	if len(paths) == 0 {
		return ""
	}
	value, _ := json.Marshal(paths)
	return string(value)
}

// ignoreSet is the folder names the walk skips, and the test for one. A
// folder whose name is in the set, and everything under it, is left out
// of the walk. A nil set skips nothing.
type ignoreSet map[string]bool

func (s ignoreSet) skips(name string) bool {
	return s[name]
}

// parseIgnore reads the ignore list the operator JSON-encodes into the
// environment. A single JSON value carries a folder name of any
// character, and an empty or unreadable value is an empty set.
func parseIgnore(raw string) ignoreSet {
	set := ignoreSet{}
	if raw == "" {
		return set
	}
	var names []string
	if err := json.Unmarshal([]byte(raw), &names); err != nil {
		return set
	}
	for _, name := range names {
		set[name] = true
	}
	return set
}

// The catalog API address the scanner posts to when the environment
// names none. The agent binds it on the pod's loopback, so the scanner
// and its agent share one address.
const defaultCatalogAPI = "http://127.0.0.1:8080"

// libraryMountPath is where the operator mounts the Library's claim in
// the scanner container. The root from the Library's spec is a path
// inside that mount, so the volume's own layout is what the spec names
// and the mount point is this operator's choice.
const libraryMountPath = "/library"

// artMountPath is where the operator mounts a franchises Job's art claim,
// beside the read-only storage claim. A franchise's directory in the
// checkout and its art directory on the art claim carry the same name.
const artMountPath = "/art"

// catalogWriteTimeout bounds a walk's writes to the catalog agent, so a
// stuck agent cannot hold a walk open forever.
const catalogWriteTimeout = 2 * time.Minute

// One scan Job's scanner: the root it walks, the catalog it
// writes, and the run it records. The walk's own numbers are held under a
// mutex, because the walk and the run row that reads them are written in
// different steps.
type scanner struct {
	root    string
	library string
	kind    string
	ignore  ignoreSet
	// art is the mount a franchises scan writes its art into, and empty
	// for every other kind.
	art     string
	catalog *Catalog
	// The Job this container runs, the folders it rescans, and how
	// long it waits for a catalog pod to confirm its run.
	job            string
	scanPaths      []string
	handoffTimeout time.Duration
	// The phases volume of a library Job, and nil for a scanner run alone.
	board *phaseBoard
	// log is where the scanner writes a walk that could not finish a catalog
	// step, so a swallowed error shows in the pod log instead of a gap in
	// the report. A scanner built without one writes nowhere.
	log io.Writer

	// What the walk read, which the run row carries and nothing
	// publishes.
	mutex  sync.Mutex
	report libraryReport

	// One walk runs at a time, so the reconciliation reads a
	// settled catalog whichever caller drives the walk.
	walkMutex sync.Mutex

	// The stale partial files the full walk found, which the scan hands to
	// the close container before it writes its mark.
	stalePartials []string
	// The outputs of gone videos and the stale temporaries the full walk
	// found, which the scan hands to the close container only for a walk
	// that counts (plan 101).
	orphans          []orphanOutput
	staleTemporaries []string

	// Whether the Library posts webhooks, so the scan notes its videos
	// before the walk, and the write its copy must hold before that read.
	webhooks    bool
	sync        syncTarget
	syncTimeout time.Duration
	// The agent whose verdict the scan waits for after the sync target.
	verdictAgent agentReader
	// The languages the dialogue fact of this Job looks for.
	dialogueLanguages []string
	// The household's subgenres, which every title is scored against.
	subgenres givenSubgenres
	// Whether the catalog is a Database, whose runs name no write.
	inDatabase bool
	// Whether the scan noted the videos before the walk, and whether the walk
	// read the whole root, so the scan notes the scope the body names.
	noted       bool
	walkedWhole bool
}

// The scan role's whole program: read the environment, run the
// one walk, and end the process with what the Job left. A failure is a
// non-zero exit, so the Job fails and Kubernetes retries it.
func runScan() {
	// The kernel runs no default action for a signal sent to PID 1, and
	// the scanner is its container's PID 1. The signal context is what
	// ends the wait below, on the kubelet's SIGTERM or on the interrupt
	// a person who runs the binary by hand sends.
	stopped, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	scan, err := newScanner(time.Now().UTC(), os.Stdout)
	if err != nil {
		fmt.Fprintf(os.Stderr, "library.liken.sh: %v\n", err)
		stop()
		os.Exit(1)
	}
	if err := scan.runPhase(stopped); err != nil {
		scan.logf("the scan job failed: %v", err)
		stop()
		os.Exit(1)
	}
}

// The scan phase of a library Job: the walk between the running lock and
// the mark. A walk that failed writes a failed mark and exits zero, so the
// Job's other phases and its close container still run, and the scan row
// carries the failure to the Library's status. A scanner with no phases
// volume runs the walk alone and exits with its outcome.
func (s *scanner) runPhase(ctx context.Context) error {
	if s.board == nil {
		if s.subgenres.unread != nil {
			return s.subgenres.unread
		}
		return s.runJob(ctx)
	}
	if err := s.board.start(scanPhase); err != nil {
		return err
	}
	if s.subgenres.unread != nil {
		return s.board.finish(scanPhase, s.subgenres.unread)
	}
	// A walk of a copy that lacks rows does harm, so a copy that does not
	// catch up fails the container and Kubernetes retries the Job. The scan
	// would note the videos the copy lacks as added. The count of titles
	// before the walk, which keeps a volume that reads short from emptying
	// the library, would be too low. The failed mark lets the other
	// containers end, because the pod fails only when each has.
	if err := awaitSyncedCopy(ctx, s.catalog, s.sync, s.verdictAgent, s.syncTimeout); err != nil {
		if ctx.Err() != nil {
			return err
		}
		return errors.Join(err, s.board.finish(scanPhase, err))
	}
	if s.inDatabase && !s.walkedBefore(ctx) {
		s.sync.actor = ""
	}
	s.noteVideosBefore(ctx)
	walked := s.runJob(ctx)
	if ctx.Err() != nil {
		return walked
	}
	s.noteWalkScope()
	s.noteStalePartials()
	if walked == nil && s.namesOrphans() {
		s.noteOrphans()
	}
	return s.board.finish(scanPhase, walked)
}

// walkedBefore says whether this copy has a full walk of the library that
// ended well. The operator chose this Job by a report, and the report can be of
// a Database that somebody deleted and made again since. A walk that compared
// the volume with an empty copy would post every video as added.
func (s *scanner) walkedBefore(ctx context.Context) bool {
	runs, err := s.catalog.Runs(ctx)
	if err != nil {
		s.logf("could not read the last walk, so this one counts as the first: %v", err)
		return false
	}
	walk, held := runOf(runs[s.library], workerScan)
	return held && !walk.Finished.IsZero() && walk.Failure == ""
}

// NewScanner reads the container's environment and builds the
// client that speaks for this Library. started is the time the walk's own
// record carries before it reads anything.
func newScanner(started time.Time, log io.Writer) (*scanner, error) {
	namespace := os.Getenv(libraryNamespaceVariable)
	name := os.Getenv(libraryNameVariable)
	kind := os.Getenv(libraryKindVariable)
	root := os.Getenv(libraryRootVariable)
	if root == "" {
		root = "/"
	}
	ignore := parseIgnore(os.Getenv(libraryIgnoreVariable))
	mountRoot := path.Join(libraryMountPath, root)

	// One line in the pod's log says what this container was given, so
	// a person who reads the pod sees the same wiring the Library
	// declares.
	fmt.Fprintf(log, "library.liken.sh: %s/%s is a %s library at %s\n",
		namespace, name, kind, mountRoot)

	client := &http.Client{Timeout: catalogWriteTimeout}
	catalog, _, err := openContainerCatalog(client)
	if err != nil {
		return nil, err
	}
	if catalogInDatabase() {
		catalog.copy = &pacedCopy{storeCopy: catalog.copy}
	}
	return &scanner{
		root:           mountRoot,
		library:        libraryKey(namespace, name),
		kind:           kind,
		ignore:         ignore,
		art:            os.Getenv(libraryArtVariable),
		catalog:        catalog,
		log:            log,
		report:         libraryReport{LastWalk: started, LastChange: started},
		job:            os.Getenv(jobNameVariable),
		scanPaths:      scanPathsOf(os.Getenv(scanPathsVariable), os.Getenv(scanPathVariable)),
		handoffTimeout: handoffTimeout(os.Getenv(handoffTimeoutVariable)),
		board:          boardOf(os.Getenv(libraryPhasesVariable)),
		webhooks:       os.Getenv(libraryNoteVideosVariable) != "",
		sync:           syncTargetOf(os.Getenv(syncActorVariable), os.Getenv(syncVersionVariable)),
		syncTimeout:    syncTimeout(os.Getenv(syncTimeoutVariable)),
		verdictAgent:   jobAgentReader(client, catalog),

		dialogueLanguages: commaNames(os.Getenv(libraryDialogueLanguagesVariable)),
		subgenres:         readSubgenres(os.LookupEnv(subgenresVariable)),
		inDatabase:        catalogInDatabase(),
	}, nil
}

// The whole of a walk: write the run with no finish, walk, and write the
// run again with what the walk left. A scanner run alone then hands off to
// the standing catalog pods.
//
// The first write says a walk is running. The hand-off is what proves a
// standing pod holds every row this Job wrote. In a library Job the close
// container makes the hand-off after every phase, and its write covers the
// walk's rows, because every container of the Job writes through one agent.
func (s *scanner) runJob(ctx context.Context) error {
	run := libraryRun{Worker: s.worker(), Job: s.job, Started: time.Now().UTC()}
	if _, _, err := s.catalog.UpsertRun(ctx, s.library, run); err != nil {
		return fmt.Errorf("writing the run of %s: %w", s.library, err)
	}
	// This worker's old tally rows are deleted where the run's start is
	// written, so the table holds the retention and no more. A sweep that
	// fails never ends the walk, because a count is not the work.
	if err := s.catalog.sweepTallies(ctx, s.library, run.Worker,
		run.Started.Add(-tallyRetention)); err != nil {
		s.logf("could not sweep the tallies of %s: %v", s.library, err)
	}

	walked := s.walkOnce(ctx)

	run.Finished = time.Now().UTC()
	if walked != nil {
		run.Failure = opaqueError(walked, s.root)
	}
	s.mutex.Lock()
	run.Unidentified = s.report.Unidentified
	run.Removed = s.report.RemovedLastSweep
	s.mutex.Unlock()

	if s.board != nil {
		if _, _, err := s.catalog.UpsertRun(ctx, s.library, run); err != nil {
			return fmt.Errorf("writing the finished run of %s: %w", s.library, err)
		}
		return walked
	}
	if err := handOff(ctx, s.catalog, s.library, run, s.log, s.handoffTimeout); err != nil {
		return err
	}
	return walked
}

// The worker whose runs row this Job writes. A Job that names folders
// is the rescan worker, so its row stands beside the full walk's row and
// never over it, and the reporter reads the walk's own numbers off the
// scan row alone.
//
// A folder scan that falls back to the whole root keeps the
// rescan worker, because the Job it runs is the one the webhooks asked
// for.
func (s *scanner) worker() string {
	if len(s.scanPaths) == 0 {
		return workerScan
	}
	return workerRescan
}

// The one walk this Job runs: the whole root, or each folder SCAN_PATHS
// names. A path that names no folder on the volume makes it a walk of the
// whole root, which covers every folder the webhooks named.
func (s *scanner) walkOnce(ctx context.Context) error {
	if s.kind == libraryKindFranchises {
		return s.franchiseScan(ctx)
	}
	if len(s.scanPaths) == 0 {
		return s.fullWalk(ctx)
	}
	folders := make([]string, 0, len(s.scanPaths))
	for _, scanPath := range s.scanPaths {
		absolute := s.resolveWebhookPath(scanPath)
		if absolute == "" {
			s.logf("could not map %s onto the volume, walking the whole root", s.named(scanPath))
			return s.fullWalk(ctx)
		}
		folders = append(folders, absolute)
	}
	var failed error
	for _, absolute := range folders {
		if err := s.rescan(ctx, absolute); err != nil && failed == nil {
			failed = err
		}
	}
	return failed
}

// walkFolders streams this library's title folders, read by the pool in
// walk.go and handed one at a time to the caller, which is the walk's one
// collector. An unknown kind streams nothing and reports zero titles rather
// than failing. A cancelled context stops the stream between folders, so a
// walk of a large volume does not run on past a shutdown.
func (s *scanner) walkFolders(ctx context.Context) iter.Seq[*walkResult] {
	switch s.kind {
	case libraryKindMovies:
		return walkTree(ctx, s.root, movieFolderRule(s.sweepingScan()))
	case libraryKindSeries:
		return walkTree(ctx, s.root, seriesFolderRule(s.sweepingScan()))
	}
	return func(yield func(*walkResult) bool) {}
}

// The reader's view of this scanner's library, which the full walk and a
// rescan share. Nothing here writes the volume.
func (s *scanner) folderScan() folderScan {
	return folderScan{root: s.root, library: s.library, kind: s.kind, ignore: s.ignore,
		dialogueLanguages: s.dialogueLanguages, subgenres: s.subgenres.list}
}

// The read of the full walk, which also sweeps each title where a Job has a
// close container to hand the sweep to.
func (s *scanner) sweepingScan() folderScan {
	scan := s.folderScan()
	scan.sweep = s.board != nil
	return scan
}

// FullWalk is the walk's one collector. A pool of workers reads the
// root, and this goroutine takes their folders one at a time. It buffers the
// rows until the item rows reach scanFlushBatch; the file, link, and alias
// rows travel with their items and stay uncounted. The people of the store
// follow the titles through the same buffer, one person counted as one item.
// It flushes each buffer:
// it upserts the rows and marks them with the walk's epoch. It then prunes
// the rows the walk did not mark, and records what it read. A write that
// fails leaves the catalog as it was and fails the Job, so the next run
// retries. An incomplete walk keeps its prune for the next clean walk, so a
// partial read never mass-deletes.
func (s *scanner) fullWalk(ctx context.Context) error {
	s.walkMutex.Lock()
	defer s.walkMutex.Unlock()
	s.walkedWhole = true

	started := time.Now()
	s.logf("walking %s", s.root)

	epoch, err := s.catalog.beginMarks(ctx)
	if err != nil {
		return s.walkFailed("ensure the seen table", err)
	}

	before, err := s.catalog.countItems(ctx, s.library)
	if err != nil {
		return s.walkFailed("count the catalog before the walk", err)
	}

	buffer := &walkResult{}
	// The fold lives for the whole walk, so a set derives from every member
	// the walk reads and not from the batch its members landed in.
	sets := setFold{}
	buffered, items, titles, unidentified := 0, 0, 0, 0
	var reopened reopenedFacts
	readError := false
	var unidentifiedNames []string
	flush := func() error {
		if err := ctx.Err(); err != nil {
			return s.walkFailed("write a walk batch", err)
		}
		if buffered == 0 {
			return nil
		}
		if err := flushWalk(ctx, s.catalog, buffer, epoch); err != nil {
			return s.walkFailed("write a walk batch", err)
		}
		buffer = &walkResult{}
		buffered = 0
		return nil
	}

	for folder := range s.walkFolders(ctx) {
		if folder.readError {
			readError = true
		}
		// The collector takes each folder as the worker hands it
		// over, so a failed read reaches the log at the moment it happens
		// and names the path. The summary line below reports only that the
		// pass was incomplete.
		for _, failure := range folder.readFailures {
			s.logf("could not read %s: %v", s.named(failure.path), failure.err)
		}
		s.logReplaced(folder.reopened)
		reopened = reopened.add(folder.reopened)
		s.stalePartials = append(s.stalePartials, folder.stalePartials...)
		s.orphans = append(s.orphans, folder.swept.outputs...)
		s.staleTemporaries = append(s.staleTemporaries, folder.swept.temporaries...)
		appendFolder(buffer, folder)
		sets.add(folder.movies)
		found := len(folder.movies) + len(folder.series) + len(folder.episodes)
		items += found
		buffered += found
		titles += folder.titles
		unidentified += folder.unidentified
		unidentifiedNames = appendSample(unidentifiedNames, folder.unidentifiedNames, unidentifiedSample)
		if buffered >= scanFlushBatch {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	if err := flush(); err != nil {
		return err
	}

	// The people are read after the last title folder, because the walk of the
	// titles skips every dot directory and this store is the one exception. They
	// stream through the same buffer as the titles, so the scanner holds one
	// batch of people and never the whole store. A store the scanner cannot read
	// marks the pass incomplete, as a title folder does, so a store that would
	// not open never sweeps its people.
	for person := range walkContributors(ctx, s.root, s.library) {
		if person.readError {
			readError = true
		}
		reopened = reopened.add(person.reopened)
		s.stalePartials = append(s.stalePartials, person.stalePartials...)
		appendFolder(buffer, person)
		buffered += len(person.contributors)
		if buffered >= scanFlushBatch {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	if err := flush(); err != nil {
		return err
	}

	// A cancelled walk read only part of the volume and wrote only part
	// of its rows, so it prunes nothing, writes no counts, and leaves the
	// last-walk time where it was.
	if err := ctx.Err(); err != nil {
		return s.walkFailed("finish the walk", err)
	}

	// An incomplete walk read only part of the volume, so its counts
	// do not describe what the volume holds. It fails the Job here without
	// pruning, so a partial read never mass-deletes.
	if incompleteWalk(readError, items, before) {
		s.logIncompleteWalk(readError, items, before)
		return errIncompleteWalk
	}

	// The sets are written after the last folder, because a set is derived
	// from all of its members. They carry the walk's own epoch, so a set
	// whose last member left the volume is unmarked and the prune below takes
	// it. A write that fails returns before the prune, because a prune with
	// no set marked would sweep every set the catalog holds.
	if err := flushWalk(ctx, s.catalog, &walkResult{sets: sets.rows()}, epoch); err != nil {
		return s.walkFailed("write the sets", err)
	}

	s.logReopened(reopened)
	s.settleWalk(ctx, epoch, before, titles, unidentified, unidentifiedNames, started)
	return nil
}

// settleWalk is the tail every walk of this library shares: the prune,
// the counts, the report, and the one summary line. The walk read its
// source and wrote what it holds, so the count is settled before this
// runs. The prune and the second count read the catalog back through the
// query API, which can miss the walk's own writes for a window after a
// fresh agent starts, so a failure in either is logged and left for the
// next walk. `folders` is what the walk read, and the title count the
// log carries is what the catalog holds after the prune. The two differ
// where two folders name one provider id, because the id is the item's
// key and the second folder writes over the first. The log names both,
// so the number the Library's status shows is in the line beside the
// number the walk read.
func (s *scanner) settleWalk(ctx context.Context, epoch int64, before, folders, unidentified int,
	unidentifiedNames []string, started time.Time) {
	removed := -1
	if count, err := pruneLibrary(ctx, s.catalog, s.library, epoch); err != nil {
		s.logWalk("prune the catalog", err)
	} else {
		removed = count
	}

	after, err := s.catalog.countItems(ctx, s.library)
	countedItems := err == nil
	if err != nil {
		s.logWalk("count the catalog after the walk", err)
		after = before
	}

	// The catalog's own file count, read here beside the item count.
	// A read that fails leaves the walk's own file count at zero, the way
	// the item count holds on a failed read.
	files, err := s.catalog.countFiles(ctx, s.library)
	countedFiles := err == nil
	if err != nil {
		s.logWalk("count the catalog's files", err)
	}

	// The titles the catalog holds, which is what the reporter publishes
	// and the Library's status carries. It is read for the log alone, so
	// a read that lags behind the walk's own writes costs one line and
	// never a count the operator acts on. A read that fails leaves the
	// folder count in its place, so the walk still reports a number.
	titles, err := s.catalog.countTitles(ctx, s.library)
	if err != nil {
		s.logWalk("count the catalog's titles", err)
		titles = folders
	}

	now := time.Now().UTC()
	s.mutex.Lock()
	s.report.Titles = folders
	s.report.Unidentified = unidentified
	s.report.LastWalk = now
	if removed > 0 || after != before {
		s.report.LastChange = now
	}
	if removed >= 0 {
		s.report.RemovedLastSweep = removed
	}
	if countedItems {
		s.report.Items = after
	}
	if countedFiles {
		s.report.Files = files
	}
	s.mutex.Unlock()

	s.logWalkComplete(titles, folders, unidentified, removed, unidentifiedNames, time.Since(started))
}

// The walk read only part of the volume, so it pruned nothing and
// kept the counts it had. The Job fails on it, because a run that read
// half a library is not a run the catalog can be reconciled against.
var errIncompleteWalk = errors.New("the walk did not read the whole volume")

// unidentifiedSample bounds how many unidentified folder names a walk
// names in its log, so a library of millions logs a sample and never one
// line per folder. The count is always reported; the names past this are a
// tally.
const unidentifiedSample = 10

// appendSample folds a folder's unidentified names into a running
// sample, stopping at the limit, so the walk holds a sample and never every
// name.
func appendSample(have, more []string, limit int) []string {
	for _, name := range more {
		if len(have) >= limit {
			return have
		}
		have = append(have, name)
	}
	return have
}

// logWalk writes one line about a walk that could not finish a step, naming
// the step and the error. It turns a swallowed catalog error into a visible
// line in the pod log, in place of a count held at its last value until the
// next walk. A scanner built without a log writes nowhere.
func (s *scanner) logWalk(step string, err error) {
	s.logf("full walk could not %s: %v", step, err)
}

// Names the step that stopped a walk in the pod log and in the
// error the Job fails with, so the failure reads the same in both places.
func (s *scanner) walkFailed(step string, err error) error {
	s.logWalk(step, err)
	return fmt.Errorf("could not %s: %w", step, err)
}

// LogIncompleteWalk names why a walk pruned nothing and kept the
// counts it had: a root it could not read, or a count far below the
// catalog's.
func (s *scanner) logIncompleteWalk(readError bool, items, before int) {
	if readError {
		s.logf("incomplete walk: could not read the whole volume, keeping the last counts")
		return
	}
	s.logf("incomplete walk: read %d of %d cataloged items, keeping the last counts", items, before)
}

// logWalkComplete writes the one summary line a finished walk leaves:
// the counts, the sweep, and how long the walk took, then a capped sample of
// the folders it could not identify.
func (s *scanner) logWalkComplete(titles, folders, unidentified, removed int, names []string, took time.Duration) {
	if removed >= 0 {
		s.logf("walk complete: %d titles from %d folders, %d unidentified, %d removed, in %s", titles, folders, unidentified, removed, took.Round(time.Millisecond))
	} else {
		s.logf("walk complete: %d titles from %d folders, %d unidentified, prune deferred, in %s", titles, folders, unidentified, took.Round(time.Millisecond))
	}
	if unidentified == 0 {
		return
	}
	names = slices.Clone(names)
	for index, name := range names {
		names[index] = s.named(name)
	}
	if more := unidentified - len(names); more > 0 {
		s.logf("unidentified folders: %s, and %d more", strings.Join(names, ", "), more)
		return
	}
	s.logf("unidentified folders: %s", strings.Join(names, ", "))
}

// logf writes one scanner log line under the shared prefix, or nothing
// when the scanner was built without a log. An error in the line keeps its
// cause and loses every path through opaqueError, because a read the volume
// refused names the whole path.
func (s *scanner) logf(format string, args ...any) {
	if s.log == nil {
		return
	}
	fmt.Fprintf(s.log, "library.liken.sh: "+format+"\n", opaqueErrors(args, s.root)...)
}

// named is a path on the volume, absolute or relative to the root, as a
// scanner line names it.
func (s *scanner) named(path string) string {
	return opaquePath(s.root, path)
}

// Rescan reads one title or series folder and reconciles the
// catalog to it, the answer to the folder a scan Job is given. It upserts what
// the folder holds and prunes only that folder's rows the re-read did not
// produce, such as a file an upgrade replaced. A folder that left the
// volume marks nothing, so all of its rows leave. It moves the last-change
// time when it wrote or removed a row, and leaves the counts and the
// last-walk time to the next full walk. A path that resolves to no folder
// falls back to a full walk.
func (s *scanner) rescan(ctx context.Context, absolute string) error {
	folder := s.titleFolderOf(absolute)
	if folder == "" {
		return s.fullWalk(ctx)
	}

	s.walkMutex.Lock()
	defer s.walkMutex.Unlock()

	named := s.named(folder)
	written, removed, reopened, err := rescanFolder(ctx, s.catalog, s.folderScan(), folder)
	if err != nil {
		return s.walkFailed("rescan "+named, err)
	}
	s.logReplaced(reopened)
	s.logReopened(reopened)

	if written == 0 && removed == 0 {
		s.logf("rescanned %s: no change", named)
		return nil
	}
	s.logf("rescanned %s: wrote %d, removed %d", named, written, removed)
	s.mutex.Lock()
	s.report.LastChange = time.Now().UTC()
	s.report.RemovedLastSweep = removed
	s.mutex.Unlock()
	return nil
}

// What a reader of one folder needs beside the folder: the root, the
// library and kind the rows belong to, and the folder names the walk skips.
// There is no writer, because the walk and a fact's re-read both only
// read.
type folderScan struct {
	root    string
	library string
	kind    string
	ignore  ignoreSet
	// Whether the read also names the outputs of gone videos and the stale
	// temporaries, which only a full walk of a Job does (plan 101).
	sweep bool
	// The languages the dialogue fact looks for in this Job.
	dialogueLanguages []string
	// The household's subgenres. Every read of a folder scores its titles, and
	// a read without the list would take the rows of each strip away.
	subgenres []CatalogSubgenre
}

// Reads one title or series folder into rows, upserts them, and prunes the
// folder's rows the read did not produce. It is the body of a webhook rescan,
// and the identity fact calls it after it writes a title's ids, because the
// id keys every other row of the title.
func rescanFolder(ctx context.Context, catalog *Catalog, scan folderScan, folder string) (int, int, reopenedFacts, error) {
	relative := relativePath(scan.root, folder)
	if err := catalog.ensureSeen(ctx); err != nil {
		return 0, 0, reopenedFacts{}, fmt.Errorf("ensure the seen table: %w", err)
	}
	epoch := time.Now().UnixNano()
	result := readFolder(scan, folder)
	if result == nil {
		return 0, 0, reopenedFacts{}, nil
	}
	// A read that failed describes only part of the folder, so the rescan
	// writes nothing and prunes nothing. It is the rule the full walk
	// follows, and it is what keeps a share that refuses one directory
	// from emptying a title's rows.
	if result.readError {
		return 0, 0, reopenedFacts{}, fmt.Errorf("could not read %s in full", opaquePath(scan.root, folder))
	}

	// The sets this folder's movies named are read before the upsert, so a
	// movie that left its set still names the set that has to be derived
	// again. The set the folder names now is affected as well.
	var affected []string
	if scan.kind == libraryKindMovies {
		held, err := catalog.setIDsUnder(ctx, scan.library, relative)
		if err != nil {
			return 0, 0, reopenedFacts{}, fmt.Errorf("read the sets of a rescan: %w", err)
		}
		affected = append(held, setIDsOf(result.movies)...)
	}

	if err := flushWalk(ctx, catalog, result, epoch); err != nil {
		return 0, 0, reopenedFacts{}, fmt.Errorf("write a rescan: %w", err)
	}

	removed, err := pruneScope(ctx, catalog, scan.library, relative, epoch)
	if err != nil {
		return 0, removed, reopenedFacts{}, fmt.Errorf("prune a rescan: %w", err)
	}

	// The mark keeps a set that a walk beside this rescan knows nothing of.
	marks := make([]string, len(affected))
	for i, id := range affected {
		marks[i] = seenItem + id
	}
	if _, err := catalog.markSeen(ctx, marks, epoch); err != nil {
		return 0, removed, reopenedFacts{}, fmt.Errorf("mark the sets of a rescan: %w", err)
	}

	// A rescan reads one folder and not a set's other members, so each
	// affected set derives again from the movie rows the catalog holds, after
	// the prune has taken the rows this folder lost.
	if err := reconcileSets(ctx, catalog, scan.library, affected); err != nil {
		return 0, removed, reopenedFacts{}, fmt.Errorf("write the sets of a rescan: %w", err)
	}
	written := len(result.movies) + len(result.series) + len(result.episodes) + len(result.files)
	return written, removed, result.reopened, nil
}

// One title or series folder as rows, through the reader the walk uses for
// the kind. A folder that left the volume reads as no rows, so the prune that
// follows takes every row it held. A folder the scanner could not stat
// is not a folder that left the volume, so it marks the read incomplete
// and the caller sweeps nothing. A kind with no reader reads as nil, and so
// does the library root, which holds no title: the walk reads titles only
// below it, so no row and no ledger ever belong to the root itself.
func readFolder(scan folderScan, folder string) *walkResult {
	if relativePath(scan.root, folder) == "." {
		return nil
	}
	result := &walkResult{}
	held, err := directoryExists(folder)
	result.noteReadError(err)
	if err != nil || !held {
		return result
	}
	switch scan.kind {
	case libraryKindMovies:
		scanMovieFolder(scan, folder, result)
	case libraryKindSeries:
		scanSeriesFolder(scan, folder, result)
	default:
		return nil
	}
	result.settleFacts(scan.subgenres)
	return result
}

// titleFolderOf maps a path on the volume to the title or series folder
// that holds it. A path outside the root maps to nothing, and so does a path
// that names no title folder, and the caller then walks the whole root.
func (s *scanner) titleFolderOf(absolute string) string {
	folder, held := titleFolderOf(s.root, s.kind, absolute)
	if !held {
		return ""
	}
	return folder
}

// splitPath splits a relative path into its elements, dropping the
// empty ones a leading or doubled separator leaves.
func splitPath(relative string) []string {
	var parts []string
	for _, part := range strings.Split(relative, string(filepath.Separator)) {
		if part != "" && part != "." {
			parts = append(parts, part)
		}
	}
	return parts
}
