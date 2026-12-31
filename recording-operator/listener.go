package main

// The listener of a Recorder, a pod that reads the MIDI ports of the Studio's keyboards, so
// that the screen can show the notes and the pads can do what keys do. It writes nothing. It
// is a pod of its own, because a pod that claims an unplugged keyboard can't start, and the
// screen and the space bar must not depend on one. The Sequencers have a listener of their
// own (sequencerlistener.go), with the same program and the same form of the pod.

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	resourceapi "k8s.io/api/resource/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

const (
	listenCommand = "listen"

	// listenPortsVariable has a comma between the ports. Each one is the
	// name of a request, an equals sign, and the variable with its device.
	listenPortsVariable = "LISTEN_PORTS"

	listenerGrace = 5
)

// heardPort is a port that the listener reads. Two instruments that are
// played from one keyboard share it.
type heardPort struct {
	request, class, selector, node string
	// midiPort is the MidiPort that the selector finds now.
	midiPort string
	// plays has the names of the instruments, and names what each of them
	// calls the port.
	plays, names []string
}

// heardPorts returns the ports whose notes play the instruments of a
// Studio. A port that isn't there has no node. The names of the requests
// don't depend on which ports are there, and control derives them from the
// Studio too.
func heardPorts(instruments []studio.InstrumentStatus) []heardPort {
	names := requestNames{}
	var ports []heardPort
	for _, instrument := range instruments {
		for _, port := range instrument.Ports {
			if port.Role != studio.RolePlayedFrom {
				continue
			}
			at := slices.IndexFunc(ports, func(p heardPort) bool { return p.class == port.Class && p.selector == port.Selector })
			if at < 0 {
				at = len(ports)
				ports = append(ports, heardPort{request: names.next(port.Name), class: port.Class, selector: port.Selector})
				if port.MidiPort != "" {
					ports[at].midiPort, ports[at].node = port.MidiPort, port.Node
				}
			}
			ports[at].plays = append(ports[at].plays, instrument.Name)
			ports[at].names = append(ports[at].names, port.Name)
		}
	}
	return ports
}

// claimable returns the ports that one pod can have now. A claim gets
// devices of one machine. That is node, or with an empty one, the machine of the
// first port that is there. away has the names of the others.
func claimable(ports []heardPort, node string) (here []heardPort, away []string) {
	for _, port := range ports {
		if node == "" {
			node = port.node
		}
		if port.node == "" || port.node != node {
			away = append(away, port.request)
			continue
		}
		here = append(here, port)
	}
	return here, away
}

// listenerName is the name of the Deployment. component says which of the two
// listeners it is.
func listenerName(r *recording.Recorder, component string) string {
	return shorten(r.Metadata.Name, maxChildName-len(component)-1) + "-" + component
}

func listenerMeta(r *recording.Recorder, component, name string) metav1.ObjectMeta {
	meta := screenMeta(r)
	meta.Name, meta.Labels = name, listenerLabels(r, component)
	return meta
}

func listenerLabels(r *recording.Recorder, component string) map[string]string {
	return map[string]string{labelManagedBy: componentName, labelComponent: component, labelInstance: listenerName(r, component)}
}

// newListenerClaim requests the ports. Its name has a hash of them, because
// a claim can't change. The MidiPorts are in the hash too: somebody can put another
// keyboard in the place of one, and an allocated claim keeps the device that is gone.
func newListenerClaim(r *recording.Recorder, ports []heardPort) *resourceClaim {
	claim := &resourceClaim{}
	claim.APIVersion, claim.Kind = "resource.k8s.io/v1", "ResourceClaim"
	var found []string
	for _, port := range ports {
		claim.Spec.Devices.Requests = append(claim.Spec.Devices.Requests, portRequest(port.request, port.class, port.selector))
		found = append(found, port.midiPort)
	}
	claim.ObjectMeta = listenerMeta(r, componentListener, listenerClaimName(r, componentListener, hashOf([]any{claim.Spec, found})))
	return claim
}

func listenerClaimName(r *recording.Recorder, component, hash string) string {
	return shorten(r.Metadata.Name, maxChildName-len(component)-len(hash)-2) + "-" + component + "-" + hash
}

// newListenerDeployment returns the Deployment of a listener. An update
// stops the old pod first, so that two pods never hold a virtual cable
// each. A machine has four of them by default.
func newListenerDeployment(r *recording.Recorder, component, image string, claim *resourceClaim) *deployment {
	one, none := int32(1), int32(0)
	object := &deployment{}
	object.APIVersion, object.Kind, object.ObjectMeta = appsv1.SchemeGroupVersion.String(), "Deployment", listenerMeta(r, component, listenerName(r, component))
	object.Spec = appsv1.DeploymentSpec{
		Replicas:             &one,
		RevisionHistoryLimit: &none,
		Strategy:             appsv1.DeploymentStrategy{Type: appsv1.RecreateDeploymentStrategyType},
		Selector:             &metav1.LabelSelector{MatchLabels: listenerLabels(r, component)},
		Template: corev1.PodTemplateSpec{
			ObjectMeta: metav1.ObjectMeta{Labels: listenerLabels(r, component)},
			Spec:       listenerPod(image, claim.Name, claim.Spec.Devices.Requests),
		},
	}
	if component == componentSequencerListener {
		// Without a class, it would take the place of the conductor or of a Sequencer
		// on a full node.
		object.Spec.Template.Spec.PriorityClassName = conductorPriority
	}
	body, _ := json.Marshal(object.Spec)
	object.Annotations = map[string]string{annotationTemplate: digest(body)[:16]}
	return object
}

// listenerPod has no token, no volume, and no privileges. The ports are on
// one machine, so it tolerates an unreachable node as the screen does.
func listenerPod(image, claim string, requests []resourceapi.DeviceRequest) corev1.PodSpec {
	yes, no, user, grace := true, false, int64(recorderUser), int64(listenerGrace)
	container := corev1.Container{
		Name: recorderContainer, Image: image, ImagePullPolicy: corev1.PullIfNotPresent, Args: []string{listenCommand},
		Ports: []corev1.ContainerPort{{Name: "notes", ContainerPort: statePort, Protocol: corev1.ProtocolTCP}},
		SecurityContext: &corev1.SecurityContext{
			AllowPrivilegeEscalation: &no, ReadOnlyRootFilesystem: &yes,
			Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
		},
		Resources: screenResources("10m", "8Mi", "32Mi"),
	}
	var listens []string
	for _, request := range requests {
		listens = append(listens, request.Name+"="+deviceVariable(request.Name))
		container.Resources.Claims = append(container.Resources.Claims, corev1.ResourceClaim{Name: midiVolume, Request: request.Name})
	}
	container.Env = []corev1.EnvVar{{Name: listenPortsVariable, Value: strings.Join(listens, ",")}}
	spec := corev1.PodSpec{
		AutomountServiceAccountToken: &no, EnableServiceLinks: &no, TerminationGracePeriodSeconds: &grace,
		SecurityContext: &corev1.PodSecurityContext{
			RunAsUser: &user, RunAsGroup: &user, RunAsNonRoot: &yes,
			SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
		},
		ResourceClaims: []corev1.PodResourceClaim{{Name: midiVolume, ResourceClaimName: &claim}},
		Containers:     []corev1.Container{container},
	}
	for _, taint := range []string{corev1.TaintNodeNotReady, corev1.TaintNodeUnreachable} {
		spec.Tolerations = append(spec.Tolerations, corev1.Toleration{Key: taint, Operator: corev1.TolerationOpExists, Effect: corev1.TaintEffectNoExecute})
	}
	return spec
}

// ensureListener creates the claim and the Deployment for these ports, and
// removes the claims for earlier ones.
func (o *operator) ensureListener(r *recording.Recorder, ports []heardPort) (*waiting, error) {
	claim := newListenerClaim(r, ports)
	if taken, err := ensureOwned(o.claims, r, claim); taken != nil || err != nil {
		return taken, err
	}
	if taken, err := o.ensureDeployment(r, newListenerDeployment(r, componentListener, o.images.recorder, claim)); taken != nil || err != nil {
		return taken, err
	}
	return nil, o.removeClaims(r, componentListener, claim.Name)
}

func (o *operator) removeListener(r *recording.Recorder, component string) error {
	if err := removeOwned(o.deployments, r, listenerName(r, component)); err != nil {
		return fmt.Errorf("removing the %s: %w", component, err)
	}
	return o.removeClaims(r, component)
}

// removeClaims deletes the claims of a Recorder with the label of a component,
// but the ones that are still needed. Kubernetes keeps a claim until no pod uses
// it.
func (o *operator) removeClaims(r *recording.Recorder, component string, but ...string) error {
	for _, each := range informer.CachedList[resourceClaim](o.watched.claims.View()) {
		if slices.Contains(but, each.Name) || each.Labels[labelComponent] != component || !ownedBy(&each, r.Metadata.UID) || each.DeletionTimestamp != nil {
			continue
		}
		if err := o.claims.remove(each.ObjectMeta, metav1.DeletePropagationBackground); err != nil && !apiclient.Stale(err) {
			return fmt.Errorf("deleting the ResourceClaim %s of the %s: %w", each.Name, component, err)
		}
	}
	return nil
}
