package main

// The listener of the Sequencers, for their notes on the live view. It is a pod beside the
// listener of the keyboards, because a pod gets no other claim later: with one pod for
// both, each Sequencer that comes or goes would take the pads away for some seconds.
//
// It can't delay a Sequencer or the clock. The kernel copies each message to every cable
// that listens, and drops what the reader of a cable doesn't take. But it needs a virtual
// cable for each Sequencer, and whoever makes or saves the music goes first:
//
//   - It runs only while the conductor does. A conductor that starts finds the cables free.
//   - It ends while a Sequencer on the machine has no free cable, and comes back when that
//     one runs. While a Sequencer starts, no listener starts and none asks for more cables.
//   - During a session, it shares the claim of the recorder that saves these notes, and with
//     it the cables. It gives its own back when the session starts, before that recorder
//     needs them. The two read the same device, and the kernel gives each open file all of it.

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	resourceapi "k8s.io/api/resource/v1"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/recording-operator/recording"
)

// sequencerListenerKey is the key of this listener in what the operator remembers about
// refused writes.
func sequencerListenerKey(r *recording.Recorder) string {
	return r.Metadata.UID + "-" + componentSequencerListener
}

// lacksCable reports whether midi-operator can't start the program because every
// virtual cable is taken.
func (s sequencer) lacksCable() bool {
	return s.isNotReady(reasonNoFreeCable)
}

// starts reports whether the program may still need its cable. midi-operator says this,
// and no longer that no cable is free, as soon as there is one. The kubelet tries the pod
// again only 10 to 15 seconds later.
func (s sequencer) starts() bool { return s.isNotReady(sequencerStarting) }

func (s sequencer) isNotReady(reason string) bool {
	ready, _ := conditions.Find(s.Status.Conditions, conditionReady)
	return ready.Status == conditions.False && ready.Reason == reason
}

// sequencerWish is what the listener needs. The claim of a session isn't its own.
type sequencerWish struct {
	names []string
	claim *resourceClaim
	owns  bool
}

// sequencerWish returns nil while the listener has nothing to do, or has to leave the
// cables to somebody else. The reason is for a person, and nil when nobody has to do
// anything. There can be both, when a listener runs and leaves a Sequencer out.
func (o *operator) sequencerWish(r *recording.Recorder, c *cluster) (*sequencerWish, *waiting, error) {
	clock := r.Spec.SendsClock()
	if !r.Spec.Shows().Notes || clock == nil || r.Status.ConductorAddress == "" {
		return nil, nil, nil
	}
	if session := c.sessionWithClockOf(r); session != nil {
		claim := newPodsClaim(session)
		held, err := o.claims.get(claim.Namespace, claim.Name)
		if err != nil {
			return nil, nil, fmt.Errorf("reading the ResourceClaim %s: %w", claim.Name, err)
		}
		if held == nil || !belongs(held.ObjectMeta, session) || held.DeletionTimestamp != nil {
			return nil, nil, nil
		}
		return &sequencerWish{names: session.Status.Pods.Sequencers, claim: claim}, nil, nil
	}
	if without := o.sequencerBeside(clock.Name, sequencer.lacksCable); without != "" {
		return nil, &waiting{reasonNoFreeCable, fmt.Sprintf(
			"The screen leaves the notes of the Sequencers out, because the Sequencer %s has no free virtual cable. Add a card of them to the machine", without)}, nil
	}
	found := o.sequencersWithPorts(r.Metadata.Namespace, clock.Name)
	if len(found) == 0 {
		return nil, nil, nil
	}
	if starting := o.sequencerBeside(clock.Name, sequencer.starts); starting != "" {
		wish, why := o.unchangedListener(r, found, starting)
		return wish, why, nil
	}
	return &sequencerWish{names: sequencerNames(found), claim: newSequencerListenerClaim(r, found), owns: true}, nil, nil
}

// unchangedListener returns the listener as it is while a Sequencer starts, or nil when
// there is none, and which Sequencers it leaves out. midi-operator doesn't say whether that
// one has its cable yet, so the listener takes no other cable until it runs.
func (o *operator) unchangedListener(r *recording.Recorder, found []sequencer, starting string) (*sequencerWish, *waiting) {
	var wish *sequencerWish
	for _, each := range informer.CachedList[resourceClaim](o.watched.claims.View()) {
		if each.Labels[labelComponent] == componentSequencerListener && ownedBy(&each, r.Metadata.UID) && each.DeletionTimestamp == nil {
			wish = &sequencerWish{claim: &each, owns: true}
		}
	}
	var out []string
	for _, name := range sequencerNames(found) {
		if wish != nil && wish.claim.selects(sequencerSelector(r.Metadata.Namespace, name)) {
			wish.names = append(wish.names, name)
		} else {
			out = append(out, name)
		}
	}
	if len(out) == 0 {
		return wish, nil
	}
	return wish, &waiting{reasonSequencerStarting, fmt.Sprintf(
		"The screen leaves the notes of %s out while the Sequencer %s starts. The condition Ready of that Sequencer says what it waits for", strings.Join(out, ", "), starting)}
}

func (c *resourceClaim) selects(selector string) bool {
	return slices.ContainsFunc(c.Spec.Devices.Requests, func(request resourceapi.DeviceRequest) bool {
		return request.Exactly != nil && slices.ContainsFunc(request.Exactly.Selectors, func(s resourceapi.DeviceSelector) bool { return s.CEL != nil && s.CEL.Expression == selector })
	})
}

// sessionWithClockOf returns the session that runs with the clock of a Recorder, or nil.
// Of two, it's the one that saves the notes, because the other one has no claim for them.
func (c *cluster) sessionWithClockOf(r *recording.Recorder) *recording.Recording {
	var found *recording.Recording
	for at := range c.recordings {
		each := &c.recordings[at]
		if each.Metadata.Namespace != r.Metadata.Namespace || each.Spec.Clock == nil || each.Spec.Clock.Recorder != r.Metadata.Name || !each.Active() {
			continue
		}
		if found == nil || len(found.Status.Pods.Sequencers) == 0 && len(each.Status.Pods.Sequencers) > 0 {
			found = each
		}
	}
	return found
}

// sequencerBeside returns the name of a Sequencer on the machine of a clock, in any
// namespace, that is as a caller asks.
func (o *operator) sequencerBeside(clock string, is func(sequencer) bool) string {
	node := ""
	if held, _ := o.midiClockNamed(clock); held != nil {
		node = held.Status.Node
	}
	for _, each := range informer.CachedList[sequencer](o.watched.sequencers.View()) {
		if is(each) && each.Status.Node == node {
			return each.Metadata.Namespace + "/" + each.Metadata.Name
		}
	}
	return ""
}

// newSequencerListenerClaim requests the ports. Somebody can delete a Sequencer and create
// another one with its name. The selector is the same then, and the port isn't, so the
// name of the claim has the ports in its hash.
func newSequencerListenerClaim(r *recording.Recorder, sequencers []sequencer) *resourceClaim {
	claim := &resourceClaim{}
	claim.APIVersion, claim.Kind = "resource.k8s.io/v1", "ResourceClaim"
	for _, port := range sequencerPorts(r.Metadata.Namespace, sequencerNames(sequencers)) {
		claim.Spec.Devices.Requests = append(claim.Spec.Devices.Requests, portRequest(port.Request, port.Class, port.Selector))
	}
	var ports []string
	for _, each := range sequencers {
		ports = append(ports, each.Status.Port)
	}
	claim.ObjectMeta = listenerMeta(r, componentSequencerListener, listenerClaimName(r, componentSequencerListener, hashOf([]any{claim.Spec, ports})))
	return claim
}

// settleSequencerListener takes the listener one step further, and returns why the screen
// has no notes of the Sequencers. While the pod starts, that is nil, because it starts
// again with each Sequencer and with each session.
func (o *operator) settleSequencerListener(r *recording.Recorder, c *cluster) (*waiting, error) {
	wish, why, err := o.sequencerWish(r, c)
	if err != nil {
		return nil, err
	}
	if wish == nil {
		return why, errors.Join(o.removeListener(r, componentSequencerListener), o.reportSequencerListener(r, nil))
	}
	taken, err := o.whileNotRefused(sequencerListenerKey(r), conditionLiveReady, func() (*waiting, error) { return o.ensureSequencerListener(r, wish) })
	if err != nil {
		return nil, err
	}
	if taken != nil {
		return ofSequencers(taken), o.reportSequencerListener(r, nil)
	}
	delete(o.refusals, sequencerListenerKey(r))
	p, fault, err := o.programPod(r, componentSequencerListener, listenerName(r, componentSequencerListener), recorderContainer, reasonListenerStarting)
	if err != nil {
		return nil, err
	}
	if fault != nil {
		if fault.reason != reasonListenerStarting {
			why = ofSequencers(fault)
		}
		return why, o.reportSequencerListener(r, nil)
	}
	return why, o.reportSequencerListener(r, &recording.SequencerListener{Address: recorderAddress(p), Sequencers: wish.names})
}

// ofSequencers says what the fault costs, because LiveReady is about the keyboards too.
func ofSequencers(why *waiting) *waiting {
	return &waiting{why.reason, "The screen has no notes of the Sequencers. " + why.message}
}

func (o *operator) ensureSequencerListener(r *recording.Recorder, wish *sequencerWish) (*waiting, error) {
	if wish.owns {
		if taken, err := ensureOwned(o.claims, r, wish.claim); taken != nil || err != nil {
			return taken, err
		}
	}
	if taken, err := o.ensureDeployment(r, newListenerDeployment(r, componentSequencerListener, o.images.recorder, wish.claim)); taken != nil || err != nil {
		return taken, err
	}
	return nil, o.removeClaims(r, componentSequencerListener, wish.claim.Name)
}

func (o *operator) reportSequencerListener(r *recording.Recorder, listener *recording.SequencerListener) error {
	return o.updateRecorder(r, func(s *recording.RecorderStatus) { s.SequencerListener = listener })
}
