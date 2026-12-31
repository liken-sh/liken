package main

import (
	"context"
	"fmt"
	"slices"
	"sync/atomic"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/cache"

	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/kubernetes/memo"
	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

var (
	recordingsResource = schema.GroupVersionResource{Group: recording.APIGroup, Version: "v1alpha1", Resource: "recordings"}
	studiosResource    = schema.GroupVersionResource{Group: studio.APIGroup, Version: "v1alpha1", Resource: "studios"}
	sourcesResource    = schema.GroupVersionResource{Group: "audio.liken.sh", Version: "v1alpha1", Resource: "sources"}
	podsResource       = schema.GroupVersionResource{Version: "v1", Resource: "pods"}
	jobsResource       = schema.GroupVersionResource{Group: "batch", Version: "v1", Resource: "jobs"}
	recordersResource  = schema.GroupVersionResource{Group: recording.APIGroup, Version: "v1alpha1", Resource: "recorders"}
	songsResource      = schema.GroupVersionResource{Group: recording.APIGroup, Version: "v1alpha1", Resource: "songs"}
	claimsResource     = schema.GroupVersionResource{Group: "resource.k8s.io", Version: "v1", Resource: "resourceclaims"}

	deploymentsResource     = schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "deployments"}
	serviceAccountsResource = schema.GroupVersionResource{Version: "v1", Resource: "serviceaccounts"}
	synthesizersResource    = schema.GroupVersionResource{Group: "midi.liken.sh", Version: "v1alpha1", Resource: "synthesizers"}
	mixersResource          = schema.GroupVersionResource{Group: studio.APIGroup, Version: "v1alpha1", Resource: "mixers"}
	liveAccessResource      = schema.GroupVersionResource{Group: "rbac.authorization.k8s.io", Version: "v1", Resource: "clusterrolebindings"}
	clusterRolesResource    = schema.GroupVersionResource{Group: "rbac.authorization.k8s.io", Version: "v1", Resource: "clusterroles"}
	roleBindingsResource    = schema.GroupVersionResource{Group: "rbac.authorization.k8s.io", Version: "v1", Resource: "rolebindings"}
	rolesResource           = schema.GroupVersionResource{Group: "rbac.authorization.k8s.io", Version: "v1", Resource: "roles"}
	midiClocksResource      = schema.GroupVersionResource{Group: "midi.liken.sh", Version: "v1alpha1", Resource: "midiclocks"}
)

// retryAfterError is the wait before the pass that follows a failed one,
// such as one whose write the API server refused while it restarted. No
// event follows such a failure.
const retryAfterError = 30 * time.Second

// soundNamesPatience is how long the first pass waits for an answer about the
// Synthesizers. An API server that answers does so in much less.
const soundNamesPatience = 3 * time.Second

// watched has the watch of each kind that a pass reads.
type watched struct {
	recordings, studios, sources, pods, jobs, claims      *informer.Collection
	recorders, deployments, serviceAccounts, roleBindings *informer.Collection

	// A pass doesn't need these. They matter only for the live screen, the
	// chord finder, and the names of a synthesizer's sounds, and an operator without
	// the permission to read them still has to record.
	synthesizers, liveAccess, tunerRole, tunerBinding *informer.Collection

	// roles are only for the keys of the parts of a song, and refusedRoles is
	// true once the API server refused to list them.
	roles        *informer.Collection
	refusedRoles *atomic.Bool

	// songs are only for the takes, and the role and the binding for the keys
	// that mute an input. Each flag is true once the API server refused to list
	// them.
	songs                      *informer.Collection
	refusedSongs, refusedMutes *atomic.Bool
	muteRole, muteBinding      *informer.Collection

	// midiClocks are only for the conductors, and refusedClocks is true once the
	// API server refused to list them.
	midiClocks    *informer.Collection
	refusedClocks *atomic.Bool
	// sequencers are for the access of the keys and for their notes in a session.
	// After a refusal this watch has none and is synced.
	sequencers      *informer.Collection
	sequencerAccess *lateAccess

	// refusedTuner is true once the API server refused to list the role or
	// the binding of tuneraccess.go.
	refusedTuner *atomic.Bool

	// askedSynthesizers is true from the first answer about the
	// Synthesizers on, also when it was a refusal, and after
	// soundNamesPatience in any case.
	askedSynthesizers *atomic.Bool
}

// needed has the watches that a pass can't do without.
func (w watched) needed() []*informer.Collection {
	return []*informer.Collection{w.recordings, w.studios, w.sources, w.pods, w.jobs, w.claims, w.recorders, w.deployments, w.serviceAccounts, w.roleBindings}
}

func (w watched) all() []*informer.Collection {
	return append(w.needed(), w.synthesizers, w.liveAccess, w.tunerRole, w.tunerBinding, w.roles, w.songs, w.muteRole, w.muteBinding, w.midiClocks, w.sequencers)
}

// accessAgain is the wait until the next look at a kind that is missing or that the pod
// may not read. Nothing tells it that a ClusterRole, a Role, or a CRD is there now.
const accessAgain = time.Minute

// accessWithin is the longest time until the watch has what came. The reflector waits up
// to 60 seconds more before a list, because one look a minute never resets its backoff.
const accessWithin = accessAgain + time.Minute

// accessSoon is that wait in the first minute, because the access often comes a moment
// after the pod asks for the first time.
const accessSoon = 3 * time.Second

// lateAccess is for the watch of a kind that can come after the pod, and so can the
// access to it, for example in an upgrade. The watch is empty until then. client-go
// would log a refusal again and again.
type lateAccess struct {
	// refused is the last refusal. The watch writes it, and told means that refusal
	// returned it as a new one.
	refused atomic.Pointer[error]
	told    bool
}

// options adds what the watch needs to wait.
func (a *lateAccess) options(options informer.Options) informer.Options {
	options.Absent, options.AbsentRecheck, options.AbsentRecheckAtFirst = a.isAbsent, accessAgain, accessSoon
	return options
}

func (a *lateAccess) isAbsent(err error) bool {
	switch {
	case apierrors.IsForbidden(err):
		a.refused.Store(&err)
		return true
	case apierrors.IsNotFound(err):
		a.refused.Store(nil)
		return true
	}
	return false
}

// isRefused reports that the watch is empty only because the pod may not read the kind.
func (a *lateAccess) isRefused(watched *informer.Collection) bool {
	return a.refused.Load() != nil && seenOf(watched) == kindMissing
}

// refusal returns why the pod may not read the kind, or nil. isNew is true only the
// first time, for one line in the log.
func (a *lateAccess) refusal(watched *informer.Collection) (why error, isNew bool) {
	if a.isRefused(watched) {
		isNew, a.told = !a.told, true
		return *a.refused.Load(), isNew
	}
	if seenOf(watched) != kindUnknown {
		a.told = false
	}
	return nil, false
}

// synced reports whether every store that a pass needs is complete. A pass
// before that would miss a recorder's pod that is already running.
//
// The first pass also waits for the first answer about the Synthesizers. It
// can be the one that takes the snapshot of a session, and the names of the
// sounds would be missing from that session for good.
func (w watched) synced() bool {
	if !w.askedSynthesizers.Load() {
		return false
	}
	return !slices.ContainsFunc(w.needed(), func(c *informer.Collection) bool { return !c.Synced() })
}

// answeredTuner reports whether the API server has said if the role and the
// binding of tuneraccess.go exist. A refusal is an answer too.
func (w watched) answeredTuner() bool {
	return w.refusedTuner.Load() || w.tunerRole.Synced() && w.tunerBinding.Synced()
}

// wakeups returns a channel and a function that puts one value in it.
// Several calls before the next receive count as one.
func wakeups() (<-chan struct{}, func()) {
	wake := make(chan struct{}, 1)
	return wake, func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
}

// run watches the cluster and the recorders, and runs a pass for each
// change until ctx ends. When it returns, no pass is running and every
// watch and connection is closed, so the caller can release the Lease. The
// recorders' pods keep recording.
func (o *operator) run(ctx context.Context, watcher dynamic.Interface) {
	wake, signal := wakeups()
	// A watch that recovers starts a pass, because passes stop while the
	// API server forbids a watch.
	follow := func(source informer.Source, handler cache.ResourceEventHandler, absent func(error) bool) *informer.Collection {
		return informer.Start(ctx, watcher, source, informer.Options{Handler: handler, Synced: signal, Recovered: signal, Absent: absent})
	}
	all := func(resource schema.GroupVersionResource) informer.Source { return informer.Source{Resource: resource} }
	own := func(resource schema.GroupVersionResource) informer.Source {
		return informer.Source{Resource: resource, LabelSelector: labelManagedBy + "=" + componentName}
	}
	// The Studio and Source kinds are absent until someone installs their
	// operators. The Recorder kind is absent when somebody updates the
	// operator before the CRDs, and sessions go on without it. Their
	// informers then list again every few minutes, because the API server
	// sends no event to these watches when a CRD appears.
	askedSynthesizers := &atomic.Bool{}
	asked := func() {
		if !askedSynthesizers.Swap(true) {
			signal()
		}
	}
	defer time.AfterFunc(soundNamesPatience, asked).Stop()
	// Each of these watches selects one object by its name, and the
	// operator's role allows no more.
	named := func(resource schema.GroupVersionResource, name string) informer.Source {
		return informer.Source{Resource: resource, FieldSelector: "metadata.name=" + name}
	}
	// These watches can lack their permission, when somebody updates the operator
	// without its other manifests.
	optional := func(source informer.Source, handler cache.ResourceEventHandler, refused *atomic.Bool, absent func(error) bool) *informer.Collection {
		return informer.Start(ctx, watcher, source, informer.Options{
			Handler: handler, Synced: signal, Recovered: signal, Absent: absent,
			ListFailed: func(err error) {
				if apierrors.IsForbidden(err) && !refused.Swap(true) {
					signal()
				}
			},
		})
	}
	sequencerAccess := &lateAccess{}
	refusedTuner, refusedRoles, refusedSongs, refusedMutes := &atomic.Bool{}, &atomic.Bool{}, &atomic.Bool{}, &atomic.Bool{}
	refusedClocks := &atomic.Bool{}
	o.watched = watched{
		recordings: follow(all(recordingsResource), markHandler(signal, recordingMark), nil),
		studios:    follow(all(studiosResource), anyChange(signal), apierrors.IsNotFound),
		sources:    follow(all(sourcesResource), markHandler(signal, sourceMark), apierrors.IsNotFound),
		pods:       follow(own(podsResource), anyChange(signal), nil),
		jobs:       follow(own(jobsResource), anyChange(signal), nil),
		claims:     follow(own(claimsResource), anyChange(signal), nil),

		recorders:       follow(all(recordersResource), markHandler(signal, recorderMark), apierrors.IsNotFound),
		deployments:     follow(own(deploymentsResource), anyChange(signal), nil),
		serviceAccounts: follow(own(serviceAccountsResource), anyChange(signal), nil),
		roleBindings:    follow(own(roleBindingsResource), anyChange(signal), nil),

		// Only a snapshot reads the Synthesizers, so a knob that somebody
		// turns starts no pass.
		synthesizers: informer.Start(ctx, watcher, all(synthesizersResource), informer.Options{Synced: asked, Absent: apierrors.IsNotFound, ListFailed: func(error) { asked() }}),

		askedSynthesizers: askedSynthesizers,

		// The kind Sequencer is absent without midi-operator. An operator that may
		// not read it saves no notes of them.
		sequencers: informer.Start(ctx, watcher, all(sequencersResource), sequencerAccess.options(informer.Options{
			Handler: markHandler(signal, sequencerMark), Synced: signal, Recovered: signal,
		})),
		sequencerAccess: sequencerAccess,

		liveAccess: follow(named(liveAccessResource, liveRole), anyChange(signal), nil),

		tunerRole:    optional(named(clusterRolesResource, tunerRole), anyChange(signal), refusedTuner, nil),
		tunerBinding: optional(named(liveAccessResource, tunerRole), anyChange(signal), refusedTuner, nil),
		refusedTuner: refusedTuner,

		roles:        optional(own(rolesResource), anyChange(signal), refusedRoles, nil),
		refusedRoles: refusedRoles,

		// The kind Song is absent when somebody updates the operator before the
		// CRDs, and sessions go on without it.
		songs:        optional(all(songsResource), markHandler(signal, songMark), refusedSongs, apierrors.IsNotFound),
		refusedSongs: refusedSongs,
		muteRole:     optional(named(clusterRolesResource, muteRole), anyChange(signal), refusedMutes, nil),
		muteBinding:  optional(named(liveAccessResource, muteRole), anyChange(signal), refusedMutes, nil),
		refusedMutes: refusedMutes,

		// The kind MidiClock is absent without midi-operator.
		midiClocks:    optional(all(midiClocksResource), markHandler(signal, midiClockMark), refusedClocks, apierrors.IsNotFound),
		refusedClocks: refusedClocks,
	}
	o.pods = children[pod, *pod]{client: o.client, kind: "Pod", watch: o.watched.pods, versions: memo.New(), collection: podsPath}
	o.jobs = children[job, *job]{client: o.client, kind: "Job", watch: o.watched.jobs, versions: memo.New(), collection: jobsPath}
	o.claims = children[resourceClaim, *resourceClaim]{client: o.client, kind: "ResourceClaim", watch: o.watched.claims, versions: memo.New(), collection: claimsPath}
	o.deployments = children[deployment, *deployment]{client: o.client, kind: "Deployment", watch: o.watched.deployments, versions: memo.New(), collection: deploymentsPath}
	o.serviceAccounts = children[serviceAccount, *serviceAccount]{client: o.client, kind: "ServiceAccount", watch: o.watched.serviceAccounts, versions: memo.New(), collection: serviceAccountsPath}
	o.roleBindings = children[roleBinding, *roleBinding]{client: o.client, kind: "RoleBinding", watch: o.watched.roleBindings, versions: memo.New(), collection: roleBindingsPath}
	o.roles = children[role, *role]{client: o.client, kind: "Role", watch: o.watched.roles, versions: memo.New(), collection: rolesPath}
	o.splitters = &programReaders[splitterState]{program: componentSplitter, parse: readSplitterState, ctx: ctx, transport: o.transport, changed: signal, running: map[string]*programReader[splitterState]{}}
	o.chordModels = &programReaders[chordsModel]{program: chordsPod.program, path: modelStatePath, parse: readChordsModel, ctx: ctx, transport: o.transport, changed: signal, running: map[string]*programReader[chordsModel]{}}
	o.players = &programReaders[playerSaying]{program: componentPlayer, parse: readPlayerSaying, ctx: ctx, transport: o.transport, changed: signal, running: map[string]*programReader[playerSaying]{}}
	o.conductors = &programReaders[conductorState]{program: componentConductor, parse: readConductorState, ctx: ctx, transport: o.transport, changed: signal, running: map[string]*programReader[conductorState]{}}
	o.readers = &stateReaders{ctx: ctx, transport: o.transport, changed: signal, running: map[string]*stateReader{}, saved: map[string]savedAudio{}}
	defer func() {
		o.readers.keepOnly(nil)
		o.splitters.keepOnly(nil)
		o.chordModels.keepOnly(nil)
		o.players.keepOnly(nil)
		o.conductors.keepOnly(nil)
		for _, collection := range o.watched.all() {
			<-collection.Done()
		}
	}()

	var due <-chan time.Time
	for {
		select {
		case <-ctx.Done():
		case <-wake:
		case <-due:
		}
		// select picks at random when a wake and the end of ctx are both
		// ready, so check again before a pass starts.
		if ctx.Err() != nil {
			return
		}
		if why, isNew := o.watched.sequencerAccess.refusal(o.watched.sequencers); isNew {
			o.log("the operator may not read Sequencers, so no session saves their notes, and the keys of a screen can't change them: %v. Apply the ClusterRole of this version. The operator sees the access within %s", why, accessWithin)
		}
		if !o.watched.synced() {
			continue
		}
		err := o.pass(ctx)
		if ctx.Err() == nil {
			o.passes.Result(err)
		}
		if err != nil {
			o.wakeAt(time.Now().Add(retryAfterError))
		}
		due = nil
		if !o.next.IsZero() {
			due = time.After(time.Until(o.next))
		}
	}
}

// The marks are the parts of a kind whose change can change what a pass
// does. The operator's own status writes don't change the mark of a
// Recording, so they start no pass. A mark has the UID, because an object
// that was deleted and created again while the watch was down arrives as
// an update.
func recordingMark(r recording.Recording) string {
	return fmt.Sprint(r.Metadata.UID, r.Metadata.Generation, deleting(&r), r.Metadata.Finalizers, r.Metadata.Annotations)
}

func recorderMark(r recording.Recorder) string {
	return fmt.Sprint(r.Metadata.UID, r.Metadata.Generation, r.Metadata.DeletionTimestamp != nil)
}

func sourceMark(s audioSource) string {
	ready := s.ready()
	altered := waiting{}
	if found := s.altered(); found != nil {
		altered = *found
	}
	return fmt.Sprintf("%s %s %+v %s", s.Metadata.UID, ready.Status, altered, s.Status.NodeName)
}

// markHandler starts a pass when an object is added or deleted, and when
// an update changes its mark. An object that doesn't convert is reported
// and starts a pass, because a needless pass costs less than a missed
// change.
func markHandler[T any](signal func(), mark func(T) string) cache.ResourceEventHandler {
	return cache.ResourceEventHandlerFuncs{
		AddFunc:    func(any) { signal() },
		DeleteFunc: func(any) { signal() },
		UpdateFunc: func(previous, current any) {
			before, earlier := informer.Convert[T](previous)
			after, err := informer.Convert[T](current)
			if err != nil {
				informer.Report("a new copy", err)
			}
			if err != nil || earlier != nil || mark(before) != mark(after) {
				signal()
			}
		},
	}
}

// anyChange starts a pass for each new version of an object. Few of the
// changes of these kinds are of no interest: the operator created the
// objects itself, or, for a Studio, only its operator writes the status.
func anyChange(signal func()) cache.ResourceEventHandler {
	return cache.ResourceEventHandlerFuncs{
		AddFunc:    func(any) { signal() },
		UpdateFunc: func(any, any) { signal() },
		DeleteFunc: func(any) { signal() },
	}
}
