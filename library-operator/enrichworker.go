package main

// enrichworker.go is what every phase container of a library Job shares: the
// environment it reads, the gap query it works from, and where it records
// what it did.

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// One enricher container: the Library it serves, the volume it writes, and
// the catalog it reads its gap out of.
type enricher struct {
	library string
	kind    string
	root    string
	// The folders this Job walks, in the form the webhook named them, and
	// none where the Job covers the whole library.
	scanPaths []string
	job       string
	// The container's own name, which is its phase.
	container string
	catalog   *Catalog
	writer    *volumeWriter
	log       io.Writer
	// The phases volume, and the phases this container waits for. The
	// board is nil where no phases volume is mounted, as in a test, and the
	// container then runs its facts once.
	board *phaseBoard
	needs []string
	// Whether the container waits for the end of the walk before its first
	// gap read (awaitWalk).
	afterWalk bool
	// The write the local copy must hold before the first gap read, and
	// the agent whose verdict the container waits for after it. A
	// container with no address takes no verdict.
	sync         syncTarget
	verdictAgent agentReader
	// When this container stops starting titles, and the zero time where
	// its phase has no time limit.
	stopStarting time.Time
	// The worker whose run this container belongs to, and the counts it
	// raises under that run.
	worker  string
	tallies *tallies
	// The folder names the walk skips. A fact reads its folder through the
	// scan's reader after each write, and that reader takes the same set.
	ignore ignoreSet
	// The refresh and retry times of every fact the Library named, which the
	// gap query of that fact binds.
	refresh reopenTimes
	// The folders this Job was narrowed to, relative to the library root,
	// and none where the Job covers the whole library.
	scopes []string
	// How long a container waits for its own copy to hold the walk
	// that the catalog pods hold.
	syncTimeout time.Duration
	// Whether the rating.imdb gap holds episodes, and which old ratings it
	// opens, from the environment.
	ratingScope ratingGapScope
	// The languages the dialogue fact looks for, and the ones the providers
	// answer in.
	dialogueLanguages []string
	languages         []string
	// The household's subgenres, which every read of a title's folder scores
	// the title against.
	subgenres givenSubgenres
	// How long the dialogue fact gives one video.
	dialogueTime time.Duration
	// The transport every provider client of this container sends through,
	// and the transport of the IMDb dataset reads. A test names the transport
	// of its own fake server here.
	providerTransport http.RoundTripper
	datasetTransport  http.RoundTripper
	// The IMDb dataset reads the nfo container starts when it starts: the
	// rating's and the credits'.
	datasets *datasetReads
	credits  *creditReads
	// Whether the alternate-titles fact's read of title.akas failed in this
	// container, so a later pass does not ask IMDb for the file again.
	akasUnread bool
	// The providers a container can ask, built once and held here, so a provider
	// that spends its day in one fact is not asked again in the next fact of the
	// same container.
	providers *answerLine
	// The TMDb account the credits fact asks for the TMDb id of a credit that
	// holds only an IMDb id, built with the answer line. It is nil where the
	// Library's sources reach no TMDb account.
	personFinder *tmdbClient
	// The sources of the keywords fact, built once and held here, so the
	// classes of Wikidata are read once for the whole container.
	keywordSources []keywordAnswerer
	// The providers the art container can ask, built once and held here, so
	// the settings one of them states are read once for the whole container.
	art *artLine
	// The providers the trailer container asks, built once and held here, as the
	// art line is.
	trailers *trailerLine
	// The sites the trailers container downloads from, built once and held
	// here, as the trailer line is.
	trailerFiles *trailerFetchLine
}

// A container with no API credential learns everything from its environment,
// as the scanner does.
//
// A container whose environment names no worker is a manifest to repair, so
// it fails here. It never counts under a worker it does not belong to, and it
// never sweeps that worker's rows.
func newEnricher(log io.Writer) (*enricher, error) {
	namespace := os.Getenv(libraryNamespaceVariable)
	name := os.Getenv(libraryNameVariable)
	root := os.Getenv(libraryRootVariable)
	if root == "" {
		root = "/"
	}
	mountRoot := path.Join(libraryMountPath, root)
	job := os.Getenv(jobNameVariable)
	worker := os.Getenv(libraryWorkerVariable)
	if worker == "" {
		return nil, fmt.Errorf("%s names no worker", libraryWorkerVariable)
	}
	container := os.Getenv(libraryContainerVariable)

	client := &http.Client{Timeout: catalogWriteTimeout}
	catalog, _, err := openContainerCatalog(client)
	if err != nil {
		return nil, err
	}
	work := &enricher{
		library:           libraryKey(namespace, name),
		kind:              os.Getenv(libraryKindVariable),
		root:              mountRoot,
		scanPaths:         scanPathsOf(os.Getenv(scanPathsVariable), os.Getenv(scanPathVariable)),
		job:               job,
		container:         container,
		catalog:           catalog,
		verdictAgent:      jobAgentReader(client, catalog),
		writer:            newVolumeWriter(writerName(job, container)),
		log:               log,
		needs:             phaseNeeds(os.Getenv(libraryPhaseNeedsVariable)),
		afterWalk:         catalogInDatabase(),
		sync:              syncTargetOf(os.Getenv(syncActorVariable), os.Getenv(syncVersionVariable)),
		ignore:            parseIgnore(os.Getenv(libraryIgnoreVariable)),
		refresh:           parseReopenTimes(os.Getenv(libraryRefreshVariable)),
		syncTimeout:       syncTimeout(os.Getenv(syncTimeoutVariable)),
		worker:            worker,
		ratingScope:       ratingScopeFromEnvironment(time.Now().UTC()),
		dialogueLanguages: commaNames(os.Getenv(libraryDialogueLanguagesVariable)),
		subgenres:         readSubgenres(os.LookupEnv(subgenresVariable)),
		dialogueTime:      dialogueVideoTimeout,
		languages:         commaNames(os.Getenv(libraryLanguagesVariable)),
		providerTransport: http.DefaultTransport,
		// The dataset reads wait a minute for the headers of an answer, and
		// set no bound on the body, because the largest file downloads in
		// minutes on a slow link.
		datasetTransport: &http.Transport{ResponseHeaderTimeout: time.Minute},
	}
	if work.board = boardOf(os.Getenv(libraryPhasesVariable)); work.board != nil {
		work.writer.locks = work.board.dir
	}
	work.tallies = newTallies(work.catalog, work.library, worker, job, container, time.Now().UTC())
	work.scopes = work.narrowedScopes()
	return work, nil
}

// The name a container's temporaries carry. The containers of one Job write
// beside the same titles at the same time, so the name holds the container
// as well as the Job.
func writerName(job, container string) string {
	if job == "" || container == "" {
		return job
	}
	return job + "-" + container
}

// Each scope is the title folder that holds a path of SCAN_PATHS, the folder
// the scan's rescan reads for the same path. A webhook can name a video file,
// and the title's art, its .nfo file, and its trailers are in the title folder
// and not under the video. A scope of the video alone skips every one of them.
//
// A Job that names a folder the volume does not hold covers the whole library
// and not nothing, because a folder that moved still has gaps somewhere. A path
// that no title folder holds, such as the root, covers the whole library too,
// because the scan walks the whole root for it.
func (e *enricher) narrowedScopes() []string {
	var scopes []string
	for _, scanPath := range e.scanPaths {
		absolute := resolveVolumePath(e.root, scanPath)
		if absolute == "" {
			e.logf("could not map %s onto the volume, working over the whole library", e.named(scanPath))
			return nil
		}
		folder, held := titleFolderOf(e.root, e.kind, absolute)
		if !held {
			return nil
		}
		scopes = append(scopes, relativePath(e.root, folder))
	}
	return scopes
}

// How a narrowed Job tells a path it owns from one it does not: the path is
// one of the scopes or has one of them as its directory prefix.
func (e *enricher) inScope(relative string) bool {
	if len(e.scopes) == 0 {
		return true
	}
	for _, scope := range e.scopes {
		if relative == scope || strings.HasPrefix(relative, scope+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// When a container may start one more title. A phase with a time limit
// finishes the title it has and starts no other once the limit has passed.
func (e *enricher) mayStartTitle() bool {
	return e.stopStarting.IsZero() || time.Now().Before(e.stopStarting)
}

// Reads one fact's gap out of the local copy of the catalog, with
// the same query the reporter counts the gap with.
func (e *enricher) gaps(ctx context.Context, fact string, now time.Time) ([]string, error) {
	params := gapParams(fact, e.library, now, e.refresh.of(fact))
	if fact == factRatingIMDb {
		// The reporter binds its own pair, and the container binds the pair its
		// environment states.
		copy(params[len(params)-2:], imdbRatingGapParams(e.ratingScope))
	}
	keys, err := e.catalog.queryStrings(ctx, gapQueries[fact], params)
	if err != nil {
		return nil, fmt.Errorf("reading the %s gap of %s: %w", fact, e.library, err)
	}
	return keys, nil
}

// sweepOldTallies deletes this worker's old tally rows where the Job marks
// its start, so the table holds the retention and no more. A sweep that fails
// is logged and never ends the run, because a count is not the work.
func (e *enricher) sweepOldTallies(ctx context.Context, now time.Time) {
	if err := e.catalog.sweepTallies(ctx, e.library, e.worker, now.Add(-tallyRetention)); err != nil {
		e.logf("could not sweep the tallies of %s: %v", e.library, err)
	}
}

// An attempt is recorded whatever the outcome, so a miss is a fact with a
// date and never a hole a fact falls into every run. The entry path is
// relative to the folder that holds the .liken directory, which is how the
// scanner keys it.
func (e *enricher) recordAttempt(folder, fact, entryPath, result string, at time.Time) {
	e.tallies.add(tallyAttempts, 1, "fact", fact, "result", result)
	err := e.writer.updateLikenLedger(folder, fact, func(ledger *likenLedger) {
		ledger.noteAttempt(likenAttempt{Path: entryPath, At: at, Result: result})
	})
	if err != nil {
		e.logf("could not record the %s attempt at %s: %v", fact, e.named(filepath.Join(folder, entryPath)), err)
	}
	e.writeRows(fact, folder, result == attemptFound)
}

// logf writes one line of this Job. An error in the line keeps its cause and
// loses every path and address through opaqueError, because an os error
// names the whole path it failed on and a failed request names the whole
// address it asked.
func (e *enricher) logf(format string, args ...any) {
	if e.log == nil {
		return
	}
	fmt.Fprintf(e.log, "library.liken.sh: "+format+"\n", opaqueErrors(args, e.root)...)
}

// named is a path on the volume, absolute or relative to the root, as a line
// of this Job names it.
func (e *enricher) named(path string) string {
	return opaquePath(e.root, path)
}

// The folder whose .liken directory records a file fact's attempt: the
// folder the walk reads an .nfo file from, which is the title folder even where
// the file is in a movie's extras.
func likenFolderFor(kind, absolute string) (string, string) {
	dir := filepath.Dir(absolute)
	if folder := likenFolderOf(kind, dir); folder != dir {
		return folder, filepath.Join(filepath.Base(dir), filepath.Base(absolute))
	}
	return dir, filepath.Base(absolute)
}

// The folder whose .liken directory holds the entries for the files of one
// directory. For a movie's extras folder, that is the title folder above it.
func likenFolderOf(kind, dir string) string {
	if kind == libraryKindMovies && extrasFolderName(filepath.Base(dir)) != "" {
		return filepath.Dir(dir)
	}
	return dir
}
