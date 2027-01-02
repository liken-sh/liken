package main

// The messages about plays between the operator and the recorder, which
// keeps the watch history of a namespace. The recorder is the mode progress of
// programs/. It holds no Kubernetes credential, and the operator never opens
// the store, so every fact that crosses between them crosses the bus. The crate
// progress/ has the recorder's side, and the messages of the screens and of
// Jellyfin that the operator does not read.
//
// The flow of one Play. The operator publishes the audience: who
// watched, and the work's aliases. The playback pod's sidecar
// publishes the position on media-operator's own status topic. The
// recorder joins the two into rows and publishes what it
// recorded. When the Play ends, the operator publishes its final
// status off the API, the recorder records it and marks the row
// ended, and the operator reads that mark to release the Play's
// finalizer. Every one of these messages is retained, so a restart on
// either side reads the current state back from the broker.

import "strings"

// The base of media-operator's topic tree, which the recorder
// reads for each Play's position. liken/media is media-operator's
// default, and the variable moves it with that operator's own setting.
const (
	mediaTopicBaseVariable = "LIBRARY_MEDIA_TOPIC_BASE"
	defaultMediaTopicBase  = "liken/media"
)

// The kinds under a Play's topic and a person's topic in this
// operator's tree.
const (
	playAudienceKind    = "audience"
	playFinalKind       = "final"
	playRecordedKind    = "recorded"
	personForgetKind    = "forget"
	personForgottenKind = "forgotten"
)

// playAudience is what the operator knows about a Play that the
// recorder cannot read for itself: the Player it ran on, the
// people who watched, and the work's aliases.
// The operator publishes it retained under the Play's audience topic
// as soon as the Play exists, and republishes it on every pass the
// Play is seen, so a recorder that starts late reads it back.
type playAudience struct {
	PlayUID string `json:"playUID,omitempty"`
	Attempt int64  `json:"attempt,omitempty"`
	Pod     string `json:"pod,omitempty"`
	// The Player the Play ran on, so a Play with no people still has
	// a row a screen can show.
	Player string `json:"player"`
	// The Library the items came from, as its name, or empty for a
	// Play this operator did not create.
	Library string `json:"library,omitempty"`
	// The people who watched, as Person names, from the Play's owner
	// references. Empty for a Play nobody claimed.
	People []string `json:"people,omitempty"`
	// The work's ids by provider, from the Play's alias annotations:
	// {"tmdb": "2101", "imdb": "tt9002101"}.
	Aliases map[string]string `json:"aliases,omitempty"`
	// The season and episode numbers for an episode, and 0 for a work
	// that has none.
	Season  int `json:"season,omitempty"`
	Episode int `json:"episode,omitempty"`
	// Every credits mark of the Play's first item, in seconds, from the
	// Play's presentation. The jellyfin role reads it for the watched
	// rule, and a work whose file has no mark has none.
	Credits []creditsSpan `json:"credits,omitempty"`
}

// One credits span, in seconds from the start of the file. An absent start
// is the start of the file, and an absent end is its end.
type creditsSpan struct {
	Start *float64 `json:"start,omitempty"`
	End   *float64 `json:"end,omitempty"`
}

// playFinal is a Play's last status, read off the API by the operator
// once the Play's phase is Finished or Failed. It closes the gap the
// bus leaves: a recorder that was down for the last report of a
// film still records where the film ended. The positions are H:MM:SS
// as the Play status carries them.
type playFinal struct {
	PositionVersion string `json:"positionVersion,omitempty"`
	PlayUID         string `json:"playUID,omitempty"`
	Attempt         int64  `json:"attempt,omitempty"`
	Pod             string `json:"pod,omitempty"`
	Phase           string `json:"phase"`
	Item            int    `json:"item"`
	Position        string `json:"position"`
	Duration        string `json:"duration"`
}

// playRecorded is what the recorder wrote last for one Play. The
// operator releases the Play's finalizer only when Ended is true, so
// a Play is never deleted before its last position is in the store.
type playRecorded struct {
	PositionVersion string `json:"positionVersion,omitempty"`
	PlayUID         string `json:"playUID,omitempty"`
	Attempt         int64  `json:"attempt,omitempty"`
	Duration        string `json:"duration,omitempty"`
	Item            int    `json:"item"`
	Position        string `json:"position"`
	Ended           bool   `json:"ended"`
	// The time of the write, RFC 3339 in UTC.
	At string `json:"at"`
}

// The alias annotations on a Play, one per provider, and the two
// number annotations an episode carries beside them. The operator
// writes them when it creates a Play, and reads them back off any
// Play it sees, so a Play created by hand with the same annotations is
// recorded the same way.
const (
	aliasAnnotationPrefix = "library.liken.sh/alias."
	seasonAnnotation      = "library.liken.sh/season"
	episodeAnnotation     = "library.liken.sh/episode"
	// The Library the items came from, by name. The audience carries
	// it, so a row in the store names the library that holds the item
	// without a read of the catalog.
	libraryAnnotation = "library.liken.sh/library"
)

// The finalizer the operator holds on a Play until its last position
// is recorded, and on a Person until their rows are gone from every
// namespace's store.
const progressFinalizer = "library.liken.sh/progress"

// Carries the audience of one Play. Retained; the operator publishes
// and clears it.
func playAudienceTopic(base, namespace, name string) string {
	return base + "/plays/" + namespace + "/" + name + "/" + playAudienceKind
}

// The branch every topic of one namespace's plays is under. The media
// browser takes it in its environment and names each mark under it.
func playsBranch(base, namespace string) string {
	return base + "/plays/" + namespace
}

// The branch every recommendation of one namespace is under. The media
// browser takes it in its environment and names each press under it.
func recommendationsBranch(base, namespace string) string {
	return base + "/recommendations/" + namespace
}

// Carries the last status of an ended Play. Retained; the operator
// publishes and clears it.
func playFinalTopic(base, namespace, name string) string {
	return base + "/plays/" + namespace + "/" + name + "/" + playFinalKind
}

// Carries what the recorder last wrote for one Play. Retained;
// the recorder publishes it, and the operator clears it with the
// other two when it releases the Play.
func playRecordedTopic(base, namespace, name string) string {
	return base + "/plays/" + namespace + "/" + name + "/" + playRecordedKind
}

// Reaches what every recorder wrote, in every namespace.
func playRecordedFilter(base string) string {
	return base + "/plays/+/+/" + playRecordedKind
}

// Carries the operator's request to forget one person, to every
// namespace's recorder at once. Retained, with an empty payload
// as the clear. A person is cluster-scoped, so the topic has no
// namespace.
func personForgetTopic(base, person string) string {
	return base + "/people/" + person + "/" + personForgetKind
}

// Carries one namespace's answer that the person's rows are gone.
// Retained; the recorder publishes it, and the operator clears
// it with the request once every namespace has answered.
func personForgottenTopic(base, person, namespace string) string {
	return base + "/people/" + person + "/" + personForgottenKind + "/" + namespace
}

// Reaches the answers of every recorder.
func personForgottenFilter(base string) string {
	return base + "/people/+/" + personForgottenKind + "/+"
}

// Carries online or offline for one namespace's recorder. Retained, with offline
// as the Last Will, so a killed pod does not read as a running role.
func progressAvailabilityTopic(base, namespace string) string {
	return base + "/progress/" + namespace + "/" + libraryAvailabilityKind
}

// Carries how many rows each table of the progress store has
// (copytotals.go). The recorder publishes it retained, and each screen
// compares its own copy with it.
func progressTotalsTopic(base, namespace string) string {
	return base + "/progress/" + namespace + "/" + storeTotalsKind
}

// Carries whether a recorder has its Database (progressStoreReport).
// Retained.
func progressStoreTopic(base, namespace string) string {
	return base + "/progress/" + namespace + "/" + progressStoreKind
}

const progressStoreKind = "store"

func parseProgressStoreTopic(base, topic string) (namespace string, ok bool) {
	rest, found := strings.CutPrefix(topic, base+"/progress/")
	if !found {
		return "", false
	}
	namespace, found = strings.CutSuffix(rest, "/"+progressStoreKind)
	return namespace, found && namespace != "" && !strings.Contains(namespace, "/")
}

// parsePlayTopic reads the namespace, the Play name, and the kind out
// of a topic under either tree's plays branch. It answers ok false for
// any other shape.
func parsePlayTopic(base, topic string) (namespace, name, kind string, ok bool) {
	rest, found := strings.CutPrefix(topic, base+"/plays/")
	if !found {
		return "", "", "", false
	}
	parts := strings.Split(rest, "/")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return "", "", "", false
	}
	return parts[0], parts[1], parts[2], true
}

// parsePersonTopic reads the person and, for a forgotten message, the
// namespace out of a topic under the people branch. The namespace is
// empty for a forget request.
func parsePersonTopic(base, topic string) (person, kind, namespace string, ok bool) {
	rest, found := strings.CutPrefix(topic, base+"/people/")
	if !found {
		return "", "", "", false
	}
	parts := strings.Split(rest, "/")
	switch {
	case len(parts) == 2 && parts[1] == personForgetKind && parts[0] != "":
		return parts[0], parts[1], "", true
	case len(parts) == 3 && parts[1] == personForgottenKind && parts[0] != "" && parts[2] != "":
		return parts[0], parts[1], parts[2], true
	}
	return "", "", "", false
}
