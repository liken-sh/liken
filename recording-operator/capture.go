package main

// An armed session. The operator takes the snapshot, waits until no older
// Recording has the interface, and then keeps one recorder's pod running
// until the session ends.

import (
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/endedpods"
	"github.com/liken-sh/liken/recording-operator/recording"
)

// annotationTries counts the earlier pods of a session that the kubelet
// ended (kubernetes/endedpods).
const annotationTries = recording.APIGroup + "/tries"

// mismatchDelay is the wait before the next pod after one whose claim got
// another device than the Source's.
const mismatchDelay = time.Minute

// replacement is what a session keeps from a pod that the operator
// deleted until it creates the next one. It is only in memory. An operator
// that restarts between the two creates the next pod at once.
type replacement struct {
	tries int
	// quiet is true when the next pod gets no Event, because it is one more
	// of a series that the kubelet keeps ending.
	quiet     bool
	notBefore time.Time
	// why is what the session waits for until then.
	why *waiting
}

// capture runs one pass of an armed session.
func (o *operator) capture(r *recording.Recording, c *cluster) error {
	if r.Status.Snapshot == nil {
		taken, wait := c.takeSnapshot(r)
		if wait != nil {
			return o.waitToCapture(r, wait)
		}
		if err := o.update(r, func(s *recording.Status) { s.Snapshot = taken }, append(c.addBacking(r, taken), chordsWanted(r, taken)...)...); err != nil || r.Status.Snapshot == nil {
			return err
		}
	}
	running, err := o.pods.get(r.Metadata.Namespace, childName(r, componentRecorder))
	if err != nil {
		return fmt.Errorf("reading the recorder's pod: %w", err)
	}
	if err := o.noteAddress(r, running); err != nil {
		return err
	}
	switch {
	case running == nil:
		if err := o.noteLostPod(r); err != nil {
			return err
		}
		if o.refusedLately(r.Metadata.UID, conditionCapturing) {
			return nil
		}
		return o.reportRefusal(r, o.startRecorder(r, c))
	case !belongs(running.ObjectMeta, r):
		return o.waitToCapture(r, nameTaken("Pod", running.Name))
	case running.DeletionTimestamp != nil:
		return o.waitToCapture(r, &waiting{reasonRecorderStopping, fmt.Sprintf("The pod %s is being deleted, and a new one starts when it is gone", running.Name)})
	case endedpods.Ended(string(running.Status.Phase)):
		return o.replaceRecorder(r, running)
	}
	return o.followRecorder(r, c, running)
}

// waitToCapture reports a session that isn't capturing.
func (o *operator) waitToCapture(r *recording.Recording, why *waiting) error {
	return o.reportSession(r, capturing(conditions.False, *why), reading{})
}

// reportSession writes the conditions of an armed session. heard is what
// the recorder said last, or empty when it said nothing.
func (o *operator) reportSession(r *recording.Recording, now conditions.Condition, heard reading) error {
	wanted := []conditions.Condition{now, archived(conditions.False, waiting{reasonSessionActive, "The session hasn't ended"})}
	wanted = append(wanted, notesNow(r, now, heard)...)
	state := heard.state
	if state == nil || !state.hasAudio() {
		// A new recorder reports no audio until it has read the outbox, so a
		// state without audio changes nothing about the session's.
		if !hasAudio(r) {
			wanted = append(wanted, conditions.Condition{Type: conditionContinuous, Status: conditions.Unknown, Reason: reasonNoAudioYet, Message: "No audio has been recorded yet"})
		}
		return o.update(r, nil, wanted...)
	}
	whole := continuous(state.Gaps, state.GapFrames, state.SampleRate, "so far")
	if missing := max(heard.missing, lostStart(r, state.StartedAt)); missing > 0 {
		whole = earlierAudioMissing(r, missing)
	}
	return o.update(r, func(s *recording.Status) {
		s.Gaps, s.StartedAt = &state.Gaps, earliest(s.StartedAt, state.StartedAt)
		if state.SampleRate > 0 {
			s.SampleRate = state.SampleRate
		}
	}, append(wanted, lasting(r, whole))...)
}

// startRecorder creates the claim and the recorder's pod.
//
// The finalizer comes first, so a deletion can't remove the Recording
// while the outbox has audio that isn't archived. The claim and the pod
// come together, because the scheduler allocates a claim only for a pod.
func (o *operator) startRecorder(r *recording.Recording, c *cluster) error {
	wait, err := o.holder(r, c)
	if err != nil {
		return err
	}
	if wait != nil {
		return o.waitToCapture(r, wait)
	}
	last := o.replaced[r.Metadata.UID]
	if time.Now().Before(last.notBefore) {
		// The watches of the pod and the claim are separate, so a pass after
		// the deletion can have seen the pod without its device and reported
		// something else.
		o.wakeAt(last.notBefore)
		return o.waitToCapture(r, last.why)
	}
	if err := o.addFinalizer(r); err != nil {
		return err
	}
	_, wait, err = o.ensureClaim(r)
	if err != nil {
		return err
	}
	if wait != nil {
		return o.waitToCapture(r, wait)
	}
	midiClaim, ports, err := o.claimPorts(r, c)
	if err != nil {
		o.log("the Recording %s/%s starts without notes: %v", r.Metadata.Namespace, r.Metadata.Name, err)
	}
	session, err := o.ensureSession(r, recorderSession(r, ports))
	if err != nil {
		return fmt.Errorf("creating the ConfigMap of the session: %w", err)
	}
	wanted := newRecorderPod(r, o.images.recorder, session, midiClaim, ports)
	if last.tries > 0 {
		wanted.Annotations = map[string]string{}
		endedpods.SetTries(wanted.Annotations, annotationTries, last.tries)
	}
	created, err := o.createRecorder(r, wanted)
	if err != nil {
		return fmt.Errorf("creating the recorder's pod: %w", err)
	}
	if !created {
		o.backOff(r.Metadata.UID, conditionCapturing)
		return o.waitToCapture(r, nameTaken("Pod", wanted.Name))
	}
	delete(o.replaced, r.Metadata.UID)
	delete(o.refusals, r.Metadata.UID)
	if !last.quiet {
		o.recorder.Normal(reference(r), eventRecorderCreated, fmt.Sprintf("Created the pod %s to record from the Source %s", wanted.Name, r.Status.Snapshot.Source))
	}
	return o.waitToCapture(r, &waiting{reasonRecorderStarting, fmt.Sprintf("The pod %s is starting", wanted.Name)})
}

// replaceRecorder deletes a pod that the kubelet ended, such as for an
// eviction or the shutdown of the node. No kubelet starts such a pod
// again. The pod stays until its replacement is due, so a person can read
// why it ended.
func (o *operator) replaceRecorder(r *recording.Recording, ended *pod) error {
	end := endOf(ended)
	due := end.ReplaceAt()
	why := fmt.Sprintf("The kubelet ended the pod %s (%s)", ended.Name, endedpods.Words(ended.Status.Reason, ended.Status.Message))
	if time.Now().Before(due) {
		o.wakeAt(due)
		return o.waitToCapture(r, &waiting{reasonRecorderEnded, fmt.Sprintf("%s, and a new one starts at %s", why, due.UTC().Format(time.RFC3339))})
	}
	o.replaced[r.Metadata.UID] = replacement{tries: end.Tries + 1, quiet: !end.FirstOfLoop()}
	if err := o.pods.remove(ended.ObjectMeta, metav1.DeletePropagationBackground); err != nil {
		return fmt.Errorf("deleting the recorder's pod that ended: %w", err)
	}
	if err := o.noteEndedPod(r, ended); err != nil {
		return err
	}
	return o.waitToCapture(r, &waiting{reasonRecorderEnded, why + ", and a new one replaces it"})
}

// endOf returns what decides when a pod that the kubelet ended gets a
// replacement.
func endOf(ended *pod) endedpods.Pod {
	end := endedpods.Pod{
		Phase: string(ended.Status.Phase), Reason: ended.Status.Reason, Created: ended.CreationTimestamp.Time,
		Tries: endedpods.Tries(ended.Annotations, annotationTries),
	}
	for _, c := range ended.Status.Conditions {
		end.Conditions = append(end.Conditions, endedpods.Condition{Type: string(c.Type), Status: string(c.Status), LastTransitionTime: c.LastTransitionTime.Time})
	}
	if last := recorderStatus(ended).State.Terminated; last != nil {
		end.Finished = append(end.Finished, last.FinishedAt.Time)
	}
	return end
}

// followRecorder reports what the recorder's pod is doing.
func (o *operator) followRecorder(r *recording.Recording, c *cluster, running *pod) error {
	if err := o.noteRecorder(r, running); err != nil {
		return err
	}
	held, wait, err := o.ensureClaim(r)
	if err != nil {
		return err
	}
	if wait != nil {
		return o.waitToCapture(r, wait)
	}
	source := r.Status.Snapshot.Source
	device, matches := allocated(held, source)
	if device != "" && !matches {
		// The claim's second selector rules this out while audio-operator
		// names a device after its Source. A recording of the wrong input
		// can't be repeated, so this check doesn't rely on that.
		why := &waiting{reasonDeviceMismatch, fmt.Sprintf("The ResourceClaim %s got the device %s and not the Source %s", held.Name, device, source)}
		o.replaced[r.Metadata.UID] = replacement{notBefore: time.Now().Add(mismatchDelay), why: why}
		if err := o.pods.remove(running.ObjectMeta, metav1.DeletePropagationBackground); err != nil {
			return fmt.Errorf("deleting the recorder's pod, whose claim has the wrong device: %w", err)
		}
		return o.waitToCapture(r, why)
	}
	if why := o.stuckOnMIDI(r, c, running); why != "" {
		if err := o.dropMIDI(r, running, why); err != nil {
			return err
		}
		return o.waitToCapture(r, &waiting{reasonRecorderStarting, fmt.Sprintf("The pod %s couldn't start with its MIDI ports, and a new one starts without them", running.Name)})
	}
	if message := unscheduled(running); message != "" {
		return o.waitToCapture(r, &waiting{reasonUnschedulable, fmt.Sprintf("The scheduler can't place the pod %s: %s", running.Name, message) + c.sourceHint(source)})
	}
	status := recorderStatus(running)
	if status.State.Running == nil || running.Status.PodIP == "" {
		o.readers.stop(r.Metadata.UID)
		return o.waitToCapture(r, o.notRunning(running, status))
	}
	heard := o.readers.read(r.Metadata.UID, string(running.UID), recorderAddress(running), savedTracks(r), r.Spec.Clock != nil)
	heard.claimed = claimedRequests(running)
	switch {
	case heard.failure != nil:
		why := waiting{reasonRecorderUnreachable, fmt.Sprintf("The operator can't read the state of the recorder in the pod %s: %v. The recorder may still be recording", running.Name, heard.failure)}
		return o.reportSession(r, capturing(conditions.Unknown, why), heard)
	case heard.state == nil:
		if held, usable := lastHeard(r, status.State.Running.StartedAt.Time); usable {
			return o.reportSession(r, held, heard)
		}
		return o.waitToCapture(r, &waiting{reasonRecorderStarting, fmt.Sprintf("The recorder in the pod %s hasn't reported its state yet", running.Name)})
	case !heard.state.Capturing:
		why := waiting{heard.state.Reason, heard.state.Message + c.sourceHint(source)}
		return o.reportSession(r, capturing(conditions.False, why), heard)
	}
	if altered := c.sources[source].altered(); altered != nil {
		altered.message += ". The recorder saves what it gets until then"
		return o.reportSession(r, capturing(conditions.False, *altered), heard)
	}
	saving := waiting{reasonSavingAudio, fmt.Sprintf("The recorder saves %s of the Source %s", count(len(r.Status.Snapshot.Tracks), "channel"), source)}
	saving.message += o.warnOfOutbox(r, heard)
	return o.reportSession(r, capturing(conditions.True, saving), heard)
}

// lastHeard returns the condition that another process of the operator wrote
// from the state of the recorder that runs now, and false when there is
// none. A process that has just started has heard nothing yet. The session
// can be fine, so the condition stays until the recorder answers, or until
// the operator reports RecorderUnreachable.
//
// A recorder that started after Capturing became True isn't the one that it
// was about. No operator was there to report the interruption between them.
func lastHeard(r *recording.Recording, started time.Time) (conditions.Condition, bool) {
	held, found := conditions.Find(r.Status.Conditions, conditionCapturing)
	if !found || unanswered[held.Reason] || held.Status == conditions.True && held.LastTransitionTime.Before(started) {
		return conditions.Condition{}, false
	}
	return held, true
}

// notRunning returns why a pod's recorder doesn't run: what the kubelet
// waits for, or how the last run ended. The recorder ends by itself when
// the container needs the interface's new name, and then the kubelet
// starts another one.
func (o *operator) notRunning(p *pod, status corev1.ContainerStatus) *waiting {
	ended := status.State.Terminated
	if ended == nil {
		ended = status.LastTerminationState.Terminated
	}
	if ended != nil {
		return &waiting{reasonRecorderRestarting, fmt.Sprintf("The recorder in the pod %s ended with exit status %d, and the kubelet starts it again: %s", p.Name, ended.ExitCode, ended.Message)}
	}
	if stuck := o.cantStart(p, status); stuck != nil {
		return stuck
	}
	return &waiting{reasonRecorderStarting, fmt.Sprintf("The pod %s is starting", p.Name)}
}

// sourceHint returns a sentence to add to a message when the session's
// Source isn't ready, and otherwise nothing. An interface that somebody
// moved to another machine has a new name there, and this session can't
// follow it.
func (c *cluster) sourceHint(name string) string {
	source, found := c.sources[name]
	if found && source.ready().Status == conditions.True {
		return ""
	}
	return fmt.Sprintf(". The Source %s isn't ready. If its interface came back under another name, disarm this Recording and create a new one", name)
}
