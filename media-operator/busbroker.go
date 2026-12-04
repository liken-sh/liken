package main

// The operator finds the bus through one Broker of mqtt-operator, which
// MEDIA_BROKER names as <namespace>/<name>. The operator watches that
// Broker by its name, and each pass reads two fields of its status:
// status.address, the URL that every client dials, and
// status.trustBundle, which selects the ClusterTrustBundles with the CA
// of the broker's certificate.
//
// When the address or the trust changes, the pass gives the operator's
// own client the new target, and the client closes its connection and
// dials it. The pods that the operator builds get the new values, so the
// template hash of each long-lived pod changes and the pass replaces it
// (persistent.go). A playback pod keeps its values until its run ends.
//
// While the Broker does not exist or has no address, the operator's
// client dials nothing, and the operator creates no pod that connects to
// the bus (clientgate.go).

import (
	"bytes"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/mqtt-operator/mqtt"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// brokerVariable names the Broker of the bus as <namespace>/<name>. The
// base sets liken-system/bus.
const brokerVariable = "MEDIA_BROKER"

// readBrokerSetting reads MEDIA_BROKER through lookup. It refuses to
// read it while MEDIA_BUS_ADDRESS is set, because that variable named a
// broker in an older release. An install that set it for a broker of its
// own would otherwise move to the Broker of the base with no message.
func readBrokerSetting(lookup func(string) (string, bool)) (brokerReference, error) {
	if old, set := lookup(busAddressVariable); set {
		return brokerReference{}, fmt.Errorf("%s is %q, but media-operator takes the bus address from the Broker that %s names, such as liken-system/bus. "+
			"Remove %s from the media-operator Deployment. For a broker of your own, declare an external Broker and name it in %s",
			busAddressVariable, old, brokerVariable, busAddressVariable, brokerVariable)
	}
	value, _ := lookup(brokerVariable)
	return parseBrokerReference(value)
}

// brokerReference is the namespace and name of the Broker.
type brokerReference struct {
	namespace string
	name      string
}

func (r brokerReference) String() string { return r.namespace + "/" + r.name }

// parseBrokerReference reads the value of MEDIA_BROKER.
func parseBrokerReference(value string) (brokerReference, error) {
	namespace, name, found := strings.Cut(value, "/")
	if !found || namespace == "" || name == "" || strings.Contains(name, "/") {
		return brokerReference{}, fmt.Errorf("%s is %q; write it as <namespace>/<name> of a Broker, such as liken-system/bus", brokerVariable, value)
	}
	return brokerReference{namespace: namespace, name: name}, nil
}

// busState is what one pass read of the Broker. target is nil and
// unavailable says why while the operator has no broker to dial.
type busState struct {
	broker      brokerReference
	address     string
	trust       *mqtt.TrustBundle
	target      *busTarget
	unavailable string
}

// readBusState reads the Broker from the view.
func (o *operator) readBusState() busState {
	state := busState{broker: o.broker}
	broker, err := oneOf[mqtt.Broker](o.view.brokers, o.broker.String())
	switch {
	case errors.Is(err, apiclient.ErrNotFound):
		state.unavailable = fmt.Sprintf("The Broker %s that %s names does not exist", o.broker, brokerVariable)
		return state
	case err != nil:
		state.unavailable = fmt.Sprintf("Reading the Broker %s: %v", o.broker, err)
		return state
	case broker.Status.Address == "":
		state.unavailable = fmt.Sprintf("The Broker %s has no status.address yet", o.broker)
		return state
	}
	target, err := parseBusAddressWith(broker.Status.Address, filePair(certificateFile, keyFile), o.trustRoots(broker.Status.TrustBundle))
	if err != nil {
		state.unavailable = fmt.Sprintf("The status.address of the Broker %s: %v", o.broker, err)
		return state
	}
	state.address, state.trust, state.target = broker.Status.Address, broker.Status.TrustBundle, target
	return state
}

// key identifies the address and the trust, so the pass retargets the
// client only when either changes.
func (s busState) key() string {
	trust, _ := json.Marshal(s.trust)
	return s.address + " " + string(trust)
}

// followBroker reads the Broker and, when its address or its trust
// changed since the last pass, gives the client the new target.
func (o *operator) followBroker() {
	state := o.readBusState()
	o.busState = state
	if o.busFollowed && state.key() == o.busTargetKey {
		return
	}
	o.busFollowed, o.busTargetKey = true, state.key()
	o.bus.Retarget(state.target)
	if state.target == nil {
		logLine(o.log, "media.liken.sh: the bus has no broker to dial: %s", state.unavailable)
		return
	}
	logLine(o.log, "media.liken.sh: dialing %s, the address of the Broker %s", state.address, state.broker)
}

// The ClusterTrustBundle API of Kubernetes.
const clusterTrustBundlesPath = "/apis/certificates.k8s.io/v1/clustertrustbundles"

type clusterTrustBundle struct {
	Spec struct {
		TrustBundle string `json:"trustBundle"`
	} `json:"spec"`
}

type clusterTrustBundleList struct {
	Items []clusterTrustBundle `json:"items"`
}

// trustRoots returns the reader of the CAs that trust selects. The
// operator reads them from the API server at each connection, because a
// static projection in its own Deployment could not follow a change of
// the Broker's trust. A Broker with no trustBundle is external with no
// CA of its own, and the client checks it against the CAs of the
// operator's image.
func (o *operator) trustRoots(trust *mqtt.TrustBundle) func() (*x509.CertPool, error) {
	if trust == nil {
		return func() (*x509.CertPool, error) { return nil, nil }
	}
	selected := *trust
	return func() (*x509.CertPool, error) {
		bundle, err := readTrustBundles(o.client, selected)
		if err != nil {
			return nil, fmt.Errorf("reading the broker's CA: %w", err)
		}
		return poolOf(bundle, "the ClusterTrustBundles of the Broker's status.trustBundle")
	}
}

// readTrustBundles joins the PEM of every ClusterTrustBundle that trust
// selects: the one that name names, or each bundle of the signer that
// matches the label selector. It selects as the kubelet does for a
// clusterTrustBundle projection, so the operator trusts the same CAs as
// the pods that it creates. A signer with no label selector selects no
// bundle, and an empty label selector selects every bundle of the
// signer.
func readTrustBundles(client *apiclient.Client, trust mqtt.TrustBundle) ([]byte, error) {
	if trust.Name != "" {
		bundle, err := apiclient.Get[clusterTrustBundle](client, clusterTrustBundlesPath+"/"+trust.Name)
		if err != nil {
			return nil, err
		}
		return []byte(bundle.Spec.TrustBundle), nil
	}
	if trust.SignerName == "" || trust.LabelSelector == nil {
		return nil, nil
	}
	selector, err := metav1.LabelSelectorAsSelector(trust.LabelSelector)
	if err != nil {
		return nil, err
	}
	query := url.Values{}
	query.Set("fieldSelector", "spec.signerName="+trust.SignerName)
	if labels := selector.String(); labels != "" {
		query.Set("labelSelector", labels)
	}
	list, err := apiclient.Get[clusterTrustBundleList](client, clusterTrustBundlesPath+"?"+query.Encode())
	if err != nil {
		return nil, err
	}
	var joined bytes.Buffer
	for _, bundle := range list.Items {
		joined.WriteString(bundle.Spec.TrustBundle)
		joined.WriteString("\n")
	}
	return joined.Bytes(), nil
}
