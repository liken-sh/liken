package main

// closerun.go is the close container of a library Job. It starts with the
// phases and does no work on titles. It writes the run's start first, so
// the operator reads a run in flight from the moment the Job starts. It
// then waits for its copy of the catalog to catch up and for the mark of
// every phase the Job includes, removes the stale partial files the scan
// found, the outputs of gone videos and the stale temporaries beside the
// media (orphans.go), and the ledgers of the .liken directory at the
// library root (rootliken.go), derives the Library's set rows and mark
// estimates (markestimaterows.go), publishes the work list of each heavy
// fact the Library runs (worklist.go), writes the one finished runs row,
// and waits for a catalog pod to confirm it. Every container of the Job
// writes through the one agent, so that confirmation covers every row the
// Job wrote. Last, it posts the walk to the Library's webhooks
// (webhookpost.go).

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"
)

// The role the close container runs, and its container name.
const closeMode = "close"

// The variable that names the heavy facts whose work lists the close
// container publishes, separated by commas. A Library that runs none names
// none.
const libraryWorkListsVariable = "LIBRARY_WORK_LISTS"

// The close container: the phase environment every container reads, how
// long it waits to be confirmed, and the heavy facts whose lists it
// publishes on the broker it dials.
type closeRun struct {
	*enricher
	handoffTimeout time.Duration
	workLists      []string
	// The most videos each heavy fact's list takes, for the facts whose
	// block sets videosPerJob (worklistlength.go).
	listLengths map[string]int
	// Whether the Library runs the titles fact. The container deletes the
	// placements of a Library that does not.
	placesTitles bool
	// The household's subtitle languages, which choose the subtitle file
	// each mark estimate reads.
	subtitleLanguages []string
	base              string
	dial              func(context.Context) (net.Conn, error)
	// The addresses the Library posts its walks to, and none for a Library
	// that names none.
	webhooks webhookPoster
}

// The role's whole program. A Job no catalog pod confirms fails, so its rows
// stay on its claim and the retry carries them.
func runClose() {
	stopped, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	run, err := newCloseRun(os.Stdout)
	if err != nil {
		fmt.Fprintf(os.Stderr, "library.liken.sh: %v\n", err)
		stop()
		os.Exit(1)
	}
	if err := run.runJob(stopped); err != nil {
		run.logf("the library job failed: %v", err)
		stop()
		os.Exit(1)
	}
}

// The container reads everything it needs from its environment, as every
// phase container does.
func newCloseRun(log io.Writer) (*closeRun, error) {
	work, err := newEnricher(log)
	if err != nil {
		return nil, err
	}
	bus := busEndpointOf(os.Getenv(busAddressVariable), os.Getenv(topicBaseVariable))
	return &closeRun{
		enricher:          work,
		handoffTimeout:    handoffTimeout(os.Getenv(handoffTimeoutVariable)),
		workLists:         commaNames(os.Getenv(libraryWorkListsVariable)),
		listLengths:       parseWorkListLengths(os.Getenv(libraryWorkListLengthsVariable)),
		placesTitles:      slices.Contains(commaNames(os.Getenv(libraryWorkListsVariable)), factTitles),
		subtitleLanguages: commaNames(os.Getenv(librarySubtitleLanguagesVariable)),
		base:              bus.base,
		dial:              bus.dial,
		webhooks:          newWebhookPoster(),
	}, nil
}

// The start, the wait for every phase, the sets, the work lists, and the
// hand-off. A phase that failed does not fail the Job: its failure goes into
// the runs row, and its gaps stay open for the next Job.
//
// The lists go after every phase has ended, so each one reads the gap after
// the probe has measured the lengths this Job found. They go before the
// finished runs row, because the operator starts a worker when it reads that
// row, and the worker reads the list. A list that did not publish is a
// failure in the runs row, and the operator starts no worker on it.
func (r *closeRun) runJob(ctx context.Context) error {
	run := libraryRun{Worker: workerEnrich, Job: r.job, Started: time.Now().UTC()}
	if _, _, err := r.catalog.UpsertRun(ctx, r.library, run); err != nil {
		return fmt.Errorf("writing the run of %s: %w", r.library, err)
	}
	r.sweepOldTallies(ctx, run.Started)

	// The sets, the estimates, and the work lists below come from this copy,
	// so a Job whose copy did not catch up derives and hands off nothing.
	if err := r.awaitCatalogSync(ctx); err != nil {
		return err
	}
	failures, err := r.awaitPhases(ctx)
	if err != nil {
		return err
	}
	r.sweepStalePartials(time.Now())
	r.sweepOrphans(time.Now())
	r.removeRootLiken()
	if r.kind == libraryKindMovies {
		if err := deriveLibrarySets(ctx, r.catalog, r.library); err != nil {
			r.logf("could not derive the sets of %s: %v", r.library, err)
			failures = append(failures, "the sets: "+err.Error())
		}
	}
	if !r.placesTitles {
		if err := r.catalog.deleteTitlesPlacements(ctx, r.library); err != nil {
			r.logf("could not delete the placements of %s: %v", r.library, err)
			failures = append(failures, "the placements: "+err.Error())
		}
	}
	if err := deriveMarkEstimates(ctx, r.catalog, r.library, r.subtitleLanguages); err != nil {
		r.logf("could not derive the mark estimates of %s: %v", r.library, err)
		failures = append(failures, "the mark estimates: "+err.Error())
	}
	for _, fact := range r.workLists {
		if err := r.publishWorkList(ctx, fact); err != nil {
			r.logf("could not publish the %s work list of %s: %v", fact, r.library, err)
			failures = append(failures, "the "+fact+" work list: "+err.Error())
		}
	}
	run.Finished = time.Now().UTC()
	// The failure reaches the Library's log word for word, so a path in it
	// turns opaque here, where the root is known.
	run.Failure = opaqueText(strings.Join(failures, "; "), r.root)
	if err := handOff(ctx, r.catalog, r.library, run, r.log, r.handoffTimeout); err != nil {
		return err
	}
	r.postWebhooks(ctx, run)
	return nil
}

// Waits until every phase of the Job has ended, and returns the failures the
// failed phases wrote. A container with no phases volume waits for nothing.
func (r *closeRun) awaitPhases(ctx context.Context) ([]string, error) {
	if r.board == nil {
		return nil, nil
	}
	wake, stop, err := r.wakes(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer stop()
	for !r.needsEnded(ctx) {
		if err := r.awaitWake(ctx, wake); err != nil {
			return nil, err
		}
	}
	_, failures := r.board.allEnded(r.needs)
	return failures, nil
}

// One fact's gap, read from this Job's copy of the catalog and published on
// the bus as the list the fact's worker works. A Job narrowed to some folders
// still lists the whole Library, because the list replaces the one before
// it. An empty gap publishes nothing, and the operator clears the list
// before it.
func (r *closeRun) publishWorkList(ctx context.Context, fact string) error {
	items, err := r.catalog.workItems(ctx, fact, r.library, time.Now().UTC(), r.refresh.of(fact))
	if err != nil {
		return err
	}
	if len(items) == 0 {
		r.logf("the %s gap is empty, so there is no list to publish", fact)
		return nil
	}
	listed := listedItems(items, r.listLengths[fact])
	if len(listed) < len(items) {
		r.logf("the %s gap holds %s, so the list takes %d of them", fact, counted(len(items), "video"),
			len(listed))
	}
	items = listed
	ctx, cancel := context.WithTimeout(ctx, r.handoffTimeout)
	defer cancel()
	namespace, name, _ := strings.Cut(r.library, "/")
	session, err := openBusSession(ctx, r.dial, busClientID(closeMode, namespace, r.job+"-"+fact))
	if err != nil {
		return err
	}
	defer session.close()
	list := workList{namespace: namespace, library: name, fact: fact, run: r.job}
	if err := publishWorkList(session, r.base, list, items); err != nil {
		return err
	}
	r.logf("published the %s list: %s", fact, counted(len(items), "video"))
	return nil
}
