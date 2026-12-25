package main

// One pass over one Library: resolve the storage it names, stand its
// catalog claim, start its Job when one is due and no other Job of it is
// unfinished, and write what all of it says into its status.
//
// The order is the order of the conditions. A Library that names a
// claim nothing has bound has no volume to mount, so it gets no Job, and
// the Bound condition alone says why.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"slices"
	"strconv"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/endedpods"
	"github.com/liken-sh/liken/kubernetes/memo"
)

// Binding is what a Library's storage resolved to: the volume behind
// the claim, and the reason and message the Bound condition carries. A
// binding with no volume is a Library that cannot be scanned, and the
// reason names which of the three ways it failed.
type binding struct {
	volume  *LibraryVolume
	reason  string
	message string
}

// Reconcile brings one Library into line and reports on it. It reads
// the whole state every pass rather than acting on what an event
// carried, so the same facts reach the same status whatever order the
// events arrived in.
//
// The catalog is a precondition beside the storage. A Library gets a
// Job only when its storage is bound and its namespace holds exactly
// one Catalog. Every Job's catalog agent joins the cluster that Catalog
// creates and uses a volume that it sizes.
func (o *operator) reconcile(ctx context.Context, library *Library, choice catalogChoice,
	jobs []Job, pods []Pod, providers providerSet, now time.Time) error {
	if err := o.holdLibrary(ctx, library); err != nil {
		return err
	}
	// The status records the generation this pass judged, so the next pass
	// reads it back and the edit leaves one line.
	if observedGeneration(library.Status.Conditions) < library.Metadata.Generation {
		o.logf("library %s/%s: acting on spec generation %d, which the status has not observed",
			library.Metadata.Namespace, library.Metadata.Name, library.Metadata.Generation)
	}

	bound, err := o.resolveStorage(ctx, library)
	if err != nil {
		return err
	}
	templates, err := o.readGPUClaimTemplates(ctx, library)
	if err != nil {
		return err
	}

	namespace, name := library.Metadata.Namespace, library.Metadata.Name
	var heldUntil time.Time
	o.publishMark(libraryRefreshTopic(o.topicBase, namespace, name), factReopenTimes(library))
	trial := o.trialIn(namespace)
	if trial != nil {
		o.publishMark(libraryRefreshTopic(trial.base, namespace, name), factReopenTimes(library))
	}
	jobs = trial.jobsOn(jobs)
	report := reportFor(library, o.reportOf(namespace, name), providers)
	o.metrics.observeLibraryReport(library, report)
	o.metrics.observeTitlesModels(library)

	// A Library with no volume, or in a namespace with no single
	// Catalog, gets no Job. There would be nothing to mount, or no
	// cluster to join, and the Ready condition says which.
	// Every Job of a Library connects to the broker, so none starts while
	// no pod that connects can start, and the Ready condition says why.
	// The deletes and the edits of Jobs that run still happen then, so a
	// Library that turns a fact off stops its worker.
	var clients blocker
	if libraryStands(bound, choice) {
		var err error
		if clients, err = o.clientsBlocked(ctx, namespace); err != nil {
			return err
		}
		if err := o.retireLegacyWorkers(ctx, library); err != nil {
			return err
		}
		if err := o.standCatalogClaim(ctx, library, choice.catalog); err != nil {
			return err
		}
		if err := o.retireOwnedClaimTemplates(ctx, library); err != nil {
			return err
		}
	}
	if libraryStands(bound, choice) && clients.reason != "" {
		if err := o.stopTurnedOffJobs(ctx, library, jobs); err != nil {
			return err
		}
	}
	if libraryStands(bound, choice) && clients.reason == "" {
		// A worker runs no catalog agent and waits for no source, so it
		// starts whatever the gate of the library Job says.
		if err := o.runFactWorkers(ctx, library, report, jobs, templates, now); err != nil {
			return err
		}
		// The fit of the titles model is a worker of the same kind: one pod
		// on the volume, with no catalog agent.
		if err := o.runTitlesFit(ctx, library, report, jobs, now); err != nil {
			return err
		}
		// A Job that reads the catalog waits while a durable catalog copy
		// is behind, because the Job's agent syncs from those copies. The
		// hold has a bound, and a Job created past it posts an Event. A
		// worker reads no catalog, and a cleanup Job's deletes reach a copy
		// that is behind as it fills, so neither waits.
		// The Jobs of a trial read none of those copies.
		until, behind := catalogCopiesHold(choice.catalog)
		behind = behind && trial == nil
		if behind && now.Before(until) {
			heldUntil = until
		} else {
			created := o.jobsCreated
			var err error
			if jobs, err = o.runCatalogJobs(ctx, library, choice.catalog, report, jobs, providers, now); err != nil {
				return err
			}
			if behind && o.jobsCreated > created {
				postStartedBehindCopies(o.recorder, library, until)
			}
		}
	}

	// The observation is read once. A write that meets a 409 derives the
	// status again from the fresh copy and this same observation.
	observation := libraryObservation{
		bound:             bound,
		choice:            choice,
		report:            report,
		jobs:              jobs,
		sources:           checkSources(library, providers),
		resolved:          resolveSources(library, providers),
		online:            o.reporterOnline(namespace),
		gpuTemplates:      templates,
		titlesFit:         o.titlesFits.latestFor(namespace, name),
		titlesPlacing:     o.titlesPlacings.latestFor(namespace, name),
		operatorNamespace: o.namespace,
		fault:             o.observeJobFault(ctx, jobs, pods, report, namespace, name, now),
		copiesHeldUntil:   heldUntil,
		clients:           clients,
	}
	return writeLibraryStatus(ctx, o.recorder, o.client, o.versions.libraries, library,
		func(held *Library) LibraryStatus { return deriveLibraryStatus(held, observation, now) })
}

// HoldLibrary puts the finalizer on a Library that does not carry
// it, so a later delete waits for the departure in depart.go instead
// of taking the rows' only sweeper with the object. A Library from
// before this operator held finalizers adopts one here on its next
// pass. The patch produces a new resourceVersion, and the copy
// carries it forward so the status write later in this pass states
// the version the server now holds.
func (o *operator) holdLibrary(ctx context.Context, library *Library) error {
	if library.Metadata.holds(libraryFinalizer) && !library.Metadata.holds(formerLibraryFinalizer) {
		return nil
	}
	// The former name goes in the same patch that puts the current
	// one on, so a Library from the release that named it swaps in
	// one write.
	finalizers := library.Metadata.without(formerLibraryFinalizer)
	if !slices.Contains(finalizers, libraryFinalizer) {
		finalizers = append(finalizers, libraryFinalizer)
	}
	var version string
	err := o.versions.libraries.Send(memo.Key(&library.Metadata),
		func() (string, error) {
			var err error
			version, err = PatchLibraryFinalizers(ctx, o.client, library.Metadata.Namespace,
				library.Metadata.Name, library.Metadata.ResourceVersion, finalizers)
			return version, err
		})
	if errors.Is(err, apiclient.ErrConflict) {
		// A write after the copy this pass read is in the copy the
		// next pass reads, and that pass patches again.
		return nil
	}
	if err != nil {
		return err
	}
	library.Metadata.Finalizers = finalizers
	library.Metadata.ResourceVersion = version
	return nil
}

// LibraryStands reports the one condition a Library's Jobs need: its
// storage is bound, and its namespace holds exactly one Catalog. The pass
// reads it to create the objects, and the status derivation reads it to
// report the webhook address, so the two cannot answer differently.
func libraryStands(bound binding, choice catalogChoice) bool {
	return bound.volume != nil && choice.catalog != nil
}

// ResolveStorage reads the claim a Library names and the volume behind
// it. Every answer that is the cluster's own state is a binding rather
// than a failure: a claim a person has not created, a claim still
// waiting on a volume, and a volume that has gone are all states to
// report. Only a request that fails is an error, because then the pass
// does not know what the storage is.
func (o *operator) resolveStorage(ctx context.Context, library *Library) (binding, error) {
	namespace, name := library.Metadata.Namespace, library.Spec.Storage.Claim

	claim, err := o.readClaim(ctx, namespace, name)
	if errors.Is(err, apiclient.ErrNotFound) {
		return binding{
			reason: reasonClaimNotFound,
			message: fmt.Sprintf("the PersistentVolumeClaim %s does not exist in namespace %s",
				name, namespace),
		}, nil
	}
	if err != nil {
		return binding{}, fmt.Errorf("reading the claim %s: %w", name, err)
	}

	// The binder writes volumeName, so a claim is usable only once it
	// carries both the Bound phase and a volume to read.
	if claim.Status.Phase != claimBound || claim.Spec.VolumeName == "" {
		return binding{
			reason:  reasonClaimUnbound,
			message: fmt.Sprintf("the PersistentVolumeClaim %s is %s", name, claimState(claim)),
		}, nil
	}

	volume, err := o.readVolume(ctx, claim.Spec.VolumeName)
	if errors.Is(err, apiclient.ErrNotFound) {
		return binding{
			reason: reasonVolumeNotFound,
			message: fmt.Sprintf("the PersistentVolume %s the claim %s names does not exist",
				claim.Spec.VolumeName, name),
		}, nil
	}
	if err != nil {
		return binding{}, fmt.Errorf("reading the volume %s: %w", claim.Spec.VolumeName, err)
	}

	return binding{
		volume: libraryVolume(volume),
		reason: reasonBound,
		message: fmt.Sprintf("the claim %s is bound to the PersistentVolume %s",
			name, volume.Metadata.Name),
	}, nil
}

// ClaimState names what a claim is doing, for the message the Bound
// condition carries. Pending is a claim no volume has answered, and
// Lost is a claim whose volume has gone.
func claimState(claim *PersistentVolumeClaim) string {
	if claim.Status.Phase == "" {
		return "not bound to a volume"
	}
	return claim.Status.Phase
}

// LibraryVolume reports what serves the storage. The type is the name
// of the volume's own source key, so a cluster that serves its movies
// through a driver this operator knows nothing about still reports
// which one. The NFS pair is filled for an NFS volume alone, because
// a media reference over NFS is built from the server and the export.
func libraryVolume(volume *PersistentVolume) *LibraryVolume {
	reported := &LibraryVolume{Name: volume.Metadata.Name, Type: volume.Spec.Source}
	if volume.Spec.NFS != nil {
		reported.Server = volume.Spec.NFS.Server
		reported.Path = volume.Spec.NFS.Path
	}
	return reported
}

// runCatalogJobs starts the Jobs of a Library that read the catalog: the
// placing of the end titles and the library Job. It returns the Jobs with
// any placing it created.
func (o *operator) runCatalogJobs(ctx context.Context, library *Library, catalog *NamespaceCatalog, report *libraryReport,
	jobs []Job, providers providerSet, now time.Time) ([]Job, error) {
	if o.trialHoldsJobs(library.Metadata.Namespace, report) {
		return jobs, nil
	}
	// The placing of the end titles runs an agent on the catalog claim, as
	// a library Job does, so the Job it creates joins the list the library
	// step reads, and that step starts no Job beside it.
	placing, err := o.runTitlesPlace(ctx, library, report, jobs, now)
	if err != nil {
		return jobs, err
	}
	if placing != nil {
		jobs = append(jobs, *placing)
	}
	// No Job of this Library is built while any source it names has no
	// verdict yet. A Job built while a check is outstanding would receive
	// a partial source list, and a phase would close a refresh entry
	// with that list.
	if providers.everySourceChecked(library.Metadata.Namespace, library.Spec.Sources) {
		if err := o.runLibrary(ctx, library, catalog.Spec.Subgenres, report, jobs, providers, now); err != nil {
			return jobs, err
		}
	}
	return jobs, nil
}

// stopTurnedOffJobs is the part of a pass that stops the Jobs a Library
// turned off, for a pass that creates no Job: each worker takes the
// Library's block, and each titles Job of a Library whose titles are off
// stops.
func (o *operator) stopTurnedOffJobs(ctx context.Context, library *Library, jobs []Job) error {
	for _, worker := range factWorkers {
		if err := o.editRunningWorkers(ctx, library, worker, jobs); err != nil {
			return err
		}
	}
	if library.Spec.Titles.Enabled {
		return nil
	}
	if err := o.stopTitlesJobs(ctx, library, jobs, titlesFitMode, "the titles fit"); err != nil {
		return err
	}
	return o.stopTitlesJobs(ctx, library, jobs, titlesPlaceMode, "the placing of the end titles")
}

// StandPod brings the cluster into line with the pod a pass built, and
// returns the pod that stands after it: the live pod when it matches the
// template, the created pod when there was none, the stale pod marked as
// deleted when this pass deleted it, and nil when another writer created
// it first. Every pod this
// operator stands and rebuilds goes through here: a Catalog's catalog pod
// and a Player's screen pod both. A stale copy of a store of two or more
// copies is the exception, and copyevictions.go evicts it.
//
// A Deployment finds a stale pod by stamping a hash of the
// template it built and comparing that hash, never by comparing live
// specs, because the API server defaults fields the builder never set and a
// live comparison would either roll on every pass or grow a
// field-by-field allowlist. This operator does the same with one
// annotation on the pod it creates.
func (o *operator) standPod(ctx context.Context, desired *Pod, now time.Time) (*Pod, error) {
	// A pod that connects to the broker waits while none can start, and a
	// live one keeps running with what it has.
	if ready, err := o.prepareBusClient(ctx, &desired.Spec, desired.Metadata.Namespace); err != nil || !ready {
		if err != nil {
			return nil, err
		}
		return o.keptPod(ctx, desired.Metadata.Namespace, desired.Metadata.Name)
	}
	if err := stampTemplateHash(&desired.Metadata, desired.Spec); err != nil {
		return nil, err
	}
	namespace, name := desired.Metadata.Namespace, desired.Metadata.Name

	live, err := o.readPod(ctx, namespace, name)
	if errors.Is(err, apiclient.ErrNotFound) {
		created, err := CreatePod(ctx, o.client, desired)
		if errors.Is(err, apiclient.ErrConflict) {
			// Another pass, or another copy of this operator, created
			// the pod first, which is success. The next pass reads it.
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		return created, nil
	}
	if err != nil {
		return nil, err
	}

	// A pod on its way out counts as still present. The delete this
	// operator sent is in progress, and the pass leaves it alone until
	// it completes, so one divergence causes one delete and not one
	// delete per pass.
	//
	// On a class that is not per-node this wait is also the ReadWriteOnce
	// handoff for the catalog pod, whose claim admits one pod at a time:
	// the pass creates the replacement only after the old pod releases
	// the claim, which is the create on the not-found branch above.
	//
	// A screen pod's catalog claim is ReadWriteOnce on such a class as
	// well, so the same wait is its handoff: the replacement mounts the
	// claim only after the pod before it has released it.
	if live.Metadata.DeletionTimestamp != "" {
		return live, nil
	}

	// A pod that the kubelet ended is replaced after a wait
	// (endedpods.go). A pod of another template is not: the person who
	// changed the template can have fixed what the kubelet refused, so
	// the branch below replaces it at once, and the new pod has no count.
	if endedpods.Ended(live.Status.Phase) && sameTemplate(&live.Metadata, &desired.Metadata) {
		return o.replaceEnded(ctx, live, desired, now)
	}

	// A live pod stamped with a different hash is stale, and so is one
	// carrying no stamp at all. The delete is the whole replacement:
	// the next pass finds no pod and creates the one it built.
	if !sameTemplate(&live.Metadata, &desired.Metadata) {
		if err := DeletePod(ctx, o.client, namespace, name); err != nil {
			return nil, err
		}
		o.forgetPod(namespace, name)
		return markedDeleted(live, now), nil
	}
	return live, nil
}

// keptPod is the live pod, which the pass keeps as it is, or nil when
// there is none.
func (o *operator) keptPod(ctx context.Context, namespace, name string) (*Pod, error) {
	live, err := o.readPod(ctx, namespace, name)
	if errors.Is(err, apiclient.ErrNotFound) {
		return nil, nil
	}
	return live, err
}

// markedDeleted is a copy of a pod that this pass has just deleted, with a
// deletionTimestamp. The pod usually stays until the kubelet stops its
// containers, and each later pass reads it with the deletionTimestamp that
// the API server wrote. The copy gives the deleting pass the same view, so
// a status that this pass writes says that the operator is replacing the
// pod, and not that the pod does not exist yet.
func markedDeleted(live *Pod, now time.Time) *Pod {
	deleted := *live
	deleted.Metadata.DeletionTimestamp = now.UTC().Format(time.RFC3339)
	return &deleted
}

// TemplateHash reduces one built spec to the string the annotation
// carries. fnv-1a is enough, because the whole job is to tell one
// pass's output from another's. Nothing signs the value and nothing
// outside this operator reads it, so the hash needs no collision
// resistance against an attacker.
//
// The input is the spec alone and never the metadata, so the
// annotation is not part of what it hashes and a stamped pod hashes to
// the same value as the pod before the stamp.
func templateHash(spec any) (string, error) {
	body, err := json.Marshal(spec)
	if err != nil {
		return "", err
	}
	sum := fnv.New64a()
	// A hash never fails a write, so the error is the interface's and
	// not a state this code can reach.
	_, _ = sum.Write(body)
	return strconv.FormatUint(sum.Sum64(), 16), nil
}

// StampTemplateHash writes the hash of one built spec onto the object
// that carries it. The caller hands in the metadata and the spec of
// the same object, and the stamp is what a later pass compares
// against.
func stampTemplateHash(metadata *ObjectMeta, spec any) error {
	hash, err := templateHash(spec)
	if err != nil {
		return err
	}
	if metadata.Annotations == nil {
		metadata.Annotations = map[string]string{}
	}
	metadata.Annotations[templateHashAnnotation] = hash
	return nil
}

// SameTemplate reports whether a live pod carries the hash the pass
// just stamped on the pod it built. An absent annotation reads as an
// empty string, which never equals a hash, so a pod created by
// anything but this operator counts as diverged.
func sameTemplate(live, desired *ObjectMeta) bool {
	return live.Annotations[templateHashAnnotation] == desired.Annotations[templateHashAnnotation]
}

// The newest generation any condition of a status judged, and zero for a
// status that holds none.
func observedGeneration(conditions []Condition) int64 {
	var newest int64
	for _, condition := range conditions {
		newest = max(newest, condition.ObservedGeneration)
	}
	return newest
}
