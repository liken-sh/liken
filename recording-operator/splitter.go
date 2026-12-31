package main

// The splitter of a Recorder, a pod that takes parts such as the vocals out
// of a song and sends the rest back to the mixer. splitter/README.md is the
// contract with the program.
//
// It is a pod of its own, because splitting takes several processors and a
// model that hangs must not end a session. It claims only the Sink. The claim
// for an audio device is exclusive, and a session needs the one for the Source.
// The Sink's claim gives it the PipeWire that has both. The player of a song's
// layers (player.go) uses the same claim when it plays on the same Sink.

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	resourceapi "k8s.io/api/resource/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/liken-sh/liken/recording-operator/recording"
)

const (
	splitterContainer = "splitter"
	splitterCommand   = "run"
	splitterGrace     = 5

	// sinkRequest is the claim's one request, and also the name that the pod
	// gives the claim.
	sinkRequest = "sink"

	modelVolume = "model"
	modelPath   = "/model"

	// One step of the model takes two seconds with six threads, and more
	// threads made it slower. The limit is above the threads, because the
	// threads that carry the sound are in the same container and must not be
	// throttled. The splitter runs only its other threads with a lower
	// priority. The request is low, because the song is silent most of the
	// time, and a session gives way to nothing.
	splitterThreads = 5
	splitterCPU     = "250m"
	splitterLimit   = "6"

	// The model takes 2.5 GB. The request covers it, because the kubelet
	// evicts a pod first that uses more than it requested.
	splitterMemory      = "2560Mi"
	splitterMemoryLimit = "4Gi"
)

// sinkWish is the Sink that a program plays on.
type sinkWish struct{ class, selector string }

// splitterWish is what a splitter needs.
type splitterWish struct {
	sinkWish
	// sourceNode is the PipeWire node of the mixer's Source. captures are the
	// channels of it that bring the song in, and returns the channels of the
	// Sink that take it back, both with the left one first.
	sourceNode        string
	captures, returns []int
	// model is the image of the model.
	model string
}

func splitterName(r *recording.Recorder) string {
	return shorten(r.Metadata.Name, maxChildName-len(componentSplitter)-1) + "-" + componentSplitter
}

func splitterLabels(r *recording.Recorder) map[string]string {
	return map[string]string{labelManagedBy: componentName, labelComponent: componentSplitter, labelInstance: splitterName(r)}
}

func splitterMeta(r *recording.Recorder, name string) metav1.ObjectMeta {
	meta := screenMeta(r)
	meta.Name, meta.Labels = name, splitterLabels(r)
	return meta
}

// newSinkClaim requests the Sink. Its name has a hash of the request, because a
// claim can't change. So the splitter, the player, and the conductor of one Sink
// share a claim, and PipeWire adds their sound. The claim has the splitter's name
// and label also when only another one uses it, because a session that saves a
// song has the name in its snapshot.
//
// It has no toleration for a mixer that is off. The pod then ends, and the
// next one waits for the mixer.
func newSinkClaim(r *recording.Recorder, wish sinkWish) *resourceClaim {
	claim := &resourceClaim{}
	claim.APIVersion, claim.Kind = "resource.k8s.io/v1", "ResourceClaim"
	claim.Spec.Devices.Requests = []resourceapi.DeviceRequest{portRequest(sinkRequest, wish.class, wish.selector)}
	hash := hashOf(claim.Spec)
	claim.ObjectMeta = splitterMeta(r, shorten(r.Metadata.Name, maxChildName-len(componentSplitter)-len(hash)-2)+"-"+componentSplitter+"-"+hash)
	return claim
}

// newSplitterDeployment returns the Deployment of the splitter. An update stops
// the old pod first, because the Sink belongs to one claim at a time.
func newSplitterDeployment(r *recording.Recorder, image string, wish splitterWish, claim string) *deployment {
	one, none := int32(1), int32(0)
	object := &deployment{}
	object.APIVersion, object.Kind, object.ObjectMeta = appsv1.SchemeGroupVersion.String(), "Deployment", splitterMeta(r, splitterName(r))
	object.Spec = appsv1.DeploymentSpec{
		Replicas:             &one,
		RevisionHistoryLimit: &none,
		Strategy:             appsv1.DeploymentStrategy{Type: appsv1.RecreateDeploymentStrategyType},
		Selector:             &metav1.LabelSelector{MatchLabels: splitterLabels(r)},
		Template: corev1.PodTemplateSpec{
			ObjectMeta: metav1.ObjectMeta{Labels: splitterLabels(r)},
			Spec:       splitterPod(image, wish, claim),
		},
	}
	body, _ := json.Marshal(object.Spec)
	object.Annotations = map[string]string{annotationTemplate: digest(body)[:16]}
	return object
}

// splitterPod has no token and no privileges. It reads the model and writes
// nothing.
func splitterPod(image string, wish splitterWish, claim string) corev1.PodSpec {
	yes, no, user, grace := true, false, int64(recorderUser), int64(splitterGrace)
	spec := corev1.PodSpec{
		AutomountServiceAccountToken: &no, EnableServiceLinks: &no, TerminationGracePeriodSeconds: &grace,
		SecurityContext: &corev1.PodSecurityContext{
			RunAsUser: &user, RunAsGroup: &user, RunAsNonRoot: &yes,
			SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
		},
		ResourceClaims: []corev1.PodResourceClaim{{Name: sinkRequest, ResourceClaimName: &claim}},
		Containers: []corev1.Container{{
			Name: splitterContainer, Image: image, ImagePullPolicy: corev1.PullIfNotPresent,
			Args: []string{
				splitterCommand, "--model", modelPath, "--source-node", wish.sourceNode,
				"--in", numberList(wish.captures), "--return", numberList(wish.returns),
				"--port", strconv.Itoa(statePort), "--threads", strconv.Itoa(splitterThreads),
			},
			Ports: []corev1.ContainerPort{{Name: "state", ContainerPort: statePort, Protocol: corev1.ProtocolTCP}},
			SecurityContext: &corev1.SecurityContext{
				AllowPrivilegeEscalation: &no, ReadOnlyRootFilesystem: &yes,
				Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
			},
			Resources: corev1.ResourceRequirements{
				Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse(splitterCPU), corev1.ResourceMemory: resource.MustParse(splitterMemory)},
				Limits:   corev1.ResourceList{corev1.ResourceCPU: resource.MustParse(splitterLimit), corev1.ResourceMemory: resource.MustParse(splitterMemoryLimit)},
				Claims:   []corev1.ResourceClaim{{Name: sinkRequest, Request: sinkRequest}},
			},
			VolumeMounts: []corev1.VolumeMount{{Name: modelVolume, MountPath: modelPath, ReadOnly: true}},
		}},
		Volumes: []corev1.Volume{modelFiles(wish.model)},
	}
	for _, taint := range []string{corev1.TaintNodeNotReady, corev1.TaintNodeUnreachable} {
		spec.Tolerations = append(spec.Tolerations, corev1.Toleration{Key: taint, Operator: corev1.TolerationOpExists, Effect: corev1.TaintEffectNoExecute})
	}
	return spec
}

// modelFiles returns the volume of an image that has only the files of a model.
func modelFiles(image string) corev1.Volume {
	return corev1.Volume{Name: modelVolume, VolumeSource: corev1.VolumeSource{
		Image: &corev1.ImageVolumeSource{Reference: image, PullPolicy: corev1.PullIfNotPresent},
	}}
}

func numberList(numbers []int) string {
	var list []string
	for _, number := range numbers {
		list = append(list, strconv.Itoa(number))
	}
	return strings.Join(list, ",")
}

// ensureSplitter creates the claim and the Deployment.
func (o *operator) ensureSplitter(r *recording.Recorder, wish splitterWish) (*waiting, error) {
	claim := newSinkClaim(r, wish.sinkWish)
	if taken, err := ensureOwned(o.claims, r, claim); taken != nil || err != nil {
		return taken, err
	}
	return o.ensureDeployment(r, newSplitterDeployment(r, o.images.splitter, wish, claim.Name))
}

func (o *operator) removeSplitter(r *recording.Recorder) error {
	o.splitters.stop(r.Metadata.UID)
	if err := removeOwned(o.deployments, r, splitterName(r)); err != nil {
		return fmt.Errorf("removing the splitter: %w", err)
	}
	return nil
}
