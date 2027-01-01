package main

// The matcher finds the two ports of each MidiConnection and writes them
// to its status. The pod on their machine reads them there, makes the
// connection, and reports it in the MidiPort of the source. The matcher
// turns that report into the condition Connected. The same pass assigns
// the ports of each Synthesizer, chooses the machine of each MidiClock,
// and runs the program of each Sequencer.

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	resourceapi "k8s.io/api/resource/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/kubernetes/memo"
)

// matcherRetry is the wait before the pass that follows a failed one,
// such as one whose status write the API server refused while it
// restarted.
const matcherRetry = 30 * time.Second

// matcherQuiet is how long the cluster must be quiet before a pass. The
// ports of one device arrive one at a time, and a connection keeps the
// port that it has. Without the wait, a selector that matches every jack
// of an interface would get the first one that arrived, and not the
// reason SeveralMatches.
const matcherQuiet = 500 * time.Millisecond

type matcher struct {
	client   *apiclient.Client
	recorder *events.Recorder
	report   func(string)

	// podName and namespace are the ones of the matcher's own pod.
	podName, namespace string
	image              string

	ports, connections, nodes                    *informer.Collection
	synthesizers, midiClocks, sequencers, slices *optional
	// forClocks and forSequencers have every kind that a pass reads for a
	// MidiClock and for a Sequencer.
	forClocks, forSequencers []*optional

	// pods and claims are the ones that the matcher made.
	pods   children[pod, *pod]
	claims children[resourceClaimObject, *resourceClaimObject]

	// wake starts a pass, and later does so at laterAt, when a pod may be
	// replaced or a name may be free.
	wake    waker
	later   *time.Timer
	laterAt time.Time

	// written has the version of each MidiConnection that the matcher
	// wrote, because the watch can deliver it after the next pass starts.
	written, synthWritten, clockWritten, sequencerWritten *memo.Versions
	selectors                                             *selectors
}

func newMatcher(client *apiclient.Client, recorder *events.Recorder, podName, namespace string, report func(string)) *matcher {
	return &matcher{
		client: client, recorder: recorder, report: report, podName: podName, namespace: namespace, wake: newWaker(),
		written: memo.New(), synthWritten: memo.New(), clockWritten: memo.New(), sequencerWritten: memo.New(), selectors: newSelectors(),
		pods:   children[pod, *pod]{client: client, versions: memo.New(), collection: podsPath},
		claims: children[resourceClaimObject, *resourceClaimObject]{client: client, versions: memo.New(), collection: resourceClaimsPath},
	}
}

// run matches until ctx ends. When it returns, no pass is running, so
// the caller can release the Lease.
func (m *matcher) run(ctx context.Context, watcher dynamic.Interface) {
	wake := m.wake
	m.ports = wake.follow(ctx, watcher, informer.Source{Resource: portsResource}, informer.Options{Handler: markHandler(wake.signal, portMark)})
	m.connections = wake.follow(ctx, watcher, informer.Source{Resource: connectionsResource}, informer.Options{Handler: markHandler(wake.signal, specMark)})
	m.synthesizers = wake.followOptional(ctx, watcher, informer.Source{Resource: synthesizersResource}, informer.Options{Handler: markHandler(wake.signal, synthSpecMark)})
	m.nodes = wake.follow(ctx, watcher, informer.Source{Resource: nodesResource}, informer.Options{
		Handler: markHandler(wake.signal, nodeMark), Transform: keepReadiness,
	})
	m.midiClocks = wake.followOptional(ctx, watcher, informer.Source{Resource: clocksResource}, informer.Options{Handler: markHandler(wake.signal, clockMark)})
	m.sequencers = wake.followOptional(ctx, watcher, informer.Source{Resource: sequencersResource}, informer.Options{Handler: markHandler(wake.signal, sequencerMark)})
	m.slices = wake.followOptional(ctx, watcher, informer.Source{Resource: slicesResource, FieldSelector: "spec.driver=" + domain}, informer.Options{Handler: markHandler(wake.signal, sliceMark)})
	pods := wake.followOptional(ctx, watcher, informer.Source{Resource: podsResource, LabelSelector: managedByLabel + "=" + component}, informer.Options{Handler: markHandler(wake.signal, podMark)})
	claims := wake.followOptional(ctx, watcher, informer.Source{Resource: claimsResource, LabelSelector: managedByLabel + "=" + component}, informer.Options{Handler: markHandler(wake.signal, claimMark)})
	m.pods.watch, m.claims.watch = pods.Collection, claims.Collection
	watched := []*informer.Collection{m.ports, m.connections, m.nodes}
	m.forClocks = []*optional{m.midiClocks, m.slices, pods, claims}
	m.forSequencers = append(slices.Clone(m.forClocks), m.synthesizers, m.sequencers)
	defer waitForEnd(watched, m.forSequencers...)
	defer func() {
		if m.later != nil {
			m.later.Stop()
		}
	}()
	loop{watched: watched, programs: m.forSequencers, quiet: matcherQuiet, retry: matcherRetry, report: m.report, work: "matching the MidiConnections", pass: m.pass}.run(ctx, wake)
}

// A mark has the UID, because an object that was deleted and created
// again while the watch was down arrives as an update.
func portMark(port midiPort) string { return fmt.Sprintf("%s %+v", port.Metadata.UID, port.Status) }
func specMark(c midiConnection) string {
	return fmt.Sprint(c.Metadata.UID, c.Metadata.Generation)
}
func synthSpecMark(s synthesizerObject) string {
	return fmt.Sprint(s.Metadata.UID, s.Metadata.Generation, " ", receivedChannels(s))
}
func nodeMark(node corev1.Node) string {
	return fmt.Sprint(node.UID, isReady(node), node.Labels[routerLabel])
}

// clockMark leaves out the followers and the tempo, which a matcher
// doesn't read.
func clockMark(c midiClock) string {
	return fmt.Sprint(c.Metadata.UID, c.Metadata.Generation, " ", c.Status.Node, c.Status.meter)
}
func sequencerMark(s sequencerObject) string {
	return fmt.Sprint(s.Metadata.UID, s.Metadata.Generation)
}
func sliceMark(s resourceapi.ResourceSlice) string {
	free, published := programCables(s)
	return fmt.Sprint(s.UID, free, published)
}
func podMark(p corev1.Pod) string {
	return fmt.Sprint(p.UID, p.DeletionTimestamp, digestOf(p.Status))
}
func claimMark(c resourceapi.ResourceClaim) string {
	return fmt.Sprint(c.UID, c.DeletionTimestamp, c.Annotations[specAnnotation])
}

// routerLabel is what liken sets on each of its machines. A machine with
// another system has no such label, and is known by its MidiPorts.
const routerLabel = "liken.sh/midi"

func isReady(node corev1.Node) bool {
	return slices.ContainsFunc(node.Status.Conditions, func(condition corev1.NodeCondition) bool {
		return condition.Type == corev1.NodeReady && condition.Status == corev1.ConditionTrue
	})
}

// keepReadiness drops everything of a Node but its name, its conditions,
// and the label of the router from the store. The rest, such as the list
// of images, is large.
func keepReadiness(node *unstructured.Unstructured) {
	held, _, _ := unstructured.NestedFieldNoCopy(node.Object, "status", "conditions")
	node.SetAnnotations(nil)
	router, labeled := node.GetLabels()[routerLabel]
	node.SetLabels(nil)
	if labeled {
		node.SetLabels(map[string]string{routerLabel: router})
	}
	delete(node.Object, "spec")
	node.Object["status"] = map[string]any{"conditions": held}
}

func (m *matcher) pass(ctx context.Context) (bool, error) {
	// A pod or a claim that can't be read looks like one that is missing, so
	// a program and its status stay as they are until all of it can be read.
	// A kind that can be read a moment later starts another pass, and this one
	// must not take its objects for missing.
	readsSynthesizers, readsClocks := m.synthesizers.Synced(), synced(m.forClocks)
	readsSequencers := readsSynthesizers && readsClocks && synced(m.forSequencers)
	view := m.connections.View()
	view.Whole = true
	wanted, err := informer.List[midiConnection](m.client, informer.Held{View: view, Versions: m.written}, connectionsPath, connectionPath)
	if err != nil {
		return false, fmt.Errorf("listing the MidiConnections: %w", err)
	}
	find := &finder{ports: informer.CachedList[midiPort](m.ports.View()), ready: map[string]bool{}, compiled: m.selectors}
	for _, node := range informer.CachedList[corev1.Node](m.nodes.View()) {
		find.ready[node.Name] = isReady(node)
	}
	defer m.selectors.forgetUnused()

	var problems []error
	listed := map[string]bool{}
	for index := range wanted {
		if ctx.Err() != nil {
			return false, errors.Join(problems...)
		}
		item := &wanted[index]
		listed[item.Metadata.Name] = true
		if err := m.settle(ctx, item, find); err != nil {
			problems = append(problems, fmt.Errorf("writing the status of the MidiConnection %s: %w", item.Metadata.Name, err))
		}
	}
	m.written.ForgetGone(view.Store, listed)
	var synthesizers []synthesizerObject
	var clocks []midiClock
	if readsSynthesizers {
		synthesizers, err = m.matchSynthesizers(ctx, find)
		problems = append(problems, err)
	}
	if readsClocks {
		clocks, err = m.matchClocks(ctx, find)
		problems = append(problems, err)
	}
	if readsSequencers {
		problems = append(problems, m.matchSequencers(ctx, find, clocks, synthesizers))
	}
	return false, errors.Join(problems...)
}

func (m *matcher) settle(ctx context.Context, item *midiConnection, find *finder) error {
	var next conditions.Condition
	var transitioned bool
	written, err := informer.SettleStatus[midiConnection](m.client, m.written, connectionPath(item.Metadata.Name), item, func(held *midiConnection) bool {
		var status midiConnectionStatus
		status, next = match(ctx, held, find)
		status.Conditions = slices.Clone(held.Status.Conditions)
		transitioned = conditions.Set(&status.Conditions, next)
		if reflect.DeepEqual(held.Status, status) {
			return false
		}
		held.APIVersion, held.Kind, held.Status = apiVersion, connectionKind, status
		return true
	})
	if errors.Is(err, apiclient.ErrNotFound) {
		// Somebody deleted the object during the pass.
		return nil
	}
	if written && transitioned {
		bad := conditions.False
		if slices.Contains([]string{reasonConnecting, reasonClockNotSent, reasonSequencerNotRunning, reasonMuted}, next.Reason) {
			bad = ""
		}
		m.recorder.Transition(events.ObjectReference{
			APIVersion: apiVersion, Kind: connectionKind, Name: item.Metadata.Name, UID: item.Metadata.UID,
		}, next, bad)
	}
	return err
}

// maxMessage is the maxLength of a condition's message in the CRD. The
// API server refuses a whole status write for one that is longer.
const maxMessage = 32768

// match returns the status of a MidiConnection without its conditions,
// and the condition Connected.
func match(ctx context.Context, item *midiConnection, find *finder) (midiConnectionStatus, conditions.Condition) {
	from := find.choose(ctx, "from", source, item.Spec.From, item.Status.From)
	to := find.choose(ctx, "to", destination, item.Spec.To, item.Status.To)

	var next midiConnectionStatus
	if from.port != nil {
		next.From = from.port.Metadata.Name
	}
	if to.port != nil {
		next.To = to.port.Metadata.Name
	}
	if from.port != nil && to.port != nil && from.port.Status.Node == to.port.Status.Node {
		next.Node = from.port.Status.Node
	}

	connected := conditions.Condition{Type: conditionConnected, Status: conditions.False, ObservedGeneration: item.Metadata.Generation}
	if trouble := worst(from, to); trouble != nil {
		connected.Reason, connected.Message = trouble.reason, trouble.message
	} else {
		connected.Status, connected.Reason, connected.Message = reported(from.port, next.To)
		connected.Message += alsoMatching("from", from) + alsoMatching("to", to)
	}
	connected.Message = truncate(connected.Message, maxMessage)
	return next, connected
}

// alsoMatching names the ports that a selector matches beside the one
// that the connection keeps.
func alsoMatching(field string, end choice) string {
	if len(end.others) == 0 {
		return ""
	}
	return fmt.Sprintf(". spec.%s.selector also matches %s, and the operator keeps the current port", field, list(end.others))
}

// severity orders the reasons, so that when several ports have a problem,
// the condition has the reason of the one that a person must fix first.
var severity = []string{reasonInvalidSelector, reasonSeveralMatches, reasonNoMatch, reasonDifferentMachines, reasonNodeNotReady, reasonConnectFailed}

// mostSevere returns the most severe problem, with the messages of all of
// them, or nil.
func mostSevere(problems []problem) *problem {
	if len(problems) == 0 {
		return nil
	}
	slices.SortStableFunc(problems, func(a, b problem) int {
		return slices.Index(severity, a.reason) - slices.Index(severity, b.reason)
	})
	var messages []string
	for _, each := range problems {
		messages = append(messages, each.message)
	}
	return &problem{problems[0].reason, strings.Join(messages, ". ")}
}

// worst returns the most severe problem of the two ends, or nil.
func worst(from, to choice) *problem {
	var problems []problem
	for _, end := range []choice{from, to} {
		if end.problem != nil {
			problems = append(problems, *end.problem)
		}
	}
	if from.port != nil && to.port != nil && from.port.Status.Node != to.port.Status.Node {
		problems = append(problems, problem{reasonDifferentMachines, fmt.Sprintf(
			"The MidiPort %s is on the machine %s and %s is on %s, and both ports must be on one machine",
			from.port.Metadata.Name, from.port.Status.Node, to.port.Metadata.Name, to.port.Status.Node)})
	}
	return mostSevere(problems)
}

// reported returns what the pod on the machine reports about the
// connection from a port to another.
func reported(from *midiPort, to string) (conditions.Status, string, string) {
	at := slices.IndexFunc(from.Status.Connections, func(c portConnection) bool { return c.Port == to })
	switch {
	case at >= 0:
	case from.Status.Muted:
		return conditions.False, reasonMuted, fmt.Sprintf(
			"The Sequencer %s/%s is muted, so %s gets none of its notes", from.Status.SequencerNamespace, from.Status.Sequencer, to)
	case from.Status.Clock != "" && !from.Status.HasProgram:
		return conditions.False, reasonClockNotSent, fmt.Sprintf(
			"No pod sends the MidiClock %q. The connection to %s is made when one claims the clock's Destination", from.Status.Clock, to)
	case from.Status.Sequencer != "" && !from.Status.HasProgram:
		return conditions.False, reasonSequencerNotRunning, fmt.Sprintf(
			"The pod of the Sequencer %s/%s has no cable yet. The connection to %s is made when it has one", from.Status.SequencerNamespace, from.Status.Sequencer, to)
	}
	if at < 0 {
		return conditions.False, reasonConnecting, fmt.Sprintf(
			"The operator's pod on the machine %s hasn't reported the connection from %s to %s", from.Status.Node, from.Metadata.Name, to)
	}
	if report := from.Status.Connections[at]; !report.Connected {
		return conditions.False, reasonConnectFailed, fmt.Sprintf(
			"The kernel on the machine %s refused to connect %s to %s: %s", from.Status.Node, from.Metadata.Name, to, report.Error)
	}
	return conditions.True, reasonPortsConnected, fmt.Sprintf("%s feeds %s", from.Metadata.Name, to)
}
