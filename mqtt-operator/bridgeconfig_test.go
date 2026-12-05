package main

// The configuration that the operator writes for each Bridge: one
// connection for each Bridge in bridges.conf of the Secret
// <broker>-bridges of the local end, which the broker's pod mounts.

import (
	"regexp"
	"strings"
	"testing"
	"testing/synctest"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const bridgesStore = "mqtt.liken.sh/v1alpha1/bridges"

func (w *world) putBridge(b bridge) {
	b.APIVersion, b.Kind = brokerAPIVersion, bridgeKind
	if b.Namespace == "" {
		b.Namespace = "media"
	}
	w.api.put(bridgesStore, b)
}

func (w *world) bridge(t *testing.T, namespace, name string) bridge {
	t.Helper()
	var out bridge
	if !w.api.stored(t, bridgesStore, namespace, name, &out) {
		t.Fatalf("the Bridge %s/%s is not stored", namespace, name)
	}
	return out
}

// mediaTopics are two topics of the table of plan 02, one in each
// direction.
func mediaTopics() []bridgeTopic {
	return []bridgeTopic{
		{Pattern: "players/+/+/status", Direction: directionOut, LocalPrefix: "liken/media/", RemotePrefix: "liken/media/"},
		{Pattern: "plays/+/+/commands", Direction: directionIn, QoS: new(int32(1)), RemotePrefix: "liken/media/"},
	}
}

// bridgeTo is a Bridge in media from the managed Broker bus to the
// Broker remote in namespace, or in media when namespace is empty.
func bridgeTo(remote, namespace string) bridge {
	return bridge{
		ObjectMeta: metav1.ObjectMeta{Name: "home-assistant", Namespace: "media"},
		Spec: bridgeSpec{Local: bridgeLocal{BrokerName: "bus"}, Remote: bridgeRemote{BrokerName: remote, Namespace: namespace},
			Topics: mediaTopics()},
	}
}

// bridgesSecret answers the Secret <broker>-bridges, and fails the test
// when the operator wrote none.
func bridgesSecret(t *testing.T, w *world, namespace, broker string) corev1.Secret {
	t.Helper()
	var secret corev1.Secret
	if !w.api.stored(t, secretsStore, namespace, broker+"-bridges", &secret) {
		t.Fatalf("the operator wrote no Secret %s-bridges in %s", broker, namespace)
	}
	return secret
}

// bridgeConnection answers the connection of the Bridge media/<name> in
// the bridges.conf of the Broker bus, or "" when the file has none. A
// blank line separates the connections.
func bridgeConnection(t *testing.T, w *world, name string) string {
	t.Helper()
	file := string(bridgesSecret(t, w, "media", "bus").Data[bridgesFile])
	for connection := range strings.SplitSeq(file, "\n\n") {
		if strings.HasPrefix(connection, "# mqtt-operator writes this connection for the Bridge media/"+name+".\n") {
			return strings.TrimSuffix(connection, "\n") + "\n"
		}
	}
	return ""
}

// digestPattern matches the digest in a connection name.
var digestPattern = regexp.MustCompile(`home-assistant-[0-9a-f]{16}(?:-[0-9a-f]{8})?`)

// randomPattern matches the random end of a local client identifier.
var randomPattern = regexp.MustCompile(`(local_clientid \S+\.)[A-Z2-7]{26}\n`)

// withoutDigest replaces the digest of the connection name and the
// random end of the local client identifier, so a test can compare the
// rest of the file.
func withoutDigest(file string) string {
	file = randomPattern.ReplaceAllString(file, "${1}<random>\n")
	return digestPattern.ReplaceAllString(file, "home-assistant-<digest>")
}

func TestABridgeToAManagedBrokerIsWrittenIntoTheLocalBrokersSecret(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.putBroker(managedBroker("bus"))
		lights := managedBroker("lights")
		lights.Namespace = "home"
		w.putBroker(lights)
		w.putBridge(bridgeTo("lights", "home"))
		w.waitForIdle()

		secret := bridgesSecret(t, w, "media", "bus")
		want := strings.Join([]string{
			"# mqtt-operator writes this connection for the Bridge media/home-assistant.",
			"connection home-assistant-<digest>",
			"notification_topic $SYS/broker/bridges/home-assistant-<digest>/state",
			"address lights.home.svc:8883",
			"remote_clientid media.home-assistant.uid-medi",
			"bridge_protocol_version mqttv50",
			"notifications_local_only true",
			"keepalive_interval 20",
			"bridge_cafile /mosquitto/trust/ca.crt",
			"bridge_certfile /mosquitto/certificate/tls.crt",
			"bridge_keyfile /mosquitto/certificate/tls.key",
			"local_clientid local.media.home-assistant.uid-medi.<random>",
			"topic players/+/+/status out 0 liken/media/ liken/media/",
			`topic plays/+/+/commands in 1 "" liken/media/`,
		}, "\n") + "\n"
		if got := withoutDigest(bridgeConnection(t, w, "home-assistant")); got != want {
			t.Errorf("the connection of home-assistant is\n%s\nwant\n%s", got, want)
		}
		if len(secret.OwnerReferences) != 1 || secret.OwnerReferences[0].Kind != brokerKind || secret.OwnerReferences[0].Name != "bus" {
			t.Errorf("the Secret's owners are %+v, want the Broker bus", secret.OwnerReferences)
		}
		if got := w.bridge(t, "media", "home-assistant").Status.ClientID; got != "media.home-assistant.uid-medi" {
			t.Errorf("status.clientID is %q, want media.home-assistant.uid-medi", got)
		}
	})
}

// houseCredentials is a credentials Secret with the label that lets the
// Broker house use it.
func houseCredentials(label string, data map[string][]byte) corev1.Secret {
	return corev1.Secret{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Secret"},
		ObjectMeta: metav1.ObjectMeta{Name: "house-login", Namespace: "media", Labels: map[string]string{brokerLabel: label}},
		Data:       data}
}

func TestABridgeToAnExternalBrokerCarriesItsCAAndCredentials(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		ca := newTestCA(t)
		w.putCAConfigMap(ca)
		w.api.put(secretsStore, houseCredentials("house", map[string][]byte{"username": []byte("liken"), "password": []byte("s3cret")}))
		house := tlsBroker("house")
		house.Spec.External.CredentialsSecretName = "house-login"
		w.putBroker(house)
		w.putBroker(managedBroker("bus"))
		w.putBridge(bridgeTo("house", ""))
		w.waitForIdle()

		secret := bridgesSecret(t, w, "media", "bus")
		file := bridgeConnection(t, w, "home-assistant")
		for _, line := range []string{
			"address broker.example:8883",
			"bridge_cafile /mosquitto/bridges/home-assistant-ca.crt",
			"bridge_certfile /mosquitto/certificate/tls.crt",
			"bridge_keyfile /mosquitto/certificate/tls.key",
			"remote_username liken",
			"remote_password s3cret",
		} {
			if !containsLine(file, line) {
				t.Errorf("the connection of home-assistant is\n%s\nwant the line %q", file, line)
			}
		}
		if got := string(secret.Data["home-assistant-ca.crt"]); got != ca.pem {
			t.Errorf("home-assistant-ca.crt is\n%s\nwant the CA of the ConfigMap broker-ca\n%s", got, ca.pem)
		}
	})
}

func TestTheTLSOfABridgeFollowsTheRemoteAddress(t *testing.T) {
	cases := []struct {
		name    string
		remote  broker
		want    []string
		without []string
	}{
		{"a plaintext address", externalBrokerAt("house", "mqtt://broker.example"),
			[]string{"address broker.example:1883"}, []string{"bridge_cafile", "bridge_certfile", "bridge_tls_use_os_certs"}},
		{"a TLS address with no CA", externalBrokerAt("house", "mqtts://broker.example"),
			[]string{"address broker.example:8883", "bridge_tls_use_os_certs true", "bridge_certfile /mosquitto/certificate/tls.crt"},
			[]string{"bridge_cafile"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := startWorld(t)
				w.putBroker(c.remote)
				w.putBroker(managedBroker("bus"))
				w.putBridge(bridgeTo("house", ""))
				w.waitForIdle()
				file := bridgeConnection(t, w, "home-assistant")
				for _, line := range c.want {
					if !containsLine(file, line) {
						t.Errorf("the connection of home-assistant is\n%s\nwant the line %q", file, line)
					}
				}
				for _, setting := range c.without {
					if strings.Contains(file, setting) {
						t.Errorf("the connection of home-assistant is\n%s\nwant no %s", file, setting)
					}
				}
			})
		})
	}
}

// connectionName answers the name of the bridge's connection in
// bridges.conf.
func connectionName(t *testing.T, w *world) string {
	t.Helper()
	file := bridgeConnection(t, w, "home-assistant")
	return digestPattern.FindString(file)
}

// A changed Bridge gets a new connection name, so Mosquitto replaces
// that bridge at its next reload. A Bridge whose settings did not
// change keeps its name, so Mosquitto leaves it connected.
func TestABridgesConnectionNameChangesOnlyWithItsSettings(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.putBroker(managedBroker("bus"))
		w.putBroker(externalBrokerAt("house", "mqtt://broker.example"))
		b := bridgeTo("house", "")
		w.putBridge(b)
		w.waitForIdle()
		first := connectionName(t, w)

		b.Labels = map[string]string{"team": "media"}
		w.putBridge(b)
		other := bridgeTo("house", "")
		other.Name = "lights"
		w.putBridge(other)
		w.waitForIdle()
		if got := connectionName(t, w); got != first {
			t.Errorf("after a label and another Bridge, the connection is %s, want %s", got, first)
		}

		b.Spec.Topics = append(b.Spec.Topics, bridgeTopic{Pattern: "plays/+/+/status", Direction: directionOut})
		w.putBridge(b)
		w.waitForIdle()
		if got := connectionName(t, w); got == first || got == "" {
			t.Errorf("after a new topic, the connection is %q, want a name other than %s", got, first)
		}
	})
}

// A connection name with no digest of a version at its end, as an
// earlier release of the operator wrote it, stays while the settings
// stay. So an upgrade of the operator does not replace each bridge.
func TestABridgeKeepsAConnectionNameOfAnEarlierRelease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.putBroker(managedBroker("bus"))
		w.putBroker(externalBrokerAt("house", "mqtt://broker.example"))
		w.putBridge(bridgeTo("house", ""))
		w.waitForIdle()
		named := connectionName(t, w)
		earlier := named[:len("home-assistant-")+16]
		secret := bridgesSecret(t, w, "media", "bus")
		secret.Data[bridgesFile] = []byte(strings.ReplaceAll(string(secret.Data[bridgesFile]), named, earlier))
		w.api.put(secretsStore, secret)
		w.waitForIdle()

		if got := connectionName(t, w); got != earlier {
			t.Errorf("the connection is %s, want the name %s that bridges.conf contained", got, earlier)
		}
		if got := w.bridge(t, "media", "home-assistant").Status.Connection; got != earlier {
			t.Errorf("status.connection is %q, want %s", got, earlier)
		}
	})
}

// The kubelet writes a changed Secret into the running pod, and the
// reloader sends Mosquitto a SIGHUP, so a changed Bridge does not
// replace the broker's pod.
func TestABridgeChangesNeitherTheBrokersPodTemplateNorItsConfiguration(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.putBroker(externalBrokerAt("house", "mqtt://broker.example"))
		before, _, _ := storedBroker(t, w, managedBroker("bus"))
		w.putBridge(bridgeTo("house", ""))
		w.waitForIdle()

		var after appsv1.StatefulSet
		w.api.stored(t, statefulSetsStore, "media", "bus", &after)
		if before.Spec.Template.Annotations[configHashAnnotation] != after.Spec.Template.Annotations[configHashAnnotation] {
			t.Errorf("the pod template's %s changed from %q to %q when a Bridge was added", configHashAnnotation,
				before.Spec.Template.Annotations[configHashAnnotation], after.Spec.Template.Annotations[configHashAnnotation])
		}
		if bridgeConnection(t, w, "home-assistant") == "" {
			t.Errorf("bridges.conf of the Secret bus-bridges has no connection for home-assistant")
		}
	})
}

// The broker's pod mounts the Secret at /mosquitto/bridges in each
// container.
func TestTheBrokersPodMountsItsBridges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		statefulSet, _, _ := storedBroker(t, w, managedBroker("bus"))
		pod := statefulSet.Spec.Template.Spec
		var source *corev1.SecretVolumeSource
		for _, volume := range pod.Volumes {
			if volume.Name == "bridges" {
				source = volume.Secret
			}
		}
		if source == nil || source.SecretName != "bus-bridges" {
			t.Fatalf("the pod's volumes are %+v, want a volume bridges of the Secret bus-bridges", pod.Volumes)
		}
		for _, container := range pod.Containers {
			mounted := false
			for _, mount := range container.VolumeMounts {
				mounted = mounted || (mount.Name == "bridges" && mount.MountPath == "/mosquitto/bridges")
			}
			if !mounted {
				t.Errorf("the container %s mounts %+v, want bridges at /mosquitto/bridges", container.Name, container.VolumeMounts)
			}
		}
		// A Broker with no Bridge still gets the Secret, so its pod can
		// start.
		bridgesSecret(t, w, "media", "bus")
	})
}

// The connection name is public: it is in the topic of the bridge's
// state and in the message of Connected. So its digest covers the
// credentials Secret's UID and resourceVersion in place of the
// password, and a person who reads the name cannot test a guess of the
// password against it.
func TestABridgesConnectionNameCoversTheCredentialsSecretAndNotThePassword(t *testing.T) {
	name := func(password, version string) string {
		t.Helper()
		end := remoteEnd{address: "mqtts://broker.example:8883",
			credentials: credentials{username: "liken", password: password, version: version}}
		rendered, err := renderBridge(new(bridgeTo("house", "")), end, "local.media.home-assistant.uid-medi.random", writtenConnection{})
		if err != nil {
			t.Fatalf("renderBridge: %v", err)
		}
		if !strings.Contains(string(rendered.text), "\nremote_password "+password+"\n") {
			t.Fatalf("the connection is\n%s\nwant the line remote_password %s", rendered.text, password)
		}
		return rendered.connection
	}
	first := name("s3cret", "uid-login/41")
	if got := name("hunter2", "uid-login/41"); got != first {
		t.Errorf("with another password in the same version of the Secret, the connection is %s, want %s", got, first)
	}
	if got := name("s3cret", "uid-login/42"); got == first {
		t.Errorf("after the Secret changed, the connection is still %s, want a new name", got)
	}
}

func TestAChangedCredentialsSecretRenamesTheBridgesConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.api.put(secretsStore, houseCredentials("house", map[string][]byte{"username": []byte("liken"), "password": []byte("s3cret")}))
		house := externalBrokerAt("house", "mqtt://broker.example")
		house.Spec.External.CredentialsSecretName = "house-login"
		w.putBroker(house)
		w.putBroker(managedBroker("bus"))
		w.putBridge(bridgeTo("house", ""))
		w.waitForIdle()
		first := connectionName(t, w)

		w.api.put(secretsStore, houseCredentials("house", map[string][]byte{"username": []byte("liken"), "password": []byte("hunter2")}))
		w.waitForIdle()
		file := bridgeConnection(t, w, "home-assistant")
		if got := connectionName(t, w); got == first || !containsLine(file, "remote_password hunter2") {
			t.Errorf("after the password changed, the connection of home-assistant is\n%s\nwant remote_password hunter2 under a connection other than %s", file, first)
		}
	})
}

// localClientID answers the local_clientid line of a Bridge's
// connection.
func localClientID(t *testing.T, w *world, name string) string {
	t.Helper()
	file := bridgeConnection(t, w, name)
	for line := range strings.SplitSeq(file, "\n") {
		if id, found := strings.CutPrefix(line, "local_clientid "); found {
			return id
		}
	}
	t.Fatalf("the connection of %s is\n%s\nwant a local_clientid line", name, file)
	return ""
}

// The bridge's client on the local broker has an identifier too, and a
// client of the local broker that connects with it disconnects the
// bridge. Mosquitto's default, local.<remote_clientid>, is in the
// Bridge's status, so the operator sets a random one and keeps it in
// the Secret, where it stays for the life of the Bridge.
func TestABridgesLocalClientHasAnIdentifierThatNoOtherClientKnows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.putBroker(managedBroker("bus"))
		w.putBroker(externalBrokerAt("house", "mqtt://broker.example"))
		b := bridgeTo("house", "")
		w.putBridge(b)
		other := bridgeTo("house", "")
		other.Name = "lights"
		w.putBridge(other)
		w.waitForIdle()
		first := localClientID(t, w, "home-assistant")
		if !regexp.MustCompile(`^local\.media\.home-assistant\.uid-medi\.[A-Z2-7]{26}$`).MatchString(first) {
			t.Errorf("the local client identifier is %q, want local.media.home-assistant.uid-medi. and 26 random characters", first)
		}
		if lights := localClientID(t, w, "lights"); lights == first {
			t.Errorf("the Bridges home-assistant and lights both have the local client identifier %s", first)
		}

		b.Spec.Topics = append(b.Spec.Topics, bridgeTopic{Pattern: "plays/+/+/status", Direction: directionOut})
		w.putBridge(b)
		w.waitForIdle()
		if got := localClientID(t, w, "home-assistant"); got != first {
			t.Errorf("after a new topic, the local client identifier is %s, want %s", got, first)
		}
	})
}

// The operator makes a new local client identifier on each pass until
// the watch delivers the Secret that it wrote. The connection name does
// not depend on the identifier, so those passes do not rename the
// bridge, and Mosquitto does not replace it.
func TestABridgesConnectionNameDoesNotDependOnItsLocalClientIdentifier(t *testing.T) {
	name := func(localID string) string {
		t.Helper()
		rendered, err := renderBridge(new(bridgeTo("house", "")), remoteEnd{address: "mqtt://broker.example"}, localID, writtenConnection{})
		if err != nil {
			t.Fatalf("renderBridge: %v", err)
		}
		return rendered.connection
	}
	if first, second := name("local.media.home-assistant.uid-medi.A"), name("local.media.home-assistant.uid-medi.B"); first != second {
		t.Errorf("the connection is %s with one local identifier and %s with another, want one name", first, second)
	}
}
