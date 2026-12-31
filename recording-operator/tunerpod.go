package main

// What the operator does for a Recorder with a tuner, the program that finds the pitch of what
// people play. It is a command of the recorder's image, and tunerstate.go has the contract with
// it.
//
// The tuner reads the audio interface through the PipeWire of its machine. A pod reaches that
// PipeWire with a claim for one of its devices, and a Source belongs to the recorder of a session.
// So the tuner has the claim for the Sink of spec.tuner.playback, which it shares with the
// splitter, the player, and the conductor of the Recorder. It plays nothing there.
//
// No session and no screen waits for any of it.

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

const (
	// The request for the processor is what the detector takes with several
	// players on a slow machine. There is no limit, because a throttled tuner
	// would be late. The sound that it keeps is a few megabytes.
	tunerCPU         = "100m"
	tunerMemory      = "64Mi"
	tunerMemoryLimit = "128Mi"
)

// tunerNeeds is what a tuner needs: the sound that it hears, and the Sink whose claim lets it
// reach PipeWire.
type tunerNeeds struct {
	sound tunerWish
	sink  sinkWish
}

func tunerName(r *recording.Recorder) string {
	return shorten(r.Metadata.Name, maxChildName-len(componentTuner)-1) + "-" + componentTuner
}

// tunerKey is the key of the tuner in what the operator remembers about refused creates.
func tunerKey(r *recording.Recorder) string { return r.Metadata.UID + "-" + componentTuner }

func tunerMeta(r *recording.Recorder) metav1.ObjectMeta {
	meta := screenMeta(r)
	meta.Name = tunerName(r)
	meta.Labels = map[string]string{labelManagedBy: componentName, labelComponent: componentTuner, labelInstance: tunerName(r)}
	return meta
}

// newTunerDeployment returns the Deployment of the tuner. An update stops the old pod first, as
// for the other programs with this claim.
func newTunerDeployment(r *recording.Recorder, image string, sound tunerWish, claim string) *deployment {
	one, none := int32(1), int32(0)
	object := &deployment{}
	object.APIVersion, object.Kind, object.ObjectMeta = appsv1.SchemeGroupVersion.String(), "Deployment", tunerMeta(r)
	object.Spec = appsv1.DeploymentSpec{
		Replicas:             &one,
		RevisionHistoryLimit: &none,
		Strategy:             appsv1.DeploymentStrategy{Type: appsv1.RecreateDeploymentStrategyType},
		Selector:             &metav1.LabelSelector{MatchLabels: object.Labels},
		Template:             corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: object.Labels}, Spec: tunerPod(image, sound, claim)},
	}
	body, _ := json.Marshal(object.Spec)
	object.Annotations = map[string]string{annotationTemplate: digest(body)[:16]}
	return object
}

// tunerPod has no token, no privileges, and no files. The claim decides its machine. It waits
// there for a machine that doesn't answer, because no other one has the Sink.
func tunerPod(image string, sound tunerWish, claim string) corev1.PodSpec {
	yes, no, user, grace := true, false, int64(recorderUser), int64(soundGrace)
	resources := screenResources(tunerCPU, tunerMemory, tunerMemoryLimit)
	resources.Claims = []corev1.ResourceClaim{{Name: sinkRequest, Request: sinkRequest}}
	spec := corev1.PodSpec{
		AutomountServiceAccountToken: &no, EnableServiceLinks: &no, TerminationGracePeriodSeconds: &grace,
		PriorityClassName: soundPriority,
		SecurityContext: &corev1.PodSecurityContext{
			RunAsUser: &user, RunAsGroup: &user, RunAsNonRoot: &yes,
			SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
		},
		ResourceClaims: []corev1.PodResourceClaim{{Name: sinkRequest, ResourceClaimName: &claim}},
		Containers: []corev1.Container{{
			Name: componentTuner, Image: image, ImagePullPolicy: corev1.PullIfNotPresent, Args: tunerArguments(sound),
			Ports: []corev1.ContainerPort{{Name: "state", ContainerPort: statePort, Protocol: corev1.ProtocolTCP}},
			SecurityContext: &corev1.SecurityContext{
				AllowPrivilegeEscalation: &no, ReadOnlyRootFilesystem: &yes,
				Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
			},
			Resources: resources,
		}},
	}
	for _, taint := range []string{corev1.TaintNodeNotReady, corev1.TaintNodeUnreachable} {
		spec.Tolerations = append(spec.Tolerations, corev1.Toleration{Key: taint, Operator: corev1.TolerationOpExists, Effect: corev1.TaintEffectNoExecute})
	}
	return spec
}

// tunerWish finds what a tuner needs in the Studio. With a reason that is passing, the needs can
// be complete too: the Studio isn't ready while another interface of it is away.
func (c *cluster) tunerWish(r *recording.Recorder, tunes *recording.Tuner) (tunerNeeds, *missing) {
	from, _, unknown := c.selectTracks(r.Metadata.Namespace, r.Spec.Studio, r.Spec.Channels)
	if unknown != nil {
		return tunerNeeds{}, &missing{*unknown, true}
	}
	channels, wrong, err := tunedChannels(&from, r)
	if err != nil {
		why, ofNames := faultOf(err)
		return tunerNeeds{}, &missing{why, !ofNames}
	}
	sound, why := wishOn(&from, channels, newTunerWish("", channels), wrong)
	if sound.empty() {
		return tunerNeeds{}, why
	}
	out, lacks := tunerPlayback(&from, tunes)
	if lacks != nil {
		if lacks.reason == reasonPlaybackNotReady && why != nil && why.passing {
			lacks = why // A mixer that is off has no Sink either, and the Studio says more about it.
		}
		return tunerNeeds{}, lacks
	}
	sound.sourceNode = c.sources[sound.source].Status.NodeName
	if sound.sourceNode == "" {
		if why == nil || !why.passing {
			why = &missing{waiting{reasonSourceNotReady, fmt.Sprintf("The Source %s has no PipeWire node now, so the tuner can't hear it. Check that the audio interface is on", sound.source)}, true}
		}
		return tunerNeeds{}, why
	}
	if at, _ := from.Status.SourceFor(channels[0].Source); at.Node != out.Node {
		return tunerNeeds{}, &missing{waiting: waiting{reasonPlaybackOnAnotherNode, fmt.Sprintf(
			"The playback %s is on the node %q and the Source %s on the node %q, and the tuner hears only the PipeWire of its own node. Name an entry in spec.tuner.playback that is on %q",
			out.Name, out.Node, sound.source, at.Node, at.Node)}}
	}
	return tunerNeeds{sound, sinkWish{out.Class, out.Selector}}, why
}

// tunerPlayback finds the entry of the Studio's playback that the tuner reaches PipeWire with, the
// first one unless the Recorder names another.
func tunerPlayback(from *studio.Studio, tunes *recording.Tuner) (studio.PlaybackStatus, *missing) {
	name := tunes.Playback
	if name == "" {
		if len(from.Spec.Playback) == 0 {
			return studio.PlaybackStatus{}, &missing{waiting: waiting{reasonNoPlayback, fmt.Sprintf(
				"The Studio %s has no playback, and the tuner reaches the sound of an audio interface only with one. Add an entry for that interface to spec.playback of the Studio", from.Metadata.Name)}}
		}
		name = from.Spec.Playback[0].Name
	}
	out, _, lacks := playbackOf(from, name, "the tuner can't hear anything")
	return out, lacks
}

// tunedSources returns the names of the Sources that a Recorder's Studio has now, sorted.
func (c *cluster) tunedSources(r *recording.Recorder) []string {
	var names []string
	for _, each := range c.studios[r.Metadata.Namespace+"/"+r.Spec.Studio].Status.Sources {
		if each.Source != "" {
			names = append(names, each.Source)
		}
	}
	return sortedNames(names)
}

// settleTuner takes the tuner of a Recorder one step further, and returns the claims that it
// needs.
//
// While the mixer is off, a tuner that exists keeps its arguments and its claim. Its pod ends
// then, and the next one waits for the mixer. While only another interface is off, the claim is
// the one for the Sink of now, as for the other programs that share it.
func (o *operator) settleTuner(r *recording.Recorder, c *cluster) ([]string, error) {
	tunes := r.Spec.Tunes()
	if tunes == nil {
		if err := o.removeTuner(r); err != nil {
			return nil, err
		}
		return nil, o.updateRecorder(r, func(s *recording.RecorderStatus) {
			s.TunerAddress = ""
			dropCondition(s, conditionTunerReady)
		})
	}
	needs, why := c.tunerWish(r, tunes)
	// A name that is wrong is no reason to leave the others out.
	certain := why == nil || !why.passing && !needs.sound.empty()
	used := o.claimsUsedBy(r, tunerName(r))
	keeps := !certain && why.passing && len(used) > 0
	if needs.sound.empty() && !keeps {
		if err := o.removeTuner(r); err != nil {
			return nil, err
		}
		return nil, o.reportTuner(r, c, "", "", &why.waiting)
	}
	needed, hears := used, ""
	if !needs.sound.empty() {
		needed = []string{newSinkClaim(r, needs.sink).Name}
	}
	step := func() (*waiting, error) {
		if !needs.sound.empty() {
			if taken, err := ensureOwned(o.claims, r, newSinkClaim(r, needs.sink)); taken != nil || err != nil {
				return taken, err
			}
		}
		sound, taken, err := o.updateTuner(r, needed[0])
		hears = sound.source
		return taken, err
	}
	if !keeps {
		hears = needs.sound.source
		step = func() (*waiting, error) { return o.ensureTuner(r, needs) }
	}
	refused, err := o.whileNotRefused(tunerKey(r), conditionTunerReady, step)
	if err != nil {
		return nil, err
	}
	if refused != nil {
		needed = append(needed, used...)
	} else {
		delete(o.refusals, tunerKey(r))
	}
	address, unready, err := o.tunerState(r)
	if err != nil {
		return nil, err
	}
	unready = cmp.Or(refused, unready)
	if why != nil && (!why.passing || address == "") {
		unready = &why.waiting
	}
	return needed, o.reportTuner(r, c, address, hears, unready)
}

// ensureTuner creates the claim, unless another program of the Recorder has it already, and the
// Deployment. Until 2026.12.31-005, the tuner had an account for audio-api, which goes after it.
func (o *operator) ensureTuner(r *recording.Recorder, needs tunerNeeds) (*waiting, error) {
	claim := newSinkClaim(r, needs.sink)
	if taken, err := ensureOwned(o.claims, r, claim); taken != nil || err != nil {
		return taken, err
	}
	if taken, err := o.ensureDeployment(r, newTunerDeployment(r, o.images.recorder, needs.sound, claim.Name)); taken != nil || err != nil {
		return taken, err
	}
	return nil, o.removeTunerAccount(r)
}

// updateTuner gives a tuner everything of this release, such as its image, and keeps what it
// hears. Otherwise the first note of an evening would wait for a second pod. It changes nothing
// about arguments that this release doesn't know.
func (o *operator) updateTuner(r *recording.Recorder, claim string) (tunerWish, *waiting, error) {
	held, err := o.deployments.get(r.Metadata.Namespace, tunerName(r))
	if err != nil {
		return tunerWish{}, nil, fmt.Errorf("reading the Deployment %s: %w", tunerName(r), err)
	}
	if held == nil || len(held.Spec.Template.Spec.Containers) == 0 {
		return tunerWish{}, nil, nil
	}
	sound, err := readTunerArguments(held.Spec.Template.Spec.Containers[0].Args)
	if err != nil {
		return tunerWish{}, nil, nil
	}
	taken, err := o.ensureDeployment(r, newTunerDeployment(r, o.images.recorder, sound, claim))
	return sound, taken, err
}

func (o *operator) removeTunerAccount(r *recording.Recorder) error {
	if err := removeOwned(o.serviceAccounts, r, tunerName(r)); err != nil {
		return fmt.Errorf("removing the ServiceAccount of the tuner: %w", err)
	}
	return nil
}

func (o *operator) removeTuner(r *recording.Recorder) error {
	if err := removeOwned(o.deployments, r, tunerName(r)); err != nil {
		return errors.Join(fmt.Errorf("removing the tuner: %w", err), o.removeTunerAccount(r))
	}
	return o.removeTunerAccount(r)
}

// tunerState returns the address of the tuner while it runs, and why it doesn't. The operator
// doesn't read what the tuner says, because the tuner listens only while somebody does.
func (o *operator) tunerState(r *recording.Recorder) (string, *waiting, error) {
	p, why, err := o.programPod(r, componentTuner, tunerName(r), componentTuner, reasonTunerStarting)
	if why == nil && err == nil {
		why = nodeGone(p, reasonTunerUnreachable)
	}
	if why != nil || err != nil {
		return "", why, err
	}
	return recorderAddress(p), nil, nil
}

// reportTuner writes the address and TunerReady. source is what the tuner hears.
func (o *operator) reportTuner(r *recording.Recorder, c *cluster, address, source string, why *waiting) error {
	next := conditions.Condition{Type: conditionTunerReady, Status: conditions.True, Reason: reasonTunerReady, Message: "The tuner has access to the sound of " + source}
	if why = cmp.Or(c.noSource(r, "tuner", c.tunedSources(r)), why); why != nil {
		next.Status, next.Reason, next.Message = conditions.False, why.reason, why.message
	}
	return o.updateRecorder(r, func(s *recording.RecorderStatus) { s.TunerAddress = address }, next)
}
