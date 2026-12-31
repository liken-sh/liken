package main

// The player of a Recorder, a pod that plays the layers of a song and a click
// into the mixer. recorder/PLAYER.md is the contract with the program, which is
// a command of the recorder's image.
//
// The pod is there as long as the Recorder has spec.layers, also between the
// songs. So it must never be in the way of a session: it asks for little, a
// recorder that finds no room takes its place, and it mounts no claim that only
// one pod can have (layervolumes.go).

import (
	"encoding/json"
	"fmt"
	"strconv"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/liken-sh/liken/recording-operator/recording"
)

const (
	playerContainer = "player"
	playCommand     = "play"
	playerGrace     = 5

	// playerPriority is the PriorityClass in deploy/priority.yaml, whose value
	// is below the 0 of a recorder's pod.
	playerPriority = "recorder-player"

	// Eight stereo layers took 49 MiB, and 76 MiB with the page cache. The request
	// covers a song with many more, because the kubelet evicts a pod first that
	// uses more than it requested.
	//
	// The same layers took 0.03 of a CPU. On a busy CPU, the request is the
	// player's share of the time, so it's higher than that: a player that waits
	// for 200 ms is silent for a moment. It's below the one of the session's
	// recorder, which gets the larger share. There is no CPU limit, because a
	// throttled player would be silent too.
	playerCPU         = "250m"
	playerMemory      = "128Mi"
	playerMemoryLimit = "512Mi"
)

// playerWish is what a player needs.
type playerWish struct {
	sinkWish
	// sourceNode is the PipeWire node of the Source that the sessions record
	// from, and returns the channels of the Sink to play on, the left one first.
	sourceNode string
	returns    []int
}

func playerName(r *recording.Recorder) string {
	return shorten(r.Metadata.Name, maxChildName-len(componentPlayer)-1) + "-" + componentPlayer
}

func playerLabels(r *recording.Recorder) map[string]string {
	return map[string]string{labelManagedBy: componentName, labelComponent: componentPlayer, labelInstance: playerName(r)}
}

// newPlayerDeployment returns the Deployment of the player. An update stops the
// old pod first, so that no layer is heard twice.
func newPlayerDeployment(r *recording.Recorder, image string, wish playerWish, claim string) *deployment {
	one, none := int32(1), int32(0)
	object := &deployment{}
	object.APIVersion, object.Kind, object.ObjectMeta = appsv1.SchemeGroupVersion.String(), "Deployment", screenMeta(r)
	object.Name, object.Labels = playerName(r), playerLabels(r)
	object.Spec = appsv1.DeploymentSpec{
		Replicas:             &one,
		RevisionHistoryLimit: &none,
		Strategy:             appsv1.DeploymentStrategy{Type: appsv1.RecreateDeploymentStrategyType},
		Selector:             &metav1.LabelSelector{MatchLabels: playerLabels(r)},
		Template: corev1.PodTemplateSpec{
			ObjectMeta: metav1.ObjectMeta{Labels: playerLabels(r)},
			Spec:       playerPod(r, image, wish, claim),
		},
	}
	body, _ := json.Marshal(object.Spec)
	object.Annotations = map[string]string{annotationTemplate: digest(body)[:16]}
	return object
}

// playerPod has no token and no privileges. It runs as the recorder's user, who
// owns the files, and can write none of them. It sets no fsGroup, because the
// kubelet would then change the group of the files of a session that runs.
func playerPod(r *recording.Recorder, image string, wish playerWish, claim string) corev1.PodSpec {
	yes, no, user, grace := true, false, int64(recorderUser), int64(playerGrace)
	spec := corev1.PodSpec{
		AutomountServiceAccountToken: &no, EnableServiceLinks: &no, TerminationGracePeriodSeconds: &grace,
		PriorityClassName: playerPriority,
		SecurityContext: &corev1.PodSecurityContext{
			RunAsUser: &user, RunAsGroup: &user, RunAsNonRoot: &yes,
			SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
		},
		ResourceClaims: []corev1.PodResourceClaim{{Name: sinkRequest, ResourceClaimName: &claim}},
		Containers: []corev1.Container{{
			Name: playerContainer, Image: image, ImagePullPolicy: corev1.PullIfNotPresent,
			Args: []string{
				playCommand, "--source-node", wish.sourceNode, "--return", numberList(wish.returns),
				"--outbox", outboxPath, "--archive", archivePath, "--port", strconv.Itoa(statePort),
			},
			Ports: []corev1.ContainerPort{{Name: "state", ContainerPort: statePort, Protocol: corev1.ProtocolTCP}},
			SecurityContext: &corev1.SecurityContext{
				AllowPrivilegeEscalation: &no, ReadOnlyRootFilesystem: &yes,
				Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
			},
			Resources: corev1.ResourceRequirements{
				Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse(playerCPU), corev1.ResourceMemory: resource.MustParse(playerMemory)},
				Limits:   corev1.ResourceList{corev1.ResourceMemory: resource.MustParse(playerMemoryLimit)},
				Claims:   []corev1.ResourceClaim{{Name: sinkRequest, Request: sinkRequest}},
			},
			VolumeMounts: []corev1.VolumeMount{
				{Name: outboxVolume, MountPath: outboxPath, ReadOnly: true},
				{Name: archiveVolume, MountPath: archivePath, ReadOnly: true},
			},
		}},
		Volumes: []corev1.Volume{claimedVolume(outboxVolume, r.Spec.Outbox)},
	}
	if r.Spec.Archive == r.Spec.Outbox {
		// As in the archive's Job, two volumes of one claim can keep a pod from
		// starting.
		spec.Containers[0].VolumeMounts[1].Name = outboxVolume
	} else {
		spec.Volumes = append(spec.Volumes, claimedVolume(archiveVolume, r.Spec.Archive))
	}
	for _, taint := range []string{corev1.TaintNodeNotReady, corev1.TaintNodeUnreachable} {
		spec.Tolerations = append(spec.Tolerations, corev1.Toleration{Key: taint, Operator: corev1.TolerationOpExists, Effect: corev1.TaintEffectNoExecute})
	}
	return spec
}

// claimedVolume doesn't say readOnly itself. Some storage drivers then attach the
// volume read-only to the node, and the recorder there couldn't write. Only the
// mount in the container is read-only.
func claimedVolume(name string, of recording.Volume) corev1.Volume {
	return corev1.Volume{Name: name, VolumeSource: corev1.VolumeSource{
		PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: of.ClaimName},
	}}
}

// ensurePlayer creates the claim, unless the splitter has it already, and the
// Deployment.
func (o *operator) ensurePlayer(r *recording.Recorder, wish playerWish) (*waiting, error) {
	claim := newSinkClaim(r, wish.sinkWish)
	if taken, err := ensureOwned(o.claims, r, claim); taken != nil || err != nil {
		return taken, err
	}
	return o.ensureDeployment(r, newPlayerDeployment(r, o.images.recorder, wish, claim.Name))
}

func (o *operator) removePlayer(r *recording.Recorder) error {
	o.players.stop(r.Metadata.UID)
	if err := removeOwned(o.deployments, r, playerName(r)); err != nil {
		return fmt.Errorf("removing the player: %w", err)
	}
	return nil
}

// playerFailed is the state of a player that can't play.
const playerFailed = "failed"

// playerSaying is what the operator reads of a line of the player's state. A player
// sends twenty lines a second while a song plays. studio-control reads all of it.
type playerSaying struct {
	State   string `json:"state"`
	Message string `json:"message"`
}

func readPlayerSaying(line []byte) (playerSaying, error) {
	var state playerSaying
	return state, json.Unmarshal(line, &state)
}

func (s playerSaying) works() bool { return s.State != playerFailed }

func (s playerSaying) differs(next playerSaying) bool {
	return s.works() != next.works() || !s.works() && s.Message != next.Message
}
