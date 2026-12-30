package main

// The part of the program on each machine that has the router. It
// publishes a MidiPort for each direction of each port of the machine's
// hardware, and makes the router's connections match the MidiConnections
// and the claims. It also ends the notes that a source leaves behind.
//
// A connection stays in the kernel when this program ends. So a restart
// changes nothing, and the program first reads what is there.

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"sync"
	"time"

	"k8s.io/client-go/dynamic"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/kubernetes/memo"
	"github.com/liken-sh/liken/kubernetes/resourceslice"
	"github.com/liken-sh/liken/midi-operator/sequencer"
)

const (
	// nodeRequestTimeout limits one request to the API server. A pass
	// that waits for one can't silence an instrument meanwhile.
	nodeRequestTimeout = 10 * time.Second

	// nodeRetry is the wait before the next try after a failure. A pod
	// that has the raw MIDI of a port open keeps the router out, and the
	// router announces nothing when it closes the port. So the node tries
	// a refused connection again on this timer until it succeeds.
	nodeRetry = 10 * time.Second
)

type node struct {
	client  *apiclient.Client
	router  router
	machine string
	sysfs   string
	// cdi is the directory of the CDI files.
	cdi         string
	report      func(string)
	wake        waker
	reset       func(cable) error
	inventories chan inventory

	ports, connections *informer.Collection
	slice              *resourceslice.Watch

	// written has the version of each MidiPort that the node wrote.
	written *memo.Versions

	// owner is the Node object, once a pass has read it.
	owner *ownerReference

	// mu keeps the calls of the kubelet and the passes from changing the
	// router at the same time. It covers fed, ringing, and holds. A pass
	// doesn't hold it while it writes to the API server, so a slow API
	// server delays no pod.
	mu sync.Mutex

	// holds has what each prepared claim has, by the claim's UID.
	holds map[string][]hold

	// fed is the connections that the last pass left in the router. A
	// source that is gone can't say which destinations it fed. The first
	// pass reads them from the status that the last pod wrote. It's nil
	// before that.
	fed map[link]bool

	// ringing has each destination that lost a source and hasn't been
	// silenced yet.
	ringing map[end]bool

	// failed has the kernel's error for each connection that it refused.
	failed map[link]string

	// skipped is what the last pass reported about cards that it left
	// out, so each is logged once.
	skipped []string
}

// newNode reads the claims that the last pod prepared. Their connections
// stay only because of that, so nothing may change the router before it.
func newNode(client *apiclient.Client, r router, machine, sysfs, cdi string, report func(string)) (*node, error) {
	holds, err := readHolds(cdi)
	if err != nil {
		return nil, err
	}
	return &node{
		client: client, router: r, machine: machine, sysfs: sysfs, cdi: cdi, report: report, wake: newWaker(),
		reset: resetCable, inventories: make(chan inventory, 1), written: memo.New(), ringing: map[end]bool{}, holds: holds,
	}, nil
}

// run keeps the machine's ports and connections current until ctx ends.
// It returns an error when the router can no longer be read.
func (n *node) run(ctx context.Context, watcher dynamic.Interface) error {
	ctx, stop := context.WithCancel(ctx)
	// The API server sends only the objects of this machine, so a change
	// on another machine wakes nothing here.
	selector := "status.node=" + n.machine
	n.ports = n.wake.follow(ctx, watcher, informer.Source{Resource: portsResource, FieldSelector: selector}, informer.Options{Handler: markHandler(n.wake.signal, uidMark)})
	n.connections = n.wake.follow(ctx, watcher, informer.Source{Resource: connectionsResource, FieldSelector: selector}, informer.Options{Handler: markHandler(n.wake.signal, chosenMark)})
	n.slice = resourceslice.Start(ctx, watcher, sliceName(n.machine), n.wake.signal, nil)
	watched := []*informer.Collection{n.ports, n.connections}
	defer waitForEnd(watched)
	instruments := make(chan struct{})
	go func() {
		defer close(instruments)
		n.followSynthesizers(ctx, watcher)
	}()
	defer func() { stop(); <-instruments }()
	if closed := (loop{watched: watched, changes: n.router.Changes(), retry: nodeRetry, report: n.report, pass: n.pass}).run(ctx, n.wake); closed {
		return fmt.Errorf("the MIDI router can no longer be read: %w", cmp.Or(n.router.Err(), errors.New("it closed")))
	}
	return nil
}

// Only this node writes its MidiPorts, so an update of one is an echo.
func uidMark(port midiPort) string { return port.Metadata.UID }

func chosenMark(c midiConnection) string {
	return fmt.Sprintf("%s %q %q %q", c.Metadata.UID, c.Status.From, c.Status.To, c.Status.Node)
}

// pass works on the router first, so that a slow API server doesn't keep
// an instrument sounding. It returns true when the kernel refused a
// connection.
func (n *node) pass(ctx context.Context) (bool, error) {
	if n.fed == nil {
		fed, err := n.publishedLinks()
		if err != nil {
			return false, err
		}
		n.mu.Lock()
		// The status names no cable of a pod, but the holds do.
		for _, holds := range n.holds {
			for _, h := range holds {
				if h.Port.Status.Direction == source {
					for _, l := range linksOf(h.connection()) {
						fed[l] = true
					}
				}
			}
		}
		n.fed = fed
		n.mu.Unlock()
	}
	now, err := n.route(ctx)
	if now == nil || ctx.Err() != nil {
		return false, err
	}
	// A slow instrument must never delay a disconnection or silence.
	// Only the latest inventory matters to the instrument loop.
	select {
	case <-n.inventories:
	default:
	}
	n.inventories <- now.found
	return len(n.failed) > 0, errors.Join(err, n.publish(ctx, now), n.publishSlice(n.sliceDevices(now)))
}

// publishedLinks returns the links of the connections between ports that
// the last pod reported.
func (n *node) publishedLinks() (map[link]bool, error) {
	published, err := n.published()
	if err != nil {
		return nil, err
	}
	links := map[link]bool{}
	for _, port := range published {
		for _, to := range port.Status.Connections {
			if to.Connected {
				for _, l := range linksOf(connection{port.Metadata.Name, to.Port}) {
					links[l] = true
				}
			}
		}
	}
	return links, nil
}

// routed is what a pass found and left in the router, for the part of
// the pass that publishes it.
type routed struct {
	found inventory
	links map[link]bool
	// asked has the connections that the MidiConnections and the claims
	// ask for, and the ones that the router didn't let go.
	asked map[connection]bool
	// held has the port of each hold.
	held []midiPort
	// free is how many cables a claim for a port can get.
	free int
}

// route makes the router's connections match the MidiConnections and the
// claims, and silences each destination that lost a source. The order
// matters: a destination is silenced after its source is disconnected, so
// that the source can't start another note, and before a new source is
// connected, so that the silence cuts none of the new one's notes.
//
// It returns nil when it can't read the router.
func (n *node) route(ctx context.Context) (*routed, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	found, skipped, err := readInventory(ctx, n.router, n.machine, n.sysfs)
	if err != nil {
		return nil, err
	}
	for _, reason := range skipped {
		if !slices.Contains(n.skipped, reason) {
			n.report("publishing no MidiPort for a card: " + reason)
		}
	}
	n.skipped = skipped
	current, err := found.links(ctx, n.router)
	if err != nil {
		return nil, err
	}
	// The set has one entry for a pair, however many MidiConnections want
	// it.
	now := &routed{found: found, asked: map[connection]bool{}, free: len(found.freeCables(n.holds, found.cards()))}
	for _, declared := range informer.CachedList[midiConnection](n.connections.View()) {
		if declared.Status.Node == n.machine {
			now.asked[connection{declared.Status.From, declared.Status.To}] = true
		}
	}
	for _, holds := range n.holds {
		for _, h := range holds {
			now.held = append(now.held, h.Port)
			now.asked[h.connection()] = true
		}
	}
	wanted := map[link]bool{}
	for c := range now.asked {
		for _, l := range linksOf(c) {
			if found.has(l) {
				wanted[l] = true
			}
		}
	}

	for l := range n.fed {
		if !current[l] {
			n.ringing[l.to] = true
		}
	}
	n.fed = current

	var problems []error
	for _, l := range sorted(current) {
		if wanted[l] || ctx.Err() != nil {
			continue
		}
		if err := n.router.Disconnect(found.address(l)); err != nil {
			problems = append(problems, fmt.Errorf("disconnecting %s: %w", l, err))
			// It still carries notes, so the status still has it.
			now.asked[connection{string(l.from), string(l.to)}] = true
			continue
		}
		delete(current, l)
		n.ringing[l.to] = true
		n.report("disconnected " + l.String())
	}

	problems = append(problems, n.silence(ctx, found))

	failed := map[link]string{}
	for _, l := range sorted(wanted) {
		if current[l] || ctx.Err() != nil {
			continue
		}
		err := n.router.Connect(found.address(l))
		switch {
		case err == nil:
			current[l] = true
			n.report("connected " + l.String())
		case errors.Is(err, sequencer.ErrPortGone):
			// The router announces that the port went, and the next pass
			// finds it gone.
			problems = append(problems, fmt.Errorf("connecting %s: %w", l, err))
		default:
			failed[l] = err.Error()
			if n.failed[l] != failed[l] {
				n.report(fmt.Sprintf("connecting %s: %v", l, err))
			}
		}
	}
	n.failed = failed
	now.links = maps.Clone(current)
	return now, errors.Join(problems...)
}

// silence ends the notes of each destination that lost a source. A cable
// can be one, and then the program in the pod gets the messages. The
// caller holds mu.
func (n *node) silence(ctx context.Context, found inventory) error {
	var problems []error
	for _, each := range slices.Sorted(maps.Keys(n.ringing)) {
		if to, plugged := found.ends[destination][each]; plugged {
			err := n.router.Silence(ctx, to)
			if err != nil && !errors.Is(err, sequencer.ErrPortGone) {
				problems = append(problems, fmt.Errorf("silencing %s: %w", each, err))
				continue
			}
			if err == nil {
				n.report("silenced " + string(each) + ", because a source that fed it is gone")
			}
		}
		delete(n.ringing, each)
	}
	return errors.Join(problems...)
}

func sorted(links map[link]bool) []link {
	return slices.SortedFunc(maps.Keys(links), func(a, b link) int {
		return cmp.Or(cmp.Compare(a.from, b.from), cmp.Compare(a.to, b.to))
	})
}

// published returns the MidiPorts of this machine that the cluster has.
func (n *node) published() ([]midiPort, error) {
	view := n.ports.View()
	// The watch has a selector, but it leaves out nothing that this node
	// wrote. So a port that the watch hasn't delivered yet is read again,
	// and not created again.
	view.Whole = true
	held, err := informer.List[midiPort](n.client, informer.Held{View: view, Versions: n.written}, portsPath+"?fieldSelector=status.node%3D"+n.machine, portPath)
	if err != nil {
		return nil, fmt.Errorf("listing the MidiPorts of %s: %w", n.machine, err)
	}
	names := map[string]bool{}
	for _, port := range held {
		names[port.Metadata.Name] = true
	}
	n.written.ForgetGone(view.Store, names)
	return held, nil
}

// publish makes the MidiPorts of this machine match the inventory and
// the connections that route left.
func (n *node) publish(ctx context.Context, now *routed) error {
	jacks := now.found.jacks
	held, err := n.published()
	if err != nil {
		return err
	}
	var problems []error
	exists := map[string]*midiPort{}
	for index := range held {
		name := held[index].Metadata.Name
		if _, plugged := jacks[name]; plugged {
			exists[name] = &held[index]
			continue
		}
		if err := n.remove(name); err != nil {
			problems = append(problems, fmt.Errorf("deleting the MidiPort %s: %w", name, err))
		}
	}
	for _, name := range slices.Sorted(maps.Keys(jacks)) {
		if ctx.Err() != nil {
			break
		}
		if err := n.settle(name, exists[name], n.statusOf(name, now)); err != nil {
			problems = append(problems, fmt.Errorf("publishing the MidiPort %s: %w", name, err))
		}
	}
	return errors.Join(problems...)
}

// statusOf adds the connections that start at a port to its status. It
// leaves out the cables of claims, because the status names MidiPorts.
func (n *node) statusOf(name string, now *routed) midiPortStatus {
	status := now.found.jacks[name].status
	for c := range now.asked {
		if _, port := now.found.jacks[c.to]; !port || c.from != name {
			continue
		}
		links, made := linksOf(c), 0
		report := portConnection{Port: c.to}
		for _, l := range links {
			if now.links[l] {
				made++
			}
			report.Error = cmp.Or(report.Error, truncate(n.failed[l], maxPortError))
		}
		report.Connected = made > 0 && made == len(links)
		if report.Connected || report.Error != "" {
			status.Connections = append(status.Connections, report)
		}
	}
	slices.SortFunc(status.Connections, func(a, b portConnection) int { return cmp.Compare(a.Port, b.Port) })
	return status
}

// maxPortError is the maxLength of a connection's error in the CRD.
const maxPortError = 1024

func (n *node) remove(name string) error {
	err := n.written.Send(name, func() (string, error) {
		return "", n.client.RequestJSON(http.MethodDelete, portPath(name), nil, nil)
	})
	if err != nil && !errors.Is(err, apiclient.ErrNotFound) {
		return err
	}
	n.report("deleted the MidiPort " + name + ", because it was unplugged")
	return nil
}

func (n *node) settle(name string, port *midiPort, status midiPortStatus) error {
	if port == nil {
		created, err := n.create(name)
		if err != nil {
			return err
		}
		port = created
	}
	_, err := informer.SettleStatus[midiPort](n.client, n.written, portPath(name), port, func(held *midiPort) bool {
		if reflect.DeepEqual(held.Status, status) {
			return false
		}
		held.APIVersion, held.Kind, held.Status = apiVersion, portKind, status
		return true
	})
	return err
}

// create makes a MidiPort with no status. One that exists already is one
// whose pod ended before it wrote the status, and the selector of the
// watch leaves it out.
func (n *node) create(name string) (*midiPort, error) {
	owner, err := n.nodeOwner()
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(midiPort{
		APIVersion: apiVersion, Kind: portKind,
		Metadata: metadata{Name: name, OwnerReferences: []ownerReference{*owner}},
	})
	if err != nil {
		return nil, err
	}
	created, err := memo.Written[midiPort](n.written, name, func() (*midiPort, error) {
		created := new(midiPort)
		return created, n.client.RequestJSON(http.MethodPost, portsPath, body, created)
	})
	if errors.Is(err, apiclient.ErrConflict) {
		return informer.ReadFresh[midiPort](n.client, n.written, name, portPath(name))
	}
	if err != nil {
		return nil, err
	}
	n.report("published the MidiPort " + name)
	return created, nil
}

// nodeOwner returns the owner of the MidiPorts and the ResourceSlice of
// this machine.
func (n *node) nodeOwner() (*ownerReference, error) {
	if n.owner == nil {
		machine, err := apiclient.Get[struct {
			Metadata metadata `json:"metadata"`
		}](n.client, nodesPath+"/"+n.machine)
		if err != nil {
			return nil, fmt.Errorf("reading the Node %s: %w", n.machine, err)
		}
		n.owner = &ownerReference{APIVersion: "v1", Kind: "Node", Name: machine.Metadata.Name, UID: machine.Metadata.UID}
	}
	return n.owner, nil
}
