package main

// The Jobs that end a session. One moves its files from the outbox to the
// archive, and runs again after the markers change. The other deletes the
// files of a session that a person doesn't want.
//
// The operator runs one Job at a time for each set of files (backingfiles.go), and
// starts the next one only when the last one and its pods are gone. The recorder's lock on
// the session's directory would also keep two apart, but a file lock on a
// network volume depends on the server.

import (
	"fmt"
	"slices"
	"strings"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/recording-operator/recording"
)

// The commands of the recorder that a Job runs. Both have the same flags,
// exit statuses, and report. discard deletes the session's directory from
// the outbox, and succeeds when it is already gone. It mounts no archive.
const (
	commandArchive = "archive"
	commandDiscard = "discard"
)

// annotationMarkers has the hash of the markers that a Job writes.
const annotationMarkers = recording.APIGroup + "/markers"

// The wait before the next Job after a failure starts at firstRetry and
// doubles up to maxRetry.
const (
	firstRetry = time.Minute
	maxRetry   = time.Hour
)

// quickRetries is how often the Job controller itself starts another pod
// after exit status 1. It waits 10 and then 20 seconds, which is enough
// for a network volume that stalls for a moment.
const quickRetries = 2

// newSessionJob returns the Job that runs a command on a session.
func newSessionJob(r *recording.Recording, image, session, command string) *job {
	object := &job{}
	object.APIVersion, object.Kind = "batch/v1", "Job"
	object.ObjectMeta = childMeta(r, command, componentArchive)
	object.Annotations = map[string]string{annotationMarkers: markersHash(r.Spec.Markers)}
	pods := sessionPod(r, image, session, command)
	pods.RestartPolicy = corev1.RestartPolicyNever
	container := &pods.Containers[0]
	container.Resources = corev1.ResourceRequirements{
		Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("10m"), corev1.ResourceMemory: resource.MustParse("64Mi")},
		Limits:   corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("256Mi")},
	}
	if command == commandArchive {
		container.VolumeMounts = append(container.VolumeMounts, corev1.VolumeMount{Name: archiveVolume, MountPath: archivePath})
		if r.Spec.Archive == r.Spec.Outbox {
			// Two volumes of one claim can keep a pod from starting, because
			// the kubelet can wait for the second one forever. So both paths
			// mount the same volume. The recorder keeps apart what is in
			// it: a directory for each uid, and one for each Studio.
			container.VolumeMounts[len(container.VolumeMounts)-1].Name = outboxVolume
		} else {
			pods.Volumes = append(pods.Volumes, corev1.Volume{Name: archiveVolume, VolumeSource: corev1.VolumeSource{
				PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: r.Spec.Archive.ClaimName},
			}})
		}
	}
	retries := int32(quickRetries)
	object.Spec = batchv1.JobSpec{
		BackoffLimit: &retries,
		// A disrupted pod didn't fail, so it doesn't count against the
		// limit. The other rules follow the exit statuses in
		// recorder/README.md. There is no deadline, because a long session
		// can take hours to copy to a slow share.
		PodFailurePolicy: &batchv1.PodFailurePolicy{Rules: []batchv1.PodFailurePolicyRule{
			{
				Action:          batchv1.PodFailurePolicyActionIgnore,
				OnPodConditions: []batchv1.PodFailurePolicyOnPodConditionsPattern{{Type: corev1.DisruptionTarget, Status: corev1.ConditionTrue}},
			},
			onExit(recorderContainer, batchv1.PodFailurePolicyActionFailJob, exitRefused, exitPerson),
			onExit(recorderContainer, batchv1.PodFailurePolicyActionCount, exitRetry),
		}},
		Template: corev1.PodTemplateSpec{
			ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{labelManagedBy: componentName, labelComponent: componentArchive}},
			Spec:       pods,
		},
	}
	return object
}

func onExit(container string, action batchv1.PodFailurePolicyAction, statuses ...int32) batchv1.PodFailurePolicyRule {
	return batchv1.PodFailurePolicyRule{Action: action, OnExitCodes: &batchv1.PodFailurePolicyOnExitCodesRequirement{
		ContainerName: &container, Operator: batchv1.PodFailurePolicyOnExitCodesOpIn, Values: statuses,
	}}
}

// sessionFileOf returns the name of the ConfigMap that a Job mounts.
func sessionFileOf(j *job) string {
	for _, volume := range j.Spec.Template.Spec.Volumes {
		if volume.Name == sessionVolume && volume.ConfigMap != nil {
			return volume.ConfigMap.Name
		}
	}
	return ""
}

// removeJob deletes a Job and the ConfigMap that it used. The foreground
// deletion keeps the Job until its pods are gone, so a Job that no longer
// exists has no pod that still writes.
func (o *operator) removeJob(j *job) error {
	if j.DeletionTimestamp != nil {
		return nil
	}
	if err := o.jobs.remove(j.ObjectMeta, metav1.DeletePropagationForeground); err != nil {
		return fmt.Errorf("deleting the Job %s: %w", j.Name, err)
	}
	if o.archiveUses(j) {
		return nil
	}
	if err := o.removeSession(j.Namespace, sessionFileOf(j)); err != nil {
		return fmt.Errorf("deleting the ConfigMap of the Job %s: %w", j.Name, err)
	}
	return nil
}

// runJob takes a command one step further: it reports a Job that runs,
// records the failure of one that ended, waits until the next one is due,
// and starts it. It returns the outcome of a Job that succeeded, and nil
// in every other case. The caller calls it only while the command is still
// needed.
func (o *operator) runJob(r *recording.Recording, of fileSet, command string, file sessionFile) (*outcome, error) {
	held, err := o.jobs.get(r.Metadata.Namespace, of.job(r, command))
	if err != nil {
		return nil, fmt.Errorf("reading the Job: %w", err)
	}
	if held != nil && !belongs(held.ObjectMeta, r) {
		return nil, o.update(r, nil, of.failed(*nameTaken("Job", held.Name)))
	}
	if held != nil && held.DeletionTimestamp != nil {
		return nil, nil
	}
	if held != nil && of.progress(&r.Status).Job != string(held.UID) {
		if ended, _ := held.ended(); !ended {
			return nil, o.reportRunning(r, of, command, held)
		}
		result, err := o.outcomeOf(held)
		if err != nil {
			return nil, err
		}
		if command == commandArchive {
			result = verified(r, of, held, result)
		}
		if result.failure == nil {
			result.job = held
			return &result, nil
		}
		if of.condition == conditionArchived && len(file.Tempo) > 0 && refusesTempo(result.failure) {
			result.person, result.again = false, true
			result.failure.message += ". The recorder's image is older than the operator, so the next Job leaves the tempo out"
		}
		if err := o.recordFailure(r, of, command, held, result); err != nil {
			return nil, err
		}
	}
	if err := o.retryWhenAsked(r, of); err != nil {
		return nil, err
	}
	if failure := failureOf(r, of, command); failure != nil {
		if failure.RetryAt == nil || time.Now().Before(*failure.RetryAt) {
			if failure.RetryAt != nil {
				o.wakeAt(*failure.RetryAt)
			}
			if held == nil && deleting(r) {
				// The deletion of a namespace deletes the failed Job too, and
				// nothing else tells the operator about it.
				return nil, o.probeNamespace(r.Metadata.Namespace)
			}
			return nil, nil
		}
	}
	if held != nil {
		// The watch reports when the Job is gone, and the next pass starts
		// the new one.
		return nil, o.removeJob(held)
	}
	if o.refusedLately(of.key(r), of.condition) {
		return nil, nil
	}
	return nil, o.reportRefusalOf(r, of, o.startJob(r, of, command, file))
}

func (o *operator) startJob(r *recording.Recording, of fileSet, command string, file sessionFile) error {
	session, err := "", error(nil)
	if command == commandChords {
		session, err = o.sessionOfTheArchive(r)
	}
	if err != nil {
		return err
	}
	if session == "" {
		if command == commandChords && r.Spec.Song != "" {
			return o.update(r, nil, ofChords.failed(noSessionFile(r)))
		}
		if session, err = o.ensureSession(r, file); err != nil {
			return fmt.Errorf("creating the ConfigMap of the session: %w", err)
		}
	}
	wanted := newSessionJob(r, o.images.recorder, session, command)
	if command == commandChords {
		wanted = newChordsJob(r, o.images, session)
	}
	wanted.Name = of.job(r, command)
	wanted.Spec.Template.Spec.Affinity = o.besidePlayer(wanted)
	created, err := o.jobs.create(wanted)
	if err != nil {
		return fmt.Errorf("creating the Job %s: %w", wanted.Name, err)
	}
	if !created {
		return o.update(r, nil, of.failed(*nameTaken("Job", wanted.Name)))
	}
	delete(o.refusals, of.key(r))
	return o.reportRunning(r, of, command, wanted)
}

// failureOf returns the last failure of a command, or nil when its last
// Job didn't fail. A discard starts at once after a failed archive.
func failureOf(r *recording.Recording, of fileSet, command string) *recording.Failure {
	if failure := of.progress(&r.Status).Failure; failure != nil && failure.Command == command {
		return failure
	}
	return nil
}

// recordFailure writes a failed Job to the status, with the time of the
// next one.
//
// The next Job starts on a timer because no event says that a file server
// answers again or that a volume has space. The session has ended, so no
// later change of the Recording would start one either. A discard has no
// failure that a person has to fix in the archive, so it always tries
// again.
func (o *operator) recordFailure(r *recording.Recording, of fileSet, command string, held *job, result outcome) error {
	attempts := 1
	if earlier := failureOf(r, of, command); earlier != nil {
		attempts = earlier.Attempts + 1
	}
	next := &recording.Failure{Command: command, Reason: result.failure.reason, Message: result.failure.message, Attempts: attempts}
	if !result.person || command == commandDiscard {
		wait := retryDelay(attempts)
		if result.again {
			wait = 0
		}
		due := time.Now().Add(wait).UTC().Truncate(time.Second)
		next.RetryAt = &due
	}
	wanted := []conditions.Condition{of.failed(failed(next))}
	if result.missing > 0 {
		wanted = append(wanted, lasting(r, earlierAudioMissing(r, result.missing)))
	}
	return o.update(r, func(s *recording.Status) {
		progress := of.progress(s)
		progress.Failure, progress.Job = next, string(held.UID)
	}, wanted...)
}

// refusesTempo reports whether a recorder from before the field tempo of the session
// file refused the file for it.
func refusesTempo(failure *waiting) bool {
	return failure.reason == reasonSessionRefused && strings.Contains(failure.message, "unknown field `tempo`")
}

// leavesOutTempo reports whether the last Job of the session's archive failed for that.
func leavesOutTempo(r *recording.Recording) bool {
	failure := failureOf(r, ofSession, commandArchive)
	return failure != nil && refusesTempo(&waiting{failure.Reason, failure.Message})
}

func retryDelay(attempts int) time.Duration {
	delay := firstRetry
	for range attempts - 1 {
		if delay *= 2; delay >= maxRetry {
			return maxRetry
		}
	}
	return delay
}

// failed returns the reason and the message for a failure, with what
// happens next.
func failed(f *recording.Failure) waiting {
	if f.RetryAt == nil {
		return waiting{f.Reason, fmt.Sprintf("%s. Fix this, and then set the annotation %s to start another Job", f.Message, annotationRetryArchive)}
	}
	return waiting{f.Reason, fmt.Sprintf("%s. The next Job starts at %s", f.Message, f.RetryAt.UTC().Format(time.RFC3339))}
}

// reportRunning reports a Job that hasn't ended. After a failure, the
// condition keeps the failure's reason until a Job succeeds, so each retry
// doesn't post two more Events.
func (o *operator) reportRunning(r *recording.Recording, of fileSet, command string, running *job) error {
	progress := of.progress(&r.Status)
	why := waiting{reasonCopying, fmt.Sprintf("The Job %s is moving the %s to %s in the claim %s", running.Name, of.noun, progress.Directory, r.Spec.Archive.ClaimName)}
	if progress.Markers != "" {
		why = waiting{reasonMarkersChanged, fmt.Sprintf("Every track is in %s, and the Job %s is writing the current markers to session.yaml", progress.Directory, running.Name)}
	}
	if command == commandDiscard {
		why = waiting{reasonDiscarding, fmt.Sprintf("The Job %s is deleting the %s from the claim %s", running.Name, of.noun, r.Spec.Outbox.ClaimName)}
	}
	stuck, err := o.stuckPodOf(r, running)
	if err != nil {
		return err
	}
	if stuck != nil {
		why = *stuck
	} else if failure := failureOf(r, of, command); failure != nil {
		why = waiting{failure.Reason, fmt.Sprintf("%s. The Job %s is trying again", failure.Message, running.Name)}
	} else if late := o.podlessChords(command, running); late != nil {
		why = *late
	} else if command == commandChords {
		with, _ := chordNames(r.Status.Snapshot.Chords)
		return o.update(r, nil, chordsSaved(conditions.Unknown, reasonNamingChords, fmt.Sprintf("The archive has the session, and the Job %s is naming the chords of %s", running.Name, strings.Join(with, " and "))))
	}
	return o.update(r, nil, of.failed(why))
}

// podsOf returns the pods of a Job that haven't been deleted.
func (o *operator) podsOf(j *job) []pod {
	return slices.DeleteFunc(informer.CachedList[pod](o.pods.watch.View()), func(p pod) bool {
		return p.Namespace != j.Namespace || p.Labels[batchv1.JobNameLabel] != j.Name || p.DeletionTimestamp != nil
	})
}

// stuckPodOf returns why a pod of a Job can't start, or nil.
func (o *operator) stuckPodOf(r *recording.Recording, j *job) (*waiting, error) {
	for _, each := range o.podsOf(j) {
		if message := unscheduled(&each); message != "" {
			// The Job of the chords doesn't mount the outbox.
			if j.Name != ofChords.job(r, commandChords) {
				if missing, err := o.outboxMissing(r); err != nil {
					return nil, err
				} else if missing {
					return lostOutbox(r), nil
				}
			}
			return &waiting{reasonUnschedulable, fmt.Sprintf("The scheduler can't place a pod of the Job %s: %s", j.Name, message)}, nil
		}
		if each.Status.Phase == corev1.PodPending {
			if status, due := slowStart(&each); due {
				if stuck := o.cantStart(&each, status); stuck != nil {
					return stuck, nil
				}
			}
		}
	}
	return nil, nil
}
