package main

// The matcher finds the two ports of each MidiConnection and writes them
// to its status. The pod on their machine reads them there, makes the
// connection, and reports it in the MidiPort of the source. The matcher
// turns that report into the condition Connected. The same pass assigns
// the ports of each Synthesizer.

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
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

	ports, connections, synthesizers, nodes *informer.Collection

	// written has the version of each MidiConnection that the matcher
	// wrote, because the watch can deliver it after the next pass starts.
	written, synthWritten *memo.Versions
	selectors             *selectors
}

func newMatcher(client *apiclient.Client, recorder *events.Recorder, report func(string)) *matcher {
	return &matcher{client: client, recorder: recorder, report: report, written: memo.New(), synthWritten: memo.New(), selectors: newSelectors()}
}

// run matches until ctx ends. When it returns, no pass is running, so
// the caller can release the Lease.
func (m *matcher) run(ctx context.Context, watcher dynamic.Interface) {
	wake := newWaker()
	m.ports = wake.follow(ctx, watcher, informer.Source{Resource: portsResource}, informer.Options{Handler: markHandler(wake.signal, portMark)})
	m.connections = wake.follow(ctx, watcher, informer.Source{Resource: connectionsResource}, informer.Options{Handler: markHandler(wake.signal, specMark)})
	m.synthesizers = wake.follow(ctx, watcher, informer.Source{Resource: synthesizersResource}, informer.Options{Handler: markHandler(wake.signal, synthSpecMark)})
	m.nodes = wake.follow(ctx, watcher, informer.Source{Resource: nodesResource}, informer.Options{
		Handler: markHandler(wake.signal, nodeMark), Transform: keepReadiness,
	})
	watched := []*informer.Collection{m.ports, m.connections, m.synthesizers, m.nodes}
	defer waitForEnd(watched)
	loop{watched: watched, quiet: matcherQuiet, retry: matcherRetry, report: m.report, pass: m.pass}.run(ctx, wake)
}

// A mark has the UID, because an object that was deleted and created
// again while the watch was down arrives as an update.
func portMark(port midiPort) string { return fmt.Sprintf("%s %+v", port.Metadata.UID, port.Status) }
func specMark(c midiConnection) string {
	return fmt.Sprint(c.Metadata.UID, c.Metadata.Generation)
}
func synthSpecMark(s synthesizerObject) string {
	return fmt.Sprint(s.Metadata.UID, s.Metadata.Generation)
}
func nodeMark(node corev1.Node) string { return fmt.Sprint(node.UID, isReady(node)) }

func isReady(node corev1.Node) bool {
	return slices.ContainsFunc(node.Status.Conditions, func(condition corev1.NodeCondition) bool {
		return condition.Type == corev1.NodeReady && condition.Status == corev1.ConditionTrue
	})
}

// keepReadiness drops everything of a Node but its name and conditions
// from the store. The rest, such as the list of images, is large.
func keepReadiness(node *unstructured.Unstructured) {
	held, _, _ := unstructured.NestedFieldNoCopy(node.Object, "status", "conditions")
	node.SetAnnotations(nil)
	node.SetLabels(nil)
	delete(node.Object, "spec")
	node.Object["status"] = map[string]any{"conditions": held}
}

func (m *matcher) pass(ctx context.Context) (bool, error) {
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
	return false, errors.Join(errors.Join(problems...), m.matchSynthesizers(ctx, find))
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
		if next.Reason == reasonConnecting {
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

// severity orders the reasons, so that when both ends have a problem,
// the condition has the reason of the one that a person must fix first.
var severity = []string{reasonInvalidSelector, reasonSeveralMatches, reasonNoMatch, reasonDifferentMachines, reasonNodeNotReady}

// worst returns the most severe problem of the two ends, with the
// messages of all of them, or nil.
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

// reported returns what the pod on the machine reports about the
// connection from a port to another.
func reported(from *midiPort, to string) (conditions.Status, string, string) {
	at := slices.IndexFunc(from.Status.Connections, func(c portConnection) bool { return c.Port == to })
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
