package main

// The wire types are hand-written, the way liken and the sibling
// operators write theirs. The Kubernetes API is HTTPS that serves
// JSON, and importing client-go for a dozen structs brings informers,
// work queues, and a release cadence this program does not use. Each
// type carries only the fields this operator reads or writes; the API
// server fills in the rest.

import (
	"encoding/json"
	"slices"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
)

// The group this operator serves, and the core group it writes
// into: a Library becomes ordinary Jobs and their ordinary pods, so
// any tool that reads them reads what a Library became.
const (
	libraryAPIVersion = "library.liken.sh/v1alpha1"
	podAPIVersion     = "v1"
)

// The group media-operator serves. This operator reads Players from it
// and writes none, so the group appears here for the read path alone.
const playerAPIVersion = "media.liken.sh/v1alpha1"

// The taint key a cluster owner sets on a machine that exists to drive
// one screen. The key belongs to media-operator's vocabulary, because
// the Player is media's object, and it appears here beside the group
// for the same reason.
const playerTaintKey = "media.liken.sh/player"

// The group people-operator serves. A Person is a subject of the whole
// cluster, and this operator holds a finalizer on each one and writes
// nothing else.
const personAPIVersion = "people.liken.sh/v1alpha1"

// The one kind this operator names in an owner reference and reads
// back off a Play. A Play's owners are the people who watched it,
// which is what an audience is.
const personKind = "Person"

// The finalizer this operator holds on every Library. It keeps a
// deleted Library open until the departure in depart.go has swept
// the library's rows out of every surviving agent's catalog. The
// name is in this operator's own group, so the finalizer says which
// controller answers for it.
const libraryFinalizer = "library.liken.sh/cleanup-library"

// Release 2026.08.31-004 named the finalizer sweep. The operator
// still reads that name so a Library which adopted it under that
// release swaps to the current name on a pass, and deletes instead
// of sticking on a finalizer nothing releases.
const formerLibraryFinalizer = "library.liken.sh/sweep"

// ObjectMeta carries what this operator reads or writes: name and
// namespace for the URL, resourceVersion for the conditional write,
// uid with ownerReferences so the garbage collector takes a scanner
// pod with its Library, and labels so one watch selects every scanner
// pod in the cluster.
//
// Annotations carry the template hash the operator stamps on a scanner
// pod, which is how a pass tells a live pod from the pod it would
// build now. deletionTimestamp is set by the API server on an object
// on its way out, and a pod with one set is left alone until the
// delete completes. finalizers is here because the operator holds a
// Library open past the delete request, and that window is where the
// departure in depart.go sweeps the catalog. generateName is the prefix
// the API server mints a name from; a Play carries it in place of a
// name, because every start of a title is its own Play and the operator
// keeps no record of what it created.
type ObjectMeta struct {
	Name              string            `json:"name,omitempty"`
	GenerateName      string            `json:"generateName,omitempty"`
	Namespace         string            `json:"namespace,omitempty"`
	UID               string            `json:"uid,omitempty"`
	Generation        int64             `json:"generation,omitempty"`
	ResourceVersion   string            `json:"resourceVersion,omitempty"`
	Labels            map[string]string `json:"labels,omitempty"`
	Annotations       map[string]string `json:"annotations,omitempty"`
	Finalizers        []string          `json:"finalizers,omitempty"`
	DeletionTimestamp string            `json:"deletionTimestamp,omitempty"`
	OwnerReferences   []OwnerReference  `json:"ownerReferences,omitempty"`
	// The API server writes the time it created the object. The wait
	// before a pod that the kubelet ended is replaced counts from it
	// (endedpods.go).
	CreationTimestamp time.Time `json:"creationTimestamp,omitzero"`
}

// Deleting reports that somebody asked for this object's deletion.
// The API server does not remove an object that carries a finalizer;
// it writes the deletion timestamp instead, and that window is where
// the departure runs.
func (m ObjectMeta) deleting() bool { return m.DeletionTimestamp != "" }

// Holds reports whether this object carries the named finalizer.
func (m ObjectMeta) holds(finalizer string) bool {
	return slices.Contains(m.Finalizers, finalizer)
}

// With answers the finalizer list with one added, and without
// answers it with one removed. Both answer a new slice, because the
// caller's copy is the object as the server has it, and a patch that
// fails must leave that copy alone.
func (m ObjectMeta) with(finalizer string) []string {
	if m.holds(finalizer) {
		return m.Finalizers
	}
	return append(slices.Clone(m.Finalizers), finalizer)
}

func (m ObjectMeta) without(finalizers ...string) []string {
	kept := []string{}
	for _, held := range m.Finalizers {
		if !slices.Contains(finalizers, held) {
			kept = append(kept, held)
		}
	}
	return kept
}

// An ownerReference ties an object's life to its owner's: the garbage
// collector deletes the owned object when the owner goes, which is
// this operator's whole teardown. Controller is true because exactly
// one thing manages each owned object; there is no blockOwnerDeletion,
// because nothing here needs the owner to wait.
type OwnerReference struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	Name       string `json:"name"`
	UID        string `json:"uid"`
	Controller bool   `json:"controller"`
}

// A list's own resourceVersion is the revision of the whole
// collection, which is what a watch resumes from.
type ListMeta struct {
	ResourceVersion string `json:"resourceVersion,omitempty"`
}

// The longest name a Library, a Catalog, a MetadataProvider, or a Player
// may take, which each CRD enforces. The operator builds the names of the
// Jobs, pods, Services, and claims it creates from these names, and
// Kubernetes limits some of them to 63 characters: a Job name, the
// hostname <job>-<index> of an Indexed Job's pod, a Service name, and a
// label value, which every per-node claim's name becomes. Past those
// limits, the API server refuses the object, and the operator can never
// create it.
const maxNameLength = 32

// A Library is a volume of media of one kind. The operator reads the
// spec and writes the status: the spec is what a person declared, and
// the status is what the volume resolved to and what the scanner
// reports.
type Library struct {
	APIVersion string        `json:"apiVersion,omitempty"`
	Kind       string        `json:"kind,omitempty"`
	Metadata   ObjectMeta    `json:"metadata"`
	Spec       LibrarySpec   `json:"spec"`
	Status     LibraryStatus `json:"status"`
}

type LibraryList struct {
	Metadata ListMeta  `json:"metadata"`
	Items    []Library `json:"items"`
}

// A Library names its storage, its kind, and the settings for that
// kind. The settings blocks are pointers because their presence is the
// declaration: the block that matches the kind is there and no other,
// and the CRD's own rule refuses any other combination.
type LibrarySpec struct {
	Storage LibraryStorage   `json:"storage"`
	Kind    string           `json:"kind"`
	Movies  *LibrarySettings `json:"movies,omitempty"`
	Series  *LibrarySettings `json:"series,omitempty"`
	// Franchises is the settings block of the franchises kind: the image
	// every block carries, and the art claim that this kind alone names.
	Franchises *LibraryFranchises `json:"franchises,omitempty"`

	// The metadata providers to ask about a title, in the order they
	// are asked. Enrichment reads the list; nothing acts on it yet.
	Sources []string `json:"sources,omitempty"`

	// The languages this library prefers, most preferred first, as tags such as
	// en or en-US. Enrichment ranks a provider's answers by them, ahead of the
	// household's own list.
	Languages []string `json:"languages,omitempty"`

	// The path components the walk skips, wherever they sit under the
	// library root. An owner names the junk their storage keeps, such as
	// a recycle bin or a staging folder, because no fixed list can
	// anticipate every volume's layout.
	Ignore []string `json:"ignore,omitempty"`

	// One time per fact, by the names status.gaps uses: an attempt
	// this fact made before that time does not count, so every title
	// is in that fact's gap again and the fact asks a provider again
	// and rewrites its own files and rows in place.
	// Nothing is deleted, and a fact this map does not name is
	// untouched.
	Refresh map[string]time.Time `json:"refresh,omitempty"`

	// One time per fact, by the names status.gaps uses: an attempt of
	// this fact made before that time whose result is not found does not
	// count, so each title the fact missed or failed on is in that fact's
	// gap again. A found attempt still counts, so the titles the fact
	// answered stay as they are. Nothing is deleted.
	Retry map[string]time.Time `json:"retry,omitempty"`

	// How often the full walk runs.
	Scan LibraryScan `json:"scan,omitzero"`

	// Whether this library builds the thumbnail sheets a scrub bar reads, which
	// costs hours of CPU over a whole library on the first run.
	Trickplay LibraryTrickplay `json:"trickplay,omitzero"`

	// Whether this library pulls one trailer file beside each title from the
	// links the trailer fact recorded.
	Trailers LibraryTrailers `json:"trailers,omitzero"`

	// Whether this library finds which credited people are on screen at each
	// second of its features, which decodes every frame of every feature once.
	Appearances LibraryAppearances `json:"appearances,omitzero"`

	// Whether this library reads the text on screen in the last minutes of
	// each video, which decodes those minutes of every video once.
	Titles LibraryTitles `json:"titles,omitzero"`

	// Whether this library measures from the tiles of its films which of them
	// are in black and white.
	Color LibraryColor `json:"color,omitzero"`
	// Whether this library writes the words spoken in its videos as text files
	// that a screen can search.
	Dialogue LibraryDialogue `json:"dialogue,omitzero"`

	// The addresses a walk Job posts to after it adds or replaces a video,
	// with every title it changed (webhookpost.go).
	Webhooks []LibraryWebhook `json:"webhooks,omitempty"`

	// The resources of each container this Library's Jobs run, by the
	// container's name in the pod. A field the Library leaves out keeps
	// the number the operator's build uses (containerresources.go).
	Containers LibraryContainers `json:"containers,omitzero"`
}

// One address a Library posts its walks to, and the Secret key the request
// carries as a bearer token, where the receiver checks one.
type LibraryWebhook struct {
	URL       string        `json:"url"`
	SecretRef *SecretKeyRef `json:"secretRef,omitempty"`
}

// The trailers block of the spec, off unless the owner turns it on.
type LibraryTrailers struct {
	Enabled bool `json:"enabled,omitempty"`
}

// The dialogue block of the spec, on unless the owner turns it off, because
// the fact asks no provider and reads a few megabytes of each video.
type LibraryDialogue struct {
	Enabled *bool `json:"enabled,omitempty"`
}

func (d LibraryDialogue) runs() bool { return d.Enabled == nil || *d.Enabled }

// The trickplay block of the spec, off unless the owner turns it on.
type LibraryTrickplay struct {
	Enabled bool `json:"enabled,omitempty"`

	// The ResourceClaimTemplate in the Library's namespace that the trickplay
	// worker's pod claims its render node from (gpuclaim.go). Unset, the
	// worker carries no claim and decodes in software.
	GPUResourceClaimTemplate string `json:"gpuResourceClaimTemplate,omitempty"`

	// How many pods the trickplay worker runs at once, each on its own share
	// of the list. The CRD defaults it to 1.
	Parallelism int `json:"parallelism,omitempty"`

	// The most videos of the gap that one trickplay worker Job takes. Unset,
	// it is 0, and the list takes the whole gap up to maxWorkListLength.
	VideosPerJob int `json:"videosPerJob,omitempty"`
}

// The appearances block of the spec, off unless the owner turns it on.
type LibraryAppearances struct {
	Enabled bool `json:"enabled,omitempty"`

	// The ResourceClaimTemplate in the Library's namespace that the
	// appearances worker's pod claims its GPU from, to decode the video and
	// to run the face models (gpuclaim.go). Unset, the worker carries no
	// claim and does both on the CPU.
	GPUResourceClaimTemplate string `json:"gpuResourceClaimTemplate,omitempty"`

	// How many pods the appearances worker runs at once, each on its own
	// share of the list. The CRD defaults it to 1.
	Parallelism int `json:"parallelism,omitempty"`

	// The most videos of the gap that one appearances worker Job takes.
	// Unset, it is 0, and the list takes the whole gap up to
	// maxWorkListLength.
	VideosPerJob int `json:"videosPerJob,omitempty"`
}

// The titles block of the spec, off unless the owner turns it on.
type LibraryTitles struct {
	Enabled bool `json:"enabled,omitempty"`

	// The ResourceClaimTemplate in the Library's namespace that the titles
	// worker's pod claims its render node from, to decode the video
	// (gpuclaim.go). Unset, the worker carries no claim and decodes in
	// software. The text models run on the CPU with or without it.
	GPUResourceClaimTemplate string `json:"gpuResourceClaimTemplate,omitempty"`

	// How many pods the titles worker runs at once, each on its own share
	// of the list. The CRD defaults it to 1.
	Parallelism int `json:"parallelism,omitempty"`

	// The most videos of the gap that one titles worker Job takes. Unset, it
	// is 0, and the list takes the whole gap up to maxWorkListLength.
	VideosPerJob int `json:"videosPerJob,omitempty"`
}

// The schedule the Library's full walk runs on, as a cron expression
// in the form a CronJob takes. The operator reads it with the CronJob
// controller's own parser and starts the walk itself.
type LibraryScan struct {
	Schedule string `json:"schedule,omitempty"`
}

// Once an hour, which is the interval a library with a webhook
// needs as a backstop and a library with none can live on.
const defaultScanSchedule = "0 * * * *"

// The schedule the walks follow: the Library's own, or the
// default when it names none. The CRD defaults the field, so a Library
// from the API server always carries one, and this answers for the ones
// built in this program.
func (s LibrarySpec) scanSchedule() string {
	if s.Scan.Schedule != "" {
		return s.Scan.Schedule
	}
	return defaultScanSchedule
}

// The kinds of media a Library holds. Each one names a settings block
// on the spec and a scanner to run, and a new kind is a new block
// beside the ones here.
const (
	libraryKindMovies = "movies"
	libraryKindSeries = "series"
	// A franchises library walks the franchise.yaml files on its storage
	// claim, and writes the art it downloads into the second claim that
	// its settings block names.
	libraryKindFranchises = "franchises"
)

// Settings is the block that matches the kind, which is the block the
// scanner receives. Keeping the choice here keeps the Go side and the
// CRD's rule saying the same thing, so a new kind is one more case
// here and one more clause there.
func (s LibrarySpec) settings() *LibrarySettings {
	switch s.Kind {
	case libraryKindMovies:
		return s.Movies
	case libraryKindSeries:
		return s.Series
	case libraryKindFranchises:
		if s.Franchises == nil {
			return nil
		}
		return &s.Franchises.LibrarySettings
	}
	return nil
}

// artClaim is the claim a franchises scan writes its art into, and empty
// for every other kind. The checkout is read-only, so the art has to land
// on a claim of its own.
func (s LibrarySpec) artClaim() string {
	if s.Kind != libraryKindFranchises || s.Franchises == nil {
		return ""
	}
	return s.Franchises.Art.Claim
}

// screenClaim is the claim that holds the files a screen reads: the art
// claim of a franchises library, and the storage claim of every other
// kind. The screen pod, the play request, and the library Job all ask it,
// so no one of them decides the question on its own.
func (s LibrarySpec) screenClaim() string {
	if claim := s.artClaim(); claim != "" {
		return claim
	}
	return s.Storage.Claim
}

// screenRoot is the directory inside the screen's claim that holds this
// library's files. The storage root applies to the storage claim alone,
// and the art of a franchises library lands at the root of its own claim,
// so a screen and a play reference read the art from there.
func (s LibrarySpec) screenRoot() string {
	if s.artClaim() != "" {
		return "/"
	}
	return s.Storage.Root
}

// LibraryStorage is the volume and the directory inside it. Every kind
// mounts the claim read-only, a franchises library included, because the
// claim holds the truth the scan walks and the scan writes nothing to it.
// The operator reads the PersistentVolume behind the claim for the
// volume's kind and address.
type LibraryStorage struct {
	Claim string `json:"claim,omitempty"`

	// The directory inside the claim this library starts at, always an
	// absolute path from the root of the volume. The CRD defaults it
	// to / and refuses a relative path, so the scanner takes this
	// field as it stands.
	Root string `json:"root,omitempty"`
}

// LibrarySettings is the one setting every kind's block carries. The
// movies and series blocks are this struct alone, and the franchises block
// embeds it beside the art claim.
type LibrarySettings struct {
	// The scanner image to run in place of the one the project ships
	// for the kind, which is how a person supplies a scanner of their
	// own. Empty means the operator's own image.
	Image string `json:"image,omitempty"`
}

// LibraryFranchises is the settings block of the franchises kind: the
// image every block carries, and the art claim that this kind alone names.
// The CRD requires the art claim, because a franchises scan always
// downloads art and the checkout cannot take it.
type LibraryFranchises struct {
	LibrarySettings
	Art LibraryArt `json:"art,omitzero"`
}

// LibraryArt names the writable claim, in the Library's namespace, that a
// franchises scan downloads the art into. It is the claim a screen mounts
// for this library, because the art is what a screen reads of a franchise.
type LibraryArt struct {
	Claim string `json:"claim,omitempty"`
}

// LibraryRequests is the CPU and memory a pod asks for, summed over its
// containers.
type LibraryRequests struct {
	CPU    string `json:"cpu,omitempty"`
	Memory string `json:"memory,omitempty"`
}

// LibraryStatus is what the operator reports on a Library: the volume
// the claim resolved to, the scanner's report, the pod that runs the
// scanner, and the conditions.
//
// The counts carry no omitempty. A library of zero titles is a
// real answer, and a column that reads 0 says it, where an omitted
// field reads as nothing at all. The conditions say whether a report
// arrived.
//
// RemovedLastSweep is the count of catalog rows the scanner's last full
// sweep removed, folded from the bus report. A partial walk that pruned
// too much shows here, so a mass delete is visible without a shell.
type LibraryStatus struct {
	Volume *LibraryVolume `json:"volume,omitempty"`
	// Phase says what the scanner is doing, in one word a person reads at
	// a glance: one of the four values below. Where Ready is the condition a
	// program matches on, Phase is the sentence a person reads.
	Phase        string `json:"phase,omitempty"`
	Titles       int    `json:"titles"`
	Unidentified int    `json:"unidentified"`
	// Items is how many item rows the catalog holds for this library,
	// across the movies, series, and episodes tables, and Files how many
	// file rows. Both are the catalog's own counts, read after the prune,
	// so they describe what a screen can read and not what one walk saw.
	Items            int       `json:"items"`
	Files            int       `json:"files"`
	RemovedLastSweep int       `json:"removedLastSweep"`
	LastWalk         time.Time `json:"lastWalk,omitzero"`
	LastChange       time.Time `json:"lastChange,omitzero"`
	// One entry per worker, from the reporter: the Job that ran
	// last for that worker and when it finished.
	Runs []libraryStatusRun `json:"runs,omitempty"`
	// Gaps is one count per fact of the rows that fact has left to fill.
	// Waiting is the titles whose identity ended in candidates for a person to
	// choose from, and Unresolved the titles TMDb could not name. All three
	// are the reporter's own numbers.
	Gaps       map[string]int `json:"gaps,omitempty"`
	Waiting    int            `json:"waiting"`
	Unresolved int            `json:"unresolved"`
	// The titles a fact left because another writer holds the element group it
	// writes. The repair is to stop that writer for this library.
	Fights int `json:"fights"`
	// Webhook is the URL of this Library's webhook endpoint on the
	// operator, the address a person gives to Radarr, Sonarr, or
	// Jellyfin.
	Webhook string `json:"webhook,omitempty"`
	// PodRequests is the CPU and memory the pod of this Library's newest
	// Job asks for, summed over its containers. A request is what the
	// scheduler places a pod by, and a Job's pod holds a dozen containers,
	// so this is the number a person reads after changing
	// spec.containers.
	PodRequests *LibraryRequests `json:"podRequests,omitempty"`
	// Sources is one entry per name in spec.sources, in spec order, and
	// SourcesSummary is the count of the ready ones against the count named,
	// in the form 6/6, which the SOURCES printer column reads.
	Sources        []librarySource `json:"sources,omitempty"`
	SourcesSummary string          `json:"sourcesSummary,omitempty"`
	// One entry for each kind of titles a model places, on a Library that
	// turns the titles fact on: the model's score and the last fit
	// (titlesfitjob.go).
	TitlesModels []titlesModelStatus `json:"titlesModels,omitempty"`
	Conditions   []Condition         `json:"conditions,omitempty"`
}

// LibraryVolume is the PersistentVolume the claim is bound to,
// reported here so that whoever plays a title from this library reads
// the volume without a second request for the claim. Type is the name of the volume's
// source key, and the NFS pair is filled only for an NFS volume.
type LibraryVolume struct {
	Name   string `json:"name"`
	Type   string `json:"type,omitempty"`
	Server string `json:"server,omitempty"`
	Path   string `json:"path,omitempty"`
}

// A Player is media-operator's unit of equipment. This operator reads
// its status.idle, the block media-operator publishes for the controller it
// delegated the idle screen to, and the language preferences of its spec,
// which the browser marks the tracks of a film by. Nothing here is written
// back.
type Player struct {
	APIVersion string       `json:"apiVersion,omitempty"`
	Kind       string       `json:"kind,omitempty"`
	Metadata   ObjectMeta   `json:"metadata"`
	Spec       PlayerSpec   `json:"spec"`
	Status     PlayerStatus `json:"status"`
}

// The four preference fields of a Player's spec, media-operator's own
// names. A nil list, or an empty Subtitles or SDH, is a field this Player
// does not state, and the household's MediaPreferences answers it.
type PlayerSpec struct {
	AudioLanguages    []string `json:"audioLanguages,omitempty"`
	SubtitleLanguages []string `json:"subtitleLanguages,omitempty"`
	Subtitles         string   `json:"subtitles,omitempty"`
	SDH               string   `json:"sdh,omitempty"`
}

// The idle block the Player carries, and an empty one for a Player that
// carries none. The empty block names no controller and no claim, so a Player
// with no idle status is a Player this operator stands nothing for.
func (p *Player) idle() PlayerIdleStatus {
	if p.Status.Idle == nil {
		return PlayerIdleStatus{}
	}
	return *p.Status.Idle
}

// Whether this operator stands the Player's idle screen. The pass acts
// on status.idle and never on spec.idle: the spec can inherit its controller
// from MediaPreferences, and media-operator alone resolves those tiers.
func (p *Player) delegated() bool {
	return p.idle().Controller == screenController
}

// Every Player the watch holds, which the pass reads.
type PlayerList struct {
	Metadata ListMeta `json:"metadata"`
	Items    []Player `json:"items"`
}

// The one name a MediaPreferences may take. media-operator's CRD pins it,
// and this operator reads the singleton by this name.
const mediaPreferencesName = "default"

// The household defaults media-operator owns, read here for the fields
// below. Nothing is written back, so the type carries those fields alone.
type MediaPreferences struct {
	APIVersion string               `json:"apiVersion,omitempty"`
	Kind       string               `json:"kind,omitempty"`
	Metadata   ObjectMeta           `json:"metadata"`
	Spec       MediaPreferencesSpec `json:"spec"`
}

// The fields of the household defaults this operator reads: the zone, the
// audio languages, the subtitle languages, and the two subtitle modes that
// the browser marks a film's subtitle track by.
type MediaPreferencesSpec struct {
	// The household wall-clock zone, an IANA name like America/New_York.
	// The browser pod reads it as TZ, so its clock and its day's draw
	// follow the house and not UTC.
	TimeZone string `json:"timeZone,omitempty"`

	// The languages the household prefers for audio, most preferred first. The
	// enricher ranks trailers by them.
	AudioLanguages []string `json:"audioLanguages,omitempty"`

	// The languages the household prefers for subtitles, most preferred
	// first. The mark estimates read the subtitle file of the first one a
	// video has.
	SubtitleLanguages []string `json:"subtitleLanguages,omitempty"`

	// Whether a play shows subtitles: on, auto, or off. sdh is prefer or
	// avoid, and ranks the SDH tracks of a language over its full tracks
	// or under them. media-operator's command sidecar chooses the track by
	// both, and the browser marks the track it will choose.
	Subtitles string `json:"subtitles,omitempty"`
	SDH       string `json:"sdh,omitempty"`
}

// Every MediaPreferences the watch holds, which the pass reads.
type MediaPreferencesList struct {
	Metadata ListMeta           `json:"metadata"`
	Items    []MediaPreferences `json:"items"`
}

// The one MediaPreferences of the cluster, out of the list one pass read, or
// nothing where the cluster holds none or holds one under another name. Every
// household setting this operator reads comes off this object, so one list
// answers them all.
func householdPreferences(list *MediaPreferencesList) *MediaPreferences {
	for index := range list.Items {
		if list.Items[index].Metadata.Name == mediaPreferencesName {
			return &list.Items[index]
		}
	}
	return nil
}

// The household defaults the list holds, or nothing where the cluster
// states none.
func householdSpec(list *MediaPreferencesList) *MediaPreferencesSpec {
	if preferences := householdPreferences(list); preferences != nil {
		return &preferences.Spec
	}
	return nil
}

// The languages the household states, most preferred first, or none where the
// cluster states none.
func householdLanguages(list *MediaPreferencesList) []string {
	if preferences := householdPreferences(list); preferences != nil {
		return preferences.Spec.AudioLanguages
	}
	return nil
}

// The subtitle languages the household states, most preferred first, or none
// where the cluster states none.
func householdSubtitleLanguages(list *MediaPreferencesList) []string {
	if preferences := householdPreferences(list); preferences != nil {
		return preferences.Spec.SubtitleLanguages
	}
	return nil
}

// The half of a Player's status this operator acts on. The idle block
// is absent on a Player that stands no idle screen.
type PlayerStatus struct {
	Idle *PlayerIdleStatus `json:"idle,omitempty"`
}

// What media-operator publishes for the idle controller it delegated
// to. Controller names that controller, and this operator acts only on its own
// name. Claim is the ResourceClaim media-operator stood for the screen, in the
// Player's namespace, and Requests names the requests in it the browser
// container states. The requests are media-operator's own list: render is
// there only for a Player whose display claim holds one.
//
// FadeAfterSeconds and OffAfterSeconds are the seconds before the
// screen fades and the seconds before the panel goes dark.
// media-operator resolves both and always writes them, because zero is
// a policy and an absent field is not one. The browser holds the
// timers, through the media-screen crate, so media-operator settles the
// policy and the client runs it.
type PlayerIdleStatus struct {
	Controller string   `json:"controller"`
	Claim      string   `json:"claim,omitempty"`
	Requests   []string `json:"requests,omitempty"`

	FadeAfterSeconds int64 `json:"fadeAfterSeconds"`
	OffAfterSeconds  int64 `json:"offAfterSeconds"`

	Bus *PlayerIdleBus `json:"bus,omitempty"`
}

// PlayerIdleBus is the broker and every topic a delegate's client reads
// or writes, as media-operator publishes them on the Player's status.
// This operator copies each one onto the browser container as the
// MEDIA_ variable of the same name, and the media-screen crate the
// browser links reads them there. An older media-operator publishes no
// block, and the browser then takes the keyboard alone.
type PlayerIdleBus struct {
	// The broker's address, which the browser connects to for every
	// topic below and for the play request it publishes on this
	// operator's own tree.
	Address string `json:"address"`
	// The Player's retained status. The browser reads the activity off
	// it: while the unit plays, the film covers the browser, and while
	// it plays nothing the browser draws its screens.
	StatusTopic string `json:"statusTopic"`
	// The Player's retained level. The browser reads the level and the
	// muted flag off it and draws them as a fading row on a live
	// message, and a volume key steps from the last level it delivered
	// and publishes the next one back on this topic. Empty for a unit
	// with no sinks, which is the speaker gate: no level is drawn and
	// no volume key publishes.
	VolumeTopic string `json:"volumeTopic,omitempty"`
	// The Player's commands topic. One message on it reaches the
	// browser: the play-next ask the playback pod publishes when a
	// person takes the up-next offer on the scrubber, which carries
	// back the request block the browser itself wrote onto the Play.
	// The browser acts on no other action there.
	CommandsTopic string `json:"commandsTopic"`
	// The topic a remote power press publishes a toggle on while the
	// Player's retained status states the power mode room, because an
	// A/V Receiver owns the power and the press must reach it and not
	// the browser. media-operator states the topic for every unit. In
	// the mode screen, and with an older media-operator's empty topic,
	// the browser keeps the key as a shade.
	PowerTopic string `json:"powerTopic,omitempty"`
	// The retained topic the browser states its panel desire on: off
	// once its off window passes with no press, and on again at the
	// next press.
	PanelTopic string `json:"panelTopic"`
	// The unit's controllers, in spec.remotes order. The browser
	// subscribes to each one's events and focus topics.
	Remotes []PlayerIdleRemote `json:"remotes,omitempty"`
}

// PlayerIdleRemote is one of the unit's controllers as a client reads
// it: the topic its presses arrive on and the topic its focus mark is
// on. The list is in spec.remotes order, because that position is the
// index a focus moment carries.
type PlayerIdleRemote struct {
	Events string `json:"events"`
	Focus  string `json:"focus"`
}

// Play is media-operator's unit of playback: the Players it plays on
// and the items it plays in order. This operator creates a Play, stamps
// its audience onto the metadata, and reads its status back for the
// last position of a Play that ended.
type Play struct {
	APIVersion string     `json:"apiVersion,omitempty"`
	Kind       string     `json:"kind,omitempty"`
	Metadata   ObjectMeta `json:"metadata"`
	Spec       PlaySpec   `json:"spec"`
	Status     PlayStatus `json:"status,omitempty"`
}

// Every Play the watch holds, across every namespace.
type PlayList struct {
	Metadata ListMeta `json:"metadata"`
	Items    []Play   `json:"items"`
}

// PlayStatus is what media-operator reports about a Play, in the fields
// this operator reads: which item was playing and where the playhead
// reached. The bus carries the same numbers while the Play runs, and
// these are where they stand once it ends.
type PlayStatus struct {
	PositionVersion string `json:"positionVersion,omitempty"`
	Attempt         int64  `json:"attempt,omitempty"`
	ActivePodUID    string `json:"activePodUID,omitempty"`
	Phase           string `json:"phase,omitempty"`
	Item            int    `json:"item,omitempty"`
	// The playhead and the item's length, as H:MM:SS.
	Position string `json:"position,omitempty"`
	Duration string `json:"duration,omitempty"`
}

// The two phases that end a Play, which are media-operator's own
// words. The operator publishes a Play's last status once it reads
// one of them, and never again after that.
const (
	playPhaseFinished = "Finished"
	playPhaseFailed   = "Failed"
)

// ended reports that this Play will report no further position: it
// finished, it failed, or somebody deleted it mid-run.
func (p *Play) ended() bool {
	return p.Status.Phase == playPhaseFinished || (p.Status.Phase == playPhaseFailed && (p.Status.Attempt == 0 || p.Status.ActivePodUID == "")) ||
		p.Metadata.deleting()
}

// A Person is a subject of the cluster, cluster-scoped and owned by
// people-operator. A Play names the people who watched it through
// owner references, so this operator reads a Person for its name and
// its uid, and the screens' people file copies the name a screen shows
// and the picture it draws.
type Person struct {
	APIVersion string       `json:"apiVersion,omitempty"`
	Kind       string       `json:"kind,omitempty"`
	Metadata   ObjectMeta   `json:"metadata"`
	Spec       PersonSpec   `json:"spec"`
	Status     PersonStatus `json:"status,omitempty"`
}

type PersonList struct {
	Metadata ListMeta `json:"metadata"`
	Items    []Person `json:"items"`
}

// The one field of a Person this operator reads, for the name a screen
// shows in place of the object's own.
type PersonSpec struct {
	DisplayName string `json:"displayName,omitempty"`
}

// The one field of a Person's status this operator reads. people-operator
// writes the thumbnail as a data: URI of a square JPEG, and this operator
// copies it to the screens unread. It is empty where people-operator does
// not run.
type PersonStatus struct {
	Thumbnail string `json:"thumbnail,omitempty"`
}

// PlaySpec names the Players and the items. A request from one screen
// names one Player.
type PlaySpec struct {
	Players []string   `json:"players,omitempty"`
	Items   []PlayItem `json:"items,omitempty"`
	// Where the first item begins, as a time the player accepts, such as
	// 0:10:00 or 600. Empty, the run begins at the start of the item. The
	// operator does not parse or check the value; the player does.
	Start string `json:"start,omitempty"`
	// Next is the work that follows this one. The display offers it on the
	// scrubber.
	Next *PlayNext `json:"next,omitempty"`
}

// PlayNext is the offer card: its three lines, the art beside them, the
// seconds of the next work that remain, and the block the browser gets back
// when a person takes the offer.
type PlayNext struct {
	Reason string `json:"reason,omitempty"`
	Title  string `json:"title,omitempty"`
	Detail string `json:"detail,omitempty"`
	Art    string `json:"art,omitempty"`
	// RemainingSeconds is how long a play of the next work runs from where
	// it starts. The display adds it to the wall clock to say when that work
	// would end. Nil where the catalog holds no length for the work, so the
	// display draws no end time rather than one at the present minute.
	RemainingSeconds *int64 `json:"remainingSeconds,omitempty"`
	// Request is the browser's own words. This operator carries it and never
	// reads it.
	Request json.RawMessage `json:"request,omitempty"`
}

// PlayItem is one item: the media reference the Player accepts, and
// the words the film's own display shows. The reference is a claim
// URI, which mounts the library's claim read-only on the playback pod.
type PlayItem struct {
	URI          string            `json:"uri"`
	Presentation *PlayPresentation `json:"presentation,omitempty"`
}

// PlayPresentation is what the display shows about one item, in
// media-operator's own field names. Every field is optional, because
// the catalog holds what the volume holds and no more.
type PlayPresentation struct {
	Type string `json:"type,omitempty"`
	Hint string `json:"hint,omitempty"`
	// Role says what the item is to the work it presents: trailer, or empty
	// for the work itself. The browser sets it and the display reads it.
	Role         string `json:"role,omitempty"`
	Title        string `json:"title,omitempty"`
	Series       string `json:"series,omitempty"`
	Season       int    `json:"season,omitempty"`
	Episode      int    `json:"episode,omitempty"`
	EpisodeTitle string `json:"episodeTitle,omitempty"`
	Year         int    `json:"year,omitempty"`
	Date         string `json:"date,omitempty"`
	Art          string `json:"art,omitempty"`
	// Logo is the title's logo art. The display draws it in the header
	// in place of the title, and draws the title as text where it is
	// absent.
	Logo      string `json:"logo,omitempty"`
	Trickplay string `json:"trickplay,omitempty"`
	// Appearances is the spans file the appearances fact wrote for the item's
	// file, and Contributors is the library's .contributors directory, which
	// the spans file names each portrait under. The display reads both when
	// the film pauses, to show who is on screen.
	Appearances  string `json:"appearances,omitempty"`
	Contributors string `json:"contributors,omitempty"`
	// Marks are the spans of the item's file that the catalog's marks fact
	// holds: every candidate of every provider, in ledger order. The display
	// merges the candidates and acts on the result, so the operator carries
	// them unread.
	Marks []PlayMark `json:"marks,omitempty"`
	// Subtitles are the subtitle tracks of the item's file with the event
	// count the probe read for each, which media-operator reads to choose a
	// track by its role. The operator carries them unread.
	Subtitles []PlaySubtitle `json:"subtitles,omitempty"`
	// Audio is the format of each audio stream of the item's file, from the
	// probe, which media-operator's display reads to name the format of an
	// audio track that mpv is not decoding. The operator carries it unread.
	Audio []PlayAudio `json:"audio,omitempty"`
	// Video is the frame and the active area of each video stream of the
	// item's file, from the probe, which media-operator's display reads to
	// put a subtitle cue of two or more lines in the black rows of a frame
	// that has its letterbox bars in it. The operator carries it unread.
	Video []PlayVideo `json:"video,omitempty"`
}

// PlayVideo is one video stream of a file, in media-operator's own field
// names. Stream is the container's index of the stream, the index ffprobe
// reports and mpv calls ff-index. Width and Height are the size of its
// frame, in which ActiveArea is measured. ActiveArea is nil where the probe
// has not measured the stream or its samples did not agree.
type PlayVideo struct {
	Stream     int             `json:"stream"`
	Width      int             `json:"width,omitempty"`
	Height     int             `json:"height,omitempty"`
	ActiveArea *PlayActiveArea `json:"activeArea,omitempty"`
}

// PlayActiveArea is the rectangle of a video's frame that contains picture,
// in pixels of the frame: its first column and row, and its size.
type PlayActiveArea struct {
	Left   int `json:"left"`
	Top    int `json:"top"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

// PlayAudio is one audio stream of a file, in media-operator's own field
// names and ffprobe's own values. Stream is the container's index of the
// stream, the index ffprobe reports and mpv calls ff-index. An empty
// Profile or Layout and a zero Channels are values that ffprobe did not
// report.
type PlayAudio struct {
	Stream   int    `json:"stream"`
	Codec    string `json:"codec,omitempty"`
	Profile  string `json:"profile,omitempty"`
	Channels int    `json:"channels,omitempty"`
	Layout   string `json:"layout,omitempty"`
}

// PlaySubtitle is one subtitle track of a file, in media-operator's own field
// names. Stream is the container's index of an embedded track, the index
// ffprobe reports and mpv calls ff-index, and File is the base name of a
// subtitle file beside the video. One of the two is set. A pointer keeps
// stream 0 apart from no stream. Events is how many events the track holds,
// and absent where the probe read no count, which differs from zero. Image
// is the probe's measurement of an image track, PGS or VobSub, and absent
// on every other track and on an image track that the probe has not
// measured.
type PlaySubtitle struct {
	Stream *int               `json:"stream,omitempty"`
	File   string             `json:"file,omitempty"`
	Events *int64             `json:"events,omitempty"`
	Image  *PlaySubtitleImage `json:"image,omitempty"`
}

// PlaySubtitleImage is the measurement of one image subtitle track, in rows
// of the track's own canvas, which media-operator reads to draw the track's
// last line on the row and at the size of every other subtitle.
// CanvasHeight is the height of the canvas, LineHeight is the height of one
// line of text that has ascenders and descenders, and InkBottom is the row
// just below the last row of text of a usual bottom cue.
type PlaySubtitleImage struct {
	CanvasHeight int `json:"canvasHeight"`
	LineHeight   int `json:"lineHeight"`
	InkBottom    int `json:"inkBottom"`
}

// PlayMark is one candidate span of one kind, in media-operator's own field
// names. Start and End are seconds from the start of the file. They are
// pointers because an absent value is not zero: an absent start is the start
// of the file, and an absent end is the end of the file. Source names the
// provider block the span came from.
type PlayMark struct {
	Kind   string   `json:"kind"`
	Start  *float64 `json:"start,omitempty"`
	End    *float64 `json:"end,omitempty"`
	Source string   `json:"source,omitempty"`
}

// The condition types this operator publishes. Bound reports the
// storage and Ready reports the scanner. A library whose claim never
// binds shows the cause in Bound, and Ready reads NotBound beside it.
// Departing reports the teardown of a deleted Library: it is the one
// condition here whose True states work in progress rather than a
// healthy fact, and its reason says how far the teardown reached.
const (
	conditionBound     = "Bound"
	conditionReady     = "Ready"
	conditionDeparting = "Departing"
	// GPUClaimTemplates reports the ResourceClaimTemplates that the
	// Library's enabled workers name.
	conditionGPUClaimTemplates = "GPUClaimTemplates"
	// EndTitlesModel reports the model that places the Library's end
	// titles, on a Library that turns the titles fact on (titlesfitjob.go).
	conditionEndTitlesModel = "EndTitlesModel"
)

// The reasons each condition takes. A reason is one CamelCase word a
// program matches on, and the message beside it is the sentence.
const (
	reasonBound          = "Bound"
	reasonClaimNotFound  = "ClaimNotFound"
	reasonClaimUnbound   = "ClaimUnbound"
	reasonVolumeNotFound = "VolumeNotFound"

	// The GPUClaimTemplates condition's reasons: every template exists, and
	// a template does not exist in the Library's namespace.
	reasonClaimTemplatesFound   = "ClaimTemplatesFound"
	reasonClaimTemplateNotFound = "ClaimTemplateNotFound"

	// The EndTitlesModel condition's reasons: the Library has a model, its
	// first fit runs, its last fit left no model because the model was under
	// the floor or because the fit failed, and it has too few videos with a
	// reading and a mark for a first fit.
	reasonModelFitted     = "Fitted"
	reasonModelFitting    = "Fitting"
	reasonModelRejected   = "Rejected"
	reasonModelFitFailed  = "FitFailed"
	reasonWaitingForMarks = "WaitingForMarks"

	reasonReady        = "Ready"
	reasonNotBound     = "NotBound"
	reasonNoCatalog    = "NoCatalog"
	reasonManyCatalogs = "ManyCatalogs"
	reasonNoReport     = "NoReport"
	// The namespace's catalog pod is not up, spec.scan.schedule does
	// not parse, and the namespace's reporter has left the bus.
	reasonCatalogPending = "CatalogPending"
	// A durable copy of the namespace's catalog has not caught up with its
	// peers, so the Library's Jobs that read the catalog wait.
	reasonCatalogCopiesBehind = "CatalogCopiesBehind"
	reasonScheduleInvalid     = "ScheduleInvalid"
	reasonOffline             = "Offline"
	// A Job of the library has a pod that has not started, and a Job of the
	// library failed and no later Job succeeded.
	reasonJobNotStarted = "JobNotStarted"
	reasonJobFailed     = "JobFailed"

	// The Departing condition's reasons, in the order depart.go
	// reaches them: a walk Job of this library is still running, the
	// cleanup Job is deleting the rows, and the cleanup cannot run at
	// all. Blocked covers a cleanup Job that failed and a namespace
	// with more than one Catalog.
	reasonScanRunning = "ScanRunning"
	reasonSweeping    = "Sweeping"
	reasonBlocked     = "Blocked"
	// A Job of this library that fills gaps, or a Job an earlier release
	// created, is still running. It writes onto the volume and into the
	// catalog the sweep is emptying.
	reasonEnrichRunning = "EnrichRunning"
)

// The values status.phase takes. libraryPhase in status.go derives
// every value but Departing from the Ready condition, the scanner's
// availability on the bus, and the newest report. Departing is not
// derived: depart.go writes it on a Library with a deletion
// timestamp, for as long as the finalizer holds the object open.
const (
	phasePending   = "Pending"
	phaseOffline   = "Offline"
	phaseScanning  = "Scanning"
	phaseEnriching = "Enriching"
	phaseIdle      = "Idle"
	phaseDeparting = "Departing"
	// Failed means the last scan of this library failed and wrote no
	// rows, or a Job of this library failed and no later Job succeeded.
	// The tables hold what the last good Job left.
	phaseFailed = "Failed"
	// Blocked means a Job of this library has a pod that has not started.
	// The one-Job gate starts no other Job of the library until that Job
	// ends.
	phaseBlocked = "Blocked"
)

// ConditionStatus and Condition are the shared condition type of
// every liken component, which has the JSON shape of metav1.Condition.
// Anyone who reads kubectl describe output on a Pod already knows how
// to read one. ObservedGeneration records which metadata.generation
// the condition judged, so a reader can tell "Ready, for the spec as
// it stands" from "Ready, but for a spec two edits ago".
//
// The shared type writes reason and message even when they are empty.
// Every condition this operator writes carries a reason, which the
// CRDs require to be at least one character, and the CRDs accept an
// empty message.
type (
	ConditionStatus = conditions.Status
	Condition       = conditions.Condition
)

const (
	ConditionTrue    = conditions.True
	ConditionFalse   = conditions.False
	ConditionUnknown = conditions.Unknown
)

// SetCondition adds or updates a condition by type, with now as the
// time of a transition. It keeps the Kubernetes rule that makes
// lastTransitionTime meaningful: the time moves only when Status
// flips, not on every write. That is what lets kubectl get answer "how
// long has this library been Ready?" instead of only "when did the
// operator last say so?".
//
// It posts no Event, because the status it builds is not written yet.
// The writer of each status posts the transitions after the API server
// takes the write (eventposts.go).
func SetCondition(list []Condition, condition Condition, now time.Time) []Condition {
	condition.LastTransitionTime = now
	conditions.Set(&list, condition)
	return list
}
