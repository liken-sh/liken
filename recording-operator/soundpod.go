package main

// The pods that hear the audio interface, which are the tuner and the chord finder. Each is a
// Deployment of a command of the recorder's image, which serves GET /state for the screen.
//
// Such a program reads the interface through the PipeWire of its machine. A pod reaches that
// PipeWire with a claim for one of its devices, and a Source belongs to the recorder of a session.
// So the pod has the claim for the Sink of a playback, which it shares with the other programs of
// the Recorder that have the same Sink: the splitter, the player, and the conductor. It plays
// nothing there.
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
	// soundPriority is the PriorityClass in deploy/priority.yaml, whose value is below the 0 of
	// a recorder's pod and of the splitter's.
	soundPriority = "recorder-tuner"

	soundGrace = 5
)

// soundPod is a kind of such a pod.
type soundPod struct {
	// component is the label, the end of the name, the name of the container, and the first
	// argument of the program. program is what a message calls it, and field is its field in a
	// Recorder.
	component, program, field string

	condition                    string
	ready, starting, unreachable string

	resources func() corev1.ResourceRequirements

	// wanted says whether a Recorder has one, playback is the name of the playback in it, and
	// sound finds what the program hears.
	wanted   func(recording.RecorderSpec) bool
	playback func(recording.RecorderSpec) string
	sound    func(*cluster, *recording.Recorder) (tunerWish, *missing)

	// arguments are the ones of the program for a sound, and read reads them.
	arguments func(tunerWish) []string
	read      func([]string) (tunerWish, error)

	// files finds what the program reads beside the sound, and mount gives it to the pod. Both
	// are nil for a program that reads nothing else.
	files func(*operator, *recording.Recorder, *cluster, *tunerWish) error
	mount func(*corev1.PodSpec, *recording.Recorder, tunerWish)

	// idle is what the condition says when nothing is wrong and there is nothing to hear, and
	// says is what it adds about a program with this address. Both are nil for a program without
	// such words.
	idle func(*recording.Recorder) string
	says func(o *operator, r *recording.Recorder, address string) string

	// address is its field in the status.
	address func(*recording.RecorderStatus) *string
}

// soundPods has every kind, in the order in which a pass settles them.
var soundPods = []*soundPod{&tunerPod, &chordsPod}

// soundNeeds is what such a program needs: the sound that it hears, and the Sink whose claim lets
// it reach PipeWire.
type soundNeeds struct {
	sound tunerWish
	sink  sinkWish
}

func (s *soundPod) name(r *recording.Recorder) string { return soundPodName(r, s.component) }

func soundPodName(r *recording.Recorder, component string) string {
	return shorten(r.Metadata.Name, maxChildName-len(component)-1) + "-" + component
}

// key is the one in what the operator remembers about refused creates. The other pods of the
// Recorder have another one.
func (s *soundPod) key(r *recording.Recorder) string { return r.Metadata.UID + "-" + s.component }

func (s *soundPod) meta(r *recording.Recorder) metav1.ObjectMeta {
	meta := screenMeta(r)
	meta.Name = s.name(r)
	meta.Labels = map[string]string{labelManagedBy: componentName, labelComponent: s.component, labelInstance: s.name(r)}
	return meta
}

// deployment returns the Deployment. An update stops the old pod first, as for the other programs
// with this claim.
func (s *soundPod) deployment(r *recording.Recorder, image string, sound tunerWish, claim string) *deployment {
	one, none := int32(1), int32(0)
	object := &deployment{}
	object.APIVersion, object.Kind, object.ObjectMeta = appsv1.SchemeGroupVersion.String(), "Deployment", s.meta(r)
	object.Spec = appsv1.DeploymentSpec{
		Replicas:             &one,
		RevisionHistoryLimit: &none,
		Strategy:             appsv1.DeploymentStrategy{Type: appsv1.RecreateDeploymentStrategyType},
		Selector:             &metav1.LabelSelector{MatchLabels: object.Labels},
		Template:             corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: object.Labels}, Spec: s.pod(r, image, sound, claim)},
	}
	body, _ := json.Marshal(object.Spec)
	object.Annotations = map[string]string{annotationTemplate: digest(body)[:16]}
	return object
}

// pod has no token and no privileges. The claim decides its machine. It waits there for a machine
// that doesn't answer, because no other one has the Sink.
func (s *soundPod) pod(r *recording.Recorder, image string, sound tunerWish, claim string) corev1.PodSpec {
	yes, no, user, grace := true, false, int64(recorderUser), int64(soundGrace)
	resources := s.resources()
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
			Name: s.component, Image: image, ImagePullPolicy: corev1.PullIfNotPresent, Args: s.arguments(sound),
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
	if s.mount != nil {
		s.mount(&spec, r, sound)
	}
	return spec
}

// needs finds what the program needs in the Studio. With a reason that is passing, the needs can
// be complete too: the Studio isn't ready while another interface of it is away. They are empty
// without a reason when there is nothing to hear.
func (s *soundPod) needs(c *cluster, r *recording.Recorder) (soundNeeds, *missing) {
	sound, why := s.sound(c, r)
	if sound.empty() {
		return soundNeeds{}, why
	}
	from, _ := c.studioNamed(r.Metadata.Namespace, r.Spec.Studio)
	out, lacks := s.playbackIn(&from, s.playback(r.Spec))
	if lacks != nil {
		if lacks.reason == reasonPlaybackNotReady && why != nil && why.passing {
			lacks = why // A mixer that is off has no Sink either, and the Studio says more about it.
		}
		return soundNeeds{}, lacks
	}
	sound.sourceNode = c.sources[sound.source].Status.NodeName
	if sound.sourceNode == "" {
		if why == nil || !why.passing {
			why = &missing{waiting{reasonSourceNotReady, fmt.Sprintf("The Source %s has no PipeWire node now, so the %s can't hear it. Check that the audio interface is on", sound.source, s.program)}, true}
		}
		return soundNeeds{}, why
	}
	if machine := machineOf(&from, sound.source); machine != out.Node {
		return soundNeeds{}, &missing{waiting: waiting{reasonPlaybackOnAnotherNode, fmt.Sprintf(
			"The playback %s is on the node %q and the Source %s on the node %q, and the %s hears only the PipeWire of its own node. Name an entry in %s.playback that is on %q",
			out.Name, out.Node, sound.source, machine, s.program, s.field, machine)}}
	}
	return soundNeeds{sound, sinkWish{out.Class, out.Selector}}, why
}

// machineOf returns the node of the cluster that has a Source.
func machineOf(from *studio.Studio, source string) string {
	for _, each := range from.Status.Sources {
		if each.Source == source {
			return each.Node
		}
	}
	return ""
}

// playbackIn finds the entry of the Studio's playback that the program reaches PipeWire with, the
// first one unless the Recorder names another.
func (s *soundPod) playbackIn(from *studio.Studio, name string) (studio.PlaybackStatus, *missing) {
	if name == "" {
		if len(from.Spec.Playback) == 0 {
			return studio.PlaybackStatus{}, &missing{waiting: waiting{reasonNoPlayback, fmt.Sprintf(
				"The Studio %s has no playback, and the %s reaches the sound of an audio interface only with one. Add an entry for that interface to spec.playback of the Studio", from.Metadata.Name, s.program)}}
		}
		name = from.Spec.Playback[0].Name
	}
	out, _, lacks := playbackOf(from, name, "the "+s.program+" can't hear anything")
	return out, lacks
}

// settle takes the program of a Recorder one step further, and returns the claims that it needs.
//
// While the mixer is off, a program that exists keeps its arguments and its claim. Its pod ends
// then, and the next one waits for the mixer.
func (s *soundPod) settle(o *operator, r *recording.Recorder, c *cluster) ([]string, error) {
	if !s.wanted(r.Spec) {
		if err := s.remove(o, r); err != nil {
			return nil, err
		}
		return nil, o.updateRecorder(r, func(status *recording.RecorderStatus) {
			*s.address(status) = ""
			dropCondition(status, s.condition)
		})
	}
	needs, why := s.needs(c, r)
	if why == nil && needs.sound.empty() {
		return nil, s.rest(o, r)
	}
	// A name that is wrong is no reason to leave the others out.
	certain := why == nil || !why.passing && !needs.sound.empty()
	used := o.claimsUsedBy(r, s.name(r))
	keeps := !certain && why.passing && len(used) > 0
	if needs.sound.empty() && !keeps {
		if err := s.remove(o, r); err != nil {
			return nil, err
		}
		return nil, s.report(o, r, c, "", "", &why.waiting)
	}
	needed, hears := used, ""
	if keeps && !needs.sound.empty() {
		needed = []string{newSinkClaim(r, needs.sink).Name}
	}
	step := func() (*waiting, error) {
		claim := used[0]
		if !needs.sound.empty() {
			wanted := newSinkClaim(r, needs.sink)
			if taken, err := ensureOwned(o.claims, r, wanted); taken != nil || err != nil {
				return taken, err
			}
			claim = wanted.Name
		}
		sound, taken, err := s.update(o, r, c, claim)
		hears = sound.source
		return taken, err
	}
	if !keeps {
		needed, hears = []string{newSinkClaim(r, needs.sink).Name}, needs.sound.source
		step = func() (*waiting, error) { return s.ensure(o, r, c, needs) }
	}
	refused, err := o.whileNotRefused(s.key(r), s.condition, step)
	if err != nil {
		return nil, err
	}
	if refused != nil {
		needed = append(needed, used...)
	} else {
		delete(o.refusals, s.key(r))
	}
	address, unready, err := s.state(o, r)
	if err != nil {
		return nil, err
	}
	unready = cmp.Or(refused, unready)
	if why != nil && (!why.passing || address == "") {
		unready = &why.waiting
	}
	return needed, s.report(o, r, c, address, hears, unready)
}

// ensure creates the claim, unless another program of the Recorder has it already, and the
// Deployment. Until 2026.12.31-005, these programs had an account for audio-api, which goes after
// it.
func (s *soundPod) ensure(o *operator, r *recording.Recorder, c *cluster, needs soundNeeds) (*waiting, error) {
	claim := newSinkClaim(r, needs.sink)
	if taken, err := ensureOwned(o.claims, r, claim); taken != nil || err != nil {
		return taken, err
	}
	if taken, err := s.write(o, r, c, needs.sound, claim.Name); taken != nil || err != nil {
		return taken, err
	}
	return nil, s.removeAccount(o, r)
}

func (s *soundPod) write(o *operator, r *recording.Recorder, c *cluster, sound tunerWish, claim string) (*waiting, error) {
	if s.files != nil {
		if err := s.files(o, r, c, &sound); err != nil {
			return nil, err
		}
	}
	return o.ensureDeployment(r, s.deployment(r, o.images.recorder, sound, claim))
}

// update gives a program everything of this release, such as its image, and keeps what it hears.
// Otherwise the first note of an evening would wait for a second pod. It changes nothing about
// arguments that this release doesn't know.
func (s *soundPod) update(o *operator, r *recording.Recorder, c *cluster, claim string) (tunerWish, *waiting, error) {
	held, err := o.deployments.get(r.Metadata.Namespace, s.name(r))
	if err != nil {
		return tunerWish{}, nil, fmt.Errorf("reading the Deployment %s: %w", s.name(r), err)
	}
	if held == nil || len(held.Spec.Template.Spec.Containers) == 0 {
		return tunerWish{}, nil, nil
	}
	sound, err := s.read(held.Spec.Template.Spec.Containers[0].Args)
	if err != nil {
		return tunerWish{}, nil, nil
	}
	taken, err := s.write(o, r, c, sound, claim)
	return sound, taken, err
}

func (s *soundPod) removeAccount(o *operator, r *recording.Recorder) error {
	if err := removeOwned(o.serviceAccounts, r, s.name(r)); err != nil {
		return fmt.Errorf("removing the ServiceAccount of the %s: %w", s.program, err)
	}
	return nil
}

func (s *soundPod) remove(o *operator, r *recording.Recorder) error {
	if s.says != nil {
		s.says(o, r, "") // Nobody asks a program that is gone.
	}
	if err := removeOwned(o.deployments, r, s.name(r)); err != nil {
		return errors.Join(fmt.Errorf("removing the %s: %w", s.program, err), s.removeAccount(o, r))
	}
	return s.removeAccount(o, r)
}

// rest removes a program that has nothing to hear.
func (s *soundPod) rest(o *operator, r *recording.Recorder) error {
	if err := s.remove(o, r); err != nil {
		return err
	}
	return o.updateRecorder(r, func(status *recording.RecorderStatus) { *s.address(status) = "" },
		conditions.Condition{Type: s.condition, Status: conditions.True, Reason: s.ready, Message: s.idle(r)})
}

// state returns the address of the program while it runs, and why it doesn't. The operator
// doesn't read what the program hears, because it listens only while somebody does.
func (s *soundPod) state(o *operator, r *recording.Recorder) (string, *waiting, error) {
	p, why, err := o.programPod(r, s.component, s.name(r), s.component, s.starting)
	if why == nil && err == nil {
		why = nodeGone(p, s.unreachable)
	}
	if why != nil || err != nil {
		return "", why, err
	}
	return recorderAddress(p), nil, nil
}

// nodeGone returns why nobody can reach a pod whose container runs, or nil.
//
// The kubelet of a node that is gone can't say that the container stopped.
// Kubernetes marks the pod as not ready.
func nodeGone(p *pod, reason string) *waiting {
	for _, c := range p.Status.Conditions {
		if c.Type == corev1.PodReady && c.Status == corev1.ConditionFalse {
			return &waiting{reason, fmt.Sprintf("The pod %s isn't ready. Its node %s may have stopped", p.Name, p.Spec.NodeName)}
		}
	}
	return nil
}

// noSource returns why a program of a Recorder has nothing to listen to, or nil when its Studio
// has a Source.
func (c *cluster) noSource(r *recording.Recorder, program string) *waiting {
	from, found := c.studios[r.Metadata.Namespace+"/"+r.Spec.Studio]
	if !found {
		return &waiting{reasonNoSource, fmt.Sprintf("The namespace %s has no Studio named %s, so the %s has nothing to listen to", r.Metadata.Namespace, r.Spec.Studio, program)}
	}
	for _, each := range from.Status.Sources {
		if each.Source != "" {
			return nil
		}
	}
	return &waiting{reasonNoSource, fmt.Sprintf("The Studio %s has no Source now, so the %s has nothing to listen to. Check that the audio interface is on. The Ready condition of the Studio says what is missing", r.Spec.Studio, program)}
}

// report writes the address and the condition. source is what the program hears.
func (s *soundPod) report(o *operator, r *recording.Recorder, c *cluster, address, source string, why *waiting) error {
	next := conditions.Condition{Type: s.condition, Status: conditions.True, Reason: s.ready, Message: "The " + s.program + " has access to the sound of " + source}
	if s.says != nil {
		if more := s.says(o, r, address); more != "" {
			next.Message += ". " + more
		}
	}
	if why = cmp.Or(c.noSource(r, s.program), why); why != nil {
		next.Status, next.Reason, next.Message = conditions.False, why.reason, why.message
	}
	return o.updateRecorder(r, func(status *recording.RecorderStatus) { *s.address(status) = address }, next)
}
