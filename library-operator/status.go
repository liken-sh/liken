package main

// Every status this operator writes comes from the one derivation in
// this file, and the derivation reads nothing but its arguments. The
// shape matters because the loop is level-triggered: a pass must reach
// the same status from the same facts, whatever order the events
// arrived in, and a function of its arguments cannot do otherwise.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/api/resource"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/kubernetes/memo"
)

// Everything one pass observed about one Library, gathered so
// the derivation stays one function of its arguments: what the API
// server says about the storage, which Catalog the namespace resolved
// to and how its pod is doing, what the
// namespace's reporter last said about this library, whether that
// reporter is on the bus, and the namespace the operator's own Service
// is in.
type libraryObservation struct {
	// Why no pod that connects to the broker can start in the Library's
	// namespace, or an empty blocker.
	clients           blocker
	bound             binding
	choice            catalogChoice
	report            *libraryReport
	online            bool
	operatorNamespace string
	// The Jobs the pass listed, which say which open run rows still have a Job
	// behind them.
	jobs []Job
	// What the Library's ordered sources resolved to against the
	// MetadataProviders this pass checked. An empty reason is a Library that
	// names no source, and that Library carries no Sources condition.
	sources sourcesVerdict
	// One entry per name in spec.sources, resolved against the same providers
	// the verdict above read.
	resolved []librarySource
	// The Job of this Library whose pod has not started, or the Job that
	// failed with no later success, and nil while the Jobs do their work.
	fault *jobFault
	// The GPU claim templates the Library's enabled workers name, and
	// whether each one exists.
	gpuTemplates gpuClaimTemplates
	// The last fit of the Library's titles model that the broker holds, or
	// nil.
	titlesFit *titlesFit
	// The last placing of the Library's end titles that the broker holds, or
	// nil.
	titlesPlacing *titlesPlacing
	// The time until which a durable catalog copy that is behind holds the
	// Library's Jobs, and zero while nothing holds them.
	copiesHeldUntil time.Time
}

// podRequestsOf sums the requests of the pod of the newest Job of a
// Library, and is nil while the Library has no Job. A Job that fills gaps
// runs fewer containers than a walk, so the sum follows the Job that
// started last.
//
// The agent of a Job is a native sidecar, an init container that the
// kubelet counts in the pod's requests, so both lists count here.
func podRequestsOf(jobs []Job) *LibraryRequests {
	var newest *Job
	for at := range jobs {
		job := &jobs[at]
		if newest == nil || job.Metadata.CreationTimestamp.After(newest.Metadata.CreationTimestamp) {
			newest = job
		}
	}
	if newest == nil {
		return nil
	}
	cpu, memory := resource.Quantity{}, resource.Quantity{}
	for _, container := range slices.Concat(newest.Spec.Template.Spec.InitContainers,
		newest.Spec.Template.Spec.Containers) {
		for name, sum := range map[string]*resource.Quantity{"cpu": &cpu, "memory": &memory} {
			amount, err := resource.ParseQuantity(container.Resources.Requests[name])
			if err != nil {
				continue
			}
			sum.Add(amount)
		}
	}
	return &LibraryRequests{CPU: cpu.String(), Memory: memory.String()}
}

// deriveLibraryStatus builds the whole status of one Library from one
// pass's observation and nothing else. A nil report is one the reporter
// has said nothing about yet.
func deriveLibraryStatus(library *Library, seen libraryObservation, now time.Time) LibraryStatus {
	status := LibraryStatus{
		Volume:         seen.bound.volume,
		Sources:        seen.resolved,
		SourcesSummary: sourcesSummary(seen.resolved),
		PodRequests:    podRequestsOf(seen.jobs),
	}

	// The webhook address names the operator's own Service and this
	// Library, so it holds for the whole life of the Library. It is
	// reported on the same condition the schedule is written on, so a
	// Library that is not being scanned reports no address to send an
	// import to.
	if libraryStands(seen.bound, seen.choice) {
		status.Webhook = webhookURL(seen.operatorNamespace,
			library.Metadata.Namespace, library.Metadata.Name)
	}

	// The counts, the times, and the runs are the reporter's, carried
	// through as it published them. A Library with no report has zero
	// counts, and the Ready condition says why. Its last walk and its runs
	// keep the values that the status recorded from an earlier report,
	// because the schedule reads them while no report has arrived
	// (lastWalkStart).
	status.LastWalk = library.Status.LastWalk
	status.Runs = library.Status.Runs
	if latest := seen.report; latest != nil {
		status.Titles = latest.Titles
		status.Unidentified = latest.Unidentified
		status.Items = latest.Items
		status.Files = latest.Files
		status.RemovedLastSweep = latest.RemovedLastSweep
		// The catalog keeps one runs row for each worker, and a walk
		// that starts writes over the last walk's finish. So the report
		// of a running walk has no lastWalk, and the status keeps the
		// finish of the walk before it.
		if !latest.Walking {
			status.LastWalk = latest.LastWalk
		}
		status.LastChange = latest.LastChange
		status.Runs = statusRuns(latest.Runs)
		// The gap counts and the two identity counts are the reporter's own,
		// carried through as it published them, so the number the operator
		// schedules on is the number a person reads.
		// The color and the dialogue have a switch each, so that a cluster can
		// read a volume that another one writes to. Their counts there are work
		// for no Job.
		status.Gaps = maps.Clone(latest.Gaps)
		if !library.Spec.Color.runs() {
			delete(status.Gaps, factColor)
		}
		if !library.Spec.Dialogue.runs() {
			delete(status.Gaps, factDialogue)
		}
		status.Waiting = latest.Waiting
		status.Unresolved = latest.Unresolved
		status.Fights = latest.Fights
	}

	// The conditions are built on a copy of the ones the Library
	// carries, because SetCondition writes in place and the caller
	// compares this status against the Library's own to decide whether
	// to write at all. Writing through the Library's slice would make
	// every status look unchanged.
	conditions := slices.Clone(library.Status.Conditions)
	generation := library.Metadata.Generation
	ready := readyCondition(seen, library.Spec.scanSchedule(), generation)
	conditions = SetCondition(conditions, boundCondition(seen.bound, generation), now)
	conditions = SetCondition(conditions, ready, now)
	// A Library that names no source carries no Sources condition at all,
	// because there is nothing to report about a list it does not have. One it
	// carried before is removed.
	if seen.sources.reason != "" {
		conditions = SetCondition(conditions, sourcesCondition(seen.sources, generation), now)
	} else {
		conditions = slices.DeleteFunc(conditions, func(c Condition) bool { return c.Type == conditionSources })
	}
	// A Library whose enabled workers name no template carries no
	// GPUClaimTemplates condition, and one it carried before is removed.
	templates, named := gpuClaimTemplatesCondition(seen.gpuTemplates, library.Metadata.Namespace, generation)
	if named {
		conditions = SetCondition(conditions, templates, now)
	} else {
		conditions = slices.DeleteFunc(conditions, func(c Condition) bool { return c.Type == conditionGPUClaimTemplates })
	}
	// The titles models are the one part of the status that the status
	// itself carries from pass to pass: a fit's result is retained on a
	// broker that keeps nothing across a restart, and the fit is not run
	// again to learn its score.
	status.TitlesModels = titlesModelsStatus(library, seen.titlesFit, seen.titlesPlacing)
	var marked titlesMarked
	if seen.report != nil {
		marked = seen.report.TitlesMarked
	}
	model, runs := endTitlesModelCondition(library, status.TitlesModels, marked, titlesJobRuns(library, seen.jobs, titlesFitMode),
		generation)
	if runs {
		conditions = SetCondition(conditions, model, now)
	} else {
		conditions = slices.DeleteFunc(conditions, func(c Condition) bool { return c.Type == conditionEndTitlesModel })
	}
	status.Conditions = conditions
	status.Phase = libraryPhase(ready, library, seen)
	return status
}

// LibraryPhase says what the library is doing, in the word a person reads in
// the status column. It reads the Ready condition this same derivation built,
// so the column and the condition never disagree. The phase is Offline when
// the reporter has left the bus, Blocked while a Job's pod has not started,
// Failed while a Job failed and no later Job succeeded, Pending while any
// other step of the path is missing, Failed while the scan run carries a
// failure, Scanning while the report says a walk runs, Enriching while the
// report carries an enrich run that has started and not finished, and Idle
// otherwise.
//
// A run row whose Job the pass did not list reads as no run at all, so a
// library whose Job died mid-run reads Idle and not Scanning or Enriching for
// ever.
func libraryPhase(ready Condition, library *Library, seen libraryObservation) string {
	latest := seen.report
	namespace, name := library.Metadata.Namespace, library.Metadata.Name
	switch {
	case ready.Reason == reasonOffline:
		return phaseOffline
	case ready.Reason == reasonJobNotStarted:
		return phaseBlocked
	case ready.Reason == reasonJobFailed:
		return phaseFailed
	case ready.Status != ConditionTrue:
		return phasePending
	case latest != nil && scanRunOf(latest).Failure != "":
		return phaseFailed
	case latest != nil && latest.Walking &&
		!runAbandoned(scanRunOf(latest), seen.jobs, namespace, name):
		return phaseScanning
	case latest != nil && enrichInFlight(latest.Runs, seen.jobs, namespace, name):
		return phaseEnriching
	default:
		return phaseIdle
	}
}

// scanRunOf is the full walk's own run out of a report, and an empty run
// where the report carries none. The commit and the failure of a library
// are the scan worker's alone, because a folder rescan reads one folder
// and never the repository.
func scanRunOf(latest *libraryReport) libraryRun {
	run, _ := runOf(latest.Runs, workerScan)
	return run
}

// Whether an enricher of this library is in flight, which the runs say: a row
// for the enrich worker with a start and no finish. The reporter derives
// Walking the same way from the scan row.
//
// The Jobs the pass listed are read beside the row, because a row whose Job
// is gone is a run that died and not a run in flight.
func enrichInFlight(runs []libraryRun, jobs []Job, namespace, library string) bool {
	run, held := runOf(runs, workerEnrich)
	return held && !run.Started.IsZero() && run.Finished.IsZero() &&
		!runAbandoned(run, jobs, namespace, library)
}

// The Sources condition reports the providers a Library names: True when
// every one exists and one of them serves the facts this library needs,
// and False with the reason that names what is wrong.
func sourcesCondition(verdict sourcesVerdict, generation int64) Condition {
	status := ConditionFalse
	if verdict.reason == reasonSourcesReady {
		status = ConditionTrue
	}
	return Condition{
		Type:               conditionSources,
		Status:             status,
		ObservedGeneration: generation,
		Reason:             verdict.reason,
		Message:            verdict.message,
	}
}

// boundCondition reports the storage. The volume is the whole verdict:
// the binding carries one only when the claim exists, is bound, and
// its PersistentVolume was read.
func boundCondition(bound binding, generation int64) Condition {
	status := ConditionFalse
	if bound.volume != nil {
		status = ConditionTrue
	}
	return Condition{
		Type:               conditionBound,
		Status:             status,
		ObservedGeneration: generation,
		Reason:             bound.reason,
		Message:            bound.message,
	}
}

// ReadyCondition reports whether this library is being scanned.
// Ready is the whole path working: the storage is bound, the namespace
// holds one Catalog whose pod runs with every container ready, the
// walk's schedule parses, the Library's Jobs start and succeed, the
// reporter is on the bus, and it has reported this library. Each reason names the step that has not
// happened, so the condition says where to look.
func readyCondition(seen libraryObservation, schedule string, generation int64) Condition {
	condition := Condition{
		Type:               conditionReady,
		Status:             ConditionFalse,
		ObservedGeneration: generation,
	}
	_, blocker := catalogPodBlocker(seen.choice.pod)
	_, unparsed := parseScanSchedule(schedule)
	switch {
	case seen.bound.volume == nil:
		condition.Reason = reasonNotBound
		condition.Message = "the library's storage is not bound"
	case seen.choice.catalog == nil:
		// The namespace has no single Catalog, so the Library waits. The
		// reason and message are the catalog choice's own, which name whether
		// the namespace has none or several.
		condition.Reason = seen.choice.reason
		condition.Message = seen.choice.message
	case seen.clients.reason != "":
		// Every Job of the Library and the reporter connect to the
		// broker, so the Library waits until they can.
		condition.Reason = seen.clients.reason
		condition.Message = seen.clients.message
	case blocker != "":
		condition.Reason = reasonCatalogPending
		condition.Message = blocker
	case !seen.copiesHeldUntil.IsZero():
		condition.Reason = reasonCatalogCopiesBehind
		condition.Message = fmt.Sprintf("a copy of the catalog has not caught up with its peers, so the Library's Jobs wait; "+
			"they start anyway at %s", seen.copiesHeldUntil.UTC().Format(time.RFC3339))
	case unparsed != nil:
		// The operator starts every walk from this schedule, so a schedule
		// it cannot read is a Library that never walks.
		condition.Reason = reasonScheduleInvalid
		condition.Message = unparsed.Error()
	case seen.fault != nil:
		// A Job that cannot start holds the Library's gate, and a Job that
		// failed did not do its work, so the Library is not being scanned
		// whatever the reporter says.
		condition.Reason = seen.fault.reason
		condition.Message = seen.fault.message()
	case !seen.online:
		condition.Reason = reasonOffline
		condition.Message = "the namespace's reporter is not on the bus"
	case seen.report == nil:
		condition.Reason = reasonNoReport
		condition.Message = "the reporter has not reported this library yet"
	default:
		condition.Status = ConditionTrue
		condition.Reason = reasonReady
		condition.Message = fmt.Sprintf("the reporter reports %d titles", seen.report.Titles)
	}
	return condition
}

// everyContainerReady reports whether the kubelet marks every
// container of a catalog pod ready.
func everyContainerReady(pod *Pod) bool {
	return everyContainerReadyBeside(pod, catalogContainer)
}

// everyContainerReadyBeside reports whether the kubelet marks every
// container in the pod ready, where agent names the Corrosion agent's
// own container. A pod the kubelet has said nothing about is not ready:
// an empty list is a pod that is still starting, not a pod whose
// containers all passed.
//
// The agent counts here as much as the container beside it, and the
// kubelet reports it under initContainerStatuses because it is a native
// sidecar. A pod whose agent has not opened its API is not up.
//
// A durable copy of a store past the first runs the agent as its own
// container and carries no sidecar, so the agent is looked for in both
// lists.
//
// The catchup container does not count. Its verdict says whether the copy
// has caught up with its peers, which only the PodDisruptionBudget and the
// Catalog's CopiesCaughtUp read. A copy that is behind stays a ready peer
// in the gossip slice, because DNS answers a headless name from ready
// endpoints alone and a copy that refills must still be found, and it
// stays an up copy to every reader here.
func everyContainerReadyBeside(pod *Pod, agent string) bool {
	if !containerReady(pod.Status.InitContainerStatuses, agent) &&
		!containerReady(pod.Status.ContainerStatuses, agent) {
		return false
	}
	if len(pod.Status.ContainerStatuses) == 0 {
		return false
	}
	for _, container := range pod.Status.ContainerStatuses {
		if !container.Ready && container.Name != catchupContainer {
			return false
		}
	}
	return true
}

// containerReady reads one named container's readiness out of a status
// list. A container the kubelet has not reported is not ready.
func containerReady(statuses []ContainerStatus, name string) bool {
	for _, status := range statuses {
		if status.Name == name {
			return status.Ready
		}
	}
	return false
}

// podPendingMessage prefers the kubelet's own words, because the
// ordinary hold is the volume: a pod whose claim no node can mount
// says so, and that sentence is the part a person acts on.
func podPendingMessage(pod *Pod) string {
	if pod.Status.Message != "" {
		return pod.Status.Message
	}
	if pod.Status.Phase == podRunning {
		return "the catalog pod runs and not every container is ready"
	}
	return "the catalog pod has not started"
}

func podFailureMessage(pod *Pod) string {
	if pod.Status.Message != "" {
		return "the kubelet ended the catalog pod: " + strings.TrimSuffix(pod.Status.Message, ".")
	}
	if pod.Status.Reason != "" {
		return "the kubelet ended the catalog pod: " + pod.Status.Reason
	}
	return "the kubelet ended the catalog pod"
}

// writeLibraryStatus writes the status compose derives from the
// Library, and only when it differs from the one the Library carries.
// Without the compare, the backstop tick would be one write per library
// every ten seconds, and every watcher of the Libraries would receive
// each one.
//
// The copy the compare reads is current: objectcache.go reads the
// Library from the API server where the store's copy is older than this
// operator's own write. A write that another writer's change refused
// with a 409 reads the Library again, composes the status from the fresh
// copy, and writes once more (memo.SettleStatus).
func writeLibraryStatus(ctx context.Context, recorder *events.Recorder, c *apiclient.Client, versions *memo.Versions,
	library *Library, compose func(*Library) LibraryStatus) error {
	// before is the status the last compose replaced, which is the status
	// the API server held when it took the write, so the Events name what
	// changed on the server.
	var before LibraryStatus
	written, err := memo.SettleStatus(c.WithContext(ctx), versions, libraryPath(library.Metadata.Namespace, library.Metadata.Name), library,
		func(held *Library) bool {
			desired := compose(held)
			if same, err := sameStatus(held.Status, desired); err == nil && same {
				return false
			}
			before = held.Status
			held.Status = desired
			return true
		})
	if written {
		object := libraryReference(library)
		postTransitions(recorder, object, before.Conditions, library.Status.Conditions)
		postWalkEnd(recorder, object, before, library.Status)
		postWebhooksEnd(recorder, object, before, library.Status)
		postTitlesPlaced(recorder, object, before, library.Status)
	}
	// A Library deleted during the pass is the state its departure
	// ends in, and has no status left to write.
	if errors.Is(err, apiclient.ErrNotFound) {
		return nil
	}
	return err
}

// sameStatus compares the marshaled form, because that is what the API
// server stores and what each field's omitempty decides: two statuses
// that marshal alike write alike.
func sameStatus[T any](current, desired T) (bool, error) {
	was, err := json.Marshal(current)
	if err != nil {
		return false, err
	}
	wants, err := json.Marshal(desired)
	if err != nil {
		return false, err
	}
	return string(was) == string(wants), nil
}
