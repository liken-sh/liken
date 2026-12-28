package main

// The recorder of the song that a session plays along to. It has a pod of its
// own beside the session's, which shares the session's outbox and the
// splitter's ResourceClaim. The operator starts it only after the session has
// audio, and reports it in a condition of its own. So nothing here can delay a
// session, end it, or change what the operator says about it.
//
// The pod never uses the session's claim. The next session needs that claim's
// interface, and the kubelet of a node that is gone never ends a pod.

import (
	"errors"
	"fmt"
	"slices"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/endedpods"
	"github.com/liken-sh/liken/recording-operator/recording"
)

// recorderSignalLost is the recorder's reason for a node that is gone or
// delivers nothing.
const recorderSignalLost = "SignalLost"

// recorderOutboxReserved is its reason for a disk that has only the space left
// that is for the session.
const recorderOutboxReserved = "OutboxReserved"

// backingGrace is how long the song's recorder has to end, in seconds. On a disk
// that stalls it loses the audio that it still has in memory. The splitter
// needs its Sink back sooner than that.
const backingGrace = 10

func backingHasAudio(r *recording.Recording) bool { return r.Status.PlayAlong.StartedAt != nil }

// hasBacking reports whether a session has a song to save.
func hasBacking(r *recording.Recording) bool {
	return r.Status.Snapshot != nil && r.Status.Snapshot.PlayAlong != nil
}

// newBackingPod returns the pod that records the song: the session's, with
// another session file and with the splitter's claim. That claim is for the
// Sink, and it gives the pod the PipeWire in which the splitter has its node.
//
// It asks for less CPU time than the session's recorder. When the CPU is busy,
// the kernel then runs the session's audio thread first.
func newBackingPod(r *recording.Recording, image, session string) *pod {
	object := newRecorderPod(r, image, session, "", nil)
	object.ObjectMeta = childMeta(r, backingSuffix, componentRecorder)
	grace, claim := int64(backingGrace), r.Status.Snapshot.PlayAlong.ResourceClaimName
	object.Spec.TerminationGracePeriodSeconds = &grace
	object.Spec.ResourceClaims = []corev1.PodResourceClaim{{Name: sinkRequest, ResourceClaimName: &claim}}
	resources := &object.Spec.Containers[0].Resources
	resources.Requests[corev1.ResourceCPU] = resource.MustParse("250m")
	resources.Claims = []corev1.ResourceClaim{{Name: sinkRequest}}
	return object
}

// captureBacking takes the recording of the song one step further, in a session
// that still records.
func (o *operator) captureBacking(r *recording.Recording, c *cluster) error {
	if !hasBacking(r) || !r.Active() {
		return nil
	}
	defer func() { o.readers.fill(r.Metadata.UID, savedTracks(r)) }()
	if err := o.noteWithout(r, c); err != nil {
		return err
	}
	running, err := o.pods.get(r.Metadata.Namespace, childName(r, backingSuffix))
	if err != nil {
		return fmt.Errorf("reading the song's pod: %w", err)
	}
	gone, err := o.splitterClaimGone(r)
	if err != nil {
		return err
	}
	if gone != nil {
		return errors.Join(o.releaseSink(r, running), o.update(r, nil, ofBacking.failed(*gone)))
	}
	switch {
	case running == nil:
		if o.refusedLately(backingUID(r), conditionPlayAlongCaptured) {
			return nil
		}
		return o.reportRefusalOf(r, ofBacking, o.startBacking(r))
	case !belongs(running.ObjectMeta, r):
		return o.update(r, nil, ofBacking.failed(*nameTaken("Pod", running.Name)))
	case running.DeletionTimestamp != nil:
		return o.update(r, nil, backingPending(fmt.Sprintf("The pod %s is being deleted, and a new one starts when it is gone", running.Name)))
	case endedpods.Ended(string(running.Status.Phase)):
		return o.replaceBacking(r, running)
	}
	return o.followBacking(r, running)
}

// splitterClaimGone returns why the song's pod can't use the splitter's claim,
// and nil when it can.
func (o *operator) splitterClaimGone(r *recording.Recording) (*waiting, error) {
	name := r.Status.Snapshot.PlayAlong.ResourceClaimName
	claim, err := o.claims.get(r.Metadata.Namespace, name)
	if err != nil {
		return nil, fmt.Errorf("reading the splitter's ResourceClaim %s: %w", name, err)
	}
	if claim != nil && claim.DeletionTimestamp == nil {
		return nil, nil
	}
	return &waiting{reasonSplitterNotReady, fmt.Sprintf(
		"The splitter of the Recorder %s doesn't have the ResourceClaim %s any more, so nothing of the song is being saved. The session's tracks aren't affected", r.Spec.PlayAlong.Recorder, name)}, nil
}

// releaseSink deletes the song's pod when the splitter's claim is going.
// Kubernetes keeps the claim, and with it the Sink, until no pod uses it. The
// next splitter would otherwise wait for the end of the session.
func (o *operator) releaseSink(r *recording.Recording, running *pod) error {
	if running == nil || !belongs(running.ObjectMeta, r) || running.DeletionTimestamp != nil {
		return nil
	}
	o.readers.stop(backingUID(r))
	if err := o.pods.remove(running.ObjectMeta, metav1.DeletePropagationBackground); err != nil {
		return fmt.Errorf("deleting the song's pod, whose claim is being deleted: %w", err)
	}
	return nil
}

func (o *operator) startBacking(r *recording.Recording) error {
	if r.Status.StartedAt == nil || r.Status.RecorderAddress == "" {
		return o.update(r, nil, backingPending("The recording of the song starts once the session has audio"))
	}
	if held, _ := conditions.Find(r.Status.Conditions, conditionPlayAlongCaptured); held.Reason == reasonOutboxNotShared {
		// Nobody can change the access modes of a claim.
		return nil
	}
	alone, err := o.outboxTakesOnePod(r)
	if err != nil {
		return err
	}
	if alone {
		return o.update(r, nil, ofBacking.failed(waiting{reasonOutboxNotShared, fmt.Sprintf(
			"The outbox claim %s has the access mode ReadWriteOncePod, so only the session's recorder can use it. The session's tracks aren't affected", r.Spec.Outbox.ClaimName)}))
	}
	session, err := o.ensureSession(r, backingSession(r))
	if err != nil {
		return fmt.Errorf("creating the ConfigMap of the song: %w", err)
	}
	wanted := newBackingPod(r, o.images.recorder, session)
	if last := o.replaced[backingUID(r)]; last.tries > 0 {
		wanted.Annotations = map[string]string{}
		endedpods.SetTries(wanted.Annotations, annotationTries, last.tries)
	}
	// As with the session's pod, the status says that the pod can exist before
	// it does.
	before := r.Status.PlayAlong.Recorder
	if before == "" {
		if err := o.setBackingRecorder(r, recording.RecorderCreated); err != nil {
			return err
		}
	}
	created, err := o.pods.create(wanted)
	var refused *refusedCreate
	if errors.As(err, &refused) {
		return errors.Join(err, o.setBackingRecorder(r, before))
	}
	if err != nil {
		return fmt.Errorf("creating the song's pod: %w", err)
	}
	if !created {
		o.backOff(backingUID(r), conditionPlayAlongCaptured)
		return errors.Join(o.setBackingRecorder(r, before), o.update(r, nil, ofBacking.failed(*nameTaken("Pod", wanted.Name))))
	}
	delete(o.replaced, backingUID(r))
	delete(o.refusals, backingUID(r))
	return o.update(r, nil, backingPending(fmt.Sprintf("The pod %s is starting", wanted.Name)))
}

// outboxTakesOnePod reports whether the outbox claim admits one pod at a time.
// The song's pod would then wait for it, and could get it at the moment when
// the operator replaces the session's.
func (o *operator) outboxTakesOnePod(r *recording.Recording) (bool, error) {
	path := "/api/v1/namespaces/" + r.Metadata.Namespace + "/persistentvolumeclaims/" + r.Spec.Outbox.ClaimName
	claim, err := apiclient.Get[corev1.PersistentVolumeClaim](o.client, path)
	if errors.Is(err, apiclient.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("reading the outbox claim %s: %w", r.Spec.Outbox.ClaimName, err)
	}
	return slices.Contains(claim.Spec.AccessModes, corev1.ReadWriteOncePod), nil
}

func (o *operator) setBackingRecorder(r *recording.Recording, run recording.RecorderRun) error {
	return o.update(r, func(s *recording.Status) { s.PlayAlong.Recorder = run })
}

// replaceBacking deletes a pod that the kubelet ended, when its replacement is
// due (capture.go has the same for the session's).
func (o *operator) replaceBacking(r *recording.Recording, ended *pod) error {
	end := endOf(ended)
	why := fmt.Sprintf("The kubelet ended the pod %s (%s), and a new one replaces it", ended.Name, endedpods.Words(ended.Status.Reason, ended.Status.Message))
	if due := end.ReplaceAt(); time.Now().Before(due) {
		o.wakeAt(due)
		return o.update(r, nil, ofBacking.failed(waiting{reasonRecorderEnded, why}))
	}
	o.replaced[backingUID(r)] = replacement{tries: end.Tries + 1}
	if err := o.pods.remove(ended.ObjectMeta, metav1.DeletePropagationBackground); err != nil {
		return fmt.Errorf("deleting the song's pod that ended: %w", err)
	}
	return o.update(r, nil, ofBacking.failed(waiting{reasonRecorderEnded, why}))
}

// followBacking reports what the song's pod is doing.
func (o *operator) followBacking(r *recording.Recording, running *pod) error {
	if message := unscheduled(running); message != "" {
		return o.update(r, nil, ofBacking.failed(waiting{reasonUnschedulable, fmt.Sprintf("The scheduler can't place the pod %s: %s", running.Name, message)}))
	}
	status := recorderStatus(running)
	if ran(running) && r.Status.PlayAlong.Recorder != recording.RecorderStarted {
		if err := o.setBackingRecorder(r, recording.RecorderStarted); err != nil {
			return err
		}
	}
	if status.State.Running == nil || running.Status.PodIP == "" {
		o.readers.stop(backingUID(r))
		why := o.notRunning(running, status)
		if why.reason == reasonRecorderStarting {
			return o.update(r, nil, backingPending(why.message))
		}
		return o.update(r, nil, ofBacking.failed(*why))
	}
	heard := o.readers.read(backingUID(r), string(running.UID), recorderAddress(running), len(backingTracks(r.Status.Snapshot.PlayAlong)))
	return o.reportBacking(r, running, heard)
}

func (o *operator) reportBacking(r *recording.Recording, running *pod, heard reading) error {
	if heard.failure != nil {
		return o.update(r, nil, conditions.Condition{Type: conditionPlayAlongCaptured, Status: conditions.Unknown, Reason: reasonRecorderUnreachable,
			Message: fmt.Sprintf("The operator can't read the state of the song's recorder in the pod %s: %v. The recorder may still be recording", running.Name, heard.failure)})
	}
	state := heard.state
	if state == nil {
		// An operator that has just started has heard nothing yet, and the
		// condition of the one before it can still hold.
		if held, _ := conditions.Find(r.Status.Conditions, conditionPlayAlongCaptured); held.Status == conditions.True {
			return nil
		}
		return o.update(r, nil, backingPending(fmt.Sprintf("The recorder in the pod %s hasn't reported its state yet", running.Name)))
	}
	change := func(s *recording.Status) { s.PlayAlong.StartedAt = earliest(s.PlayAlong.StartedAt, state.StartedAt) }
	if !state.Capturing {
		message := state.Message
		if state.Reason == recorderSignalLost {
			message += fmt.Sprintf(". The splitter of the Recorder %s sends it", r.Spec.PlayAlong.Recorder)
		}
		return o.update(r, change, ofBacking.failed(waiting{state.Reason, message + ". The session's tracks aren't affected"}))
	}
	return o.update(r, change, conditions.Condition{Type: conditionPlayAlongCaptured, Status: conditions.True, Reason: reasonSavingSong,
		Message: fmt.Sprintf("The recorder in the pod %s saves the song in %s", running.Name, count(len(backingTracks(r.Status.Snapshot.PlayAlong)), "track"))})
}

// stopBacking deletes the song's pod of a session that has ended. Only the song's
// archive waits until the pod is gone.
func (o *operator) stopBacking(r *recording.Recording) error {
	if !hasBacking(r) {
		return nil
	}
	delete(o.replaced, backingUID(r))
	running, err := o.backingPod(r)
	if err != nil {
		return err
	}
	if held, _ := conditions.Find(r.Status.Conditions, conditionPlayAlongCaptured); held.Reason == reasonSavingSong {
		if err := o.update(r, nil, backingPending("The session has ended, and the archive gets the song after the session's own files")); err != nil {
			return err
		}
	}
	if running == nil {
		o.readers.stop(backingUID(r))
		return nil
	}
	if running.DeletionTimestamp == nil {
		if err := o.pods.remove(running.ObjectMeta, metav1.DeletePropagationBackground); err != nil {
			return fmt.Errorf("deleting the song's pod: %w", err)
		}
	}
	return nil
}

// backingPod returns the pod that records the song, or nil.
func (o *operator) backingPod(r *recording.Recording) (*pod, error) {
	running, err := o.pods.get(r.Metadata.Namespace, childName(r, backingSuffix))
	if err != nil {
		return nil, fmt.Errorf("reading the song's pod: %w", err)
	}
	if running != nil && !belongs(running.ObjectMeta, r) {
		return nil, nil
	}
	return running, nil
}
