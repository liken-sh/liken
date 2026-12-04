// Package mqtt has the Go types of the mqtt.liken.sh API that the
// clients of a Broker read. A client operator, such as media-operator or
// library-operator, watches the one Broker that its setting names, and
// reads two fields of its status: the URL that a client dials, and the
// clusterTrustBundle projection that gives a pod the CA of the broker's
// certificate. mqtt-operator writes the same fields through these
// types, so a field cannot change in one place and not the other.
package mqtt

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// The group and version of the Broker kind, and its resource.
var (
	GroupVersion    = schema.GroupVersion{Group: "mqtt.liken.sh", Version: "v1alpha1"}
	BrokersResource = GroupVersion.WithResource("brokers")
)

// SignerName is the signer of every client certificate. A pod that
// connects to a Broker mounts a podCertificate volume for it.
const SignerName = "mqtt.liken.sh/client"

// ClientClusterRole is the ClusterRole that grants use of the signer. A
// pod receives a certificate only when its ServiceAccount is bound to
// it, and a client operator binds the ServiceAccount of its pods with a
// RoleBinding in each namespace.
const ClientClusterRole = "mqtt-client"

// Broker is the part of a Broker that a client reads. It has no spec,
// because a client reads only the status. A client never writes a
// Broker, so the missing fields are never erased.
type Broker struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata"`
	Status            BrokerStatus `json:"status,omitzero"`
}

// BrokerStatus has the two fields of a Broker's status that a client
// reads.
type BrokerStatus struct {
	// Address is the URL that a client dials: mqtts:// for a managed
	// Broker and for an external one with TLS, and mqtt:// for an
	// external one in plaintext. It is empty until the operator has
	// read the Broker. It is also empty while an external Broker names
	// a CA that mqtt-operator has not published in a
	// ClusterTrustBundle, so a client waits and never checks that
	// broker against the CAs of its own image.
	Address string `json:"address,omitempty"`
	// TrustBundle selects the CA of the broker's certificate. When
	// Address is set, a nil TrustBundle means only that the Broker is
	// an external mqtts:// Broker that names no CA, whose clients check
	// the broker against the CAs of their own image.
	TrustBundle *TrustBundle `json:"trustBundle,omitempty"`
}

// TrustBundle has the fields of a clusterTrustBundle projection that
// select the CA of the broker's certificate, so a client operator copies
// them into its pods' projection: SignerName and LabelSelector for a
// managed Broker, and Name for an external one.
type TrustBundle struct {
	Name          string                `json:"name,omitempty"`
	SignerName    string                `json:"signerName,omitempty"`
	LabelSelector *metav1.LabelSelector `json:"labelSelector,omitempty"`
}
