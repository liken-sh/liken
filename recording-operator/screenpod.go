package main

// What the operator creates for the screen of a Recorder.
//
// The two containers of the pod split one claim. The screen gets the
// monitor and the GPU, and control gets the keyboard. Only control has a
// token for the API server, because the other one runs the large libraries
// that draw.

import (
	"encoding/json"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/recording-operator/recording"
)

const (
	labelInstance = "app.kubernetes.io/instance"

	// annotationTemplate has a hash of the Deployment's spec as the operator
	// built it. The API server fills in defaults, so the stored spec never
	// equals the built one.
	annotationTemplate = recording.APIGroup + "/template-hash"

	controlContainer = "control"
	screenContainer  = "screen"

	// controlRole is the ClusterRole in deploy/rbac.yaml.
	controlRole = "recorder-control"

	// screenUser is the user of the screen's image. The liken driver lets
	// it read the keyboard and draw with the GPU.
	screenUser = 1000

	// These are the requests of the ResourceClaimTemplate that a person
	// writes.
	displayRequest  = "display"
	renderRequest   = "render"
	keyboardRequest = "keyboard"

	screenClaim = "devices"
	tokenVolume = "api-access"
	audioVolume = "audio-api-access"

	// windowGraceVariable is how many seconds the screen goes on without a
	// window, or with an old picture in it, before it starts again. A restart
	// of the compositor closes the window, and the program can't connect
	// again. After a lost GPU device or a call into the driver that hangs,
	// the compositor keeps showing the last picture. So this is also how long
	// the screen can say Ready while a session runs, and a longer time to
	// wait for a window makes that worse. Without the variable, the program
	// runs on in both cases (screen/src/harness/).
	windowGraceVariable = "IDLE_WINDOW_GRACE_SECONDS"
	windowGrace         = "15"

	// tunerCPU and tunerMemory are what control requests while it reads every
	// channel of the interface and looks for pitches. The container also reads
	// the space bar, which must not wait on a busy machine. The memory limit
	// stays, because the sound that control keeps is a few megabytes.
	tunerCPU    = "100m"
	tunerMemory = "64Mi"

	// screenGrace is how long the pod has to end. Neither program has
	// anything to save.
	screenGrace = 5

	// audio-api signs its own certificate, and publishes the authority as a
	// ClusterTrustBundle of this signer with this label.
	audioSigner         = audioDriver + "/api"
	audioAuthorityLabel = audioDriver + "/api-ca"

	// tokenLifetime is what the kubelet uses for the tokens that it mounts
	// by itself. It renews the token long before that.
	tokenLifetime = 3607
)

// screenName returns the name of the objects of a Recorder's screen, which
// is also the value of labelInstance.
func screenName(r *recording.Recorder) string {
	const suffix = "-" + componentScreen
	return shorten(r.Metadata.Name, maxChildName-len(suffix)) + suffix
}

func screenLabels(r *recording.Recorder) map[string]string {
	return map[string]string{labelManagedBy: componentName, labelComponent: componentScreen, labelInstance: screenName(r)}
}

func screenMeta(r *recording.Recorder) metav1.ObjectMeta {
	controller := true
	return metav1.ObjectMeta{
		Name: screenName(r), Namespace: r.Metadata.Namespace, Labels: screenLabels(r),
		OwnerReferences: []metav1.OwnerReference{{
			APIVersion: recording.APIVersion, Kind: recording.RecorderKind,
			Name: r.Metadata.Name, UID: types.UID(r.Metadata.UID), Controller: &controller,
		}},
	}
}

func newScreenAccount(r *recording.Recorder) *serviceAccount {
	no := false
	object := &serviceAccount{}
	object.APIVersion, object.Kind, object.ObjectMeta = "v1", "ServiceAccount", screenMeta(r)
	object.AutomountServiceAccountToken = &no
	return object
}

func newScreenBinding(r *recording.Recorder) *roleBinding {
	object := &roleBinding{}
	object.APIVersion, object.Kind, object.ObjectMeta = rbacv1.SchemeGroupVersion.String(), "RoleBinding", screenMeta(r)
	object.RoleRef = rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: controlRole}
	object.Subjects = []rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Name: screenName(r), Namespace: r.Metadata.Namespace}}
	return object
}

// newScreenDeployment returns the Deployment of the screen's pod. A second
// pod could not have the same monitor and keyboard, so an update stops the
// old pod first.
func newScreenDeployment(r *recording.Recorder, use images) *deployment {
	one, none := int32(1), int32(0)
	object := &deployment{}
	object.APIVersion, object.Kind, object.ObjectMeta = appsv1.SchemeGroupVersion.String(), "Deployment", screenMeta(r)
	object.Spec = appsv1.DeploymentSpec{
		Replicas:             &one,
		RevisionHistoryLimit: &none,
		Strategy:             appsv1.DeploymentStrategy{Type: appsv1.RecreateDeploymentStrategyType},
		Selector:             &metav1.LabelSelector{MatchLabels: screenLabels(r)},
		Template:             corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: screenLabels(r)}, Spec: screenPod(r, use)},
	}
	body, _ := json.Marshal(object.Spec)
	object.Annotations = map[string]string{annotationTemplate: digest(body)[:16]}
	return object
}

// screenPod tolerates an unreachable node without a time limit. The monitor
// and the keyboard are on that node, so a pod somewhere else could use
// neither, and the key has to work again as soon as the node is back.
func screenPod(r *recording.Recorder, use images) corev1.PodSpec {
	yes, no, user, grace := true, false, int64(screenUser), int64(screenGrace)
	spec := corev1.PodSpec{
		ServiceAccountName:            screenName(r),
		AutomountServiceAccountToken:  &no,
		EnableServiceLinks:            &no,
		TerminationGracePeriodSeconds: &grace,
		SecurityContext: &corev1.PodSecurityContext{
			RunAsUser: &user, RunAsGroup: &user, RunAsNonRoot: &yes,
			SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
		},
		ResourceClaims: []corev1.PodResourceClaim{{Name: screenClaim, ResourceClaimTemplateName: &r.Spec.Screen.ResourceClaimTemplateName}},
		Containers:     []corev1.Container{controlFor(r, use.own), screenFor(use.screen)},
		Volumes:        []corev1.Volume{{Name: tokenVolume, VolumeSource: corev1.VolumeSource{Projected: apiAccess()}}},
	}
	if r.Spec.Tunes() != nil {
		// Whoever reads this token can hear the room.
		control := &spec.Containers[0]
		control.Resources.Requests[corev1.ResourceCPU] = resource.MustParse(tunerCPU)
		control.Resources.Requests[corev1.ResourceMemory] = resource.MustParse(tunerMemory)
		control.VolumeMounts = append(control.VolumeMounts, corev1.VolumeMount{Name: audioVolume, MountPath: audioAccessDir, ReadOnly: true})
		spec.Volumes = append(spec.Volumes, corev1.Volume{Name: audioVolume, VolumeSource: corev1.VolumeSource{Projected: audioAccessVolume()}})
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

func controlFor(r *recording.Recorder, image string) corev1.Container {
	return corev1.Container{
		Name: controlContainer, Image: image, Args: []string{controlCommand},
		Env: []corev1.EnvVar{
			{Name: recorderNameVariable, Value: r.Metadata.Name},
			{Name: podNamespaceVariable, ValueFrom: &corev1.EnvVarSource{FieldRef: &corev1.ObjectFieldSelector{FieldPath: "metadata.namespace"}}},
		},
		Resources:    screenResources("10m", "32Mi", "128Mi", keyboardRequest),
		VolumeMounts: []corev1.VolumeMount{{Name: tokenVolume, MountPath: apiclient.ServiceAccountDir, ReadOnly: true}},
	}
}

func screenFor(image string) corev1.Container {
	return corev1.Container{
		Name: screenContainer, Image: image,
		Env:       []corev1.EnvVar{{Name: windowGraceVariable, Value: windowGrace}},
		Resources: screenResources("50m", "96Mi", "256Mi", displayRequest, renderRequest),
	}
}

// screenResources returns a container's requests, its limit of memory, and
// its part of the claim. There is no CPU limit, because a throttled
// program would answer the key late.
func screenResources(cpu, memory, limit string, requests ...string) corev1.ResourceRequirements {
	needs := corev1.ResourceRequirements{
		Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse(cpu), corev1.ResourceMemory: resource.MustParse(memory)},
		Limits:   corev1.ResourceList{corev1.ResourceMemory: resource.MustParse(limit)},
	}
	for _, request := range requests {
		needs.Claims = append(needs.Claims, corev1.ResourceClaim{Name: screenClaim, Request: request})
	}
	return needs
}

// apiAccess returns the files that the kubelet mounts into every container
// of a pod unless automountServiceAccountToken is false. As a volume, one
// container can have them alone.
func apiAccess() *corev1.ProjectedVolumeSource {
	lifetime := int64(tokenLifetime)
	return &corev1.ProjectedVolumeSource{Sources: []corev1.VolumeProjection{
		{ServiceAccountToken: &corev1.ServiceAccountTokenProjection{Path: "token", ExpirationSeconds: &lifetime}},
		{ConfigMap: &corev1.ConfigMapProjection{
			LocalObjectReference: corev1.LocalObjectReference{Name: "kube-root-ca.crt"},
			Items:                []corev1.KeyToPath{{Key: "ca.crt", Path: "ca.crt"}},
		}},
	}}
}

// audioAccessVolume returns the token for audio-api, and the authority that signs
// audio-api's certificate. The authority is optional, because a cluster
// without audio-api has none, and the key has to work there too. The kubelet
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
