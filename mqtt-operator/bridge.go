package main

// The Bridge kind, as the operator reads and writes it. A Bridge
// connects a managed Broker, the local end, to a second Broker, the
// remote end. Mosquitto runs the bridge inside the local end's pod, so
// the operator writes the bridge into the local end's configuration and
// reads its state from the local end. The struct has every spec field
// and every status field, because a write to the status subresource
// replaces the whole status.

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/liken-sh/liken/kubernetes/informer"
)

const bridgeKind = "Bridge"

var bridgesResource = schema.GroupVersionResource{Group: "mqtt.liken.sh", Version: "v1alpha1", Resource: "bridges"}

func bridgePath(namespace, name string) string {
	return "/apis/mqtt.liken.sh/v1alpha1/namespaces/" + namespace + "/bridges/" + name
}

type bridge struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata"`
	Spec              bridgeSpec   `json:"spec"`
	Status            bridgeStatus `json:"status,omitzero"`
}

func (b *bridge) GetObjectMeta() informer.Meta { return &b.ObjectMeta }

type bridgeSpec struct {
	Local  bridgeLocal   `json:"local"`
	Remote bridgeRemote  `json:"remote"`
	Topics []bridgeTopic `json:"topics"`
}

type bridgeLocal struct {
	BrokerName string `json:"brokerName"`
}

type bridgeRemote struct {
	BrokerName string `json:"brokerName"`
	Namespace  string `json:"namespace,omitempty"`
}

// bridgeTopic is one topic line. The CRD fills in the defaults of
// direction and qos, and the operator fills them in again for an object
// that skipped the CRD's defaulting.
type bridgeTopic struct {
	Pattern      string `json:"pattern"`
	Direction    string `json:"direction,omitempty"`
	QoS          *int32 `json:"qos,omitempty"`
	LocalPrefix  string `json:"localPrefix,omitempty"`
	RemotePrefix string `json:"remotePrefix,omitempty"`
}

type bridgeStatus struct {
	ObservedGeneration int64  `json:"observedGeneration,omitempty"`
	ClientID           string `json:"clientID,omitempty"`
	// Connection is the bridge's connection name in Mosquitto's
	// configuration, which the Connected condition is about.
	Connection string      `json:"connection,omitempty"`
	Conditions []condition `json:"conditions,omitempty"`
}

// The directions of a topic, in the API's words.
const (
	directionOut  = "Out"
	directionIn   = "In"
	directionBoth = "Both"
)

// remoteNamespace is the namespace of the remote end, which is the
// Bridge's own namespace when the spec names none.
func (b *bridge) remoteNamespace() string {
	if b.Spec.Remote.Namespace != "" {
		return b.Spec.Remote.Namespace
	}
	return b.Namespace
}

// bridgeClientID is the client identifier that the bridge sends to the
// remote end. It is stable for the life of the Bridge, so an external
// broker's access rules can name it. The start of the UID keeps two
// clusters with a Bridge of the same namespace and name from taking
// each other's session on one broker.
func bridgeClientID(b *bridge) string {
	uid := string(b.UID)
	if len(uid) > 8 {
		uid = uid[:8]
	}
	return b.Namespace + "." + b.Name + "." + uid
}

// conditionConnected says whether Mosquitto in the local end's pod
// reports the bridge's connection open.
const conditionConnected = "Connected"

// The reasons of the Connected condition. Connected, Connecting,
// CredentialsUnavailable, and CertificateAuthorityUnavailable have the
// meaning they have in a Broker's Reachable condition (external.go).
const (
	reasonDisconnected      = "Disconnected"
	reasonStateUnavailable  = "StateUnavailable"
	reasonLocalNotManaged   = "LocalNotManaged"
	reasonRemoteUnavailable = "RemoteUnavailable"
	reasonRemoteNotAllowed  = "RemoteNotAllowed"
	reasonRemoteIsLocal     = "RemoteIsLocal"
	reasonLoop              = "Loop"
)
