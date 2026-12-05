package main

// The reasons that the operator writes no file for a Bridge, and the
// watches that write the file again when the cause goes away.

import (
	"net/http"
	"testing"
	"testing/synctest"

	corev1 "k8s.io/api/core/v1"

	"github.com/liken-sh/liken/kubernetes/conditions"
)

func TestABridgeThatTheOperatorCannotWriteSaysWhy(t *testing.T) {
	login := func(label string, data map[string][]byte) func(*world) {
		return func(w *world) { w.api.put(secretsStore, houseCredentials(label, data)) }
	}
	withLogin := func(b *broker) { b.Spec.External.CredentialsSecretName = "house-login" }
	cases := []struct {
		name   string
		setup  func(*world)
		local  *broker
		remote *broker
		bridge func(*bridge)
		want   string
	}{
		{name: "a local Broker that does not exist", remote: new(externalBrokerAt("house", "mqtt://broker.example")),
			want: reasonLocalNotManaged},
		{name: "an external local Broker", local: new(externalBrokerAt("bus", "mqtt://bus.example")),
			remote: new(externalBrokerAt("house", "mqtt://broker.example")), want: reasonLocalNotManaged},
		{name: "a remote Broker that does not exist", local: new(managedBroker("bus")), want: reasonRemoteUnavailable},
		{name: "an external remote Broker in another namespace", local: new(managedBroker("bus")),
			remote: inNamespaceOf("home", externalBrokerAt("house", "mqtt://broker.example")),
			bridge: func(b *bridge) { b.Spec.Remote.Namespace = "home" }, want: reasonRemoteNotAllowed},
		{name: "a credentials Secret that does not exist", local: new(managedBroker("bus")),
			remote: modified(externalBrokerAt("house", "mqtt://broker.example"), withLogin), want: reasonCredentialsUnavailable},
		{name: "a credentials Secret with no label", local: new(managedBroker("bus")),
			setup: func(w *world) {
				secret := houseCredentials("", map[string][]byte{"username": []byte("liken")})
				secret.Labels = nil
				w.api.put(secretsStore, secret)
			},
			remote: modified(externalBrokerAt("house", "mqtt://broker.example"), withLogin), want: reasonCredentialsUnavailable},
		{name: "a credentials Secret labeled for another Broker", local: new(managedBroker("bus")),
			setup:  login("lights", map[string][]byte{"username": []byte("liken")}),
			remote: modified(externalBrokerAt("house", "mqtt://broker.example"), withLogin), want: reasonCredentialsUnavailable},
		{name: "a password with a line break", local: new(managedBroker("bus")),
			setup:  login("house", map[string][]byte{"username": []byte("liken"), "password": []byte("pw\nconnection other")}),
			remote: modified(externalBrokerAt("house", "mqtt://broker.example"), withLogin), want: reasonCredentialsUnavailable},
		{name: "a CA ConfigMap that does not exist", local: new(managedBroker("bus")), remote: new(tlsBroker("house")),
			want: reasonCertificateAuthorityUnavailable},
		{name: "a CA ConfigMap with no such key", local: new(managedBroker("bus")),
			setup:  func(w *world) { w.putCAConfigMap(newTestCA(t)) },
			remote: modified(tlsBroker("house"), func(b *broker) { b.Spec.External.CertificateAuthority.Key = "other.crt" }),
			want:   reasonCertificateAuthorityUnavailable},
		{name: "a pattern that the CRD refuses", local: new(managedBroker("bus")),
			remote: new(externalBrokerAt("house", "mqtt://broker.example")),
			bridge: func(b *bridge) { b.Spec.Topics[0].Pattern = "players\nconnection other" }, want: reasonSettingRefused},
		{name: "a remote Broker that is the local Broker", local: new(managedBroker("bus")),
			bridge: func(b *bridge) { b.Spec.Remote.BrokerName = "bus" }, want: reasonRemoteIsLocal},
		{name: "an external remote Broker at the local Broker's address", local: new(managedBroker("bus")),
			remote: new(externalBrokerAt("house", "mqtts://bus.media.svc:8883")), want: reasonRemoteIsLocal},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := startWorld(t)
				if c.setup != nil {
					c.setup(w)
				}
				for _, b := range []*broker{c.local, c.remote} {
					if b != nil {
						w.putBroker(*b)
					}
				}
				w.waitForIdle()
				b := bridgeTo("house", "")
				if c.bridge != nil {
					c.bridge(&b)
				}
				w.putBridge(b)
				w.waitForIdle()
				if got := connectedOf(t, w); got.Status != conditions.False || got.Reason != c.want {
					t.Errorf("Connected is %s %s %q, want False %s", got.Status, got.Reason, got.Message, c.want)
				}
				var secret corev1.Secret
				if w.api.stored(t, secretsStore, "media", "bus-bridges", &secret) && (len(secret.Data) > 1 || len(secret.Data[bridgesFile]) != 0) {
					t.Errorf("the Secret bus-bridges has the files %v and the connections\n%s\nwant none for a Bridge that is %s",
						keysOf(secret.Data), secret.Data[bridgesFile], c.want)
				}
			})
		})
	}
}

func inNamespaceOf(namespace string, b broker) *broker {
	b.Namespace = namespace
	return &b
}

func modified(b broker, change func(*broker)) *broker {
	change(&b)
	return &b
}

func keysOf(data map[string][]byte) []string {
	var keys []string
	for key := range data {
		keys = append(keys, key)
	}
	return keys
}

// The watch of Secrets selects a credentials Secret once it has the
// label, so the Bridge gets its file without another change.
func TestABridgeIsWrittenWhenItsCredentialsSecretGetsItsLabel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		secret := houseCredentials("", map[string][]byte{"username": []byte("liken"), "password": []byte("s3cret")})
		secret.Labels = nil
		w.api.put(secretsStore, secret)
		house := externalBrokerAt("house", "mqtt://broker.example")
		house.Spec.External.CredentialsSecretName = "house-login"
		w.putBroker(house)
		w.putBroker(managedBroker("bus"))
		w.waitForIdle()
		w.putBridge(bridgeTo("house", ""))
		w.waitForIdle()

		secret.Labels = map[string]string{brokerLabel: "house"}
		w.api.put(secretsStore, secret)
		w.waitForIdle()
		if file := bridgeConnection(t, w, "home-assistant"); !containsLine(file, "remote_password s3cret") {
			t.Errorf("after the label, the connection of home-assistant is\n%s\nwant the password", file)
		}
	})
}

// The operator watches the CA ConfigMap that an external Broker names,
// so a new CA reaches the bridge's file.
func TestANewCAInTheConfigMapReachesTheBridge(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.putCAConfigMap(newTestCA(t))
		w.putBroker(tlsBroker("house"))
		w.putBroker(managedBroker("bus"))
		w.waitForIdle()
		w.putBridge(bridgeTo("house", ""))
		w.waitForIdle()

		renewed := newTestCA(t)
		w.putCAConfigMap(renewed)
		w.waitForIdle()
		if got := string(bridgesSecret(t, w, "media", "bus").Data["home-assistant-ca.crt"]); got != renewed.pem {
			t.Errorf("after the ConfigMap changed, home-assistant-ca.crt is\n%s\nwant the new CA\n%s", got, renewed.pem)
		}
	})
}

// Until the watch of a CA ConfigMap has read it, the operator does not
// know the connection of its Bridge. A Secret written without that
// connection would stop the bridge that Mosquitto runs, so the operator
// writes nothing.
func TestTheOperatorKeepsABridgeWhoseCAItHasNotReadYet(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.putCAConfigMap(newTestCA(t))
		w.putBroker(tlsBroker("house"))
		w.putBroker(managedBroker("bus"))
		w.putBroker(managedBroker("lights"))
		w.waitForIdle()
		w.putBridge(bridgeTo("house", ""))
		lights := bridgeTo("lights", "")
		lights.Name = "lights"
		w.putBridge(lights)
		w.waitForIdle()
		if bridgeConnection(t, w, "home-assistant") == "" {
			t.Fatalf("bridges.conf of the Secret bus-bridges has no connection for home-assistant before the restart")
		}

		w.stop()
		w.api.refuseSelected("GET", configMapsStore, "metadata.name=broker-ca", http.StatusInternalServerError)
		w.start(t)
		if bridgeConnection(t, w, "home-assistant") == "" {
			t.Errorf("after a restart that cannot read the ConfigMap broker-ca, bridges.conf of the Secret bus-bridges lost the connection of home-assistant")
		}
	})
}

// The operator watches a CA ConfigMap only while an external Broker
// names it.
func TestTheOperatorWatchesACAConfigMapOnlyWhileABrokerNamesIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.putCAConfigMap(newTestCA(t))
		w.putBroker(tlsBroker("house"))
		w.waitForIdle()
		if got := w.api.openWatches(configMapsStore, "metadata.name=broker-ca"); got != 1 {
			t.Fatalf("the operator has %d watches of the ConfigMap broker-ca open, want 1", got)
		}
		w.putBroker(externalBrokerAt("house", "mqtts://broker.example:8883"))
		w.waitForIdle()
		if got := w.api.openWatches(configMapsStore, "metadata.name=broker-ca"); got != 0 {
			t.Errorf("the operator has %d watches of the ConfigMap broker-ca open after no Broker names it, want 0", got)
		}
	})
}
