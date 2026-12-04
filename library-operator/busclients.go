package main

// The broker that the operator and its pods connect to (mqtt-operator plan
// 03). LIBRARY_BROKER names one Broker as <namespace>/<name>, and the
// operator watches it. Its status.address is the URL each client dials,
// and its status.trustBundle selects the ClusterTrustBundle of the CA
// that signed the broker's certificate.
//
// Each pod that connects gets the URL in its environment. For an mqtts://
// URL it also gets a podCertificate volume for the signer
// mqtt.liken.sh/client, a clusterTrustBundle volume of the broker's CA,
// and the ServiceAccount library-client, which may use the signer. The
// operator adds them to each pod it builds, so the builders only name the
// URL.

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
)

// The variable of the operator's Deployment that names its Broker.
const brokerVariable = "LIBRARY_BROKER"

// The signer of every client certificate, and the key type of a client's
// key, from mqtt-operator's plan 03.
const (
	mqttClientSigner  = "mqtt.liken.sh/client"
	mqttClientKeyType = "ECDSAP384"
)

// The volumes of a client pod, with the files that brokerdial.go reads.
const (
	brokerCertificateVolume = "mqtt-certificate"
	brokerTrustVolume       = "mqtt-trust"
)

// The reason of an object whose pod waits because the Broker does not
// exist or has no address.
const reasonBrokerUnavailable = "BrokerUnavailable"

// brokerName is the Broker that LIBRARY_BROKER names.
type brokerName struct{ namespace, name string }

func (n brokerName) String() string { return n.namespace + "/" + n.name }

// parseBrokerName reads <namespace>/<name>.
func parseBrokerName(value string) (brokerName, error) {
	namespace, name, found := strings.Cut(value, "/")
	if !found || namespace == "" || name == "" || strings.Contains(name, "/") {
		return brokerName{}, fmt.Errorf("%s is %q, want <namespace>/<name> of a Broker, such as liken-system/bus",
			brokerVariable, value)
	}
	return brokerName{namespace: namespace, name: name}, nil
}

// brokerState is what the operator read of its Broker: whether it
// exists, its URL, and the projection of its CA, which is nil when its
// status names no trust bundle.
type brokerState struct {
	found   bool
	address string
	trust   *ClusterTrustBundleProjection
}

// secureAddress reports an mqtts:// address. A URL's scheme is read in any
// case, as parseBrokerURL reads it.
func secureAddress(address string) bool {
	return len(address) >= len("mqtts://") && strings.EqualFold(address[:len("mqtts://")], "mqtts://")
}

// brokerTarget is the operator's Broker, which the watch sets and the
// operator's own client and each pass read.
type brokerTarget struct {
	name    brokerName
	mutex   sync.Mutex
	state   brokerState
	changed chan struct{}
}

func newBrokerTarget(name brokerName) *brokerTarget {
	return &brokerTarget{name: name, changed: make(chan struct{})}
}

// set stores the state, and answers whether it differs from the last.
// A change closes the channel that current answered, so the client
// dials the new address.
func (t *brokerTarget) set(state brokerState) bool {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	if reflect.DeepEqual(t.state, state) {
		return false
	}
	t.state = state
	close(t.changed)
	t.changed = make(chan struct{})
	return true
}

func (t *brokerTarget) current() (string, <-chan struct{}) {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	return t.state.address, t.changed
}

func (t *brokerTarget) snapshot() brokerState {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	return t.state
}

// connectsToBus reports whether a container names a broker in its
// environment: the bus clients of this operator, and the media browser,
// which reads media-operator's variable.
func connectsToBus(container *Container) bool {
	return slices.ContainsFunc(container.Env, func(variable EnvVar) bool {
		return variable.Name == busAddressVariable || variable.Name == mediaBusAddressVariable
	})
}

func podConnectsToBus(spec *PodSpec) bool {
	for _, containers := range [][]Container{spec.InitContainers, spec.Containers} {
		for index := range containers {
			if connectsToBus(&containers[index]) {
				return true
			}
		}
	}
	return false
}

// applyBus gives a pod that connects to an mqtts:// broker its
// certificate, the broker's CA, and the ServiceAccount library-client.
// Only the containers that connect mount the volumes. A pod of an
// mqtt:// broker needs only the URL, which its builder set.
func applyBus(spec *PodSpec, broker brokerState) {
	if !secureAddress(broker.address) || !podConnectsToBus(spec) {
		return
	}
	mounts := []VolumeMount{{Name: brokerCertificateVolume, MountPath: brokerCertificateDir, ReadOnly: true}}
	if broker.trust != nil {
		mounts = append(mounts, VolumeMount{Name: brokerTrustVolume, MountPath: brokerTrustDir, ReadOnly: true})
	}
	for _, containers := range [][]Container{spec.InitContainers, spec.Containers} {
		for index := range containers {
			if container := &containers[index]; connectsToBus(container) {
				container.VolumeMounts = append(slices.Clone(container.VolumeMounts), mounts...)
			}
		}
	}
	spec.Volumes = append(slices.Clone(spec.Volumes), Volume{Name: brokerCertificateVolume, Projected: &ProjectedVolumeSource{
		Sources: []VolumeProjection{{PodCertificate: &PodCertificateProjection{
			SignerName:           mqttClientSigner,
			KeyType:              mqttClientKeyType,
			CertificateChainPath: "tls.crt",
			KeyPath:              "tls.key",
		}}},
	}})
	if broker.trust != nil {
		trust := *broker.trust
		spec.Volumes = append(spec.Volumes, Volume{Name: brokerTrustVolume, Projected: &ProjectedVolumeSource{
			Sources: []VolumeProjection{{ClusterTrustBundle: &trust}},
		}})
	}
	spec.ServiceAccountName = clientAccountName
	// The pod's certificate needs no token, and a pod that the operator
	// builds holds no Kubernetes credential.
	noToken := false
	spec.AutomountServiceAccountToken = &noToken
}

// brokerBlocker is why no new client pod can start: the Broker does not
// exist, or has no address yet. It is empty while the Broker has one.
func (o *operator) brokerBlocker() blocker {
	switch {
	case o.broker.address != "":
		return blocker{}
	case !o.broker.found:
		return blocker{reason: reasonBrokerUnavailable, message: fmt.Sprintf(
			"the Broker %s that %s names does not exist, so the operator creates no pod that connects to it",
			o.brokerName, brokerVariable)}
	default:
		return blocker{reason: reasonBrokerUnavailable, message: fmt.Sprintf(
			"the Broker %s has no status.address yet, so the operator creates no pod that connects to it",
			o.brokerName)}
	}
}

// clientsBlocked answers why a pod that connects to the broker cannot
// start in the namespace now, or an empty blocker when it can. For an
// mqtts:// broker it stands the namespace's ServiceAccount first.
func (o *operator) clientsBlocked(ctx context.Context, namespace string) (blocker, error) {
	if blocked := o.brokerBlocker(); blocked.reason != "" {
		return blocked, nil
	}
	if !secureAddress(o.broker.address) {
		return blocker{}, nil
	}
	return o.standClientAccount(ctx, namespace)
}

// prepareBusClient gives a pod that connects to the broker what its
// connection needs, and answers false when the pod cannot start now. A
// pod that does not connect is left as it is.
func (o *operator) prepareBusClient(ctx context.Context, spec *PodSpec, namespace string) (bool, error) {
	if !podConnectsToBus(spec) || slices.ContainsFunc(spec.Volumes, func(volume Volume) bool {
		return volume.Name == brokerCertificateVolume
	}) {
		return true, nil
	}
	blocked, err := o.clientsBlocked(ctx, namespace)
	if err != nil || blocked.reason != "" {
		return false, err
	}
	applyBus(spec, o.broker)
	return true, nil
}

// errClientsBlocked is the answer of createJob for a Job whose pod
// connects to the broker while no such pod can start.
var errClientsBlocked = errors.New("the Job's pod connects to the broker, and no pod that connects can start now")
