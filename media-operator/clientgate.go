package main

// Each pod that the operator creates and that connects to the bus gets
// what its client needs: the Broker's address in MEDIA_BUS_ADDRESS and,
// for an mqtts:// address, a certificate from mqtt-operator's signer and
// the broker's CA. The kubelet writes both as projected volumes. A pod
// gets a certificate only when its ServiceAccount may use the signer, so
// each such pod runs as the ServiceAccount media-client of its
// namespace, which the operator creates with a RoleBinding to the
// ClusterRole mqtt-client. The certificate then names the component, as
// system:serviceaccount:<namespace>:media-client.
//
// The gate decides, once per namespace and pass, whether the operator
// may create such a pod. It may not while the Broker has no address, or
// while another writer owns an object named media-client. The BusReady
// condition of each Play, Player, and Remote reports the gate, and a
// pod that already runs keeps running.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/mqtt-operator/mqtt"
)

// clientServiceAccount is the ServiceAccount and the RoleBinding that
// the operator creates in each namespace with a client pod.
const clientServiceAccount = "media-client"

// The projected volumes of a client pod. The mount paths are the ones
// that busaddress.go and the media-screen crate read.
const (
	certificateVolumeName = "mqtt-certificate"
	trustVolumeName       = "mqtt-trust"
	clientKeyType         = "ECDSAP384"
)

// busClient is what a client pod needs to reach the broker. secured is
// true for an mqtts:// address.
type busClient struct {
	address string
	trust   *mqtt.TrustBundle
	secured bool
}

func (s busState) client() busClient {
	return busClient{address: s.address, trust: s.trust, secured: s.target != nil && s.target.tls != nil}
}

// connect adds to the pod the ServiceAccount and the volumes that the
// container's client reads, for an mqtts:// address. A pod for an
// mqtt:// address gets only the environment variable, which each
// builder sets.
func (c busClient) connect(spec *PodSpec, container *Container) {
	if !c.secured {
		return
	}
	spec.ServiceAccountName = clientServiceAccount
	spec.Volumes = append(spec.Volumes, Volume{
		Name: certificateVolumeName,
		Projected: &ProjectedVolumeSource{Sources: []VolumeProjection{{PodCertificate: &PodCertificateProjection{
			SignerName:           mqtt.SignerName,
			KeyType:              clientKeyType,
			CertificateChainPath: "tls.crt",
			KeyPath:              "tls.key",
		}}}},
	})
	container.VolumeMounts = append(container.VolumeMounts,
		VolumeMount{Name: certificateVolumeName, MountPath: certificateDirectory, ReadOnly: true})
	// An external Broker that names no CA has no trustBundle, and the
	// client checks it against the CAs of its image.
	if c.trust == nil {
		return
	}
	spec.Volumes = append(spec.Volumes, Volume{
		Name: trustVolumeName,
		Projected: &ProjectedVolumeSource{Sources: []VolumeProjection{{ClusterTrustBundle: &ClusterTrustBundleProjection{
			Name:          c.trust.Name,
			SignerName:    c.trust.SignerName,
			LabelSelector: c.trust.LabelSelector,
			Path:          "ca.crt",
		}}}},
	})
	container.VolumeMounts = append(container.VolumeMounts,
		VolumeMount{Name: trustVolumeName, MountPath: trustDirectory, ReadOnly: true})
}

// The BusReady condition of a Play, a Player, and a Remote, and its
// reasons.
const (
	busReadyCondition       = "BusReady"
	reasonBrokerAvailable   = "BrokerAvailable"
	reasonBrokerUnavailable = "BrokerUnavailable"
	reasonNameInUse         = "NameInUse"
	// The API server refused the create of the ServiceAccount or the
	// RoleBinding, and the pass tries again.
	reasonServiceAccountNotCreated = "ServiceAccountNotCreated"
)

// clientGate is the gate of one namespace. condition is BusReady, and
// open is true when the operator may create a client pod there.
type clientGate struct {
	open      bool
	condition conditions.Condition
}

// gateFor returns the gate of a namespace, once per pass. For an
// mqtts:// address it creates the namespace's ServiceAccount and
// RoleBinding when they are missing.
func (o *operator) gateFor(namespace string) clientGate {
	if gate, found := o.gates[namespace]; found {
		return gate
	}
	gate := o.decideGate(namespace)
	if o.gates == nil {
		o.gates = map[string]clientGate{}
	}
	o.gates[namespace] = gate
	return gate
}

func (o *operator) decideGate(namespace string) clientGate {
	state := o.busState
	if state.target == nil {
		return clientGate{condition: conditions.Condition{
			Type:    busReadyCondition,
			Status:  conditions.False,
			Reason:  reasonBrokerUnavailable,
			Message: state.unavailable + ", so the operator creates no pod that connects to the bus",
		}}
	}
	if state.client().secured {
		err := o.ensureClientAccount(namespace)
		var taken *nameInUseError
		switch {
		case errors.As(err, &taken):
			return clientGate{condition: conditions.Condition{
				Type:    busReadyCondition,
				Status:  conditions.False,
				Reason:  reasonNameInUse,
				Message: taken.Error() + ", so the operator creates no pod that connects to the bus. Delete it or rename it",
			}}
		case err != nil:
			return clientGate{condition: conditions.Condition{
				Type:    busReadyCondition,
				Status:  conditions.False,
				Reason:  reasonServiceAccountNotCreated,
				Message: fmt.Sprintf("Creating the ServiceAccount and the RoleBinding %s: %v", clientServiceAccount, err),
			}}
		}
	}
	return clientGate{open: true, condition: conditions.Condition{
		Type:    busReadyCondition,
		Status:  conditions.True,
		Reason:  reasonBrokerAvailable,
		Message: fmt.Sprintf("Pods connect to %s, the address of the Broker %s", state.address, state.broker),
	}}
}

// withBusReady returns list with the gate's condition set in it. held is
// the object's stored conditions, so the condition keeps its
// lastTransitionTime while its status is unchanged.
func withBusReady(list, held []conditions.Condition, gate clientGate, generation int64) []conditions.Condition {
	condition := gate.condition
	condition.ObservedGeneration = generation
	stored := append([]conditions.Condition(nil), held...)
	conditions.Set(&stored, condition)
	folded, _ := conditions.Find(stored, busReadyCondition)
	list = append([]conditions.Condition(nil), list...)
	conditions.Set(&list, folded)
	return list
}

// postedTransitions drops from moved a BusReady that appears for the
// first time as True. Every new object and every object at the first
// pass after an upgrade gets the condition, and an Event for each would
// say nothing that a person acts on. A BusReady that appears as False,
// and each later transition, still posts its Event.
func postedTransitions(held, moved []conditions.Condition) []conditions.Condition {
	if _, had := conditions.Find(held, busReadyCondition); had {
		return moved
	}
	var posted []conditions.Condition
	for _, condition := range moved {
		if condition.Type == busReadyCondition && condition.Status == conditions.True {
			continue
		}
		posted = append(posted, condition)
	}
	return posted
}

// The objects named media-client that the operator creates carry this
// label, so the operator can tell them from objects of another writer.
const (
	managedByLabel = "app.kubernetes.io/managed-by"
	managedByValue = "media-operator"
)

// nameInUseError is the error of an object named media-client that the
// operator did not create.
type nameInUseError struct {
	kind      string
	namespace string
}

func (e *nameInUseError) Error() string {
	return fmt.Sprintf("The %s %s in the namespace %s was not created by media-operator", e.kind, clientServiceAccount, e.namespace)
}

// clientObject is the metadata of a ServiceAccount or a RoleBinding.
type clientObject struct {
	APIVersion string     `json:"apiVersion"`
	Kind       string     `json:"kind"`
	Metadata   ObjectMeta `json:"metadata"`
	// AutomountServiceAccountToken is false on the ServiceAccount,
	// because a pod certificate needs no token.
	AutomountServiceAccountToken *bool     `json:"automountServiceAccountToken,omitempty"`
	RoleRef                      *roleRef  `json:"roleRef,omitempty"`
	Subjects                     []subject `json:"subjects,omitempty"`
}

type roleRef struct {
	APIGroup string `json:"apiGroup"`
	Kind     string `json:"kind"`
	Name     string `json:"name"`
}

type subject struct {
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
}

func serviceAccountsPath(namespace string) string {
	return "/api/v1/namespaces/" + namespace + "/serviceaccounts"
}

func roleBindingsPath(namespace string) string {
	return "/apis/rbac.authorization.k8s.io/v1/namespaces/" + namespace + "/rolebindings"
}

func clientServiceAccountObject(namespace string) clientObject {
	return clientObject{
		APIVersion:                   "v1",
		Kind:                         "ServiceAccount",
		Metadata:                     clientObjectMeta(namespace),
		AutomountServiceAccountToken: noServiceAccountToken(),
	}
}

func clientRoleBindingObject(namespace string) clientObject {
	return clientObject{
		APIVersion: "rbac.authorization.k8s.io/v1",
		Kind:       "RoleBinding",
		Metadata:   clientObjectMeta(namespace),
		RoleRef:    &roleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "ClusterRole", Name: mqtt.ClientClusterRole},
		Subjects:   []subject{{Kind: "ServiceAccount", Name: clientServiceAccount, Namespace: namespace}},
	}
}

func clientObjectMeta(namespace string) ObjectMeta {
	return ObjectMeta{
		Name:      clientServiceAccount,
		Namespace: namespace,
		Labels:    map[string]string{managedByLabel: managedByValue},
	}
}

// ensureClientAccount creates the ServiceAccount and the RoleBinding of
// a namespace when the view has neither. An object of that name that
// the operator did not create is left alone, and the error is a
// *nameInUseError.
func (o *operator) ensureClientAccount(namespace string) error {
	for _, want := range []struct {
		source objectSource
		path   string
		object clientObject
	}{
		{o.view.clientAccounts, serviceAccountsPath(namespace), clientServiceAccountObject(namespace)},
		{o.view.clientBindings, roleBindingsPath(namespace), clientRoleBindingObject(namespace)},
	} {
		if err := o.ensureClientObject(want.source, want.path, want.object); err != nil {
			return err
		}
	}
	return nil
}

func (o *operator) ensureClientObject(source objectSource, path string, want clientObject) error {
	namespace := want.Metadata.Namespace
	held, err := oneOf[clientObject](source, namespace+"/"+clientServiceAccount)
	if err == nil {
		return ownedClientObject(held, want.Kind, namespace)
	}
	if !errors.Is(err, apiclient.ErrNotFound) {
		return err
	}
	body, err := json.Marshal(want)
	if err != nil {
		return err
	}
	err = o.client.RequestJSON(http.MethodPost, path, body, nil)
	if errors.Is(err, apiclient.ErrConflict) {
		// The view lags the API server, or another writer created the
		// object, so the operator reads it to learn which.
		held, err := apiclient.Get[clientObject](o.client, path+"/"+clientServiceAccount)
		if err != nil {
			return err
		}
		return ownedClientObject(held, want.Kind, namespace)
	}
	if err != nil {
		return err
	}
	logLine(o.log, "namespace %s: created %s %s for the pods that connect to the bus", namespace, want.Kind, clientServiceAccount)
	return nil
}

func ownedClientObject(held *clientObject, kind, namespace string) error {
	if held.Metadata.Labels[managedByLabel] != managedByValue {
		return &nameInUseError{kind: kind, namespace: namespace}
	}
	return nil
}
