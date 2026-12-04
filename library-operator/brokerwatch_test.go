//go:build !pod

package main

// The watch of the operator's Broker, and the operator's own connection,
// which reads the broker's CA through the API server.

import (
	"context"
	"os"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/liken-sh/liken/mqtt-operator/mqtt"
)

// The watch reads the Broker's address and trust, follows each change,
// and wakes a pass for it.
func TestTheOperatorFollowsItsBroker(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster := newFakeCluster()
		// Another Broker in the namespace, which the watch does not select.
		cluster.busClients.brokers["another"] = &mqtt.Broker{
			ObjectMeta: metav1.ObjectMeta{Namespace: "liken-system", Name: "another"},
			Status:     mqtt.BrokerStatus{Address: "mqtts://another.liken-system.svc"},
		}
		operator := testOperator(t, cluster)
		operator.brokerTarget = newBrokerTarget(testBrokerName)
		ctx, cancel := context.WithCancel(t.Context())
		watched := operator.watchBroker(ctx, testWatching(t, cluster))
		t.Cleanup(func() { cancel(); <-watched.done })
		<-watched.read
		<-operator.wake

		if got := operator.brokerTarget.snapshot(); got.address != testBusAddress || !got.found || got.trust != nil {
			t.Errorf("after the first read, the target is %+v, want the plaintext address", got)
		}

		cluster.mutex.Lock()
		cluster.busClients.brokers["bus"].Status = mqtt.BrokerStatus{Address: testSecureAddress,
			TrustBundle: &mqtt.TrustBundle{SignerName: mqtt.SignerName,
				LabelSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"mqtt.liken.sh/client-ca": "true"}}}}
		cluster.mutex.Unlock()
		cluster.announce()
		synctest.Wait()

		if got, want := operator.brokerTarget.snapshot(), managedBroker(testSecureAddress); !statesEqual(got, want) {
			t.Errorf("after the change, the target is %+v, want %+v", got, want)
		}
		select {
		case <-operator.wake:
		default:
			t.Error("the change woke no pass")
		}

		cluster.mutex.Lock()
		cluster.busClients.brokers["bus"].Status = mqtt.BrokerStatus{Address: "mqtts://mqtt.example.net",
			TrustBundle: &mqtt.TrustBundle{Name: "mqtt.liken.sh.liken-system.bus"}}
		cluster.mutex.Unlock()
		cluster.announce()
		synctest.Wait()
		if got := operator.brokerTarget.snapshot().trust; got == nil || got.Name == nil ||
			*got.Name != "mqtt.liken.sh.liken-system.bus" || got.SignerName != nil || got.Path != "ca.crt" {
			t.Errorf("the trust of an external Broker is %+v, want its bundle by name", got)
		}

		cluster.mutex.Lock()
		delete(cluster.busClients.brokers, "bus")
		cluster.mutex.Unlock()
		cluster.announce()
		synctest.Wait()
		if got := operator.brokerTarget.snapshot(); got.found || got.address != "" {
			t.Errorf("after the delete, the target is %+v, want no Broker", got)
		}
	})
}

func statesEqual(one, other brokerState) bool {
	return one.found == other.found && one.address == other.address &&
		*one.trust.SignerName == *other.trust.SignerName &&
		one.trust.LabelSelector.MatchLabels["mqtt.liken.sh/client-ca"] == other.trust.LabelSelector.MatchLabels["mqtt.liken.sh/client-ca"] &&
		one.trust.Path == other.trust.Path && one.trust.Name == nil
}

// A cluster without mqtt-operator does not serve the kind, and the
// operator reads that as no Broker, without an error.
func TestAClusterWithoutTheBrokerKindHasNoBroker(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster := newFakeCluster()
		cluster.broken[testBrokersPath] = 404
		operator := testOperator(t, cluster)
		operator.brokerTarget = newBrokerTarget(testBrokerName)
		operator.brokerTarget.set(brokerState{found: true, address: "mqtt://stale"})
		ctx, cancel := context.WithCancel(t.Context())
		watched := operator.watchBroker(ctx, testWatching(t, cluster))
		t.Cleanup(func() { cancel(); <-watched.done })
		<-watched.read

		if got := operator.brokerTarget.snapshot(); got.found || got.address != "" {
			t.Errorf("the target is %+v, want no Broker", got)
		}
	})
}

// The operator's own client checks the broker against the CA that the
// Broker's status selects, which it reads through the API server, and
// presents the certificate of its own Deployment.
func TestTheOperatorReadsTheBrokersCAThroughTheAPIServer(t *testing.T) {
	authority := newBrokerAuthority(t)
	other := newBrokerAuthority(t)
	cases := []struct {
		name    string
		state   brokerState
		bundles map[string]fakeTrustBundle
		want    string
	}{
		{"a managed Broker's bundles by signer and label", managedBroker(testSecureAddress),
			map[string]fakeTrustBundle{
				"mqtt.liken.sh:client:1": {signer: mqtt.SignerName, labels: map[string]string{"mqtt.liken.sh/client-ca": "true"},
					pem: string(authority.pem)},
				"another": {signer: "another.example/signer", pem: string(other.pem)},
			}, ""},
		{"an external Broker's bundle by name", externalBroker(testSecureAddress, "mqtt.liken.sh.liken-system.bus"),
			map[string]fakeTrustBundle{"mqtt.liken.sh.liken-system.bus": {pem: string(authority.pem)}}, ""},
		{"no bundle that the signer selects", managedBroker(testSecureAddress),
			map[string]fakeTrustBundle{}, "no ClusterTrustBundle"},
		{"a bundle of the signer without the label", managedBroker(testSecureAddress),
			map[string]fakeTrustBundle{"mqtt.liken.sh:client:other": {signer: mqtt.SignerName, pem: string(other.pem)}},
			"no ClusterTrustBundle"},
		{"no bundle of the name", externalBroker(testSecureAddress, "absent"),
			map[string]fakeTrustBundle{}, "ClusterTrustBundle absent"},
		{"a bundle of another CA", externalBroker(testSecureAddress, "other"),
			map[string]fakeTrustBundle{"other": {pem: string(other.pem)}}, "certificate"},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			cluster := newFakeCluster()
			cluster.busClients.bundles = one.bundles
			operator := testOperator(t, cluster)
			useBroker(operator, one.state)
			broker := newTLSBroker(t, authority, "bus.liken-system.svc")
			files := writeClientFiles(t, authority, "system:serviceaccount:liken-system:library-operator")
			os.Remove(files.trust)
			operator.brokerDialer = brokerDialer{certificate: files.certificate, key: files.key, network: broker.network}

			conn, err := operator.dialBroker(t.Context())

			if one.want == "" && err != nil {
				t.Fatalf("dialing the broker: %v", err)
			}
			if one.want != "" && (err == nil || !strings.Contains(err.Error(), one.want)) {
				t.Fatalf("err = %v, want it to say %q", err, one.want)
			}
			if conn != nil {
				conn.Close()
			}
		})
	}
}

func externalBroker(address, bundle string) brokerState {
	return brokerState{found: true, address: address, trust: &ClusterTrustBundleProjection{Name: &bundle, Path: "ca.crt"}}
}

// A Broker with no trust bundle is checked against the CAs of the image.
func TestTheOperatorTrustsItsImageForABrokerWithNoTrustBundle(t *testing.T) {
	roots, err := readBrokerTrust(t.Context(), nil, nil)
	if roots != nil || err != nil {
		t.Errorf("roots = %v, %v, want none, which is the image's CAs", roots, err)
	}
}

// The projection of a Broker's trust keeps the whole label selector, so
// the kubelet selects the bundles that the Broker's status selects.
func TestTheTrustOfABrokerKeepsItsWholeLabelSelector(t *testing.T) {
	state := brokerStateOf(&mqtt.Broker{Status: mqtt.BrokerStatus{Address: testSecureAddress,
		TrustBundle: &mqtt.TrustBundle{SignerName: mqtt.SignerName, LabelSelector: &metav1.LabelSelector{
			MatchLabels: map[string]string{"mqtt.liken.sh/client-ca": "true"},
			MatchExpressions: []metav1.LabelSelectorRequirement{
				{Key: "rotation", Operator: metav1.LabelSelectorOpIn, Values: []string{"current"}}},
		}}}})

	want := &LabelSelector{MatchLabels: map[string]string{"mqtt.liken.sh/client-ca": "true"},
		MatchExpressions: []LabelSelectorRequirement{{Key: "rotation", Operator: "In", Values: []string{"current"}}}}
	if got := state.trust.LabelSelector; !reflect.DeepEqual(got, want) {
		t.Errorf("selector = %+v, want %+v", got, want)
	}
}
