package main

// The Broker kind, as the operator reads and writes it. The struct has
// every spec field and every status field. A write to the status
// subresource replaces the whole status, so a status field missing here
// would be erased by each write.

import (
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/mqtt-operator/mqtt"
)

const (
	brokerAPIVersion = "mqtt.liken.sh/v1alpha1"
	brokerKind       = "Broker"
)

var brokersResource = mqtt.BrokersResource

func brokersPath(namespace string) string {
	return "/apis/mqtt.liken.sh/v1alpha1/namespaces/" + namespace + "/brokers"
}

func brokerPath(namespace, name string) string {
	return brokersPath(namespace) + "/" + name
}

type condition = conditions.Condition

type broker struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata"`
	Spec              brokerSpec   `json:"spec"`
	Status            brokerStatus `json:"status,omitzero"`
}

func (b *broker) GetObjectMeta() informer.Meta { return &b.ObjectMeta }

// managed reports whether the operator runs the broker.
func (b *broker) managed() bool { return b.Spec.External == nil }

type brokerSpec struct {
	// The fields of a broker that the operator runs. Each is optional,
	// and the operator fills in its default, because a default in the
	// CRD would set the field on an external Broker too, and the CEL rule
	// refuses that.
	Port              *int32                       `json:"port,omitempty"`
	PlaintextPort     *int32                       `json:"plaintextPort,omitempty"`
	TLS               *brokerTLS                   `json:"tls,omitempty"`
	Resources         *corev1.ResourceRequirements `json:"resources,omitempty"`
	Image             string                       `json:"image,omitempty"`
	PriorityClassName string                       `json:"priorityClassName,omitempty"`
	Storage           *brokerStorage               `json:"storage,omitempty"`
	External          *externalBroker              `json:"external,omitempty"`
}

// brokerStorage is the volume of a managed broker's retained messages.
// Size is a Kubernetes quantity, and the operator parses it, so a value
// that an API server stored without the CRD's validation is refused as
// a setting and does not stop the decoding of the Broker.
type brokerStorage struct {
	Size             string `json:"size"`
	StorageClassName string `json:"storageClassName,omitempty"`
}

type brokerTLS struct {
	MinimumVersion    string   `json:"minimumVersion,omitempty"`
	KeyExchangeGroups []string `json:"keyExchangeGroups,omitempty"`
}

type externalBroker struct {
	Address               string                `json:"address"`
	CredentialsSecretName string                `json:"credentialsSecretName,omitempty"`
	CertificateAuthority  *certificateAuthority `json:"certificateAuthority,omitempty"`
}

type certificateAuthority struct {
	ConfigMapName string `json:"configMapName"`
	Key           string `json:"key,omitempty"`
}

type brokerStatus struct {
	ObservedGeneration int64          `json:"observedGeneration,omitempty"`
	Address            string         `json:"address,omitempty"`
	PlaintextAddress   string         `json:"plaintextAddress,omitempty"`
	TLS                *negotiatedTLS `json:"tls,omitempty"`
	TrustBundle        *trustBundle   `json:"trustBundle,omitempty"`
	Conditions         []condition    `json:"conditions,omitempty"`
}

// trustBundle is the type that the clients read, from the package that
// other components import.
type trustBundle = mqtt.TrustBundle

// negotiatedTLS is what the operator's last connection to an external
// Broker negotiated.
type negotiatedTLS struct {
	Version          string `json:"version"`
	KeyExchangeGroup string `json:"keyExchangeGroup"`
}

// The defaults of a managed broker. The mutual TLS listener uses the
// port that IANA registered for MQTT over TLS.
const (
	defaultPort           = 8883
	defaultMinimumVersion = "1.3"
)

// defaultKeyExchangeGroups are the hybrid groups of root plan 96, in the
// names that OpenSSL's Groups setting takes. Each one pairs ML-KEM with
// a classical exchange, so a connection stays secure while either half
// holds.
var defaultKeyExchangeGroups = []string{"X25519MLKEM768", "SecP256r1MLKEM768", "SecP384r1MLKEM1024"}

func (b *broker) port() int32 {
	if b.Spec.Port != nil {
		return *b.Spec.Port
	}
	return defaultPort
}

func (b *broker) minimumVersion() string {
	if b.Spec.TLS != nil && b.Spec.TLS.MinimumVersion != "" {
		return b.Spec.TLS.MinimumVersion
	}
	return defaultMinimumVersion
}

func (b *broker) keyExchangeGroups() []string {
	if b.Spec.TLS != nil && len(b.Spec.TLS.KeyExchangeGroups) > 0 {
		return b.Spec.TLS.KeyExchangeGroups
	}
	return defaultKeyExchangeGroups
}
