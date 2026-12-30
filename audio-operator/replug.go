package main

// A USB sound card can leave and return while a stream plays or records
// through it. PipeWire 1.6.12 keeps the PCM device of the card open and
// tries to recover it on every cycle, which takes a full CPU core and
// writes thousands of log lines a second. It does not open the device
// again when the card returns.
//
// The command Suspend closes a node's PCM device. The operator sends it
// to the nodes of a card twice:
//
//   - When the card leaves, so that the loop ends. The node of a linked
//     stream then reports the state error.
//   - When a card with the same number returns, so that PipeWire opens
//     the new device for the streams that are still linked.
//
// The state of the node decides nothing here. A node in the state error
// still gets the second Suspend, because its card has returned.
//
// The nodes of other cards get no command, and PipeWire keeps running,
// so the other outputs keep playing.
//
// PipeWire commit fa192b51 ends the loop in PipeWire itself. It is newer
// than 1.6.12, and with it a device still stays closed until something
// opens it, so the second Suspend stays necessary.
// https://gitlab.freedesktop.org/pipewire/pipewire/-/issues/5568

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"slices"
	"syscall"
	"time"
)

// replugs remembers which instance of its PCM device each PipeWire node
// was last given: at the start of the operator, or by the last Suspend.
type replugs struct {
	instances map[nodeAddress]uint64

	// suspend sends Suspend to the node with an id, and retry requests a
	// pass after a Suspend failed. retry is nil in a test that needs none.
	suspend func(ctx context.Context, object int) error
	retry   func()
}

func newReplugs(suspend func(context.Context, int) error, retry func()) *replugs {
	return &replugs{instances: map[nodeAddress]uint64{}, suspend: suspend, retry: retry}
}

const (
	// absent is the instance of a PCM device whose card is away. No
	// directory in sysfs has the inode number 0.
	absent uint64 = 0

	// pending is what replugs remembers for a node when PipeWire may hold
	// an instance that the operator has not seen. It equals no instance,
	// so the node gets a Suspend whether its card is there or away.
	pending = ^uint64(0)
)

// pcmInstance returns the inode number of the PCM device's directory in
// sysfs. The kernel makes that directory with a new number each time it
// creates the ALSA card. So the number changes when somebody plugs the
// card in again, when the USB device is deauthorized and authorized, and
// when the driver is unbound and bound. The USB device number changes
// only in the first case, and all three end every open stream.
//
// A device counts as absent until its card also has a control device.
// The kernel makes that one last, and alsa-lib opens it before the PCM
// device.
func pcmInstance(address nodeAddress) (uint64, error) {
	stream := "p"
	if address.Direction == directionSource {
		stream = "c"
	}
	var instance uint64
	for _, name := range []string{
		fmt.Sprintf("controlC%d", address.Card),
		fmt.Sprintf("pcmC%dD%d%s", address.Card, address.PCM, stream),
	} {
		info, err := os.Stat(sysDir + "/class/sound/" + name)
		if errors.Is(err, fs.ErrNotExist) {
			return absent, nil
		}
		if err != nil {
			return absent, err
		}
		instance = info.Sys().(*syscall.Stat_t).Ino
	}
	return instance, nil
}

// start records the devices that are present when the operator starts, so
// that the first pass finds a card that was replaced while the operator
// waited for PipeWire. A device that is absent is pending: PipeWire can
// already be in the loop for it, and still is if the card is back by the
// first pass.
//
// A card that left and returned before the operator started is not
// found. Nothing records which instance PipeWire opened then.
func (p *replugs) start(declaration string) {
	nodes, err := parseDeclaration(declaration)
	if err != nil {
		fmt.Fprintf(os.Stderr, "reading which sound cards PipeWire declared: %v\n", err)
		return
	}
	for _, node := range nodes {
		instance, err := pcmInstance(node.Address)
		if err != nil {
			continue
		}
		if instance == absent {
			instance = pending
		}
		p.instances[node.Address] = instance
	}
}

// arrivals marks the nodes of each card that returned according to the
// events. The session manager can make PipeWire open the new device
// before a pass suspends the node, and the card can leave again before
// that pass, or even before the operator reads sysfs. sysfs then shows
// the same as after the first departure, and only the event tells that
// the card was there.
//
// Lost events can hide an arrival of any card, so they mark every node
// whose card was away. A node whose device was present needs no mark,
// because every later instance differs from the one it has.
func (p *replugs) arrivals(events []soundEvent) {
	if p == nil {
		return
	}
	for _, event := range events {
		card, arrived := event.arrivedCard()
		for address, instance := range p.instances {
			if instance == absent && (event.Action == lostEventsAction || arrived && address.Card == card) {
				p.instances[address] = pending
			}
		}
	}
}

// suspendLost suspends the nodes of each card that left. It leaves a card
// that returned to follow, because the kernel can still be making the
// devices of that card.
func (p *replugs) suspendLost(ctx context.Context, graph pwGraph) error {
	return p.compare(ctx, graph, func(instance uint64) bool { return instance == absent })
}

// follow suspends the nodes of each card that left or returned since the
// last call. Two instances that differ show a card that did both.
func (p *replugs) follow(ctx context.Context, graph pwGraph) error {
	return p.compare(ctx, graph, func(uint64) bool { return true })
}

// compare sends Suspend to each node whose PCM device is another instance
// than the one it remembers, when due accepts the new instance. It
// remembers the new one only after the command succeeds, so a later pass
// tries a failed command again.
func (p *replugs) compare(ctx context.Context, graph pwGraph, due func(instance uint64) bool) error {
	if p == nil {
		return nil
	}
	var failures []error
	failed := false
	for _, address := range slices.SortedFunc(maps.Keys(graph.Nodes), byNodeID(graph)) {
		node := graph.Nodes[address]
		instance, err := pcmInstance(address)
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: reading its PCM device in sysfs: %w", node.Name, err))
			continue
		}
		last, known := p.instances[address]
		if !known && instance != absent {
			p.instances[address] = instance
			continue
		}
		if known && instance == last || !due(instance) {
			continue
		}
		reason := "its sound card left"
		if instance != absent {
			reason = "its sound card returned"
		}
		if err := p.suspend(ctx, node.ID); err != nil {
			failed = true
			failures = append(failures, fmt.Errorf("%s: suspending the node because %s: %w", node.Name, reason, err))
			continue
		}
		p.instances[address] = instance
		fmt.Printf("%s: suspended the node because %s\n", node.Name, reason)
	}
	if failed && p.retry != nil {
		time.AfterFunc(writeRetryDelay, p.retry)
	}
	return errors.Join(failures...)
}

func byNodeID(graph pwGraph) func(a, b nodeAddress) int {
	return func(a, b nodeAddress) int { return cmp.Compare(graph.Nodes[a].ID, graph.Nodes[b].ID) }
}
