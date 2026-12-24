package main

// The bus topic layout. No pod this operator stands holds an API
// credential, so every fact a scanner learns about a library, and
// every choice a person makes on a screen, reaches the control plane
// over the bus. This file builds the topics the pods publish and the
// filters the operator subscribes to, so it is the public contract of
// the bus and the one place another program reads to follow a library
// or to ask for a play.
//
// The broker is the one the media operator runs. Each topic extends a
// base the operator holds as one string, liken/library by default, so
// this operator's tree and the media operator's liken/media tree stay
// disjoint on the same broker. A base that carries a cluster's name so
// several clusters share one broker is a later refinement the string
// already allows.

import (
	"strconv"
	"strings"
)

// defaultTopicBase is the base every topic extends when the operator
// sets none.
const defaultTopicBase = "liken/library"

// The two words an availability topic carries. The reporter names
// its topic as the MQTT Last Will with offline as the payload, and
// publishes online once it connects, so a retained report a killed pod
// left behind does not read as a running reporter.
const (
	availabilityOnline  = "online"
	availabilityOffline = "offline"
)

// The kind at the end of a libraries topic. parseLibraryTopic returns
// one of these so the operator folds a report and an availability
// signal through separate paths.
const (
	libraryStatusKind       = "status"
	libraryAvailabilityKind = "availability"
	libraryRefreshKind      = "refresh"
	libraryTitlesFitKind    = "titles-fit"
	libraryTitlesPlaceKind  = "titles-place"
	storeTotalsKind         = "totals"
)

// Carries one Library's report: its counts, the folders no
// .nfo file identified, and the runs of every worker. The namespace's
// reporter publishes it retained, so an operator that restarts reads the
// current counts back from the broker without waiting for a walk.
func libraryStatusTopic(base, namespace, name string) string {
	return base + "/libraries/" + namespace + "/" + name + "/" + libraryStatusKind
}

// Carries what the last fit of one Library's titles model left
// (titlesfitrun.go). The fit Job publishes it retained, so an operator that
// restarts reads the last fit back from the broker.
func titlesFitTopic(base, namespace, name string) string {
	return base + "/libraries/" + namespace + "/" + name + "/" + libraryTitlesFitKind
}

// The operator's subscription to the last fit of every Library.
func titlesFitFilter(base string) string {
	return base + "/libraries/+/+/" + libraryTitlesFitKind
}

// Carries what the last placing of one Library's end titles did
// (titlesplacerun.go). The placing Job publishes it retained, so an operator
// that restarts reads the last placing back from the broker.
func titlesPlaceTopic(base, namespace, name string) string {
	return base + "/libraries/" + namespace + "/" + name + "/" + libraryTitlesPlaceKind
}

// The operator's subscription to the last placing of every Library.
func titlesPlaceFilter(base string) string {
	return base + "/libraries/+/+/" + libraryTitlesPlaceKind
}

// The per-Library availability topic. No pod publishes it any more,
// because the reporter publishes one availability per namespace. The
// departure still clears it, so a retained message an older scanner
// pod left behind goes with the Library.
func libraryAvailabilityTopic(base, namespace, name string) string {
	return base + "/libraries/" + namespace + "/" + name + "/" + libraryAvailabilityKind
}

// Carries one Library's refresh and retry times, as a JSON object that holds
// a map of fact and RFC 3339 time for each field, the value a Job's
// containers read from LIBRARY_REFRESH. The reporter counts each gap with
// them, and it holds no API credential, so it cannot read the Library. The
// operator publishes the times retained whenever they change, so the report
// follows an edit of spec.refresh or spec.retry with no restart of the
// catalog pod, and a reporter that starts later reads the current times.
func libraryRefreshTopic(base, namespace, name string) string {
	return base + "/libraries/" + namespace + "/" + name + "/" + libraryRefreshKind
}

// The reporter's subscription: the refresh and retry times of every Library in its
// namespace, which are the Libraries its catalog serves.
func libraryRefreshFilter(base, namespace string) string {
	return base + "/libraries/" + namespace + "/+/" + libraryRefreshKind
}

// libraryStatusFilter is the subscription that reaches every Library's
// report, whatever namespace and name it carries. The two plus signs
// are the MQTT single-level wildcards for the namespace and the name.
func libraryStatusFilter(base string) string {
	return base + "/libraries/+/+/" + libraryStatusKind
}

// libraryAvailabilityFilter is the subscription that reaches every
// scanner's availability signal.
func libraryAvailabilityFilter(base string) string {
	return base + "/libraries/+/+/" + libraryAvailabilityKind
}

// Carries online or offline for the namespace's one reporter, the
// container beside the standing catalog agent that publishes every
// library's report.
func catalogAvailabilityTopic(base, namespace string) string {
	return base + "/catalogs/" + namespace + "/" + libraryAvailabilityKind
}

// Carries how many rows each replicated table of the catalog has
// (copytotals.go). The reporter publishes it retained, and each screen
// compares its own copy with it.
func catalogTotalsTopic(base, namespace string) string {
	return base + "/catalogs/" + namespace + "/" + storeTotalsKind
}

// The subscription that reaches every namespace's reporter.
func catalogAvailabilityFilter(base string) string {
	return base + "/catalogs/+/" + libraryAvailabilityKind
}

// Maps an inbound catalogs topic back to the namespace it names,
// so the operator folds one reporter's availability.
func parseCatalogAvailabilityTopic(base, topic string) (namespace string, ok bool) {
	prefix := base + "/catalogs/"
	if !strings.HasPrefix(topic, prefix) {
		return "", false
	}
	parts := strings.Split(strings.TrimPrefix(topic, prefix), "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] != libraryAvailabilityKind {
		return "", false
	}
	return parts[0], true
}

// playRequestKind is the last level of a play request topic. A screen
// pod publishes what a person chose here, because the browser holds
// the catalog and the operator holds the credential that creates a
// Play.
const playRequestKind = "play"

// playRequestTopic carries one Player's play requests. The operator
// sets it on the browser container, because the browser knows neither
// this operator's topic base nor the Player's name.
func playRequestTopic(base, namespace, player string) string {
	return base + "/players/" + namespace + "/" + player + "/" + playRequestKind
}

// playRequestFilter is the subscription that reaches every Player's
// play requests. A media browser of another make that publishes here
// gets the same service.
func playRequestFilter(base string) string {
	return base + "/players/+/+/" + playRequestKind
}

// audienceKind is the last level of a screen's audience topic. It
// names the people in one Player's room, which is not the audience of
// a Play: that one is under plays and the operator writes it.
const audienceKind = "audience"

// audienceTopic carries who is watching on one Player's screen. The
// browser writes it retained and reads it back when it starts, so a
// pod that restarts inside the idle window draws the room it had and
// asks nobody. The operator names the topic and reads none of it.
func audienceTopic(base, namespace, player string) string {
	return base + "/players/" + namespace + "/" + player + "/" + audienceKind
}

// parsePlayRequestTopic maps an inbound play topic back to the Player
// it names. The operator creates a Play only for a Player it serves,
// so the topic is what says which Player asked.
func parsePlayRequestTopic(base, topic string) (namespace, player string, ok bool) {
	prefix := base + "/players/"
	if !strings.HasPrefix(topic, prefix) {
		return "", "", false
	}
	parts := strings.Split(strings.TrimPrefix(topic, prefix), "/")
	if len(parts) != 3 {
		return "", "", false
	}
	namespace, player = parts[0], parts[1]
	if namespace == "" || player == "" || parts[2] != playRequestKind {
		return "", "", false
	}
	return namespace, player, true
}

// parseLibraryTopic maps an inbound libraries topic back to the
// Library it names and the kind of message it carries. The operator
// subscribes to the two filters above, and each wildcard subscription
// carries messages for every Library on one stream, so the topic is
// what says which Library a message belongs to.
func parseLibraryTopic(base, topic string) (namespace, name, kind string, ok bool) {
	prefix := base + "/libraries/"
	if !strings.HasPrefix(topic, prefix) {
		return "", "", "", false
	}
	parts := strings.Split(strings.TrimPrefix(topic, prefix), "/")
	if len(parts) != 3 {
		return "", "", "", false
	}
	namespace, name, kind = parts[0], parts[1], parts[2]
	if namespace == "" || name == "" {
		return "", "", "", false
	}
	if kind != libraryStatusKind && kind != libraryAvailabilityKind && kind != libraryRefreshKind &&
		kind != libraryTitlesFitKind && kind != libraryTitlesPlaceKind {
		return "", "", "", false
	}
	return namespace, name, kind, true
}

// The levels of a work list's topics. A library Job lists the videos a heavy
// fact still needs under missing, one retained message per video, and the
// count of them last (worklist.go).
const (
	workListKind  = "missing"
	workCountKind = "count"
)

// One work list: the Library it belongs to, the heavy fact it lists, and
// the library Job that published it, so the lists of two runs never mix.
type workList struct {
	namespace, library, fact, run string
}

// The topics of one work list, under the base given.
func (l workList) prefix(base string) string {
	return base + "/libraries/" + l.namespace + "/" + l.library + "/" + workListKind + "/" + l.fact + "/" + l.run
}

// The topic of one video of the list, by its index from 0.
func (l workList) itemTopic(base string, index int) string {
	return l.prefix(base) + "/" + strconv.Itoa(index)
}

// The topic of the list's count, which the library Job publishes last.
func (l workList) countTopic(base string) string {
	return l.prefix(base) + "/" + workCountKind
}

// The operator's subscription to the count of every work list. No other
// filter reaches a work list's topics, because each names its levels with +.
func workCountFilter(base string) string {
	return base + "/libraries/+/+/" + workListKind + "/+/+/" + workCountKind
}

// Maps an inbound count topic back to the list it counts.
func parseWorkCountTopic(base, topic string) (workList, bool) {
	prefix := base + "/libraries/"
	if !strings.HasPrefix(topic, prefix) {
		return workList{}, false
	}
	parts := strings.Split(strings.TrimPrefix(topic, prefix), "/")
	if len(parts) != 6 || parts[2] != workListKind || parts[5] != workCountKind {
		return workList{}, false
	}
	list := workList{namespace: parts[0], library: parts[1], fact: parts[3], run: parts[4]}
	if list.namespace == "" || list.library == "" || list.fact == "" || list.run == "" {
		return workList{}, false
	}
	return list, true
}
