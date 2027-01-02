package main

// jobvariables.go names the environment that the operator gives the
// containers of a Library's Jobs, and the reporter. A container has no
// Kubernetes credential, so it learns from these variables alone which Library
// it serves, what the spec of that Library says, and where its volumes are.
// The program that reads them is in programs/.

import (
	"encoding/json"
	"time"
)

// Which Library the container serves, where its volumes are, and how it
// reaches the bus.
const (
	libraryNamespaceVariable = "LIBRARY_NAMESPACE"
	libraryNameVariable      = "LIBRARY_NAME"
	libraryKindVariable      = "LIBRARY_KIND"
	libraryRootVariable      = "LIBRARY_ROOT"
	busAddressVariable       = "LIBRARY_BUS_ADDRESS"
	topicBaseVariable        = "LIBRARY_TOPIC_BASE"
	libraryIgnoreVariable    = "LIBRARY_IGNORE"
	// Where the art claim is mounted, for a franchises scanner alone. Every
	// other kind reads it empty and downloads nothing.
	libraryArtVariable = "LIBRARY_ART"
)

// The directory of the Database's volume, and the file for the marks of a
// walk, which the containers of one Job share.
const (
	catalogDatabaseVariable = "LIBRARY_CATALOG_DATABASE"
	walkMarksVariable       = "LIBRARY_WALK_MARKS"
)

// The folders a Job rescans, in the form the webhook handler maps onto the
// volume. SCAN_PATHS is a JSON list of every folder. SCAN_PATH names the one
// folder of a Job that walks one, so a person's own scanner image that reads
// no list still rescans it, and it is empty for a Job of several folders,
// which such an image reads as a full walk. Both empty is a full walk.
const (
	scanPathVariable  = "SCAN_PATH"
	scanPathsVariable = "SCAN_PATHS"
)

// The value SCAN_PATHS carries for a list of folders, and empty for none.
func scanPathsValue(paths []string) string {
	if len(paths) == 0 {
		return ""
	}
	value, _ := json.Marshal(paths)
	return string(value)
}

// What a container of a library Job runs, and how its counts are named.
const (
	// The facts a phase runs, by name, separated by commas, in the order it
	// runs them.
	libraryFactsVariable = "LIBRARY_FACTS"
	// The worker whose run the container belongs to, and the name of the
	// container in the pod. Both are part of the key of each count the
	// container writes.
	libraryWorkerVariable    = "LIBRARY_WORKER"
	libraryContainerVariable = "LIBRARY_CONTAINER"
	// The Library's spec.refresh and spec.retry as one JSON object, each a map
	// of fact name to an RFC 3339 time.
	libraryRefreshVariable = "LIBRARY_REFRESH"
	// The heavy facts whose work lists the close container publishes,
	// separated by commas, and empty for a Library that runs none.
	libraryWorkListsVariable = "LIBRARY_WORK_LISTS"
	// The household's subtitle languages, most preferred first. The close
	// container reads the subtitle file of the first one it finds to estimate
	// where the credits start.
	librarySubtitleLanguagesVariable = "LIBRARY_SUBTITLE_LANGUAGES"
)

// The directory the phases volume is mounted at, where each phase writes a
// mark when it ends, and the phases that this container waits for, separated
// by commas.
const (
	libraryPhasesVariable     = "LIBRARY_PHASES"
	libraryPhaseNeedsVariable = "LIBRARY_PHASE_NEEDS"
)

// The Job's own name, which its row in the runs table carries.
const jobNameVariable = "JOB_NAME"

// How long a container waits until its machine's copy of the catalog has the
// rows that other machines wrote. The default leaves room for the first copy of
// a whole namespace on a machine that never had one. The failed waits of every
// pod a Job may start fit in libraryJobDeadline, but a last pod that follows
// them has less than an hour for its own work.
const (
	syncTimeoutVariable = "SYNC_TIMEOUT"
	defaultSyncTimeout  = 30 * time.Minute
)

// How long a Job waits until its rows are safe on another machine before it
// fails. The first walk of a library makes all of its rows at once, and the
// agent sends them more slowly than the walk writes them.
const (
	handoffTimeoutVariable = "HANDOFF_TIMEOUT"
	defaultHandoffTimeout  = 30 * time.Minute
)

// walkedBeforeVariable is "true" in a Job of a library whose last full walk
// ended well and is safe on other machines (walkedBefore). A Job without it is
// on the first walk, which posts no webhook and removes no file.
const walkedBeforeVariable = "LIBRARY_WALKED_BEFORE"
