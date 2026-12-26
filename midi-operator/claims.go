package main

// Claims on ports. A pod that claims a port gets a virtual cable of its
// own, and the router connects the cable to the port. So several pods can
// use one instrument, and none of them can reach any other port.
//
// The kubelet asks for a claim to be prepared before it starts the pod,
// and to be unprepared after the pod ended. A cable belongs to its claim
// for all of that time, also while the instrument is unplugged.

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"

	"github.com/liken-sh/liken/midi-operator/sequencer"
)

// hold is one device of a prepared claim: the port that the claim got,
// and the cable that stands for it in the pod.
type hold struct {
	Request string `json:"request"`
	Pool    string `json:"pool"`
	Device  string `json:"device"`
	ShareID string `json:"shareID,omitempty"`
	Cable   cable  `json:"cable"`

	// Port is the MidiPort as it was at the preparation. The ResourceSlice
	// still describes the port from it when the instrument is unplugged.
	Port midiPort `json:"port"`
}

// link returns the connection between the hold's cable and its port.
func (h hold) link() link {
	if h.Port.Status.Direction == source {
		return link{h.Port.Metadata.Name, h.Cable.String()}
	}
	return link{h.Cable.String(), h.Port.Metadata.Name}
}

// prepare gives each device of a claim a cable and connects it. A claim
// gets all of its cables or none. One that has them already keeps them.
//
// It makes the connections itself and doesn't leave them to the next
// pass, so that the pod's first notes arrive, and so that a port that
// refuses the connection is an Event on the pod.
func (n *node) prepare(ctx context.Context, claim string, devices []allocatedDevice) ([]hold, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	found, _, err := readInventory(ctx, n.router, n.machine, n.sysfs)
	if err != nil {
		return nil, err
	}
	// A card can have another number after the machine restarts. A file
	// from before that can name a cable that isn't there.
	held := n.holds[claim]
	kept := 0
	for _, h := range held {
		if found.hasCable(h.Cable) {
			kept++
		}
	}
	if kept == len(devices) {
		return held, nil
	}
	free := found.freeCables(n.holds)
	if available := len(free) + kept; available < len(devices) {
		return nil, noCable(found, len(devices), available)
	}
	var holds, fresh []hold
	for index, device := range devices {
		// An allocation is immutable. Keep the cable of each device that
		// still has one, even if another card changed its number.
		if index < len(held) && found.hasCable(held[index].Cable) {
			holds = append(holds, held[index])
			continue
		}
		port, known := n.portOf(device.Device, found, held)
		if !known {
			return nil, fmt.Errorf("the MIDI port %s isn't plugged in", device.Device)
		}
		h := hold{
			Request: device.Request, Pool: device.Pool, Device: device.Device, ShareID: device.ShareID,
			Cable: free[len(fresh)], Port: port,
		}
		holds = append(holds, h)
		fresh = append(fresh, h)
	}
	// Before making any connection, clear timestamp framing that a
	// program in an earlier claim may have left on an input.
	for _, h := range fresh {
		if err := n.reset(h.Cable); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil, fmt.Errorf("resetting %s: if the card was added after the pod started, replace the midi-operator-node pod on %s to claim it: %w", h.Cable.node(), n.machine, err)
			}
			return nil, fmt.Errorf("resetting %s: %w", h.Cable.node(), err)
		}
	}

	var made []link
	undo := func() {
		for _, l := range made {
			if err := n.router.Disconnect(found.address(l)); err != nil {
				n.report(fmt.Sprintf("disconnecting %s: %v", l, err))
			}
		}
	}
	for _, h := range fresh {
		l := h.link()
		if !found.has(l) {
			continue
		}
		err := n.router.Connect(found.address(l))
		if err != nil && !errors.Is(err, sequencer.ErrPortGone) {
			undo()
			return nil, fmt.Errorf("connecting %s: %w", l, err)
		}
		if err == nil {
			made = append(made, l)
		}
	}
	if err := writeHolds(n.cdi, claim, holds); err != nil {
		undo()
		return nil, fmt.Errorf("writing the CDI file: %w", err)
	}
	n.holds[claim] = holds
	n.wake.signal()
	return holds, nil
}

// portOf finds the port that a device of the ResourceSlice stands for. A
// claim that was prepared before can have a port that is unplugged now.
func (n *node) portOf(device string, found inventory, held []hold) (midiPort, bool) {
	name := slug(n.machine) + "-" + device
	if at, plugged := found.jacks[name]; plugged {
		return midiPort{Metadata: metadata{Name: name}, Status: at.status}, true
	}
	index := slices.IndexFunc(held, func(h hold) bool { return h.Device == device })
	if index < 0 {
		return midiPort{}, false
	}
	return held[index].Port, true
}

// release ends a claim. The file goes last, so that a release that was
// interrupted starts again from the same record.
func (n *node) release(ctx context.Context, claim string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if holds := n.holds[claim]; len(holds) > 0 {
		found, _, err := readInventory(ctx, n.router, n.machine, n.sysfs)
		if err != nil {
			return err
		}
		current, err := found.links(ctx, n.router)
		if err != nil {
			return err
		}
		for _, h := range holds {
			l := h.link()
			if current[l] {
				if err := n.router.Disconnect(found.address(l)); err != nil {
					return fmt.Errorf("disconnecting %s: %w", l, err)
				}
				if h.Port.Status.Direction == destination {
					n.ringing[l.to] = true
				}
			}
			// The next pass must not take this for a source that was lost,
			// and silence the instrument a second time.
			delete(n.fed, l)
		}
		// The next pass tries again what fails here, so an instrument that
		// doesn't take the messages doesn't keep the pod from ending.
		if err := n.silence(ctx, found); err != nil {
			n.report(err.Error())
		}
	}
	if err := removeHolds(n.cdi, claim); err != nil {
		return fmt.Errorf("deleting the CDI file: %w", err)
	}
	delete(n.holds, claim)
	n.wake.signal()
	return nil
}

// freeCables returns the cables that no claim has.
func (i inventory) freeCables(holds map[string][]hold) []cable {
	free := maps.Clone(i.cables)
	for _, held := range holds {
		for _, h := range held {
			delete(free, h.Cable)
		}
	}
	return slices.SortedFunc(maps.Keys(free), func(a, b cable) int {
		return cmp.Or(cmp.Compare(a.Card, b.Card), cmp.Compare(a.Device, b.Device))
	})
}

// cablesPerCard is how many cables snd_virmidi gives a card, unless its
// parameter midi_devs says fewer (sound/drivers/virmidi.c).
const cablesPerCard = 4

// noCable says why a claim got no cable and what to do. The kubelet shows
// it in an Event on the pod, and tries again.
func noCable(found inventory, wanted, free int) error {
	if len(found.cables) == 0 {
		return errors.New("the machine has no virtual MIDI cables: add the module snd_virmidi to spec.modules of its Machine")
	}
	cards := map[int]bool{}
	for c := range found.cables {
		cards[c.Card] = true
	}
	// The parameter enable is an array with a value for each card, and by
	// default only the first is on.
	return fmt.Errorf("the claim needs %d virtual MIDI cables, and %d of the machine's %d are free: "+
		"delete a pod that claims a MIDI port, or set snd_virmidi.enable to \"%s\" in spec.moduleParameters of the Machine and restart it, to add %d cables",
		wanted, free, len(found.cables), strings.Repeat("1,", len(cards))+"1", cablesPerCard)
}
