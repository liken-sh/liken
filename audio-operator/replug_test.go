package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// hotplugMachine is a copy of the liken-1 fixture, with an onboard card 0
// that stays and a USB card 1 that a test unplugs and plugs in again. As
// in the operator's container, the device nodes of card 1 stay while it
// is away, and only sysfs changes.
type hotplugMachine struct {
	t *testing.T
	// card is the sysfs directory of card 1, and away is where unplug
	// moves it. The old directory is never deleted, so the next one can't
	// get its inode number. The kernel doesn't reuse the number either.
	card, away string
}

func newHotplugMachine(t *testing.T) *hotplugMachine {
	t.Helper()
	machineFixture(t, "liken-1")
	copied := filepath.Join(t.TempDir(), "sys")
	if err := os.CopyFS(copied, os.DirFS(sysDir)); err != nil {
		t.Fatalf("copying the sysfs fixture: %v", err)
	}
	sysDir = copied
	m := &hotplugMachine{t: t, away: t.TempDir(),
		card: filepath.Join(sysDir, "devices/pci0000:00/0000:00:14.0/usb1/1-6/1-6:1.0/sound/card1")}
	m.makeDevices(filepath.Join(sysDir, "devices/pci0000:00/0000:00:1f.3/sound/card0"),
		"controlC0", "pcmC0D3p", "pcmC0D7p", "pcmC0D8p", "pcmC0D9p")
	m.makeDevices(m.card, usbDevices...)
	return m
}

var usbDevices = []string{"pcmC1D0p", "pcmC1D0c", "controlC1"}

func (m *hotplugMachine) must(err error) {
	m.t.Helper()
	if err != nil {
		m.t.Fatalf("changing the sysfs fixture: %v", err)
	}
}

func (m *hotplugMachine) class(name string) string {
	return filepath.Join(sysDir, "class/sound", name)
}

// makeDevices gives a card's directory its devices, with the link to
// each one in the class directory.
func (m *hotplugMachine) makeDevices(card string, devices ...string) {
	m.t.Helper()
	for _, device := range devices {
		m.must(os.Mkdir(filepath.Join(card, device), 0o755))
		m.must(os.Symlink(filepath.Join(card, device), m.class(device)))
	}
}

func (m *hotplugMachine) unplug() {
	m.t.Helper()
	for _, name := range append([]string{"card1"}, usbDevices...) {
		m.must(os.Remove(m.class(name)))
	}
	gone, err := os.MkdirTemp(m.away, "")
	m.must(err)
	m.must(os.Rename(m.card, filepath.Join(gone, "card1")))
}

func (m *hotplugMachine) plug() {
	m.t.Helper()
	m.must(os.Mkdir(m.card, 0o755))
	m.must(os.Symlink("../../../1-6:1.0", filepath.Join(m.card, "device")))
	m.must(os.Symlink(m.card, m.class("card1")))
	m.makeDevices(m.card, usbDevices...)
}

const (
	onboardNode   = 40
	usbSinkNode   = 50
	usbSourceNode = 51
)

// hotplugGraph has a running node with a linked stream for an HDMI
// output of card 0 and for both directions of card 1. It stays the same
// while card 1 is away, as PipeWire's does.
func hotplugGraph() pwGraph {
	node := func(card, pcm int, direction pwDirection) nodeAddress {
		return nodeAddress{pcmAddress: pcmAddress{Card: card, PCM: pcm}, Direction: direction}
	}
	return pwGraph{
		Nodes: map[nodeAddress]pwNode{
			node(0, 3, directionSink):   {ID: onboardNode, Name: sinkNodeName(0, 3)},
			node(1, 0, directionSink):   {ID: usbSinkNode, Name: sinkNodeName(1, 0)},
			node(1, 0, directionSource): {ID: usbSourceNode, Name: sourceNodeName(1, 0)},
		},
		Linked: map[int]bool{onboardNode: true, usbSinkNode: true, usbSourceNode: true},
	}
}

// suspends records the id of each node that got a Suspend.
type suspends struct {
	nodes []int
	fails error
}

func (s *suspends) send(_ context.Context, object int) error {
	s.nodes = append(s.nodes, object)
	return s.fails
}

// taken returns the ids since the last call.
func (s *suspends) taken() []int {
	nodes := s.nodes
	s.nodes = nil
	return nodes
}

const (
	usbSinkName   = "liken-1-usb-0573-1573-a34004801402-usb-audio"
	usbSourceName = usbSinkName + captureSuffix
)

// hotplugOperator builds an operator over a hotplugMachine, as it is
// before its first pass. The API server stores its Sinks and Sources.
func hotplugOperator(t *testing.T) (*reconciler, *suspends, *endpointAPI) {
	t.Helper()
	specDirectory(t)
	pipewireConfigDir = filepath.Join(t.TempDir(), "pipewire.conf.d")
	t.Cleanup(func() { pipewireConfigDir = "/etc/pipewire/pipewire.conf.d" })
	outputs, err := readEndpoints()
	if err != nil {
		t.Fatalf("reading the endpoints: %v", err)
	}
	declared, err := writeNodeConfig(outputs, nil)
	if err != nil {
		t.Fatalf("declaring the nodes: %v", err)
	}
	resources := newEndpointAPI()
	slice := (&slicePublishFixture{}).handler(t)
	endpoints := resources.handler(t)
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, ResourceSlicesPath) {
			slice.ServeHTTP(w, r)
			return
		}
		endpoints.ServeHTTP(w, r)
	})
	sent := &suspends{}
	operator := &reconciler{
		client:      testClient(t, api),
		nodeName:    "liken-1",
		owner:       testOwner(),
		graph:       staticGraph(hotplugGraph()),
		declared:    declared,
		endpoints:   &endpointInventory{},
		control:     controlOver(t, api, &writeRecord{}),
		replugs:     newReplugs(sent.send, nil),
		requestPass: func() {},
		failures:    newFailures(),
	}
	operator.replugs.start(declared)
	return operator, sent, resources
}

func mustPass(t *testing.T, operator *reconciler) {
	t.Helper()
	if err := operator.pass(t.Context()); err != nil {
		t.Fatalf("running the pass: %v", err)
	}
}

var usbNodes = []int{usbSinkNode, usbSourceNode}

// PipeWire retries a card that left in a loop that takes a full CPU core,
// so the loop suspends its nodes on the event, before the settle window.
func TestACardThatLeavesHasItsNodesSuspendedAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		machine := newHotplugMachine(t)
		operator, sent, _ := hotplugOperator(t)
		uevents := make(chan soundEvent, soundEventQueue)
		passRequested := make(chan struct{}, 1)
		operator.uevents = uevents
		operator.requestPass = func() { passRequested <- struct{}{} }
		ctx, cancel := context.WithCancel(t.Context())
		ended := make(chan error, 1)
		go func() { ended <- run(ctx, operator, make(chan struct{})) }()

		machine.unplug()
		start := time.Now()
		uevents <- soundEvent{Action: "remove", DevPath: usbCardPath}
		<-passRequested

		if got := sent.taken(); !slices.Equal(got, usbNodes) {
			t.Errorf("the nodes %v got a Suspend, want %v", got, usbNodes)
		}
		if waited := time.Since(start); waited != 0 {
			t.Errorf("the Suspend was sent %v after the event, want no delay", waited)
		}
		cancel()
		if err := <-ended; err != nil {
			t.Errorf("the loop returned %v, want nil", err)
		}
	})
}

// soundEvents returns the events that the kernel sends for each device of
// card 1.
func soundEvents(action string) []soundEvent {
	events := []soundEvent{{Action: action, DevPath: usbCardPath}}
	for _, device := range usbDevices {
		events = append(events, soundEvent{Action: action, DevPath: usbCardPath + "/" + device})
	}
	return events
}

// startLoop starts run in the test's bubble with the events already
// queued, and with no pass, as when each event arrives before the settle
// window ends. The function it returns queues more events, and returns
// when the loop has handled them.
func startLoop(t *testing.T, operator *reconciler, queued ...soundEvent) func(...soundEvent) {
	t.Helper()
	uevents := make(chan soundEvent, soundEventQueue)
	operator.uevents = uevents
	send := func(events ...soundEvent) {
		for _, event := range events {
			uevents <- event
		}
		synctest.Wait()
	}
	for _, event := range queued {
		uevents <- event
	}
	ctx, cancel := context.WithCancel(t.Context())
	ended := make(chan error, 1)
	go func() { ended <- run(ctx, operator, make(chan struct{})) }()
	t.Cleanup(func() {
		cancel()
		if err := <-ended; err != nil {
			t.Errorf("the loop returned %v, want nil", err)
		}
	})
	synctest.Wait()
	return send
}

// The session manager can open the new device before the settled pass, so
// PipeWire can hold a device that no pass has seen.
func TestACardThatLeavesAgainBeforeThePassHasItsNodesSuspendedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		machine := newHotplugMachine(t)
		operator, sent, _ := hotplugOperator(t)
		send := startLoop(t, operator)
		machine.unplug()
		send(soundEvents("remove")...)
		machine.plug()
		send(soundEvents("add")...)
		sent.taken()

		machine.unplug()
		send(soundEvents("remove")...)

		if got := sent.taken(); !slices.Equal(got, usbNodes) {
			t.Errorf("the nodes %v got a Suspend when the card left again, want %v", got, usbNodes)
		}
	})
}

// While the loop waits for pw-cli, a card can return and leave again. The
// loop then never sees it in sysfs, and only the events can show it.
func TestAVisitThatTheLoopDidNotSeeHasItsNodesSuspended(t *testing.T) {
	cases := []struct {
		name   string
		events []soundEvent
	}{
		{"the arrival and the departure are queued", append(soundEvents("add"), soundEvents("remove")...)},
		{"the socket lost datagrams", []soundEvent{{Action: lostEventsAction, DevPath: "no buffer space available"}}},
		{"the queue was full", slices.Repeat(soundEvents("remove")[:1], soundEventQueue)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				machine := newHotplugMachine(t)
				operator, sent, _ := hotplugOperator(t)
				machine.unplug()
				mustPass(t, operator)
				sent.taken()

				startLoop(t, operator, c.events...)

				if got := sent.taken(); !slices.Equal(got, usbNodes) {
					t.Errorf("the nodes %v got a Suspend, want %v", got, usbNodes)
				}
			})
		})
	}
}

// Each read of the graph and each Suspend can wait for a PipeWire that
// doesn't respond, so the loop does them once for all queued events.
func TestABurstOfEventsReadsTheGraphOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		machine := newHotplugMachine(t)
		operator, sent, _ := hotplugOperator(t)
		reads := 0
		operator.graph = func(context.Context) (pwGraph, error) {
			reads++
			return hotplugGraph(), nil
		}
		machine.unplug()

		startLoop(t, operator, soundEvents("remove")...)

		if reads != 1 {
			t.Errorf("the loop read the graph %d times for one burst, want 1", reads)
		}
		if got := sent.taken(); !slices.Equal(got, usbNodes) {
			t.Errorf("the nodes %v got a Suspend, want %v", got, usbNodes)
		}
	})
}

// A Suspend interrupts the streams of a card that never left.
func TestEventsLeaveTheNodesOfACardThatStaysAlone(t *testing.T) {
	cases := []struct {
		name   string
		events []soundEvent
	}{
		{"the socket lost datagrams", []soundEvent{{Action: lostEventsAction, DevPath: "no buffer space available"}}},
		{"a late report of its arrival", soundEvents("add")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				newHotplugMachine(t)
				operator, sent, _ := hotplugOperator(t)

				startLoop(t, operator, c.events...)
				mustPass(t, operator)

				if got := sent.taken(); len(got) != 0 {
					t.Errorf("the nodes %v got a Suspend, want none", got)
				}
			})
		})
	}
}

func TestAnArrivalOfAnotherCardSuspendsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		machine := newHotplugMachine(t)
		operator, sent, _ := hotplugOperator(t)
		machine.unplug()
		mustPass(t, operator)
		sent.taken()

		startLoop(t, operator, soundEvent{Action: "add", DevPath: "/devices/pci0000:00/0000:00:1f.3/sound/card0/pcmC0D3p"})

		if got := sent.taken(); len(got) != 0 {
			t.Errorf("the nodes %v got a Suspend, want none", got)
		}
	})
}

func TestACardThatReturnsHasItsNodesSuspendedAgain(t *testing.T) {
	machine := newHotplugMachine(t)
	operator, sent, _ := hotplugOperator(t)
	machine.unplug()
	mustPass(t, operator)
	sent.taken()

	machine.plug()
	mustPass(t, operator)

	if got := sent.taken(); !slices.Equal(got, usbNodes) {
		t.Errorf("the nodes %v got a Suspend when the card returned, want %v", got, usbNodes)
	}
}

// No event and no pass sees the card away, as when the socket loses the
// datagrams, so only the identity of the returned device shows it.
func TestACardThatLeavesAndReturnsBetweenPassesHasItsNodesSuspended(t *testing.T) {
	cases := []struct {
		name   string
		passes int
	}{
		{"before the first pass", 0},
		{"after a pass", 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			machine := newHotplugMachine(t)
			operator, sent, _ := hotplugOperator(t)
			for range c.passes {
				mustPass(t, operator)
			}

			machine.unplug()
			machine.plug()
			mustPass(t, operator)

			if got := sent.taken(); !slices.Equal(got, usbNodes) {
				t.Errorf("the nodes %v got a Suspend, want %v", got, usbNodes)
			}
		})
	}
}

// A replaced operator container can start while the card is away and
// PipeWire still retries it.
func TestACardThatIsAwayAtTheStartHasItsNodesSuspended(t *testing.T) {
	machine := newHotplugMachine(t)
	machine.unplug()
	operator, sent, _ := hotplugOperator(t)

	mustPass(t, operator)

	if got := sent.taken(); !slices.Equal(got, usbNodes) {
		t.Errorf("the nodes %v got a Suspend, want %v", got, usbNodes)
	}
}

// PipeWire can be in the loop for the instance that was away when the
// operator started, although the first pass finds the new one.
func TestACardThatReturnsBeforeTheFirstPassHasItsNodesSuspended(t *testing.T) {
	machine := newHotplugMachine(t)
	machine.unplug()
	operator, sent, _ := hotplugOperator(t)

	machine.plug()
	mustPass(t, operator)

	if got := sent.taken(); !slices.Equal(got, usbNodes) {
		t.Errorf("the nodes %v got a Suspend, want %v", got, usbNodes)
	}
}

func TestANodeThatIsNewToTheGraphIsNotSuspendedWhileItsCardIsPresent(t *testing.T) {
	newHotplugMachine(t)
	operator, sent, _ := hotplugOperator(t)
	operator.replugs = newReplugs(sent.send, nil)

	mustPass(t, operator)

	if got := sent.taken(); len(got) != 0 {
		t.Errorf("the nodes %v got a Suspend, want none", got)
	}
}

// A read of sysfs that fails says nothing about the card, and a Suspend
// would interrupt a healthy one.
func TestACardThatSysfsCannotReadIsNotSuspended(t *testing.T) {
	machine := newHotplugMachine(t)
	operator, sent, _ := hotplugOperator(t)
	control := machine.class("controlC1")
	machine.must(os.Remove(control))
	// A link to itself fails with ELOOP.
	machine.must(os.Symlink(control, control))

	mustPass(t, operator)

	if got := sent.taken(); len(got) != 0 {
		t.Errorf("the nodes %v got a Suspend, want none", got)
	}
}

// Each Suspend interrupts the streams of its node, so a pass sends one
// only for a change.
func TestAPassThatFindsTheSameCardsSuspendsNothing(t *testing.T) {
	cases := []struct {
		name   string
		change func(*hotplugMachine)
	}{
		{"both cards stay", func(*hotplugMachine) {}},
		{"the card stays away", (*hotplugMachine).unplug},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			machine := newHotplugMachine(t)
			operator, sent, _ := hotplugOperator(t)
			c.change(machine)
			mustPass(t, operator)
			sent.taken()

			mustPass(t, operator)

			if got := sent.taken(); len(got) != 0 {
				t.Errorf("the nodes %v got a Suspend, want none", got)
			}
		})
	}
}

// The kernel makes a card's control device last, and alsa-lib opens it
// before the PCM device. A Suspend before that would make PipeWire try to
// open a card that can't open yet.
func TestACardThatIsStillArrivingWaitsForItsControlDevice(t *testing.T) {
	machine := newHotplugMachine(t)
	operator, sent, _ := hotplugOperator(t)
	machine.unplug()
	mustPass(t, operator)
	sent.taken()

	machine.plug()
	machine.must(os.Remove(machine.class("controlC1")))
	mustPass(t, operator)
	if got := sent.taken(); len(got) != 0 {
		t.Errorf("the nodes %v got a Suspend before the control device existed, want none", got)
	}

	machine.must(os.Symlink(filepath.Join(machine.card, "controlC1"), machine.class("controlC1")))
	mustPass(t, operator)
	if got := sent.taken(); !slices.Equal(got, usbNodes) {
		t.Errorf("the nodes %v got a Suspend once the card was complete, want %v", got, usbNodes)
	}
}

func TestASuspendThatFailsIsTriedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		machine := newHotplugMachine(t)
		operator, sent, _ := hotplugOperator(t)
		retried := make(chan struct{}, len(usbNodes))
		operator.replugs.retry = func() { retried <- struct{}{} }
		sent.fails = errors.New("PipeWire does not respond")
		machine.unplug()
		start := time.Now()
		mustPass(t, operator)
		sent.taken()

		<-retried
		if waited := time.Since(start); waited != writeRetryDelay {
			t.Errorf("the retry was requested after %v, want %v", waited, writeRetryDelay)
		}
		sent.fails = nil
		mustPass(t, operator)
		if got := sent.taken(); !slices.Equal(got, usbNodes) {
			t.Errorf("the next pass sent a Suspend to %v, want %v", got, usbNodes)
		}
	})
}

// PipeWire restarts when the drop-in is written again, and a restart
// stops every output of the machine.
func TestAReplugLeavesPipeWireRunning(t *testing.T) {
	machine := newHotplugMachine(t)
	operator, _, _ := hotplugOperator(t)
	dropIn := filepath.Join(pipewireConfigDir, dropInName)
	before, err := os.Stat(dropIn)
	if err != nil {
		t.Fatalf("reading the drop-in: %v", err)
	}

	mustPass(t, operator)
	machine.unplug()
	mustPass(t, operator)
	machine.plug()
	mustPass(t, operator)

	after, err := os.Stat(dropIn)
	if err != nil {
		t.Fatalf("reading the drop-in: %v", err)
	}
	if !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
		t.Error("the operator wrote the drop-in again, want it unchanged so that PipeWire keeps running")
	}
}

// The status follows the card, although PipeWire's graph keeps showing
// its nodes.
func TestTheStatusOfACardThatLeftIsNotConnected(t *testing.T) {
	machine := newHotplugMachine(t)
	operator, _, api := hotplugOperator(t)
	status := func() map[string]string {
		return map[string]string{
			"sink":   connectedAndReady(api.sinks[usbSinkName].Status.Conditions),
			"source": connectedAndReady(api.sources[usbSourceName].Status.Conditions),
		}
	}
	steps := []struct {
		name   string
		change func()
		want   string
	}{
		{"present", func() {}, "Connected=True/CardPresent Ready=True/NodePresent"},
		{"away", machine.unplug, "Connected=False/EndpointAbsent Ready=False/NoNode"},
		{"returned", machine.plug, "Connected=True/CardPresent Ready=True/NodePresent"},
	}
	for _, step := range steps {
		step.change()
		mustPass(t, operator)
		for kind, got := range status() {
			if got != step.want {
				t.Errorf("with the card %s, the %s reports %s, want %s", step.name, kind, got, step.want)
			}
		}
	}
}

func connectedAndReady(conditions []EndpointCondition) string {
	var parts []string
	for _, condition := range conditions {
		if condition.Type == ConnectedCondition || condition.Type == ReadyCondition {
			parts = append(parts, condition.Type+"="+string(condition.Status)+"/"+condition.Reason)
		}
	}
	return strings.Join(parts, " ")
}

// stubPWCLI puts a pw-cli first on PATH that prints output and exits
// with status.
func stubPWCLI(t *testing.T, output, status string) {
	t.Helper()
	dir := t.TempDir()
	script := "#!/bin/sh\necho '" + output + "'\nexit " + status + "\n"
	if err := os.WriteFile(filepath.Join(dir, "pw-cli"), []byte(script), 0o755); err != nil {
		t.Fatalf("writing the stub pw-cli: %v", err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// The outputs are the ones that PipeWire 1.6.12's pw-cli printed.
func TestSuspendNodeReportsACommandThatDidNotReachTheNode(t *testing.T) {
	cases := []struct {
		name, output, status string
		fails                bool
	}{
		{"a node that got the command",
			"Object: size 8, type Spa:Pod:Object:Command:Node (196610), id Spa:Pod:Object:Command:Node:Suspend (0)", "0", false},
		{"an id that PipeWire doesn't have", `Error: "send-command: unknown global (9999)"`, "0", true},
		{"a PipeWire that doesn't respond", `Error: "failed to connect: Host is down"`, "255", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			stubPWCLI(t, c.output, c.status)
			if err := suspendNode(t.Context(), usbSinkNode); (err != nil) != c.fails {
				t.Errorf("suspendNode = %v, want an error: %v", err, c.fails)
			}
		})
	}
}
