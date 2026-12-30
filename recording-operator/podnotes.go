package main

// The recorder of the notes that the Sequencers play in a session. It claims their
// ports, and shares the conductor's ResourceClaim for the Sink, because it needs the
// clock of the mixer and nothing else from it: it has no tracks.
//
// The session's own recorder never claims such a port. A machine without a free
// virtual cable would hold up its start, and then cost the notes of the keyboard.

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	resourceapi "k8s.io/api/resource/v1"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

const (
	podsSuffix = "pods"

	// sequencerPort is the name of a Sequencer's one port in the session file.
	sequencerPort = "notes"
)

var ofPodNotes = fileSet{
	noun: "notes of the sequencers", prefix: podsSuffix + "-", condition: conditionPodsCaptured, hasAudio: podNotesBegan, hasDirectory: podNotesBegan,
	progress: func(s *recording.Status) *recording.Archive { return &s.Pods.Archive },
	// The report has a list of its own for the MIDI files.
	files: func(*recording.Recording) []string { return archivedFiles(nil) },
	key:   ofSuffix(podsSuffix),
}

func podNotesBegan(r *recording.Recording) bool { return r.Status.Pods.StartedAt != nil }

type podNotes struct{}

func (podNotes) words() secondWords {
	return secondWords{suffix: podsSuffix, what: "the notes of the sequencers", pending: reasonSequencersPending, saving: reasonSavingSequencers, sinkGone: reasonConductorNotReady}
}

func (podNotes) set() fileSet { return ofPodNotes }

func (podNotes) saves(r *recording.Recording) bool { return len(r.Status.Pods.Sequencers) > 0 }

func (podNotes) run(s *recording.Status) *recording.SecondRecorder { return &s.Pods.SecondRecorder }

// look chooses the Sequencers, once: when the session has audio, the conductor runs,
// and at least one of them has a port. A pod can't get another claim later.
func (p podNotes) look(o *operator, r *recording.Recording, c *cluster) error {
	if p.saves(r) || r.Spec.Clock == nil || r.Status.StartedAt == nil {
		return nil
	}
	from := c.recorders[r.Metadata.Namespace+"/"+r.Spec.Clock.Recorder]
	if from == nil || from.Spec.SendsClock() == nil {
		return nil
	}
	clock := from.Spec.SendsClock()
	names := o.sequencersOf(r.Metadata.Namespace, clock.Name)
	wish, why := o.conductorWish(from, c, clock)
	if len(names) == 0 || why != nil {
		return nil
	}
	// A claim can have no more requests.
	names = names[:min(len(names), resourceapi.DeviceRequestsMaxSize)]
	sink := newSinkClaim(from, wish.sinkWish).Name
	if held, err := o.claims.get(r.Metadata.Namespace, sink); err != nil || held == nil || held.DeletionTimestamp != nil {
		return err
	}
	return o.update(r, func(s *recording.Status) { s.Pods.Sequencers, s.Pods.ResourceClaimName = names, sink },
		secondPending(p, "The recording of the notes starts now"))
}

// sequencersOf returns the names of the Sequencers in a namespace that follow a
// clock and have a port. The recorder refuses a name that isn't a DNS label.
func (o *operator) sequencersOf(namespace, clock string) []string {
	var names []string
	for _, each := range followersOf(clock, namespace, informer.CachedList[sequencer](o.watched.sequencers.View())) {
		if each.Status.Port != "" && dnsLabel.MatchString(each.Metadata.Name) {
			names = append(names, each.Metadata.Name)
		}
	}
	return names
}

func (podNotes) sinkClaim(r *recording.Recording) (string, string) {
	return r.Status.Pods.ResourceClaimName, "the conductor of the Recorder " + r.Spec.Clock.Recorder
}

// podPorts returns the port of each Sequencer with its request in the claim.
func podPorts(r *recording.Recording) []recording.Port {
	names := requestNames{}
	var ports []recording.Port
	for _, name := range r.Status.Pods.Sequencers {
		ports = append(ports, recording.Port{
			Name: name, Role: string(studio.RolePlayedFrom), Request: names.next(name),
			Class: midiProgramClass, Selector: sequencerSelector(r.Metadata.Namespace, name),
		})
	}
	return ports
}

// sequencerSelector selects the port with what a Sequencer plays.
func sequencerSelector(namespace, name string) string {
	return fmt.Sprintf(`device.attributes["midi.liken.sh"].?sequencer.orValue("") == %s && device.attributes["midi.liken.sh"].?sequencerNamespace.orValue("") == %s && device.attributes["midi.liken.sh"].?direction.orValue("") == "Source"`,
		strconv.Quote(name), strconv.Quote(namespace))
}

// newPodsClaim requests the ports. The session's end deletes it with the claim for
// the keyboards (removeMIDIClaims).
func newPodsClaim(r *recording.Recording) *resourceClaim {
	claim := &resourceClaim{}
	claim.APIVersion, claim.Kind = "resource.k8s.io/v1", "ResourceClaim"
	claim.ObjectMeta = childMeta(r, podsSuffix+"-"+midiSuffix, componentRecorder)
	for _, port := range podPorts(r) {
		claim.Spec.Devices.Requests = append(claim.Spec.Devices.Requests, portRequest(port.Request, port.Class, port.Selector))
	}
	return claim
}

func (podNotes) ready(o *operator, r *recording.Recording) (*waiting, error) {
	wanted := newPodsClaim(r)
	held, err := o.claims.get(wanted.Namespace, wanted.Name)
	if err == nil && held == nil {
		var created bool
		if created, err = o.claims.create(wanted); err == nil && !created {
			return nameTaken("ResourceClaim", wanted.Name), nil
		}
	}
	var refused *refusedCreate
	switch {
	case errors.As(err, &refused):
		return nil, err
	case err != nil:
		return nil, fmt.Errorf("the claim for the ports of the sequencers: %w", err)
	case held != nil && !belongs(held.ObjectMeta, r):
		return nameTaken("ResourceClaim", held.Name), nil
	}
	return nil, nil
}

func (podNotes) complete(r *recording.Recording, object *pod) {
	// Without a class, it would take the place of the conductor on a full node, and
	// the drums would stop.
	object.Spec.PriorityClassName = conductorPriority
	claim := newPodsClaim(r)
	object.Spec.ResourceClaims = append(object.Spec.ResourceClaims, corev1.PodResourceClaim{Name: midiVolume, ResourceClaimName: &claim.Name})
	resources := &object.Spec.Containers[0].Resources
	for _, request := range claim.Spec.Devices.Requests {
		resources.Claims = append(resources.Claims, corev1.ResourceClaim{Name: midiVolume, Request: request.Name})
	}
}

func (podNotes) session(r *recording.Recording) sessionFile {
	held := r.Status.Snapshot
	file := sessionFile{
		UID: ofPodNotes.key(r), Name: r.Metadata.Name, Studio: r.Spec.Studio, Directory: recorderSession(r, nil).Directory + "/" + podsSuffix,
		Tracks: []sessionTrack{}, Groups: []recording.Group{}, Markers: []recording.Marker{},
		Wiring: sessionWiring{Source: held.Source, Mixer: held.Mixer, Channels: []recording.Channel{}}, AlignTo: r.Metadata.UID,
	}
	for _, port := range podPorts(r) {
		file.Instruments = append(file.Instruments, sessionInstrument{
			Name: port.Name, Returns: []string{}, Parts: []recording.Part{},
			Ports: []sessionPort{{Name: sequencerPort, Role: sessionRoles[port.Role], Device: deviceVariable(port.Request)}},
		})
	}
	return file
}

func (p podNotes) archiveSession(r *recording.Recording) sessionFile {
	file := p.session(r)
	file.Directory = r.Status.Pods.Archive.Directory
	return file
}

func (podNotes) tracks(*recording.Recording) int { return 0 }

func (podNotes) signalLost(*recording.Recording) string {
	return "The recorder needs the playback of the mixer for its clock"
}

func podsCaptured(status conditions.Status, reason, message string) conditions.Condition {
	return conditions.Condition{Type: conditionPodsCaptured, Status: status, Reason: reason, Message: message}
}

func (podNotes) judge(r *recording.Recording, running *pod, state *recorderState) conditions.Condition {
	lost := ""
	for _, name := range r.Status.Pods.Sequencers {
		held, told := state.Notes[name]
		if told && !held.Capturing && held.Reason != "" && held.Reason != recorderStarting {
			return podsCaptured(conditions.False, held.Reason, fmt.Sprintf("The recorder in the pod %s doesn't save the notes of the Sequencer %s: %s. %s", running.Name, name, held.Message, tracksUnharmed))
		}
		if held.Lost > 0 && lost == "" {
			lost = name
		}
	}
	names := strings.Join(r.Status.Pods.Sequencers, ", ")
	if lost != "" {
		return podsCaptured(conditions.False, reasonNotesLost, fmt.Sprintf("The recorder in the pod %s saves the notes of %s, and some messages of %s were lost", running.Name, names, lost))
	}
	return podsCaptured(conditions.True, reasonSavingSequencers, fmt.Sprintf("The recorder in the pod %s saves the notes of %s", running.Name, names))
}

func (podNotes) archived(r *recording.Recording, report *archiveReport) conditions.Condition {
	files, fault := notesFiles(report.Notes)
	if fault != nil {
		return podsCaptured(conditions.False, fault.reason, fault.message)
	}
	message := fmt.Sprintf("%s are in %s in the claim %s", strings.Join(files, ", "), r.Status.Pods.Archive.Directory, r.Spec.Archive.ClaimName)
	if report.Gaps > 0 {
		message += fmt.Sprintf(". Nothing listened to the sequencers for %s, and the first part of that is from before their recorder started", length(report.GapFrames, report.SampleRate, time.Millisecond))
	}
	return podsCaptured(conditions.True, reasonFilesVerified, message)
}
