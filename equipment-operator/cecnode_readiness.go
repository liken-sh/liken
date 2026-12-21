package main

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/liken-sh/liken/equipment-operator/cec"
	"github.com/liken-sh/liken/kubernetes/apiclient"
)

func (tv *Television) wired(display string, physical cec.PhysicalAddress) bool {
	for _, listed := range tv.Status.Displays {
		if listed.Name == display && listed.PhysicalAddress == physical.String() {
			return true
		}
	}
	return false
}

// A screen can disappear before its client withdraws readiness. A
// surface from an unregistered claim cannot supply its picture.
func (tv *Television) ready(display *Display, physical cec.PhysicalAddress) bool {
	if display == nil || display.Status.PhysicalAddress != physical.String() || !tv.wired(display.Metadata.Name, physical) {
		return false
	}
	source := tv.Status.Sources[display.Metadata.Name]
	if !source.Ready || source.Claim == "" {
		return false
	}
	for _, surface := range display.Status.Surfaces {
		if surface.Region != "" && surface.Claim != "" && (surface.Claim == source.Claim || surface.Claim == source.AlternateClaim) {
			return true
		}
	}
	return false
}

func (n *cecNode) holdSource(bus *CECBus, tv *Television) {
	if tv == nil {
		n.mutex.Lock()
		n.awake, n.asleep, n.streamPath = nil, nil, nil
		n.mutex.Unlock()
		return
	}
	adapter, _ := bus.Spec.names(n.machine)
	display := adapter.Display
	own, physical, speaks := n.speaksFor(bus, display)
	var awake, asleep *displaySource
	if source, ok := tv.Status.Sources[display]; speaks && ok && tv.wired(display, physical) {
		room := &displaySource{source: source, uid: tv.Metadata.UID, television: tv.Metadata.Name, display: display, physical: physical}
		found, err := readDisplay(n.client, n.displays, display)
		asleep = room
		switch {
		case err == nil && found.Status.Node == n.machine && tv.ready(found, physical):
			awake, asleep = room, nil
		case err != nil && !errors.Is(err, apiclient.ErrNotFound) && source.Ready && source.Claim != "":
			// An outage says nothing about an existing picture. Keep
			// only the same claims at the same address. A new source
			// still has to show a live surface before it can answer.
			n.retryLater()
			n.mutex.Lock()
			same := n.awake != nil && *n.awake == *room
			n.mutex.Unlock()
			if same {
				return
			}
		}
	}
	n.mutex.Lock()
	// A watch can replace a Television without first reporting a
	// deletion. Only the original TV picked this input.
	if path := n.streamPath; path != nil && (path.uid != tv.Metadata.UID || path.display != display || path.physical != physical || (awake == nil && asleep == nil)) {
		n.streamPath = nil
	}
	was := n.awake
	n.awake, n.asleep = awake, asleep
	n.mutex.Unlock()
	if awake != nil {
		sendWake(n.sourceReady)
	}
	if was == nil || was.uid == "" || was.uid != tv.Metadata.UID || was.display != display || !speaks || awake != nil {
		return
	}
	if cmd := tv.powerCommand(); cmd != nil && cmd.Power == "Standby" && cmd.ID != n.lastStandby {
		return
	}
	if err := n.withdraw(own, physical, fmt.Sprintf("Display %s no longer has a picture", display)); err != nil {
		n.fail(err)
	}
}

type sourceRequest struct {
	uid, display string
	request      TelevisionRequest
}

// The CEC read loop only queues the newest selection. Waiting for the
// API server here could delay a reply beyond the CEC deadline.
func (n *cecNode) queueRequest(room *displaySource, action string) {
	cause := "SetStreamPath"
	if action == screenSleep {
		cause = "Standby"
	}
	req := TelevisionRequest{ID: rand.Text(), At: n.now().UTC().Format(time.RFC3339Nano), Action: action, Cause: cause}
	n.mutex.Lock()
	n.request = &sourceRequest{room.uid, room.display, req}
	n.mutex.Unlock()
	sendWake(n.wake)
}

func (r *sourceRequest) matches(room *displaySource) bool {
	return room != nil && r.display == room.display && r.uid == room.uid
}

func (n *cecNode) writeRequest(tv *Television) {
	n.mutex.Lock()
	held := n.request
	awake, asleep := n.awake, n.asleep
	n.mutex.Unlock()
	if held == nil {
		return
	}
	if tv != nil && tv.Metadata.UID == held.uid && (held.matches(awake) || held.matches(asleep)) {
		_, err := n.patchTV(n.modeContext, tv, map[string]any{"requests": map[string]TelevisionRequest{held.display: held.request}})
		if err != nil {
			fmt.Fprintf(os.Stderr, "writing %s request for Display %s on Television %s: %v\n", held.request.Action, held.display, tv.Metadata.Name, err)
			n.retryLater()
			return
		}
	}
	n.mutex.Lock()
	if n.request == held {
		n.request = nil
	}
	n.mutex.Unlock()
}
