package main

// The pods that hear the sound of audio-api, which are the chord finders. Each is a
// Deployment with an account of its own, whose program serves GET /state for the screen. The
// operator finds the sound in the Studio, runs the program, and writes its condition.
// tuneraccess.go lets them hear the sound.
//
// No session and no screen waits for any of it. The pods need no device, so they
// can run on any machine.

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
)

const (
	// soundPriority is the PriorityClass in deploy/priority.yaml, whose value is
	// below the 0 of a recorder's pod and of the splitter's. The tuner has it too.
	soundPriority = "recorder-tuner"

	soundGrace = 5

	// soundNodePatience is how many seconds the pod stays on a node that doesn't
	// answer, in place of the default of five minutes. The program has no state, so
	// another pod costs nothing.
	soundNodePatience = 15

	audioVolume = "audio-api-access"

	// audio-api signs its own certificate, and publishes the authority as a
	// ClusterTrustBundle of this signer with this label.
	audioSigner         = audioDriver + "/api"
	audioAuthorityLabel = audioDriver + "/api-ca"
)

// soundPod is a kind of such a pod.
type soundPod struct {
	// component is the label, the end of the name, the name of the container, and the first
	// argument of the program. program is what a message calls it.
	component, program string

	condition                    string
	ready, starting, unreachable string

	resources func() corev1.ResourceRequirements

	// probe is nil for a program without one.
	probe func() *corev1.Probe

	// wanted says whether a Recorder has one, wish finds what it has to hear, and sources has
	// the names of the Sources that it may hear.
	wanted  func(recording.RecorderSpec) bool
	wish    func(*cluster, *recording.Recorder) (tunerWish, *missing)
	sources func(*cluster, *recording.Recorder) []string

	// idle is what the condition says when nothing is wrong and there is nothing to hear. It is
	// nil for a program that always has something.
	idle func(*cluster, *recording.Recorder) string

	// model returns the image of a model that the program reads, or nothing, and says is what the
	// condition adds about it. Both are nil for a program that never has one.
	model func(recording.RecorderSpec) string
	says  func(o *operator, r *recording.Recorder, address string) string

	// outbox finds the outbox that the program reads, and is nil for a program that reads none.
	outbox func(*operator, *recording.Recorder, *cluster) (mount outboxMount, certain bool, err error)

	// address is its field in the status.
	address func(*recording.RecorderStatus) *string
}

// soundPods has every kind, in the order in which a pass settles them.
var soundPods = []*soundPod{&chordsPod}

func (s *soundPod) name(r *recording.Recorder) string {
	return shorten(r.Metadata.Name, maxChildName-len(s.component)-1) + "-" + s.component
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

func (s *soundPod) account(r *recording.Recorder) *serviceAccount {
	no := false
	object := &serviceAccount{}
	object.APIVersion, object.Kind, object.ObjectMeta = "v1", "ServiceAccount", s.meta(r)
	object.AutomountServiceAccountToken = &no
	return object
}

// deployment returns the Deployment. An update stops the
// old pod first, so that two of them never take a tap of the machine each.
func (s *soundPod) deployment(r *recording.Recorder, image string, wish tunerWish) *deployment {
	one, none := int32(1), int32(0)
	object := &deployment{}
	object.APIVersion, object.Kind, object.ObjectMeta = appsv1.SchemeGroupVersion.String(), "Deployment", s.meta(r)
	object.Spec = appsv1.DeploymentSpec{
		Replicas:             &one,
		RevisionHistoryLimit: &none,
		Strategy:             appsv1.DeploymentStrategy{Type: appsv1.RecreateDeploymentStrategyType},
		Selector:             &metav1.LabelSelector{MatchLabels: object.Labels},
		Template:             corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: object.Labels}, Spec: s.pod(r, image, wish)},
	}
	body, _ := json.Marshal(object.Spec)
	object.Annotations = map[string]string{annotationTemplate: digest(body)[:16]}
	return object
}

// pod has a token for audio-api and none for the API server. Whoever reads
// that token can hear the room, so no pod of another kind has one.
func (s *soundPod) pod(r *recording.Recorder, image string, wish tunerWish) corev1.PodSpec {
	yes, no, user, grace := true, false, int64(recorderUser), int64(soundGrace)
	model := ""
	if s.model != nil {
		model = s.model(r.Spec)
	}
	if wish.model = ""; model != "" {
		wish.model = modelPath
	}
	spec := corev1.PodSpec{
		ServiceAccountName: s.name(r), AutomountServiceAccountToken: &no, EnableServiceLinks: &no, TerminationGracePeriodSeconds: &grace,
		PriorityClassName: soundPriority,
		Affinity:          besideScreen(r),
		Tolerations: []corev1.Toleration{
			leavesAfter(corev1.TaintNodeNotReady, soundNodePatience), leavesAfter(corev1.TaintNodeUnreachable, soundNodePatience),
		},
		SecurityContext: &corev1.PodSecurityContext{
			RunAsUser: &user, RunAsGroup: &user, RunAsNonRoot: &yes,
			SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
		},
		Containers: []corev1.Container{{
			Name: s.component, Image: image, ImagePullPolicy: corev1.PullIfNotPresent, Args: chordsArguments(wish),
			Ports: []corev1.ContainerPort{{Name: "state", ContainerPort: statePort, Protocol: corev1.ProtocolTCP}},
			SecurityContext: &corev1.SecurityContext{
				AllowPrivilegeEscalation: &no, ReadOnlyRootFilesystem: &yes,
				Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
			},
			Resources:    s.resources(),
			VolumeMounts: []corev1.VolumeMount{{Name: audioVolume, MountPath: audioAccessDir, ReadOnly: true}},
		}},
		Volumes: []corev1.Volume{{Name: audioVolume, VolumeSource: corev1.VolumeSource{Projected: audioAccessVolume()}}},
	}
	if s.probe != nil {
		spec.Containers[0].LivenessProbe = s.probe()
	}
	if model != "" {
		spec.Containers[0].VolumeMounts = append(spec.Containers[0].VolumeMounts, corev1.VolumeMount{Name: modelVolume, MountPath: modelPath, ReadOnly: true})
		spec.Volumes = append(spec.Volumes, modelFiles(model))
	}
	wish.mount.add(&spec)
	return spec
}

// besideScreen asks for the node of the Recorder's screen, because then a second
// machine that is off takes nothing away from it. It is a preference, so a full node
// doesn't keep the pod from starting. A term about the screen's pod needs no node's name,
// which would make another pod each time the screen moves.
func besideScreen(r *recording.Recorder) *corev1.Affinity {
	return &corev1.Affinity{PodAffinity: &corev1.PodAffinity{PreferredDuringSchedulingIgnoredDuringExecution: []corev1.WeightedPodAffinityTerm{{
		Weight: 100,
		PodAffinityTerm: corev1.PodAffinityTerm{
			LabelSelector: &metav1.LabelSelector{MatchLabels: screenMeta(r).Labels}, TopologyKey: corev1.LabelHostname,
		},
	}}}}
}

func leavesAfter(taint string, seconds int64) corev1.Toleration {
	return corev1.Toleration{Key: taint, Operator: corev1.TolerationOpExists, Effect: corev1.TaintEffectNoExecute, TolerationSeconds: &seconds}
}

// audioAccessVolume returns the token for audio-api, and the authority that signs
// audio-api's certificate. The authority is optional, because a cluster
// without audio-api has none, and the program says that. The kubelet
// adds it to the running pod when somebody installs audio-api.
func audioAccessVolume() *corev1.ProjectedVolumeSource {
	lifetime, signer, yes := int64(tokenLifetime), audioSigner, true
	return &corev1.ProjectedVolumeSource{Sources: []corev1.VolumeProjection{
		{ServiceAccountToken: &corev1.ServiceAccountTokenProjection{Audience: audioAudience, Path: audioTokenFile, ExpirationSeconds: &lifetime}},
		{ClusterTrustBundle: &corev1.ClusterTrustBundleProjection{
			SignerName:    &signer,
			LabelSelector: &metav1.LabelSelector{MatchLabels: map[string]string{audioAuthorityLabel: "true"}},
			Path:          audioAuthorityFile, Optional: &yes,
		}},
	}}
}

// settle takes the pod of a Recorder one step further.
//
// While nobody knows what it has to hear, as when the mixer is off, a program that
// exists keeps its arguments. It hears nothing then unless control wants it to.
func (s *soundPod) settle(o *operator, r *recording.Recorder, c *cluster, access tunerAccess) error {
	if r.Metadata.DeletionTimestamp != nil {
		return nil
	}
	if !s.wanted(r.Spec) {
		if err := s.remove(o, r); err != nil {
			return err
		}
		return o.updateRecorder(r, func(status *recording.RecorderStatus) {
			*s.address(status) = ""
			dropCondition(status, s.condition)
		})
	}
	wish, unknown := s.wish(c, r)
	if s.idle != nil && unknown == nil && wish.empty() {
		return s.rest(o, r, s.idle(c, r))
	}
	// A name that is wrong is no reason to leave the others out.
	certain := unknown == nil || !unknown.passing && !wish.empty()
	locked, err := o.whileNotRefused(s.key(r), s.condition, func() (*waiting, error) { return s.ensure(o, r, c, wish, certain) })
	if err != nil {
		return err
	}
	if locked == nil {
		delete(o.refusals, s.key(r))
	}
	address, unready, err := s.state(o, r)
	if err != nil {
		return err
	}
	var wrong *waiting
	switch {
	case unknown != nil && !unknown.passing:
		wrong = &unknown.waiting
	case unknown != nil && unready == nil && address == "":
		unready = &unknown.waiting
	}
	return s.report(o, r, c, access, address, wrong, cmp.Or(locked, unready))
}

func (s *soundPod) remove(o *operator, r *recording.Recorder) error {
	if err := errors.Join(removeOwned(o.deployments, r, s.name(r)), removeOwned(o.serviceAccounts, r, s.name(r))); err != nil {
		return fmt.Errorf("removing the %s: %w", s.program, err)
	}
	if s.says != nil {
		s.says(o, r, "") // Nobody asks a program that is gone.
	}
	return nil
}

// rest removes a program that has nothing to hear.
func (s *soundPod) rest(o *operator, r *recording.Recorder, why string) error {
	if err := s.remove(o, r); err != nil {
		return err
	}
	return o.updateRecorder(r, func(status *recording.RecorderStatus) { *s.address(status) = "" },
		conditions.Condition{Type: s.condition, Status: conditions.True, Reason: s.ready, Message: why})
}

// ensure creates the account, and the Deployment when there is something to
// hear. The account comes first, because the access to the sound is for it.
//
// Without a wish that is certain, a Deployment that exists keeps its arguments and
// gets everything else, such as the image of an update. Otherwise the first note of
// an evening would wait for that.
func (s *soundPod) ensure(o *operator, r *recording.Recorder, c *cluster, wish tunerWish, certain bool) (*waiting, error) {
	if taken, err := ensureOwned(o.serviceAccounts, r, s.account(r)); taken != nil || err != nil {
		return taken, err
	}
	mount, mounts := outboxMount{}, true
	if s.outbox != nil {
		var err error
		if mount, mounts, err = s.outbox(o, r, c); err != nil {
			return nil, err
		}
	}
	if !certain || !mounts || wish.empty() {
		held, err := o.deployments.get(r.Metadata.Namespace, s.name(r))
		if err != nil {
			return nil, fmt.Errorf("reading the Deployment %s: %w", s.name(r), err)
		}
		if held != nil && (!certain || wish.empty()) {
			wish = s.heardBy(held)
		}
		if held != nil && !mounts {
			mount = mountIn(held.Spec.Template.Spec)
		}
	}
	if wish.empty() {
		return nil, nil
	}
	wish.mount = mount
	return o.ensureDeployment(r, s.deployment(r, o.images.own, wish))
}

// heardBy returns what the program of a Deployment hears, or nothing for arguments that
// this release doesn't know.
func (s *soundPod) heardBy(held *deployment) tunerWish {
	containers := held.Spec.Template.Spec.Containers
	if len(containers) == 0 || len(containers[0].Args) == 0 {
		return tunerWish{}
	}
	wish, _ := readChordsArguments(containers[0].Args[1:])
	return wish
}

// state returns the address of the program while it runs, and why it doesn't.
// It returns neither when there is no Deployment.
func (s *soundPod) state(o *operator, r *recording.Recorder) (string, *waiting, error) {
	held, err := o.deployments.get(r.Metadata.Namespace, s.name(r))
	if err != nil || held == nil || !ownedBy(held, r.Metadata.UID) {
		return "", nil, err
	}
	p, why, err := o.programPod(r, s.component, s.name(r), s.component, s.starting)
	if why != nil || err != nil {
		return "", why, err
	}
	if why := nodeGone(p, s.unreachable); why != nil {
		return "", why, nil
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
func (c *cluster) noSource(r *recording.Recorder, program string, sources []string) *waiting {
	if _, found := c.studios[r.Metadata.Namespace+"/"+r.Spec.Studio]; !found {
		return &waiting{reasonNoSource, fmt.Sprintf("The namespace %s has no Studio named %s, so the %s has nothing to listen to", r.Metadata.Namespace, r.Spec.Studio, program)}
	}
	if len(sources) == 0 {
		return &waiting{reasonNoSource, fmt.Sprintf("The Studio %s has no Source now, so the %s has nothing to listen to. Check that the audio interface is on. The Ready condition of the Studio says what is missing", r.Spec.Studio, program)}
	}
	return nil
}

// report writes the address and the condition, which only a Recorder with such a pod has. It
// says nothing about audio-api, whose answer only the program sees. wrong is a fault that
// somebody has to fix in the Recorder or the Studio.
func (s *soundPod) report(o *operator, r *recording.Recorder, c *cluster, access tunerAccess, address string, wrong, unready *waiting) error {
	note := func(status *recording.RecorderStatus) { *s.address(status) = address }
	if access.unknown {
		return o.updateRecorder(r, note)
	}
	sources := s.sources(c, r)
	why := cmp.Or(access.missing, wrong, c.noSource(r, s.program, sources), unready)
	if why == nil && !o.hasAccount(r, s.name(r)) {
		why = &waiting{s.starting, fmt.Sprintf("The %s has no ServiceAccount %s of its own yet, so it can't have access to the sound", s.program, s.name(r))}
	}
	next := conditions.Condition{Type: s.condition, Status: conditions.True, Reason: s.ready,
		Message: "The " + s.program + " has access to the sound of " + strings.Join(sources, ", ")}
	if s.says != nil {
		if more := s.says(o, r, address); more != "" {
			next.Message += ". " + more
		}
	}
	if why != nil {
		next.Status, next.Reason, next.Message = conditions.False, why.reason, why.message
	}
	return o.updateRecorder(r, note, next)
}
