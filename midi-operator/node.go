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
	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/events"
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
	recorder    *events.Recorder
	wake        waker
	reset       func(cable) error
	inventories chan inventory

	ports, connections *informer.Collection
	// midiClocks and sequencers have the objects that the matcher put on
	// this machine.
	midiClocks, sequencers *optional
	// pods has the pods of this machine.
	pods *optional

	slice *resourceslice.Watch

	// written has the version of each MidiPort that the node wrote.
	written *memo.Versions
	// clockWritten has the versions of the MidiClocks, whose status the
	// matcher writes too.
	clockWritten *memo.Versions

	// owner is the Node object, once a pass has read it.
	owner *ownerReference

	// mu keeps the calls of the kubelet and the passes from changing the
	// router at the same time. It covers the fields below. A pass doesn't
	// hold it while it writes to the API server, so a slow API server
	// delays no pod.
	mu sync.Mutex

	// holds has what each prepared claim has, by the claim's UID.
	holds map[string][]hold

	// fed is the connections that the last pass left in the router, each
	// with what its destination needs when it's gone. A source that is gone
	// can't say which destinations it fed. The first pass reads them from
	// the status that the last pod wrote. It's nil before that.
	fed map[link]ending

	// ringing has each destination that lost a source and hasn't been
	// silenced yet.
	ringing map[end]ending

	// mutes has whether each Sequencer is muted now, by the name of its
	// port. It differs from the spec until the next bar begins, and
	// muteWaits has since when.
	mutes     map[string]bool
	muteWaits map[string]time.Time

	// publishedMutes has what the status of each Sequencer's MidiPort says. A
	// port that this pod tries to write isn't in it, because a write that
	// failed can still have arrived.
	publishedMutes map[string]bool

	// here has the MidiClocks and the Sequencers of the last pass. The
	// kubelet can ask for a claim before the watches have started.
	here programs

	// told has the last message of each kind that each Sequencer got.
	told map[telling]string

	// clocks has the beat of each clock, and its own lock. clocksChanged
	// says that a pass changed them.
	clocks        clocks
	clocksChanged waker

	// failed has the kernel's error for each connection that it refused.
	failed map[link]string

	// foreign has the readers that were reported.
	foreign map[reading]bool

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
		reset: resetCable, inventories: make(chan inventory, 1), written: memo.New(), clockWritten: memo.New(), holds: holds,
		ringing: map[end]ending{}, mutes: map[string]bool{}, publishedMutes: map[string]bool{}, told: map[telling]string{}, clocksChanged: newWaker(),
	}, nil
}

// run keeps the machine's ports and connections current until ctx ends.
// It returns an error when the router can no longer be read.
func (n *node) run(ctx context.Context, watcher dynamic.Interface) error {
	ctx, stop := context.WithCancel(ctx)
	// The Events outlive ctx, so that the last ones are still sent.
	n.recorder = events.New(context.Background(), n.client, component, events.Options{Instance: n.machine})
	defer n.sendEvents()
	// The API server sends only the objects of this machine, so a change
	// on another machine wakes nothing here.
	selector := "status.node=" + n.machine
	n.ports = n.wake.follow(ctx, watcher, informer.Source{Resource: portsResource, FieldSelector: selector}, informer.Options{Handler: markHandler(n.wake.signal, uidMark)})
	n.connections = n.wake.follow(ctx, watcher, informer.Source{Resource: connectionsResource, FieldSelector: selector}, informer.Options{Handler: markHandler(n.wake.signal, chosenMark)})
	n.midiClocks = n.wake.followOptional(ctx, watcher, informer.Source{Resource: clocksResource, FieldSelector: selector}, informer.Options{Handler: markHandler(n.wake.signal, placedMark)})
	n.sequencers = n.wake.followOptional(ctx, watcher, informer.Source{Resource: sequencersResource, FieldSelector: selector}, informer.Options{Handler: markHandler(n.wake.signal, playedMark)})
	n.pods = n.wake.followOptional(ctx, watcher, informer.Source{Resource: podsResource, FieldSelector: "spec.nodeName=" + n.machine}, informer.Options{Handler: claimantHandler(n.wake.signal), Transform: withoutPlainPods})
	n.slice = resourceslice.Start(ctx, watcher, sliceName(n.machine), n.wake.signal, nil)
	watched := []*informer.Collection{n.ports, n.connections}
	defer waitForEnd(watched, n.midiClocks, n.sequencers, n.pods)
	listening := make(chan struct{})
	go func() {
		defer close(listening)
		n.followClocks(ctx)
	}()
	instruments := make(chan struct{})
	go func() {
		defer close(instruments)
		n.followSynthesizers(ctx, watcher)
	}()
	defer func() { stop(); <-instruments; <-listening }()
	if closed := (loop{watched: watched, programs: []*optional{n.midiClocks, n.sequencers, n.pods}, changes: n.router.Changes(), retry: nodeRetry, report: n.report, work: "connecting the MIDI ports", pass: n.pass}).run(ctx, n.wake); closed {
		return fmt.Errorf("the MIDI router can no longer be read: %w", cmp.Or(n.router.Err(), errors.New("it closed")))
	}
	return nil
}

func (n *node) sendEvents() {
	ctx, cancel := context.WithTimeout(context.Background(), events.ShutdownTimeout)
	defer cancel()
	if err := n.recorder.Shutdown(ctx); err != nil {
		n.report(err.Error())
	}
}

// Only this node writes its MidiPorts, so an update of one is an echo.
func uidMark(port midiPort) string { return port.Metadata.UID }

func chosenMark(c midiConnection) string {
	return fmt.Sprintf("%s %q %q %q", c.Metadata.UID, c.Status.From, c.Status.To, c.Status.Node)
}

// placedMark leaves out what this node writes.
func placedMark(c midiClock) string { return c.Metadata.UID + " " + c.Status.Node }

func playedMark(s sequencerObject) string {
	ready, _ := conditions.Find(s.Status.Conditions, conditionReady)
	return fmt.Sprintf("%s %d %q %q %d %+v %+v %+v %s", s.Metadata.UID, s.Metadata.Generation, s.Status.Node, s.Status.Port, s.Status.Restarts,
		s.Status.Patterns, s.Status.Forms, s.Status.Hears, ready.Status)
}

// pass works on the router first, so that a slow API server doesn't keep
// an instrument sounding. It returns true when the kernel refused a
// connection.
func (n *node) pass(ctx context.Context) (bool, error) {
	if err := n.remember(); err != nil {
		return false, err
	}
	now, err := n.route(ctx, "")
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
	return len(now.failed) > 0, errors.Join(err, n.publish(ctx, now), n.publishSlice(n.sliceDevices(now)), n.publishClocks(ctx, now.programs))
}

// remember reads what the last pod left, once.
//
// A source or a cable can go while no pod runs, and then only the status
// of the MidiPorts and the claims' files say what it fed. So a connection
// whose source can't be found keeps its place in fed, and the next route
// ends its notes.
func (n *node) remember() error {
	n.mu.Lock()
	remembered := n.fed != nil
	n.mu.Unlock()
	if remembered {
		return nil
	}
	published, err := n.published()
	if err != nil {
		return err
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, holds := range n.holds {
		for _, h := range holds {
			name := sequencerPort(n.machine, h.Claim.Namespace, h.Sequencer)
			if _, known := n.mutes[name]; !known && h.Sequencer != "" && h.UnpublishedMute != nil {
				n.mutes[name] = *h.UnpublishedMute
			}
		}
	}
	for _, port := range published {
		if port.Status.Sequencer == "" {
			continue
		}
		name := port.Metadata.Name
		n.publishedMutes[name] = port.Status.Muted
		// The spec can have changed since, and a mute waits for its bar.
		if _, known := n.mutes[name]; !known {
			n.mutes[name] = port.Status.Muted
		}
	}
	wired := wiringOf(n.machine, n.holds, nil)
	fed := map[link]ending{}
	for _, port := range published {
		for _, to := range port.Status.Connections {
			if l, needed := wired.linkOf(connection{port.Metadata.Name, to.Port}); needed && to.Connected {
				fed[l] = endingOf(port.Status)
			}
		}
	}
	// The status names no cable of a pod, but the holds do. A port of a
	// program that nobody runs feeds nothing.
	wired = wiringOf(n.machine, n.holds, n.mutes)
	for _, holds := range n.holds {
		for _, h := range holds {
			_, sent := wired.senders[h.Port.Metadata.Name]
			c, asks := h.connection(n.machine)
			if !asks || h.Port.Status.Direction != source || h.Port.Status.ofProgram() && !sent {
				continue
			}
			if l, needed := wired.linkOf(c); needed {
				fed[l] = endingOf(h.Port.Status)
			}
		}
	}
	n.fed = fed
	return nil
}

// routed is what a pass found and left in the router, for the part of
// the pass that publishes it.
type routed struct {
	machine  string
	found    inventory
	programs programs
	wired    wiring
	links    map[link]bool
	// asked has the connections that the MidiConnections and the claims
	// ask for, and the ones that the router didn't let go, each with its
	// link.
	asked map[connection]link
	// failed has the kernel's error for each link that it refused.
	failed map[link]string
	// held has the port that the device of each hold stands for.
	held []midiPort
	// free is how many cables a claim for a jack can get, and programFree
	// how many a claim for a MidiClock or a Sequencer can.
	free, programFree int
}

// ring notes what a destination needs, because it lost a source.
func (n *node) ring(to end, needs ending) { n.ringing[to] = n.ringing[to].and(needs) }

// route makes the router's connections match the MidiConnections and the
// claims, and silences each destination that lost a source. The order
// matters: a destination is silenced after its source is disconnected, so
// that the source can't start another note, and before a new source is
// connected, so that the silence cuts none of the new one's notes.
//
// bar is the name of the MidiClock whose bar begins now, or empty.
//
// It returns nil when it can't read the router.
func (n *node) route(ctx context.Context, bar string) (*routed, error) {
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
	current, foreign, err := found.links(ctx, n.router)
	if err != nil {
		return nil, err
	}
	n.here = n.programs()
	unrecorded := errors.Join(n.mute(n.here, bar), n.followHeard(n.here, found))
	now := &routed{
		machine: n.machine, found: found, programs: n.here, wired: wiringOf(n.machine, n.holds, n.mutes),
		asked: map[connection]link{}, failed: map[link]string{},
		free: len(found.freeCables(n.holds, found.cards())), programFree: len(found.freeCables(n.holds, found.programCards())),
	}
	n.reportForeign(now, foreign)
	// The sets have one entry for a pair, however many MidiConnections want
	// it.
	wanted := map[link]bool{}
	ask := func(c connection) {
		l, needed := now.wired.linkOf(c)
		now.asked[c] = l
		if needed && found.has(l) {
			wanted[l] = true
		}
	}
	for _, declared := range informer.CachedList[midiConnection](n.connections.View()) {
		if declared.Status.Node == n.machine {
			ask(connection{declared.Status.From, declared.Status.To})
		}
	}
	for _, holds := range n.holds {
		for _, h := range holds {
			now.held = append(now.held, h.device())
			if c, asks := h.connection(n.machine); asks {
				ask(c)
			}
		}
	}

	for l, needs := range n.fed {
		if !current[l] {
			n.ring(l.to, needs)
		}
	}

	problems := []error{unrecorded}
	for _, l := range sorted(current) {
		if wanted[l] || ctx.Err() != nil {
			continue
		}
		if err := n.router.Disconnect(found.address(l)); err != nil {
			problems = append(problems, fmt.Errorf("disconnecting %s: %w", l, err))
			// It still carries notes, so the status still has it.
			now.asked[now.wired.connectionOf(l)] = l
			continue
		}
		delete(current, l)
		n.ring(l.to, now.wired.endingOf(l.from))
		n.report("disconnected " + l.String())
	}
	n.fed = map[link]ending{}
	for l := range current {
		n.fed[l] = now.wired.endingOf(l.from)
	}
	problems = append(problems, n.endOfRestarted(n.here, current), n.endOfCrashed(current), n.silence(ctx, found))

	for _, l := range sorted(wanted) {
		if current[l] || ctx.Err() != nil {
			continue
		}
		err := n.router.Connect(found.address(l))
		switch {
		case err == nil:
			current[l], n.fed[l] = true, now.wired.endingOf(l.from)
			n.report("connected " + l.String())
		case errors.Is(err, sequencer.ErrPortGone):
			// The router announces that the port went, and the next pass
			// finds it gone.
			problems = append(problems, fmt.Errorf("connecting %s: %w", l, err))
		default:
			now.failed[l] = err.Error()
			if n.failed[l] != now.failed[l] {
				n.report(fmt.Sprintf("connecting %s: %v", l, err))
			}
		}
	}
	n.failed, now.links = now.failed, current
	return now, errors.Join(errors.Join(problems...), n.listen(now), n.tellSelections(ctx, now))
}

// silence ends the notes of each destination that lost a source. A cable
// can be one, and then the program in the pod gets the messages. The
// caller holds mu.
func (n *node) silence(ctx context.Context, found inventory) error {
	var problems []error
	for _, each := range slices.Sorted(maps.Keys(n.ringing)) {
		if to, plugged := found.ends[destination][each]; plugged {
			var err error
			if n.ringing[each].stop {
				err = n.router.Send(ctx, to, []byte{clockStop})
			}
			if n.ringing[each].channels != 0 {
				err = errors.Join(err, n.router.Silence(ctx, to, n.ringing[each].list()...))
			}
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
	ports := now.ports()
	held, err := n.published()
	if err != nil {
		return err
	}
	var problems []error
	exists := map[string]*midiPort{}
	for index := range held {
		name := held[index].Metadata.Name
		if _, there := ports[name]; there {
			exists[name] = &held[index]
			continue
		}
		if err := n.remove(name); err != nil {
			problems = append(problems, fmt.Errorf("deleting the MidiPort %s: %w", name, err))
		}
	}
	for _, name := range slices.Sorted(maps.Keys(ports)) {
		if ctx.Err() != nil {
			break
		}
		if err := n.settlePort(name, exists[name], n.statusOf(name, ports, now)); err != nil {
			problems = append(problems, fmt.Errorf("publishing the MidiPort %s: %w", name, err))
		}
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	return errors.Join(append(problems, n.recordMutes())...)
}

// settlePort settles a port, and notes the mute that its status has then.
func (n *node) settlePort(name string, port *midiPort, status midiPortStatus) error {
	n.mu.Lock()
	delete(n.publishedMutes, name)
	n.mu.Unlock()
	err := n.settle(name, port, status)
	if err == nil && status.Sequencer != "" {
		n.mu.Lock()
		n.publishedMutes[name] = status.Muted
		n.mu.Unlock()
	}
	return err
}

// statusOf adds the connections of a port to its status. It leaves out the
// cables of claims, because the status names MidiPorts. The port of a
// Sequencer has what its program hears.
func (n *node) statusOf(name string, ports map[string]midiPortStatus, now *routed) midiPortStatus {
	status := ports[name]
	for c, l := range now.asked {
		report := portConnection{Connected: now.links[l], Error: truncate(now.failed[l], maxPortError)}
		if !report.Connected && report.Error == "" {
			continue
		}
		if _, port := ports[c.to]; port && c.from == name {
			report.Port = c.to
			status.Connections = append(status.Connections, report)
		}
		if now.wired.listeners[end(c.to)] == name {
			report.Port = c.from
			status.Hears = append(status.Hears, report)
		}
	}
	byPort := func(a, b portConnection) int {
		return cmp.Or(cmp.Compare(a.Port, b.Port), cmp.Compare(b.Error, a.Error))
	}
	slices.SortFunc(status.Connections, byPort)
	slices.SortFunc(status.Hears, byPort)
	// Two entries can choose one port. A refusal of either one stays.
	status.Hears = slices.CompactFunc(status.Hears, func(a, b portConnection) bool { return a.Port == b.Port })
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
	n.report("deleted the MidiPort " + name + ", because its jack or its owner is gone")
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
