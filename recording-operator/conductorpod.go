package main

// The pod of a conductor, which sends a MidiClock at the speed of the Sink.
//
// It has two containers. The conductor is a command of the recorder's image, and
// has the Sink and the clock's MIDI port. follow-clock (control/src/follow_clock) has the
// token for the API server, because the other one runs PipeWire's library. They
// talk through a socket in a volume that both have, as recorder/CONDUCTOR.md
// says.
//
// The pod is there as long as the Recorder has spec.clock, because a new one
// would take seconds to start. As with the player, it must never be in the way of
// a session.

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	resourceapi "k8s.io/api/resource/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/recording-operator/recording"
)

const (
	conductorContainer   = "conductor"
	followClockContainer = "follow-clock"
	followClockCommand   = "follow-clock"
	conductCommand       = "conduct"

	// conductorGrace is more than the conductor needs to send Stop.
	conductorGrace = 5

	// conductorPriority is the PriorityClass in deploy/priority.yaml, whose value
	// is below the 0 of a recorder's pod.
	conductorPriority = "recorder-conductor"

	// clockRequest is the claim's one request, and also the name that the pod
	// gives the claim. The driver of midi-operator makes the name of the
	// conductor's variable from it, MIDI_DEVICE_CLOCK.
	clockRequest = "clock"

	// midiProgramClass is the DeviceClass of midi-operator for the virtual ports.
	midiProgramClass = "midi-program"

	// conductorCPU is far more than the conductor uses. On a busy machine, the
	// request is its share of the time. A program of midi-operator that sends a
	// clock was up to 93 ms late with a request of 10m, so this is the one that it
	// has now.
	conductorCPU = "100m"

	conductorVolume = "conductor"
	conductorDir    = "/run/conductor"
	conductorSocket = conductorDir + "/clock.sock"
)

func conductorName(r *recording.Recorder) string {
	return shorten(r.Metadata.Name, maxChildName-len(componentConductor)-1) + "-" + componentConductor
}

func conductorMeta(r *recording.Recorder) metav1.ObjectMeta {
	meta := screenMeta(r)
	meta.Name = conductorName(r)
	meta.Labels = map[string]string{labelManagedBy: componentName, labelComponent: componentConductor, labelInstance: conductorName(r)}
	return meta
}

// newClockClaim requests the port that a program sends the MidiClock to. Its name
// has a hash of the request, because a claim can't change.
func newClockClaim(r *recording.Recorder, clock string) *resourceClaim {
	claim := &resourceClaim{}
	claim.APIVersion, claim.Kind = "resource.k8s.io/v1", "ResourceClaim"
	selector := fmt.Sprintf(`device.attributes["midi.liken.sh"].?clock.orValue("") == %s && device.attributes["midi.liken.sh"].?direction.orValue("") == "Destination"`, strconv.Quote(clock))
	claim.Spec.Devices.Requests = []resourceapi.DeviceRequest{portRequest(clockRequest, midiProgramClass, selector)}
	hash := hashOf(claim.Spec)
	claim.ObjectMeta = conductorMeta(r)
	claim.Name = shorten(r.Metadata.Name, maxChildName-len(componentConductor)-len(hash)-2) + "-" + componentConductor + "-" + hash
	return claim
}

func newConductorAccount(r *recording.Recorder) *serviceAccount {
	no := false
	object := &serviceAccount{}
	object.APIVersion, object.Kind, object.ObjectMeta = "v1", "ServiceAccount", conductorMeta(r)
	object.AutomountServiceAccountToken = &no
	return object
}

// newConductorRole lets follow-clock read this one Recorder. For a list and a
// watch, the API server takes the name from the field selector metadata.name.
func newConductorRole(r *recording.Recorder) *role {
	object := &role{}
	object.APIVersion, object.Kind, object.ObjectMeta = rbacv1.SchemeGroupVersion.String(), "Role", conductorMeta(r)
	object.Rules = []rbacv1.PolicyRule{{
		APIGroups: []string{recording.APIGroup}, Resources: []string{"recorders"}, ResourceNames: []string{r.Metadata.Name}, Verbs: []string{"list", "watch"},
	}}
	return object
}

func newConductorBinding(r *recording.Recorder) *roleBinding {
	object := &roleBinding{}
	object.APIVersion, object.Kind, object.ObjectMeta = rbacv1.SchemeGroupVersion.String(), "RoleBinding", conductorMeta(r)
	object.RoleRef = rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: conductorName(r)}
	object.Subjects = []rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Name: conductorName(r), Namespace: r.Metadata.Namespace}}
	return object
}

// newConductorDeployment returns the Deployment of the conductor. An update stops
// the old pod first, because only one claim can have the clock's port.
func newConductorDeployment(r *recording.Recorder, use images, sink, clock string) *deployment {
	one, none := int32(1), int32(0)
	object := &deployment{}
	object.APIVersion, object.Kind, object.ObjectMeta = appsv1.SchemeGroupVersion.String(), "Deployment", conductorMeta(r)
	object.Spec = appsv1.DeploymentSpec{
		Replicas:             &one,
		RevisionHistoryLimit: &none,
		Strategy:             appsv1.DeploymentStrategy{Type: appsv1.RecreateDeploymentStrategyType},
		Selector:             &metav1.LabelSelector{MatchLabels: object.Labels},
		Template:             corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: object.Labels}, Spec: conductorPod(r, use, sink, clock)},
	}
	body, _ := json.Marshal(object.Spec)
	object.Annotations = map[string]string{annotationTemplate: digest(body)[:16]}
	return object
}

// conductorPod tolerates an unreachable node without a time limit, because the
// Sink and the clock are on that node. The clock goes on there without the API
// server.
func conductorPod(r *recording.Recorder, use images, sink, clock string) corev1.PodSpec {
	yes, no, user, grace := true, false, int64(recorderUser), int64(conductorGrace)
	spec := corev1.PodSpec{
		ServiceAccountName:            conductorName(r),
		AutomountServiceAccountToken:  &no,
		EnableServiceLinks:            &no,
		TerminationGracePeriodSeconds: &grace,
		PriorityClassName:             conductorPriority,
		SecurityContext: &corev1.PodSecurityContext{
			RunAsUser: &user, RunAsGroup: &user, RunAsNonRoot: &yes,
			SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
		},
		ResourceClaims: []corev1.PodResourceClaim{{Name: sinkRequest, ResourceClaimName: &sink}, {Name: clockRequest, ResourceClaimName: &clock}},
		Containers:     []corev1.Container{followClockFor(r, use.control), conductorFor(use.recorder)},
		Volumes: []corev1.Volume{
			{Name: conductorVolume, VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}},
			{Name: tokenVolume, VolumeSource: corev1.VolumeSource{Projected: apiAccess()}},
		},
	}
	for _, taint := range []string{corev1.TaintNodeNotReady, corev1.TaintNodeUnreachable} {
		spec.Tolerations = append(spec.Tolerations, corev1.Toleration{Key: taint, Operator: corev1.TolerationOpExists, Effect: corev1.TaintEffectNoExecute})
	}
	for index := range spec.Containers {
		spec.Containers[index].ImagePullPolicy = corev1.PullIfNotPresent
		spec.Containers[index].SecurityContext = &corev1.SecurityContext{
			AllowPrivilegeEscalation: &no, ReadOnlyRootFilesystem: &yes,
			Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
		}
	}
	return spec
}

func followClockFor(r *recording.Recorder, image string) corev1.Container {
	return corev1.Container{
		Name: followClockContainer, Image: image, Args: []string{followClockCommand},
		Env: []corev1.EnvVar{
			{Name: recorderNameVariable, Value: r.Metadata.Name},
			{Name: podNamespaceVariable, ValueFrom: &corev1.EnvVarSource{FieldRef: &corev1.ObjectFieldSelector{FieldPath: "metadata.namespace"}}},
		},
		Ports:     []corev1.ContainerPort{{Name: "state", ContainerPort: statePort, Protocol: corev1.ProtocolTCP}},
		Resources: screenResources("10m", "32Mi", "128Mi"),
		VolumeMounts: []corev1.VolumeMount{
			{Name: conductorVolume, MountPath: conductorDir},
			{Name: tokenVolume, MountPath: apiclient.ServiceAccountDir, ReadOnly: true},
		},
	}
}

// conductorFor has no limit for the processor, because a throttled conductor
// would send its ticks late.
func conductorFor(image string) corev1.Container {
	resources := screenResources(conductorCPU, "16Mi", "64Mi")
	resources.Claims = []corev1.ResourceClaim{{Name: sinkRequest, Request: sinkRequest}, {Name: clockRequest, Request: clockRequest}}
	return corev1.Container{
		Name: conductorContainer, Image: image, Args: []string{conductCommand, "--socket", conductorSocket},
		Resources:    resources,
		VolumeMounts: []corev1.VolumeMount{{Name: conductorVolume, MountPath: conductorDir}},
	}
}

// ensureConductor creates the claims, the access, and the Deployment.
func (o *operator) ensureConductor(r *recording.Recorder, wish conductorWish) (*waiting, error) {
	if !o.watched.roles.Synced() {
		if o.watched.refusedRoles.Load() {
			return &waiting{reasonAccessMissing, "The operator may not read Roles, so nobody can start the clock. Apply the operator's manifests of this release"}, nil
		}
		return &waiting{reasonConductorStarting, "The API server hasn't answered about the Roles yet"}, nil
	}
	sink, clock := newSinkClaim(r, wish.sinkWish), newClockClaim(r, wish.clock)
	for _, claim := range []*resourceClaim{sink, clock} {
		if taken, err := ensureOwned(o.claims, r, claim); taken != nil || err != nil {
			return taken, err
		}
	}
	if taken, err := ensureOwned(o.serviceAccounts, r, newConductorAccount(r)); taken != nil || err != nil {
		return taken, err
	}
	if taken, err := ensureOwned(o.roles, r, newConductorRole(r)); taken != nil || err != nil {
		return taken, err
	}
	if taken, err := ensureOwned(o.roleBindings, r, newConductorBinding(r)); taken != nil || err != nil {
		return taken, err
	}
	return o.ensureDeployment(r, newConductorDeployment(r, o.images, sink.Name, clock.Name))
}

// conductorClaims returns the names of both claims.
func conductorClaims(r *recording.Recorder, wish conductorWish) []string {
	return []string{newSinkClaim(r, wish.sinkWish).Name, newClockClaim(r, wish.clock).Name}
}

func (o *operator) removeConductor(r *recording.Recorder) error {
	o.conductors.stop(r.Metadata.UID)
	name := conductorName(r)
	err := errors.Join(removeOwned(o.deployments, r, name), removeOwned(o.roleBindings, r, name), removeOwned(o.serviceAccounts, r, name))
	if o.watched.roles.Synced() {
		// An operator with the manifests of an earlier release has made none.
		err = errors.Join(err, removeOwned(o.roles, r, name))
	}
	if err != nil {
		return fmt.Errorf("removing the conductor: %w", err)
	}
	return nil
}
