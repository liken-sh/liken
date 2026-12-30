package main

// What the operator does for a Recorder with a tuner. It finds the sound in the
// Studio, runs the tuner (tunerprogram.go), and writes TunerReady.
// tuneraccess.go lets the tuner hear the sound.
//
// No session and no screen waits for any of it. The pod needs no device, so it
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
	tunerContainer = "tuner"

	// tunerPriority is the PriorityClass in deploy/priority.yaml, whose value is
	// below the 0 of a recorder's pod.
	tunerPriority = "recorder-tuner"

	// The request for the processor is what the detector takes with several
	// players on a slow machine. There is no limit, because a throttled tuner
	// would be late. The sound that it keeps is a few megabytes.
	tunerCPU         = "100m"
	tunerMemory      = "64Mi"
	tunerMemoryLimit = "128Mi"

	tunerGrace = 5

	// tunerNodePatience is how many seconds the pod stays on a node that doesn't
	// answer, in place of the default of five minutes. The tuner has no state, so
	// another pod costs nothing.
	tunerNodePatience = 15

	audioVolume = "audio-api-access"

	// audio-api signs its own certificate, and publishes the authority as a
	// ClusterTrustBundle of this signer with this label.
	audioSigner         = audioDriver + "/api"
	audioAuthorityLabel = audioDriver + "/api-ca"
)

func tunerName(r *recording.Recorder) string {
	return shorten(r.Metadata.Name, maxChildName-len(componentTuner)-1) + "-" + componentTuner
}

// tunerKey is the key of the tuner in what the operator remembers about refused
// creates. The other pods of the Recorder have another one.
func tunerKey(r *recording.Recorder) string { return r.Metadata.UID + "-tuner" }

func tunerMeta(r *recording.Recorder) metav1.ObjectMeta {
	meta := screenMeta(r)
	meta.Name = tunerName(r)
	meta.Labels = map[string]string{labelManagedBy: componentName, labelComponent: componentTuner, labelInstance: tunerName(r)}
	return meta
}

func newTunerAccount(r *recording.Recorder) *serviceAccount {
	no := false
	object := &serviceAccount{}
	object.APIVersion, object.Kind, object.ObjectMeta = "v1", "ServiceAccount", tunerMeta(r)
	object.AutomountServiceAccountToken = &no
	return object
}

// newTunerDeployment returns the Deployment of the tuner. An update stops the
// old pod first, so that two of them never take a tap of the machine each.
func newTunerDeployment(r *recording.Recorder, image string, wish tunerWish) *deployment {
	one, none := int32(1), int32(0)
	object := &deployment{}
	object.APIVersion, object.Kind, object.ObjectMeta = appsv1.SchemeGroupVersion.String(), "Deployment", tunerMeta(r)
	object.Spec = appsv1.DeploymentSpec{
		Replicas:             &one,
		RevisionHistoryLimit: &none,
		Strategy:             appsv1.DeploymentStrategy{Type: appsv1.RecreateDeploymentStrategyType},
		Selector:             &metav1.LabelSelector{MatchLabels: object.Labels},
		Template:             corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: object.Labels}, Spec: tunerPod(r, image, wish)},
	}
	body, _ := json.Marshal(object.Spec)
	object.Annotations = map[string]string{annotationTemplate: digest(body)[:16]}
	return object
}

// tunerPod has a token for audio-api and none for the API server. Whoever reads
// that token can hear the room, so no other pod has one.
func tunerPod(r *recording.Recorder, image string, wish tunerWish) corev1.PodSpec {
	yes, no, user, grace := true, false, int64(recorderUser), int64(tunerGrace)
	return corev1.PodSpec{
		ServiceAccountName: tunerName(r), AutomountServiceAccountToken: &no, EnableServiceLinks: &no, TerminationGracePeriodSeconds: &grace,
		PriorityClassName: tunerPriority,
		Affinity:          besideScreen(r),
		Tolerations: []corev1.Toleration{
			leavesAfter(corev1.TaintNodeNotReady, tunerNodePatience), leavesAfter(corev1.TaintNodeUnreachable, tunerNodePatience),
		},
		SecurityContext: &corev1.PodSecurityContext{
			RunAsUser: &user, RunAsGroup: &user, RunAsNonRoot: &yes,
			SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
		},
		Containers: []corev1.Container{{
			Name: tunerContainer, Image: image, ImagePullPolicy: corev1.PullIfNotPresent, Args: tunerArguments(wish),
			Ports: []corev1.ContainerPort{{Name: "state", ContainerPort: statePort, Protocol: corev1.ProtocolTCP}},
			SecurityContext: &corev1.SecurityContext{
				AllowPrivilegeEscalation: &no, ReadOnlyRootFilesystem: &yes,
				Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
			},
			Resources:    screenResources(tunerCPU, tunerMemory, tunerMemoryLimit),
			VolumeMounts: []corev1.VolumeMount{{Name: audioVolume, MountPath: audioAccessDir, ReadOnly: true}},
		}},
		Volumes: []corev1.Volume{{Name: audioVolume, VolumeSource: corev1.VolumeSource{Projected: audioAccessVolume()}}},
	}
}

// besideScreen asks for the node of the Recorder's screen, because then a second
// machine that is off takes no pitch away. It is a preference, so a full node
// doesn't keep the tuner from starting. A term about the pod needs no node's name,
// which would make another tuner each time the screen moves.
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
// without audio-api has none, and the tuner says that on the screen. The kubelet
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

// tunerWish finds what a tuner has to hear. Without a channel there is nothing to
// hear. why says that nobody knows it for certain now, and then the wish is only for
// a tuner that doesn't exist yet: the Studio's status can still name the Source.
func (c *cluster) tunerWish(r *recording.Recorder) (wish tunerWish, why *waiting) {
	from, _, why := c.selectTracks(r.Metadata.Namespace, r.Spec.Studio, r.Spec.Channels)
	if why != nil {
		return tunerWish{}, why
	}
	channels, err := tunedChannels(&from, r)
	if err != nil || len(channels) == 0 {
		return tunerWish{}, nil
	}
	source, err := from.ReadySource(channels[0].Source)
	if err != nil {
		why = &waiting{reasonStudioNotReady, sentence(err.Error())}
		last, _ := from.Status.SourceFor(channels[0].Source)
		if last.Source == "" {
			return tunerWish{}, why
		}
		return newTunerWish(last.Source, channels), why
	}
	return newTunerWish(source.Source, channels), nil
}

// settleTuner takes the tuner of a Recorder one step further.
//
// While nobody knows what it has to hear, as when the mixer is off, a tuner that
// exists keeps its arguments. It hears nothing then unless control wants it to.
func (o *operator) settleTuner(r *recording.Recorder, c *cluster, access tunerAccess) error {
	if r.Metadata.DeletionTimestamp != nil {
		return nil
	}
	if r.Spec.Tunes() == nil {
		if err := errors.Join(removeOwned(o.deployments, r, tunerName(r)), removeOwned(o.serviceAccounts, r, tunerName(r))); err != nil {
			return fmt.Errorf("removing the tuner: %w", err)
		}
		return o.updateRecorder(r, func(s *recording.RecorderStatus) {
			s.TunerAddress = ""
			dropCondition(s, conditionTunerReady)
		})
	}
	wish, unknown := c.tunerWish(r)
	locked, err := o.whileNotRefused(tunerKey(r), conditionTunerReady, func() (*waiting, error) { return o.ensureTuner(r, wish, unknown == nil) })
	if err != nil {
		return err
	}
	if locked == nil {
		delete(o.refusals, tunerKey(r))
	}
	address, unready, err := o.tunerState(r)
	if err != nil {
		return err
	}
	if unready == nil && address == "" {
		unready = unknown
	}
	return o.reportTuner(r, c, access, address, cmp.Or(locked, unready))
}

// ensureTuner creates the account, and the Deployment when there is something to
// hear. The account comes first, because the access to the sound is for it.
//
// Without a wish that is certain, a Deployment that exists keeps its arguments and
// gets everything else, such as the image of an update. Otherwise the first note of
// an evening would wait for that.
func (o *operator) ensureTuner(r *recording.Recorder, wish tunerWish, certain bool) (*waiting, error) {
	if taken, err := ensureOwned(o.serviceAccounts, r, newTunerAccount(r)); taken != nil || err != nil {
		return taken, err
	}
	if !certain || len(wish.channels) == 0 {
		held, err := o.deployments.get(r.Metadata.Namespace, tunerName(r))
		if err != nil {
			return nil, fmt.Errorf("reading the Deployment %s: %w", tunerName(r), err)
		}
		if held != nil {
			wish = heardBy(held)
		}
	}
	if len(wish.channels) == 0 {
		return nil, nil
	}
	return o.ensureDeployment(r, newTunerDeployment(r, o.images.own, wish))
}

// heardBy returns what the tuner of a Deployment hears, or nothing for arguments that
// this release doesn't know.
func heardBy(held *deployment) tunerWish {
	containers := held.Spec.Template.Spec.Containers
	if len(containers) == 0 || len(containers[0].Args) == 0 {
		return tunerWish{}
	}
	wish, _ := readTunerArguments(containers[0].Args[1:])
	return wish
}

// tunerState returns the address of the tuner while it runs, and why it doesn't.
// It returns neither when there is no Deployment.
func (o *operator) tunerState(r *recording.Recorder) (string, *waiting, error) {
	held, err := o.deployments.get(r.Metadata.Namespace, tunerName(r))
	if err != nil || held == nil || !ownedBy(held, r.Metadata.UID) {
		return "", nil, err
	}
	p, why, err := o.programPod(r, componentTuner, tunerName(r), tunerContainer, reasonTunerStarting)
	if why != nil || err != nil {
		return "", why, err
	}
	// The kubelet of a node that is gone can't say that the container stopped.
	// Kubernetes marks the pod as not ready, and deletes it some seconds later.
	for _, c := range p.Status.Conditions {
		if c.Type == corev1.PodReady && c.Status == corev1.ConditionFalse {
			return "", &waiting{reasonTunerUnreachable, fmt.Sprintf("The pod %s isn't ready. Its node %s may have stopped", p.Name, p.Spec.NodeName)}, nil
		}
	}
	return recorderAddress(p), nil, nil
}

// reportTuner writes the address and TunerReady, a condition that only a
// Recorder with a tuner has. It says nothing about audio-api, whose answer only
// the tuner sees.
func (o *operator) reportTuner(r *recording.Recorder, c *cluster, access tunerAccess, address string, unready *waiting) error {
	note := func(s *recording.RecorderStatus) { s.TunerAddress = address }
	if access.unknown {
		return o.updateRecorder(r, note)
	}
	sources, why := c.tunedSources(r), access.missing
	_, found := c.studios[r.Metadata.Namespace+"/"+r.Spec.Studio]
	switch {
	case why != nil:
	case !found:
		why = &waiting{reasonNoSource, fmt.Sprintf("The namespace %s has no Studio named %s, so the tuner has nothing to listen to", r.Metadata.Namespace, r.Spec.Studio)}
	case len(sources) == 0:
		why = &waiting{reasonNoSource, fmt.Sprintf("The Studio %s has no Source now, so the tuner has nothing to listen to. Check that the audio interface is on. The Ready condition of the Studio says what is missing", r.Spec.Studio)}
	case unready != nil:
		why = unready
	case !o.hasAccount(r, tunerName(r)):
		why = &waiting{reasonTunerStarting, fmt.Sprintf("The tuner has no ServiceAccount %s of its own yet, so it can't have access to the sound", tunerName(r))}
	}
	next := conditions.Condition{Type: conditionTunerReady, Status: conditions.True, Reason: reasonTunerReady,
		Message: "The tuner has access to the sound of " + strings.Join(sources, ", ")}
	if why != nil {
		next.Status, next.Reason, next.Message = conditions.False, why.reason, why.message
	}
	return o.updateRecorder(r, note, next)
}
