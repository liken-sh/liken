package main

// A session can have more recorders, beside the one of its tracks: one for the
// song that it plays along to (backingcapture.go), and one for the notes of the
// sequencers (podnotes.go). Each has a pod of its own, which shares the session's
// outbox. The operator starts it only after the session has audio, and reports it
// in a condition of its own. So nothing here can delay a session, end it, or change
// what the operator says about it.
//
// Such a pod never uses the session's claim. The next session needs that claim's
// interface, and the kubelet of a node that is gone never ends a pod.

import (
	"errors"
	"fmt"
	"slices"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/endedpods"
	"github.com/liken-sh/liken/recording-operator/recording"
)

// recorderSignalLost is the recorder's reason for a node that is gone or
// delivers nothing.
const recorderSignalLost = "SignalLost"

// secondGrace is how long a second recorder has to end, in seconds. On a disk
// that stalls it loses the audio that it still has in memory. Whoever shares its
// Sink needs that back sooner than that.
const secondGrace = 10

// secondRecorder is what the two kinds of a second recorder don't share.
type secondRecorder interface {
	words() secondWords
	set() fileSet
	// saves reports whether the session has something for this recorder.
	saves(r *recording.Recording) bool
	run(s *recording.Status) *recording.SecondRecorder
	// look runs first in each pass of a session that still records.
	look(o *operator, r *recording.Recording, c *cluster) error
	// sinkClaim is the ResourceClaim of the Recorder for the Sink, which the pod
	// uses too, and who has it, for messages.
	sinkClaim(r *recording.Recording) (name, owner string)
	// ready creates what else the pod needs, or returns why it can't start.
	ready(o *operator, r *recording.Recording) (*waiting, error)
	// complete adds to the pod what only this one has.
	complete(r *recording.Recording, object *pod)
	session(r *recording.Recording) sessionFile
	archiveSession(r *recording.Recording) sessionFile
	tracks(r *recording.Recording) int
	// signalLost is what to add to the message when the node is gone.
	signalLost(r *recording.Recording) string
	// judge returns the condition of a recorder that captures.
	judge(r *recording.Recording, running *pod, state *recorderState) conditions.Condition
	// archived returns the condition of files that are in the archive.
	archived(r *recording.Recording, report *archiveReport) conditions.Condition
}

// secondWords is what the messages call it.
type secondWords struct {
	// suffix ends the names and the uid of its objects and its directory.
	suffix string
	// what is what it saves, such as the song.
	what string
	// pending and saving are reasons of its condition.
	pending, saving string
	// sinkGone is the reason when the claim for the Sink goes away.
	sinkGone string
}

// secondRecorders are independent of each other.
var secondRecorders = []secondRecorder{backingTrack{}, podNotes{}}

// secondUID identifies the directory of a second recorder in the outbox, and the
// recorder in the memory of the operator.
func secondUID(r *recording.Recording, s secondRecorder) string { return s.set().key(r) }

func secondPending(s secondRecorder, why string) conditions.Condition {
	return conditions.Condition{Type: s.set().condition, Status: conditions.Unknown, Reason: s.words().pending, Message: why}
}

const tracksUnharmed = "The session's tracks aren't affected"

// newSecondPod returns the pod of a second recorder: the session's, with another
// session file and with a claim that a pod of the Recorder has. That claim is for the
// Sink, and it gives the pod the PipeWire of the mixer.
//
// It asks for less CPU time than the session's recorder. When the CPU is busy,
// the kernel then runs the session's audio thread first.
func newSecondPod(r *recording.Recording, s secondRecorder, image, session string) *pod {
	object := newRecorderPod(r, image, session, "", nil)
	object.ObjectMeta = childMeta(r, s.words().suffix, componentRecorder)
	grace := int64(secondGrace)
	claim, _ := s.sinkClaim(r)
	object.Spec.TerminationGracePeriodSeconds = &grace
	object.Spec.ResourceClaims = []corev1.PodResourceClaim{{Name: sinkRequest, ResourceClaimName: &claim}}
	resources := &object.Spec.Containers[0].Resources
	resources.Requests[corev1.ResourceCPU] = resource.MustParse("250m")
	resources.Claims = []corev1.ResourceClaim{{Name: sinkRequest}}
	s.complete(r, object)
	return object
}

// captureSeconds takes each second recorder one step further, in a session that
// still records.
func (o *operator) captureSeconds(r *recording.Recording, c *cluster) error {
	var problems []error
	for _, s := range secondRecorders {
		problems = append(problems, o.captureSecond(s, r, c))
	}
	if hasBacking(r) && r.Active() {
		// Whether the song fills the outbox too can have changed just now.
		o.readers.fill(r.Metadata.UID, savedTracks(r))
	}
	return errors.Join(problems...)
}

func (o *operator) captureSecond(s secondRecorder, r *recording.Recording, c *cluster) error {
	if !r.Active() {
		return nil
	}
	if err := s.look(o, r, c); err != nil || !s.saves(r) {
		return err
	}
	running, err := o.pods.get(r.Metadata.Namespace, childName(r, s.words().suffix))
	if err != nil {
		return fmt.Errorf("reading the pod that saves %s: %w", s.words().what, err)
	}
	gone, err := o.sinkClaimGone(s, r)
	if err != nil {
		return err
	}
	if gone != nil {
		return errors.Join(o.releaseSink(s, r, running), o.update(r, nil, s.set().failed(*gone)))
	}
	switch {
	case running == nil:
		if o.refusedLately(secondUID(r, s), s.set().condition) {
			return nil
		}
		return o.reportRefusalOf(r, s.set(), o.startSecond(s, r))
	case !belongs(running.ObjectMeta, r):
		return o.update(r, nil, s.set().failed(*nameTaken("Pod", running.Name)))
	case running.DeletionTimestamp != nil:
		return o.update(r, nil, secondPending(s, fmt.Sprintf("The pod %s is being deleted, and a new one starts when it is gone", running.Name)))
	case endedpods.Ended(string(running.Status.Phase)):
		return o.replaceSecond(s, r, running)
	}
	return o.followSecond(s, r, c, running)
}

// sinkClaimGone returns why the pod can't use the Recorder's claim for the Sink,
// and nil when it can.
func (o *operator) sinkClaimGone(s secondRecorder, r *recording.Recording) (*waiting, error) {
	name, owner := s.sinkClaim(r)
	claim, err := o.claims.get(r.Metadata.Namespace, name)
	if err != nil {
		return nil, fmt.Errorf("reading the ResourceClaim %s of %s: %w", name, owner, err)
	}
	if claim != nil && claim.DeletionTimestamp == nil {
		return nil, nil
	}
	return &waiting{s.words().sinkGone, fmt.Sprintf(
		"%s doesn't have the ResourceClaim %s any more, so nothing of %s is being saved. %s", sentence(owner), name, s.words().what, tracksUnharmed)}, nil
}

// releaseSink deletes the pod when the claim for the Sink is going. Kubernetes keeps
// the claim, and with it the Sink, until no pod uses it. The next program that plays
// there would otherwise wait for the end of the session.
func (o *operator) releaseSink(s secondRecorder, r *recording.Recording, running *pod) error {
	if running == nil || !belongs(running.ObjectMeta, r) || running.DeletionTimestamp != nil {
		return nil
	}
	o.readers.stop(secondUID(r, s))
	if err := o.pods.remove(running.ObjectMeta, metav1.DeletePropagationBackground); err != nil {
		return fmt.Errorf("deleting the pod that saves %s, whose claim is being deleted: %w", s.words().what, err)
	}
	return nil
}

func (o *operator) startSecond(s secondRecorder, r *recording.Recording) error {
	what, key := s.words().what, secondUID(r, s)
	if r.Status.StartedAt == nil || r.Status.RecorderAddress == "" {
		return o.update(r, nil, secondPending(s, "The recording of "+what+" starts once the session has audio"))
	}
	if held, _ := conditions.Find(r.Status.Conditions, s.set().condition); held.Reason == reasonOutboxNotShared {
		// Nobody can change the access modes of a claim.
		return nil
	}
	alone, err := o.outboxTakesOnePod(r)
	if err != nil {
		return err
	}
	if alone {
		return o.update(r, nil, s.set().failed(waiting{reasonOutboxNotShared, fmt.Sprintf(
			"The outbox claim %s has the access mode ReadWriteOncePod, so only the session's recorder can use it. %s", r.Spec.Outbox.ClaimName, tracksUnharmed)}))
	}
	why, err := s.ready(o, r)
	if err != nil {
		return err
	}
	if why != nil && why.reason == s.words().pending {
		return o.update(r, nil, secondPending(s, why.message))
	}
	if why != nil {
		return o.update(r, nil, s.set().failed(*why))
	}
	session, err := o.ensureSession(r, s.session(r))
	if err != nil {
		return fmt.Errorf("creating the ConfigMap for the pod that saves %s: %w", what, err)
	}
	wanted := newSecondPod(r, s, o.images.recorder, session)
	if last := o.replaced[key]; last.tries > 0 {
		wanted.Annotations = map[string]string{}
		endedpods.SetTries(wanted.Annotations, annotationTries, last.tries)
	}
	// As with the session's pod, the status says that the pod can exist before
	// it does.
	before := s.run(&r.Status).Recorder
	if before == "" {
		if err := o.setSecondRun(s, r, recording.RecorderCreated); err != nil {
			return err
		}
	}
	created, err := o.pods.create(wanted)
	var refused *refusedCreate
	if errors.As(err, &refused) {
		return errors.Join(err, o.setSecondRun(s, r, before))
	}
	if err != nil {
		return fmt.Errorf("creating the pod that saves %s: %w", what, err)
	}
	if !created {
		o.backOff(key, s.set().condition)
		return errors.Join(o.setSecondRun(s, r, before), o.update(r, nil, s.set().failed(*nameTaken("Pod", wanted.Name))))
	}
	delete(o.replaced, key)
	delete(o.refusals, key)
	return o.update(r, nil, secondPending(s, fmt.Sprintf("The pod %s is starting", wanted.Name)))
}

// outboxTakesOnePod reports whether the outbox claim admits one pod at a time.
// A second pod would then wait for it, and could get it at the moment when the
// operator replaces the session's.
func (o *operator) outboxTakesOnePod(r *recording.Recording) (bool, error) {
	claim, err := o.volumeClaim(r.Metadata.Namespace, r.Spec.Outbox.ClaimName)
	if err != nil || claim == nil {
		return false, err
	}
	return slices.Contains(claim.Spec.AccessModes, corev1.ReadWriteOncePod), nil
}

func (o *operator) setSecondRun(s secondRecorder, r *recording.Recording, run recording.RecorderRun) error {
	return o.update(r, func(status *recording.Status) { s.run(status).Recorder = run })
}

// replaceSecond deletes a pod that the kubelet ended, when its replacement is
// due (capture.go has the same for the session's).
func (o *operator) replaceSecond(s secondRecorder, r *recording.Recording, ended *pod) error {
	end := endOf(ended)
	why := fmt.Sprintf("The kubelet ended the pod %s (%s), and a new one replaces it", ended.Name, endedpods.Words(ended.Status.Reason, ended.Status.Message))
	if due := end.ReplaceAt(); time.Now().Before(due) {
		o.wakeAt(due)
		return o.update(r, nil, s.set().failed(waiting{reasonRecorderEnded, why}))
	}
	o.replaced[secondUID(r, s)] = replacement{tries: end.Tries + 1}
	if err := o.pods.remove(ended.ObjectMeta, metav1.DeletePropagationBackground); err != nil {
		return fmt.Errorf("deleting the pod that saved %s and ended: %w", s.words().what, err)
	}
	return o.update(r, nil, s.set().failed(waiting{reasonRecorderEnded, why}))
}

// followSecond reports what the pod is doing.
func (o *operator) followSecond(s secondRecorder, r *recording.Recording, c *cluster, running *pod) error {
	if message := o.unplaced(running); message != "" {
		return o.update(r, nil, s.set().failed(waiting{reasonUnschedulable, fmt.Sprintf("The scheduler can't place the pod %s: %s", running.Name, message)}))
	}
	status := recorderStatus(running)
	if ran(running) && s.run(&r.Status).Recorder != recording.RecorderStarted {
		if err := o.setSecondRun(s, r, recording.RecorderStarted); err != nil {
			return err
		}
	}
	if status.State.Running == nil || running.Status.PodIP == "" {
		o.readers.stop(secondUID(r, s))
		if stuck := o.stuckOnMIDI(r, c, running); stuck != "" {
			// The kubelet tries again until a cable is free.
			return o.update(r, nil, s.set().failed(waiting{reasonPortsNotReady, fmt.Sprintf("The pod %s hasn't started: %s. %s", running.Name, stuck, tracksUnharmed)}))
		}
		why := o.notRunning(running, status)
		if why.reason == reasonRecorderStarting {
			return o.update(r, nil, secondPending(s, why.message))
		}
		return o.update(r, nil, s.set().failed(*why))
	}
	heard := o.readers.read(secondUID(r, s), string(running.UID), recorderAddress(running), s.tracks(r), false)
	return o.reportSecond(s, r, running, heard)
}

func (o *operator) reportSecond(s secondRecorder, r *recording.Recording, running *pod, heard reading) error {
	kind := s.set().condition
	if heard.failure != nil {
		return o.update(r, nil, conditions.Condition{Type: kind, Status: conditions.Unknown, Reason: reasonRecorderUnreachable,
			Message: fmt.Sprintf("The operator can't read the state of the recorder of %s in the pod %s: %v. The recorder may still be recording", s.words().what, running.Name, heard.failure)})
	}
	state := heard.state
	if state == nil {
		// An operator that has just started has heard nothing yet, and the
		// condition of the one before it can still hold.
		if held, _ := conditions.Find(r.Status.Conditions, kind); held.Status == conditions.True {
			return nil
		}
		return o.update(r, nil, secondPending(s, fmt.Sprintf("The recorder in the pod %s hasn't reported its state yet", running.Name)))
	}
	change := func(status *recording.Status) {
		run := s.run(status)
		run.StartedAt = earliest(run.StartedAt, state.StartedAt)
	}
	if !state.Capturing {
		message := state.Message
		if state.Reason == recorderSignalLost {
			message += ". " + s.signalLost(r)
		}
		return o.update(r, change, s.set().failed(waiting{state.Reason, message + ". " + tracksUnharmed}))
	}
	return o.update(r, change, s.judge(r, running, state))
}

// stopSeconds deletes the pods of a session that has ended. Only their own archives
// wait until they are gone.
func (o *operator) stopSeconds(r *recording.Recording) error {
	var problems []error
	for _, s := range secondRecorders {
		if s.saves(r) {
			problems = append(problems, o.stopSecond(s, r))
		} else {
			problems = append(problems, o.stopForgotten(s, r))
		}
	}
	return errors.Join(problems...)
}

// stopForgotten deletes the pod of a second recorder that the status doesn't know. An
// operator from before that recorder had the session meanwhile, and dropped the fields
// that it doesn't know. Without them, nothing can archive the files.
func (o *operator) stopForgotten(s secondRecorder, r *recording.Recording) error {
	if held, _ := conditions.Find(r.Status.Conditions, s.set().condition); held.Reason == s.words().saving {
		if err := o.update(r, nil, s.set().failed(waiting{reasonStatusLost, fmt.Sprintf(
			"An older version of the operator had this session and removed the status of %s, so no Job archives it. What was saved is still in the outbox, in the claim %s", s.words().what, r.Spec.Outbox.ClaimName)})); err != nil {
			return err
		}
	}
	running, err := o.secondPod(s, r)
	if err != nil || running == nil || running.DeletionTimestamp != nil {
		return err
	}
	if err := o.pods.remove(running.ObjectMeta, metav1.DeletePropagationBackground); err != nil {
		return fmt.Errorf("deleting the pod that saves %s: %w", s.words().what, err)
	}
	return nil
}

func (o *operator) stopSecond(s secondRecorder, r *recording.Recording) error {
	what := s.words().what
	delete(o.replaced, secondUID(r, s))
	running, err := o.secondPod(s, r)
	if err != nil {
		return err
	}
	if held, _ := conditions.Find(r.Status.Conditions, s.set().condition); held.Reason == s.words().saving {
		if err := o.update(r, nil, secondPending(s, fmt.Sprintf("The session has ended, and the archive gets %s after the session's own files", what))); err != nil {
			return err
		}
	}
	if running == nil {
		o.readers.stop(secondUID(r, s))
		return nil
	}
	if running.DeletionTimestamp == nil {
		if err := o.pods.remove(running.ObjectMeta, metav1.DeletePropagationBackground); err != nil {
			return fmt.Errorf("deleting the pod that saves %s: %w", what, err)
		}
	}
	return nil
}

// secondPod returns the pod of a second recorder, or nil.
func (o *operator) secondPod(s secondRecorder, r *recording.Recording) (*pod, error) {
	running, err := o.pods.get(r.Metadata.Namespace, childName(r, s.words().suffix))
	if err != nil {
		return nil, fmt.Errorf("reading the pod that saves %s: %w", s.words().what, err)
	}
	if running != nil && !belongs(running.ObjectMeta, r) {
		return nil, nil
	}
	return running, nil
}
