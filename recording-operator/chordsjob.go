package main

// The chords of a session, which a Job names after the archive has the session. The first
// container of its pod runs this program with the argument name-chords (chordfile.go), and
// writes chords.yaml. The second one is the recorder's archive command, which writes
// session.yaml again and lists the file there.
//
// The audio never waits for any of this. The Job starts after Archived is True, and a fault
// changes ChordsSaved and status.chords and nothing else. Only one program writes session.yaml
// at a time, so a new marker stops the Job, and it starts again after the markers are written.

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

const (
	commandChords   = nameChordsCommand
	chordsContainer = "chords"

	// The finder needs one core for about 2 to 4 minutes for each hour of an input, and 40 MiB,
	// however long the session is. It asks for a small part of the core, so that the recorder of
	// the next session on the same machine comes first.
	nameChordsCPU         = "50m"
	nameChordsMemory      = "64Mi"
	nameChordsMemoryLimit = "192Mi"
)

// ofChords has no directory in the outbox, so only the parts of a fileSet that its Job needs
// are set.
var ofChords = fileSet{
	noun: "chords", condition: conditionChordsSaved, note: tracksUnharmed, key: ofSuffix("chords"),
	progress: func(s *recording.Status) *recording.Archive { return &s.Chords.Archive },
}

// chordInputsOf finds the tracks of each name in spec.chords.inputs.
func chordInputsOf(from *studio.Studio, wanted *recording.Chords, tracks []studio.WiredChannel) []recording.ChordInput {
	if wanted == nil {
		return nil
	}
	wiring, err := studio.Resolve(from.Spec)
	if err != nil {
		return nil // No session starts with such a Studio.
	}
	var inputs []recording.ChordInput
	for _, name := range wanted.Inputs {
		input := recording.ChordInput{Name: name}
		found, _ := inputNamed(from, wiring, name)
		for _, channel := range found.channels {
			if slices.Contains(tracks, channel) {
				input.Tracks = append(input.Tracks, channel.Name)
			}
		}
		inputs = append(inputs, input)
	}
	return inputs
}

// chordNames returns the inputs that have tracks, and the ones that don't.
func chordNames(inputs []recording.ChordInput) (with, without []string) {
	for _, each := range inputs {
		if len(each.Tracks) > 0 {
			with = append(with, each.Name)
		} else {
			without = append(without, each.Name)
		}
	}
	return with, without
}

func chordsSaved(status conditions.Status, reason, message string) conditions.Condition {
	return conditions.Condition{Type: conditionChordsSaved, Status: status, Reason: reason, Message: message}
}

func notRecorded(names []string) string {
	return fmt.Sprintf("spec.chords.inputs names %s, and the session has no track of it. Check that the Studio has a channel, group, instrument, or backing track with that name, and that spec.channels doesn't leave it out",
		strings.Join(names, " and "))
}

// chordsWanted returns the condition of a session that starts.
func chordsWanted(r *recording.Recording, taken *recording.Snapshot) []conditions.Condition {
	with, without := chordNames(taken.Chords)
	switch {
	case len(taken.Chords) == 0:
		return nil
	case len(without) == 0:
		return []conditions.Condition{chordsSaved(conditions.Unknown, reasonChordsPending, "The chords of "+strings.Join(with, " and ")+" are named after the archive has the session")}
	case len(with) == 0:
		return []conditions.Condition{ofChords.failed(waiting{reasonInputNotRecorded, notRecorded(without)})}
	}
	return []conditions.Condition{ofChords.failed(waiting{reasonInputNotRecorded, notRecorded(without) + ". The chords of " + strings.Join(with, " and ") + " are named after the archive has the session"})}
}

// noChords is what a session says that recorded nothing.
func noChords(r *recording.Recording) []conditions.Condition {
	if r.Status.Snapshot == nil || len(r.Status.Snapshot.Chords) == 0 {
		return nil
	}
	return []conditions.Condition{chordsSaved(conditions.False, reasonNothingRecorded, "Nothing was recorded, so there are no chords")}
}

// saveChords takes the chords of an archived session one step further, and returns true when
// there is nothing left to do. asked says that a person wants another try.
//
// A deleted Recording waits for a Job that works, because it's the last chance. It doesn't wait
// for one that failed or can't start.
func (o *operator) saveChords(r *recording.Recording, asked bool) (bool, error) {
	if r.Status.Snapshot == nil || r.Status.Archive.Directory == "" || r.Status.Chords.File != "" {
		return true, nil
	}
	with, _ := chordNames(r.Status.Snapshot.Chords)
	if len(with) == 0 {
		return true, nil
	}
	if asked {
		delete(o.refusals, ofChords.key(r))
		if err := o.update(r, func(s *recording.Status) { s.Chords.Failure = nil }); err != nil {
			return false, err
		}
	}
	result, err := o.runJob(r, ofChords, commandChords, archiveSession(r))
	if err != nil {
		return false, err
	}
	if result != nil {
		return true, o.recordChords(r, *result)
	}
	now, _ := conditions.Find(r.Status.Conditions, conditionChordsSaved)
	gaveUp := r.Status.Chords.Failure != nil || now.Status == conditions.False && now.Reason != reasonInputNotRecorded
	return deleting(r) && gaveUp, nil
}

func (o *operator) recordChords(r *recording.Recording, result outcome) error {
	var found chordReport
	// A report that is gone costs only the name of the model.
	_ = json.Unmarshal([]byte(result.finder), &found)
	with, without := chordNames(r.Status.Snapshot.Chords)
	file := r.Status.Archive.Directory + "/" + chordFileName
	message := fmt.Sprintf("%s has the chords of %s", file, strings.Join(with, " and "))
	if found.Model != "" {
		message += ", from the model " + found.Model
	}
	if found.ModelFailure != "" {
		message += fmt.Sprintf(". The Job can't use the model of %s, so it used its own: %s", r.Spec.Chords.Model.Image, found.ModelFailure)
	}
	if report := result.report; report != nil && !report.Shortened && !slices.Contains(report.Archived, chordFileName) {
		message += ". The recorder's image is older than the operator, so session.yaml doesn't list it"
	}
	next := chordsSaved(conditions.True, reasonChordsSaved, message)
	if len(without) > 0 {
		next = chordsSaved(conditions.False, reasonInputNotRecorded, notRecorded(without)+". "+message)
	}
	return o.update(r, func(s *recording.Status) {
		s.Chords.File, s.Chords.Model, s.Chords.Job, s.Chords.Failure = file, found.Model, string(result.job.UID), nil
	}, next)
}

// sessionOfTheArchive returns the ConfigMap that the last archive Job had, or nothing when it's
// gone. session.yaml comes from it, so with the same one it says the same again. A new one would
// have the Song as it is now, without the takes that somebody has deleted since then.
func (o *operator) sessionOfTheArchive(r *recording.Recording) (string, error) {
	held, err := o.jobs.get(r.Metadata.Namespace, ofSession.job(r, commandArchive))
	if err != nil {
		return "", fmt.Errorf("reading the Job of the archive: %w", err)
	}
	if held == nil || string(held.UID) != r.Status.Archive.Job || held.DeletionTimestamp != nil {
		return "", nil
	}
	name := sessionFileOf(held)
	there, err := o.sessionExists(r.Metadata.Namespace, name)
	if err != nil || !there {
		return "", err
	}
	return name, nil
}

// sessionExists asks for a create that the API server doesn't do, because the operator may create
// a ConfigMap and read none. The API server refuses it when the name is taken.
func (o *operator) sessionExists(namespace, name string) (bool, error) {
	body, err := json.Marshal(corev1.ConfigMap{
		TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "ConfigMap"}, ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name},
	})
	if err != nil {
		return false, err
	}
	err = createObject(o.client, configMapsPath(namespace)+"?dryRun=All", "ConfigMap "+name, body, nil)
	if errors.Is(err, apiclient.ErrConflict) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("looking for the ConfigMap %s: %w", name, err)
	}
	return false, nil
}

// noSessionFile is why no Job starts for a session of a Song without the file of the archive.
func noSessionFile(r *recording.Recording) waiting {
	return waiting{reasonSessionFileMissing, fmt.Sprintf("The Job %s or its ConfigMap is gone. It had the takes of the Song %s that session.yaml lists, and a new one could have fewer. Add or change a marker in spec.markers, and the operator writes session.yaml again with the takes that the Song has now, and then names the chords",
		ofSession.job(r, commandArchive), r.Spec.Song)}
}

// archiveUses is whether another Job, the archive's, still has the ConfigMap of a Job of the
// chords. The next Job of the chords needs it.
func (o *operator) archiveUses(j *job) bool {
	return slices.ContainsFunc(informer.CachedList[job](o.jobs.watch.View()), func(other job) bool {
		return other.Namespace == j.Namespace && other.Name != j.Name && other.DeletionTimestamp == nil && sessionFileOf(&other) == sessionFileOf(j)
	})
}

// stopChords deletes a Job that names chords, before another one writes session.yaml. It returns
// true when none runs.
func (o *operator) stopChords(r *recording.Recording) (bool, error) {
	held, err := o.jobs.get(r.Metadata.Namespace, ofChords.job(r, commandChords))
	if err != nil {
		return false, fmt.Errorf("reading the Job that names the chords: %w", err)
	}
	if held == nil || !belongs(held.ObjectMeta, r) {
		return true, nil
	}
	if ended, _ := held.ended(); ended && held.DeletionTimestamp == nil {
		return true, nil
	}
	return false, o.removeJob(held)
}

// podlessChords is why a Job that names chords has no pod long after its creation, or nil. The
// API server can refuse the pod after it took the Job, such as for a quota of pods, and only the
// Events of the Job say that. A deleted Recording must not wait for it.
func (o *operator) podlessChords(command string, running *job) *waiting {
	if command != commandChords || running.CreationTimestamp.IsZero() || len(o.podsOf(running)) > 0 {
		return nil
	}
	if due := running.CreationTimestamp.Add(startLimit); time.Now().Before(due) {
		o.wakeAt(due)
		return nil
	}
	return &waiting{reasonCreateRefused, fmt.Sprintf("The Job %s has no pod since its creation at %s. The events of the Job can say why", running.Name, running.CreationTimestamp.UTC().Format(time.RFC3339))}
}

// newChordsJob returns the archive Job with one more container before the recorder's, and without
// the outbox, which has nothing of the session any more.
func newChordsJob(r *recording.Recording, from images, session string) *job {
	object := newSessionJob(r, from.recorder, session, commandArchive)
	object.Name = ofChords.job(r, commandChords)
	wish := chordFileWish{directory: r.Status.Archive.Directory, uid: r.Metadata.UID}
	for _, each := range r.Status.Snapshot.Chords {
		if len(each.Tracks) > 0 {
			wish.inputs = append(wish.inputs, chordInput{each.Name, each.Tracks})
		}
	}
	pod := &object.Spec.Template.Spec
	// It gives its place on a full machine to a session.
	pod.PriorityClassName = soundPriority
	archiver := &pod.Containers[0]
	archiver.VolumeMounts = slices.DeleteFunc(archiver.VolumeMounts, func(m corev1.VolumeMount) bool { return m.MountPath == outboxPath })
	pod.Volumes = slices.DeleteFunc(pod.Volumes, func(v corev1.Volume) bool {
		return !slices.ContainsFunc(archiver.VolumeMounts, func(m corev1.VolumeMount) bool { return m.Name == v.Name })
	})
	finder := corev1.Container{
		Name: chordsContainer, Image: from.own, ImagePullPolicy: archiver.ImagePullPolicy, SecurityContext: archiver.SecurityContext,
		Resources: corev1.ResourceRequirements{
			Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse(nameChordsCPU), corev1.ResourceMemory: resource.MustParse(nameChordsMemory)},
			Limits:   corev1.ResourceList{corev1.ResourceMemory: resource.MustParse(nameChordsMemoryLimit)},
		},
	}
	for _, mount := range archiver.VolumeMounts {
		if mount.MountPath == archivePath {
			finder.VolumeMounts = append(finder.VolumeMounts, mount)
		}
	}
	if r.Spec.Chords != nil && r.Spec.Chords.Model.Image != "" {
		wish.model = modelPath
		finder.VolumeMounts = append(finder.VolumeMounts, corev1.VolumeMount{Name: modelVolume, MountPath: modelPath, ReadOnly: true})
		pod.Volumes = append(pod.Volumes, modelFiles(r.Spec.Chords.Model.Image))
	}
	finder.Args = wish.arguments()
	pod.InitContainers = []corev1.Container{finder}
	rules := &object.Spec.PodFailurePolicy.Rules
	*rules = append(*rules, onExit(chordsContainer, batchv1.PodFailurePolicyActionFailJob, exitRefused, exitPerson),
		onExit(chordsContainer, batchv1.PodFailurePolicyActionCount, exitRetry))
	return object
}

// chordsStatus returns the state of the container that names chords, and false for a pod
// without one.
func chordsStatus(p *pod) (corev1.ContainerStatus, bool) {
	for _, status := range p.Status.InitContainerStatuses {
		if status.Name == chordsContainer {
			return status, true
		}
	}
	return corev1.ContainerStatus{}, false
}

// slowStart returns the container of a Job's pod that has to start now, and false when none
// does. While the chords are being named, the other container waits for minutes, and that is no
// fault.
func slowStart(p *pod) (corev1.ContainerStatus, bool) {
	archiver := recorderStatus(p)
	finder, there := chordsStatus(p)
	switch hold := archiver.State.Waiting; {
	case !there:
		return archiver, true
	case finder.State.Running != nil:
		return finder, false
	case finder.State.Terminated != nil:
		return archiver, hold != nil && !startingReasons[hold.Reason]
	}
	return finder, true
}

// archiveRest moves everything of an archived session that isn't its tracks: what the second
// recorders saved, and the chords. One that fails doesn't hold up the other. It returns true
// when there is nothing left to do.
func (o *operator) archiveRest(r *recording.Recording) (bool, error) {
	// The first one that looks at the annotation removes it.
	_, asked := r.Metadata.Annotations[annotationRetryArchive]
	seconds, fault := o.archiveSeconds(r)
	chords, problem := o.saveChords(r, asked)
	return seconds && chords, errors.Join(fault, problem)
}
