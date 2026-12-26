package main

// The pods of a session. The recorder's pod and the archive's Jobs run the
// same image with the same privileges, which are none.

import (
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"

	"github.com/liken-sh/liken/recording-operator/recording"
)

const (
	recorderContainer = "recorder"

	// recorderUser is the user and the group of the recorder's image.
	recorderUser = 1000

	// recorderGrace is how long the recorder has to end. After SIGTERM it
	// writes the audio that it still has in memory for up to 30 seconds.
	// The write that is running then, and the last sync, have to end too. On
	// a disk that stalled, a recorder took 47 seconds in all.
	recorderGrace = 60

	outboxVolume  = "outbox"
	outboxPath    = "/outbox"
	archiveVolume = "archive"
	archivePath   = "/archive"
	sessionVolume = "session"
)

// newRecorderPod returns the pod that records a session. It has a fixed
// name, so two copies of the operator can't create two.
//
// The restart policy is Always, because only spec.armed ends a session.
// The tolerations have no time limit. The interface exists on one node,
// so an eviction could only end the recording.
//
// midiClaim is the name of the claim for the ports, or empty for a pod
// without MIDI.
func newRecorderPod(r *recording.Recording, image, session, midiClaim string, ports []recording.Port) *pod {
	object := &pod{}
	object.APIVersion, object.Kind = "v1", "Pod"
	object.ObjectMeta = childMeta(r, componentRecorder, componentRecorder)
	object.Spec = sessionPod(r, image, session, "record")
	object.Spec.RestartPolicy = corev1.RestartPolicyAlways
	grace, claim := int64(recorderGrace), childName(r, claimSuffix)
	object.Spec.TerminationGracePeriodSeconds = &grace
	object.Spec.ResourceClaims = []corev1.PodResourceClaim{{Name: claimVolume, ResourceClaimName: &claim}}
	for _, taint := range []string{corev1.TaintNodeNotReady, corev1.TaintNodeUnreachable} {
		object.Spec.Tolerations = append(object.Spec.Tolerations, corev1.Toleration{
			Key: taint, Operator: corev1.TolerationOpExists, Effect: corev1.TaintEffectNoExecute,
		})
	}
	container := &object.Spec.Containers[0]
	container.Ports = []corev1.ContainerPort{{Name: "state", ContainerPort: statePort, Protocol: corev1.ProtocolTCP}}
	// The recorder allocates its buffer of 59 MiB when it starts.
	//
	// It uses little CPU time, but PipeWire's audio thread in it has to run
	// in each cycle, which is 21 ms long by default. Nothing keeps the audio
	// of a cycle that it misses. The request sets the container's weight in
	// the kernel's scheduler, and with a low weight the thread waits longer
	// than a cycle on a busy CPU. With realtime priority it wouldn't wait,
	// but the recorder has that only when the DeviceClass of the interface
	// allows it, so the request is for every other class. There is no CPU
	// limit, because a throttled recorder loses audio.
	container.Resources = corev1.ResourceRequirements{
		Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1"), corev1.ResourceMemory: resource.MustParse("128Mi")},
		Limits:   corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("256Mi")},
		Claims:   []corev1.ResourceClaim{{Name: claimVolume}},
	}
	if midiClaim != "" {
		object.Spec.ResourceClaims = append(object.Spec.ResourceClaims, corev1.PodResourceClaim{Name: midiVolume, ResourceClaimName: &midiClaim})
		for _, port := range distinct(ports) {
			container.Resources.Claims = append(container.Resources.Claims, corev1.ResourceClaim{Name: midiVolume, Request: port.Request})
		}
	}
	return object
}

// sessionPod returns what every pod of a session has: the recorder's image
// with one of its commands, the session file, and the outbox.
//
// fsGroup lets the recorder's user write to a new volume. With
// OnRootMismatch, the kubelet changes the ownership of the files only when
// the volume's root has another group, so it doesn't walk a large archive
// for every Job. The kubelet changes nothing on an NFS volume, so an
// export has to accept writes from this user.
//
// IfNotPresent lets a pod start on a machine that has the image while the
// registry can't be reached. Without it, Kubernetes would pull the tag
// latest again for every pod. The guide tells people to pin a version,
// because this policy keeps an old latest.
func sessionPod(r *recording.Recording, image, session, command string) corev1.PodSpec {
	yes, no, user := true, false, int64(recorderUser)
	change := corev1.FSGroupChangeOnRootMismatch
	return corev1.PodSpec{
		AutomountServiceAccountToken: &no,
		EnableServiceLinks:           &no,
		SecurityContext: &corev1.PodSecurityContext{
			RunAsUser: &user, RunAsGroup: &user, RunAsNonRoot: &yes, FSGroup: &user, FSGroupChangePolicy: &change,
			SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
		},
		Containers: []corev1.Container{{
			Name: recorderContainer, Image: image, ImagePullPolicy: corev1.PullIfNotPresent, Args: []string{command},
			SecurityContext: &corev1.SecurityContext{
				AllowPrivilegeEscalation: &no, ReadOnlyRootFilesystem: &yes,
				Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
			},
			VolumeMounts: []corev1.VolumeMount{
				{Name: sessionVolume, MountPath: sessionMountPath, ReadOnly: true},
				{Name: outboxVolume, MountPath: outboxPath},
			},
		}},
		Volumes: []corev1.Volume{
			{Name: sessionVolume, VolumeSource: corev1.VolumeSource{ConfigMap: &corev1.ConfigMapVolumeSource{
				LocalObjectReference: corev1.LocalObjectReference{Name: session},
			}}},
			{Name: outboxVolume, VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{
				ClaimName: r.Spec.Outbox.ClaimName,
			}}},
		},
	}
}

// unscheduled returns the scheduler's message for a pod that it can't
// place, and an empty string for any other pod.
func unscheduled(p *pod) string {
	for _, c := range p.Status.Conditions {
		if c.Type == corev1.PodScheduled && c.Status == corev1.ConditionFalse {
			return c.Message
		}
	}
	return ""
}

// recorderStatus returns the state of a pod's recorder container.
func recorderStatus(p *pod) corev1.ContainerStatus {
	for _, status := range p.Status.ContainerStatuses {
		if status.Name == recorderContainer {
			return status
		}
	}
	return corev1.ContainerStatus{}
}
