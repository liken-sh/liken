package main

import (
	"net"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/liken-sh/liken/kubernetes/conditions"
)

func TestAManagedBrokerGetsItsObjectsAndItsAddress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.putBroker(managedBroker("bus"))
		w.waitForIdle()

		var account corev1.ServiceAccount
		var binding rbacv1.RoleBinding
		var config corev1.ConfigMap
		var service corev1.Service
		var statefulSet appsv1.StatefulSet
		for resource, out := range map[string]any{serviceAccountsStore: &account, roleBindingsStore: &binding,
			configMapsStore: &config, servicesStore: &service, statefulSetsStore: &statefulSet} {
			if !w.api.stored(t, resource, "media", "bus", out) {
				t.Fatalf("the operator wrote no %s named bus", resource)
			}
		}
		if binding.RoleRef.Name != clientRoleName || binding.Subjects[0].Name != "bus" {
			t.Errorf("the RoleBinding binds %+v to %s, want the ServiceAccount bus to %s", binding.Subjects, binding.RoleRef.Name, clientRoleName)
		}
		if got := service.Spec.Ports[0].Port; got != 8883 || len(service.Spec.Ports) != 1 {
			t.Errorf("the Service has the ports %+v, want 8883 alone", service.Spec.Ports)
		}
		if owner := statefulSet.OwnerReferences; len(owner) != 1 || owner[0].Kind != brokerKind || owner[0].Name != "bus" {
			t.Errorf("the StatefulSet's owners are %+v, want the Broker bus", owner)
		}
		b := w.broker(t, "media", "bus")
		if b.Status.Address != "mqtts://bus.media.svc:8883" || b.Status.PlaintextAddress != "" {
			t.Errorf("the status has the addresses %q and %q, want mqtts://bus.media.svc:8883 and none",
				b.Status.Address, b.Status.PlaintextAddress)
		}
		if c := conditionOf(t, b, conditionAvailable); c.Status != conditions.False || c.Reason != reasonStatefulSetUnavailable {
			t.Errorf("Available is %s %s, want False %s before the pod is available", c.Status, c.Reason, reasonStatefulSetUnavailable)
		}
	})
}

func TestABrokerIsAvailableWhenItsStatefulSetIs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.putBroker(managedBroker("bus"))
		w.waitForIdle()
		var statefulSet map[string]any
		w.api.stored(t, statefulSetsStore, "media", "bus", &statefulSet)
		statefulSet["status"] = map[string]any{"availableReplicas": 1}
		w.api.put(statefulSetsStore, statefulSet)
		w.waitForIdle()

		b := w.broker(t, "media", "bus")
		if c := conditionOf(t, b, conditionAvailable); c.Status != conditions.True || c.Reason != reasonStatefulSetAvailable {
			t.Errorf("Available is %s %s, want True %s", c.Status, c.Reason, reasonStatefulSetAvailable)
		}
		if got := w.api.recorded.About(brokerKind, "bus"); len(got) == 0 || got[len(got)-1].Reason != reasonStatefulSetAvailable {
			t.Errorf("the Broker's Events are %+v, want one for %s last", got, reasonStatefulSetAvailable)
		}
	})
}

func TestAPassWithNothingToChangeWritesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.putBroker(managedBroker("bus"))
		w.waitForIdle()
		before := w.api.count("PATCH", statefulSetsStore) + w.api.count("POST", statefulSetsStore)
		statusBefore := w.api.count("PUT", brokersStore)
		// A change to another kind wakes a pass over every Broker.
		w.api.put(configMapsStore, corev1.ConfigMap{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "ConfigMap"}, ObjectMeta: metav1.ObjectMeta{Name: "unrelated", Namespace: "media",
			Labels: map[string]string{managedByLabel: managedByValue}}})
		w.waitForIdle()
		if after := w.api.count("PATCH", statefulSetsStore) + w.api.count("POST", statefulSetsStore); after != before {
			t.Errorf("the pass wrote the StatefulSet %d more times, want none", after-before)
		}
		if after := w.api.count("PUT", brokersStore); after != statusBefore {
			t.Errorf("the pass wrote the Broker's status %d more times, want none", after-statusBefore)
		}
	})
}

func TestAPlaintextListenerIsOnTheServiceAndInTheConfiguration(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		b := managedBroker("bus")
		b.Spec.PlaintextPort = new(int32(1883))
		// The addresses of an earlier pass, from before the other
		// writer's Service appeared.
		b.Status.Address, b.Status.PlaintextAddress = "mqtts://bus.media.svc:8883", "mqtt://bus.media.svc:1883"
		w.putBroker(b)
		w.waitForIdle()

		var service corev1.Service
		w.api.stored(t, servicesStore, "media", "bus", &service)
		if len(service.Spec.Ports) != 2 || service.Spec.Ports[1].Port != 1883 {
			t.Errorf("the Service has the ports %+v, want 8883 and 1883", service.Spec.Ports)
		}
		var config corev1.ConfigMap
		w.api.stored(t, configMapsStore, "media", "bus", &config)
		if got := config.Data[mosquittoConfigFile]; !containsLine(got, "listener 1883") || !containsLine(got, "allow_anonymous true") {
			t.Errorf("mosquitto.conf is\n%s\nwant a listener on 1883 and anonymous clients allowed", got)
		}
		if got := w.broker(t, "media", "bus").Status.PlaintextAddress; got != "mqtt://bus.media.svc:1883" {
			t.Errorf("status.plaintextAddress is %q, want mqtt://bus.media.svc:1883", got)
		}
	})
}

// A Broker whose plaintext listener is removed loses its plaintext
// address, so no client dials a port that the Service no longer has.
func TestARemovedPlaintextListenerLosesItsAddress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		b := managedBroker("bus")
		b.Spec.PlaintextPort = new(int32(1883))
		w.putBroker(b)
		w.waitForIdle()

		b = w.broker(t, "media", "bus")
		b.Spec.PlaintextPort = nil
		b.Generation++
		w.putBroker(b)
		w.waitForIdle()

		if got := w.broker(t, "media", "bus").Status.PlaintextAddress; got != "" {
			t.Errorf("status.plaintextAddress is %q, want empty", got)
		}
	})
}

func TestABrokerDoesNotTakeAnObjectItDidNotCreate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.put(servicesStore, corev1.Service{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Service"}, ObjectMeta: metav1.ObjectMeta{Name: "bus", Namespace: "media"},
			Spec: corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 1883}}}})
		b := managedBroker("bus")
		b.Spec.PlaintextPort = new(int32(1883))
		w.putBroker(b)
		// The addresses of an earlier pass, from before the other
		// writer's Service appeared. A create drops the status, as the
		// API server does, so the status goes in a second write.
		b.Status.Address, b.Status.PlaintextAddress = "mqtts://bus.media.svc:8883", "mqtt://bus.media.svc:1883"
		w.putBroker(b)
		w.start(t)
		w.waitForIdle()

		var service corev1.Service
		w.api.stored(t, servicesStore, "media", "bus", &service)
		if service.Spec.Ports[0].Port != 1883 || len(service.OwnerReferences) != 0 {
			t.Errorf("the person's Service changed to %+v", service)
		}
		if c := conditionOf(t, w.broker(t, "media", "bus"), conditionAvailable); c.Reason != reasonNameInUse || !strings.Contains(c.Message, "Service bus") {
			t.Errorf("Available is %s %s %q, want False %s naming the Service bus", c.Status, c.Reason, c.Message, reasonNameInUse)
		}
		// The Service that answers at the address is not the Broker's, so
		// the Broker advertises no address that a client would dial.
		if got := w.broker(t, "media", "bus").Status; got.Address != "" || got.PlaintextAddress != "" {
			t.Errorf("status.address is %q and status.plaintextAddress is %q, want both empty", got.Address, got.PlaintextAddress)
		}
	})
}

// A Broker that cannot have its name owns nothing, so no ServiceAccount
// of its name can get a certificate with the DNS names of a Service that
// is not the Broker's.
func TestABrokerWhoseNameIsInUseCreatesNoObject(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.api.put(configMapsStore, corev1.ConfigMap{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "ConfigMap"},
			ObjectMeta: metav1.ObjectMeta{Name: "bus", Namespace: "media"}})
		w.putBroker(managedBroker("bus"))
		w.waitForIdle()

		if c := conditionOf(t, w.broker(t, "media", "bus"), conditionAvailable); c.Reason != reasonNameInUse {
			t.Fatalf("Available is %s %s %q, want False %s", c.Status, c.Reason, c.Message, reasonNameInUse)
		}
		for _, resource := range []string{serviceAccountsStore, roleBindingsStore, servicesStore, secretsStore, statefulSetsStore} {
			for _, object := range w.api.all(resource) {
				if metadata := object["metadata"].(map[string]any); metadata["namespace"] == "media" {
					t.Errorf("the operator created the %s %s for a Broker whose name is in use", resource, metadata["name"])
				}
			}
		}
	})
}

func TestABrokerThatBecomesExternalLosesItsObjects(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.putBroker(managedBroker("bus"))
		w.waitForIdle()
		w.putBroker(externalBrokerAt("bus", "mqtt://broker.example:1883"))
		w.waitForIdle()

		for _, resource := range []string{serviceAccountsStore, roleBindingsStore, configMapsStore, servicesStore, statefulSetsStore} {
			var object map[string]any
			if w.api.stored(t, resource, "media", "bus", &object) {
				t.Errorf("the %s bus remains after the Broker became external", resource)
			}
		}
		b := w.broker(t, "media", "bus")
		if b.Status.Address != "mqtt://broker.example:1883" {
			t.Errorf("status.address is %q, want the external address", b.Status.Address)
		}
		for _, c := range b.Status.Conditions {
			if c.Type == conditionAvailable {
				t.Errorf("the external Broker still has the condition %+v", c)
			}
		}
	})
}

// The CRD refuses these values too. The operator checks them again,
// because each one is written into a configuration file, and a newline
// in one would add a line of the Broker author's choosing.
func TestABrokerRefusesATLSSettingItCannotWrite(t *testing.T) {
	cases := []struct {
		name string
		tls  brokerTLS
	}{
		{"a group that is not a name", brokerTLS{KeyExchangeGroups: []string{"X25519\nlistener 9999"}}},
		{"TLS 1.1", brokerTLS{MinimumVersion: "1.1"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := startWorld(t)
				b := managedBroker("bus")
				b.Spec.TLS = &c.tls
				b.Spec.PlaintextPort = new(int32(1883))
				w.putBroker(b)
				w.waitForIdle()

				var statefulSet map[string]any
				if w.api.stored(t, statefulSetsStore, "media", "bus", &statefulSet) {
					t.Errorf("the operator wrote a StatefulSet for a Broker whose setting it refused")
				}
				if c := conditionOf(t, w.broker(t, "media", "bus"), conditionAvailable); c.Status != conditions.False || c.Reason != reasonSettingRefused {
					t.Errorf("Available is %s %s, want False %s", c.Status, c.Reason, reasonSettingRefused)
				}
				if got := w.broker(t, "media", "bus").Status; got.Address != "" || got.PlaintextAddress != "" {
					t.Errorf("status.address is %q and status.plaintextAddress is %q for a Broker with no broker pod, want both empty", got.Address, got.PlaintextAddress)
				}
			})
		})
	}
}

func TestABrokerReportsAWriteThatTheAPIServerRefused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.api.refuse("POST", statefulSetsStore, 422)
		w.putBroker(managedBroker("bus"))
		w.waitForIdle()
		if c := conditionOf(t, w.broker(t, "media", "bus"), conditionAvailable); c.Status != conditions.False || c.Reason != reasonWriteRefused {
			t.Errorf("Available is %s %s %q, want False %s", c.Status, c.Reason, c.Message, reasonWriteRefused)
		}
	})
}

func TestTheTLSListenerRequiresACertificateAndTheHybridGroups(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.putBroker(managedBroker("bus"))
		w.waitForIdle()

		var config corev1.ConfigMap
		w.api.stored(t, configMapsStore, "media", "bus", &config)
		listener := "listener 8883\n" +
			"certfile /mosquitto/certificate/tls.crt\n" +
			"keyfile /mosquitto/certificate/tls.key\n" +
			"cafile /mosquitto/trust/ca.crt\n" +
			"require_certificate true\n" +
			"use_identity_as_username true\n" +
			"tls_version tlsv1.3\n"
		if got := config.Data[mosquittoConfigFile]; !strings.Contains(got, listener) || !containsLine(got, "allow_anonymous false") {
			t.Errorf("mosquitto.conf is\n%s\nwant no anonymous client and the listener\n%s", got, listener)
		}
		if got := config.Data[opensslConfigFile]; !strings.Contains(got, "Groups = X25519MLKEM768:SecP256r1MLKEM768:SecP384r1MLKEM1024\nMinProtocol = TLSv1.3\n") {
			t.Errorf("openssl.cnf is\n%s\nwant the hybrid groups and TLS 1.3", got)
		}
		// With per_listener_settings, Mosquitto 2.1.4 publishes no
		// bridge's state on the local broker, and Connected would never
		// leave Connecting.
		if got := config.Data[mosquittoConfigFile]; strings.Contains(got, "per_listener_settings") {
			t.Errorf("mosquitto.conf is\n%s\nwant no per_listener_settings", got)
		}
		// With check_retain_source, Mosquitto 2.1.4 delivers no retained
		// state of a bridge under $SYS/broker/bridges/, and the operator
		// reads the state when it subscribes.
		if got := config.Data[mosquittoConfigFile]; !containsLine(got, "check_retain_source false") {
			t.Errorf("mosquitto.conf is\n%s\nwant check_retain_source false", got)
		}
	})
}

func TestTheTLSSettingsReachMosquittoAndOpenSSL(t *testing.T) {
	cases := []struct {
		name                         string
		tls                          brokerTLS
		tlsVersion, groups, protocol string
	}{
		{"TLS 1.2", brokerTLS{MinimumVersion: "1.2"},
			"tls_version tlsv1.2", "Groups = X25519MLKEM768:SecP256r1MLKEM768:SecP384r1MLKEM1024", "MinProtocol = TLSv1.2"},
		{"a classical group", brokerTLS{KeyExchangeGroups: []string{"X25519MLKEM768", "X25519"}},
			"tls_version tlsv1.3", "Groups = X25519MLKEM768:X25519", "MinProtocol = TLSv1.3"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := startWorld(t)
				b := managedBroker("bus")
				b.Spec.TLS = &c.tls
				_, _, config := storedBroker(t, w, b)
				if got := config.Data[mosquittoConfigFile]; !containsLine(got, c.tlsVersion) {
					t.Errorf("mosquitto.conf is\n%s\nwant the line %s", got, c.tlsVersion)
				}
				if got := config.Data[opensslConfigFile]; !containsLine(got, c.groups) || !containsLine(got, c.protocol) {
					t.Errorf("openssl.cnf is\n%s\nwant the lines %s and %s", got, c.groups, c.protocol)
				}
			})
		})
	}
}

func TestABrokerThatBecomesManagedLosesItsReachableCondition(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		connected := make(chan net.Conn, 1)
		w.network.listen("broker.example:1883", (&fakeMQTT{connected: connected}).serve)
		w.putBroker(externalBrokerAt("bus", "mqtt://broker.example:1883"))
		w.waitForIdle()
		conn := <-connected
		conditionOf(t, w.broker(t, "media", "bus"), conditionReachable)
		w.putBroker(managedBroker("bus"))
		w.waitForIdle()
		if _, err := conn.Read(make([]byte, 1)); err == nil {
			t.Errorf("the connection to the external broker is still open after the Broker became managed")
		}

		b := w.broker(t, "media", "bus")
		for _, c := range b.Status.Conditions {
			if c.Type == conditionReachable {
				t.Errorf("the managed Broker still has the condition %+v", c)
			}
		}
		if b.Status.TLS != nil {
			t.Errorf("the managed Broker still reports the TLS %+v of the external broker", b.Status.TLS)
		}
	})
}

func TestABrokerTakesItsNameOnceTheOtherObjectIsDeleted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.api.put(servicesStore, corev1.Service{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Service"}, ObjectMeta: metav1.ObjectMeta{Name: "bus", Namespace: "media"},
			Spec: corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 1883}}}})
		w.putBroker(managedBroker("bus"))
		w.waitForIdle()
		w.api.remove(servicesStore, "media", "bus")
		time.Sleep(retryDelay)
		w.waitForIdle()

		var service corev1.Service
		if !w.api.stored(t, servicesStore, "media", "bus", &service) || len(service.OwnerReferences) != 1 {
			t.Errorf("after the other Service was deleted, the operator wrote no Service bus of its own")
		}
	})
}
