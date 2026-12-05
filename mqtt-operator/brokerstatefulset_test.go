package main

// The pod that runs a managed Broker, and the Service in front of it.

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// storedBroker runs the Broker and answers the StatefulSet, the Service,
// and the ConfigMap that the operator wrote for it.
func storedBroker(t *testing.T, w *world, b broker) (appsv1.StatefulSet, corev1.Service, corev1.ConfigMap) {
	t.Helper()
	w.putBroker(b)
	w.waitForIdle()
	var statefulSet appsv1.StatefulSet
	var service corev1.Service
	var config corev1.ConfigMap
	for resource, out := range map[string]any{statefulSetsStore: &statefulSet, servicesStore: &service, configMapsStore: &config} {
		if !w.api.stored(t, resource, "media", b.Name, out) {
			t.Fatalf("the operator wrote no %s named %s", resource, b.Name)
		}
	}
	return statefulSet, service, config
}

// projectionsOf answers the pod's podCertificate projection and its
// clusterTrustBundle projection, or nil for one it does not have.
func projectionsOf(spec corev1.PodSpec) (certificate *corev1.PodCertificateProjection, trust *corev1.ClusterTrustBundleProjection) {
	for _, volume := range spec.Volumes {
		if volume.Projected == nil {
			continue
		}
		for _, source := range volume.Projected.Sources {
			if source.PodCertificate != nil {
				certificate = source.PodCertificate
			}
			if source.ClusterTrustBundle != nil {
				trust = source.ClusterTrustBundle
			}
		}
	}
	return certificate, trust
}

// containsLine reports whether the file has the line.
func containsLine(file, line string) bool {
	return slices.Contains(strings.Split(file, "\n"), line)
}

// The broker's pod runs Mosquitto as uid 1883 with a read-only root
// filesystem and no capabilities, reads its key exchange groups from
// openssl.cnf, gets its certificate from the signer, and trusts the
// signer's bundles. Each row is a value that a person reads in the
// manual or that the broker needs to start.
func TestTheBrokersPodRunsMosquittoWithTheSignersCertificate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		statefulSet, service, _ := storedBroker(t, w, managedBroker("bus"))
		pod := statefulSet.Spec.Template
		mosquitto, reloader := pod.Spec.Containers[0], pod.Spec.Containers[1]
		certificate, trust := projectionsOf(pod.Spec)
		dropAll := (&corev1.Capabilities{Drop: []corev1.Capability{"ALL"}}).String()
		bundleSelector := (&metav1.LabelSelector{MatchLabels: map[string]string{bundleLabel: bundleLabelValue}}).String()
		cases := []struct {
			name      string
			got, want string
		}{
			{"the replicas", fmt.Sprint(*statefulSet.Spec.Replicas), "1"},
			{"the pod management policy", string(statefulSet.Spec.PodManagementPolicy), "Parallel"},
			{"the claims kept when the Broker is deleted", string(statefulSet.Spec.PersistentVolumeClaimRetentionPolicy.WhenDeleted), "Retain"},
			{"the claims kept when the StatefulSet scales down", string(statefulSet.Spec.PersistentVolumeClaimRetentionPolicy.WhenScaled), "Retain"},
			{"the claim templates", fmt.Sprint(len(statefulSet.Spec.VolumeClaimTemplates)), "0"},
			{"the shared process namespace", fmt.Sprint(*pod.Spec.ShareProcessNamespace), "true"},
			{"the user", fmt.Sprint(*pod.Spec.SecurityContext.RunAsUser), "1883"},
			{"the ServiceAccount", pod.Spec.ServiceAccountName, "bus"},
			{"the containers", mosquitto.Name + " " + reloader.Name, "mosquitto reloader"},
			{"Mosquitto's image", mosquitto.Image, mosquittoImage},
			{"Mosquitto's program", mosquitto.Command[len(mosquitto.Command)-1][strings.LastIndex(mosquitto.Command[len(mosquitto.Command)-1], "exec "):],
				"exec /usr/sbin/mosquitto -c /mosquitto/config/mosquitto.conf"},
			{"Mosquitto's OpenSSL configuration", fmt.Sprint(mosquitto.Env), "[{OPENSSL_CONF /mosquitto/config/openssl.cnf nil}]"},
			{"Mosquitto's root filesystem", fmt.Sprint(*mosquitto.SecurityContext.ReadOnlyRootFilesystem), "true"},
			{"Mosquitto's capabilities", mosquitto.SecurityContext.Capabilities.String(), dropAll},
			{"Mosquitto's resources", fmt.Sprint(mosquitto.Resources.Requests.Cpu(), " ", mosquitto.Resources.Requests.Memory(), " ",
				mosquitto.Resources.Limits.Memory()), "10m 16Mi 64Mi"},
			{"the reloader's image", reloader.Image, mosquittoImage},
			{"the reloader's shell", strings.Join(reloader.Command[:2], " "), "/bin/sh -c"},
			{"the reloader's directories", strings.Join(reloader.Command[4:], " "), "/mosquitto/certificate /mosquitto/bridges /mosquitto/loaded"},
			{"the reloader's root filesystem", fmt.Sprint(*reloader.SecurityContext.ReadOnlyRootFilesystem), "true"},
			{"the reloader's capabilities", reloader.SecurityContext.Capabilities.String(), dropAll},
			{"the certificate's signer", certificate.SignerName, signerName},
			{"the certificate's key type", certificate.KeyType, "ECDSAP384"},
			{"the trusted signer", *trust.SignerName, signerName},
			{"the trusted bundles' selector", trust.LabelSelector.String(), bundleSelector},
			{"the Service's selector", fmt.Sprint(service.Spec.Selector), fmt.Sprint(map[string]string{brokerLabel: pod.Labels[brokerLabel]})},
			{"the Service's target port", service.Spec.Ports[0].TargetPort.String(), mosquitto.Ports[0].Name},
		}
		for _, c := range cases {
			if c.got != c.want {
				t.Errorf("%s is %q, want %q", c.name, c.got, c.want)
			}
		}
	})
}

// The readiness probe reads the pod's listening sockets from /proc and
// opens no connection, because each connection that closes before a TLS
// handshake makes Mosquitto log an error. It checks every listener of
// the Broker, with each port in the hexadecimal of /proc/net/tcp.
func TestTheBrokersReadinessProbeChecksEachListenerWithoutConnecting(t *testing.T) {
	listening := func(port string) string {
		return "grep -qsE '^ *[0-9]+: [0-9A-F]+:" + port + " [0-9A-F]+:0000 0A ' /proc/net/tcp /proc/net/tcp6"
	}
	cases := []struct {
		name      string
		plaintext *int32
		want      string
	}{
		{"the TLS listener alone", nil, listening("22B3")},
		{"the TLS and plaintext listeners", new(int32(1883)), listening("22B3") + " && " + listening("075B")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := startWorld(t)
				b := managedBroker("bus")
				b.Spec.PlaintextPort = c.plaintext
				statefulSet, _, _ := storedBroker(t, w, b)
				probe := statefulSet.Spec.Template.Spec.Containers[0].ReadinessProbe
				if probe.TCPSocket != nil {
					t.Errorf("the probe connects to port %s", probe.TCPSocket.Port.String())
				}
				if probe.Exec == nil {
					t.Fatalf("the probe runs no command")
				}
				if got, want := fmt.Sprint(probe.Exec.Command), fmt.Sprint([]string{"/bin/sh", "-c", c.want}); got != want {
					t.Errorf("the probe's command is %s, want %s", got, want)
				}
			})
		})
	}
}

func TestABrokersResourcesReplaceTheDefaults(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		b := managedBroker("bus")
		b.Spec.Resources = &corev1.ResourceRequirements{Limits: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("256Mi")}}
		statefulSet, _, _ := storedBroker(t, w, b)
		if got := statefulSet.Spec.Template.Spec.Containers[0].Resources; got.Limits.Memory().String() != "256Mi" || len(got.Requests) != 0 {
			t.Errorf("Mosquitto has the resources %+v, want a memory limit of 256Mi alone", got)
		}
	})
}

// A change to the spec reaches the Service, the configuration, and the
// address. The pod template records a digest of the configuration, so
// the change also replaces the pod, and Mosquitto reads the new file.
func TestAChangedBrokerUpdatesItsObjectsAndReplacesItsPod(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		before, _, _ := storedBroker(t, w, managedBroker("bus"))
		b := managedBroker("bus")
		b.Spec.Port = new(int32(8884))
		after, service, config := storedBroker(t, w, b)

		if got := service.Spec.Ports[0].Port; got != 8884 {
			t.Errorf("the Service's port is %d, want 8884", got)
		}
		if got := config.Data[mosquittoConfigFile]; !containsLine(got, "listener 8884") {
			t.Errorf("mosquitto.conf is\n%s\nwant a listener on 8884", got)
		}
		if got := w.broker(t, "media", "bus").Status.Address; got != "mqtts://bus.media.svc:8884" {
			t.Errorf("status.address is %q, want mqtts://bus.media.svc:8884", got)
		}
		annotation := func(d appsv1.StatefulSet) string { return d.Spec.Template.Annotations[configHashAnnotation] }
		if annotation(before) == annotation(after) {
			t.Errorf("the pod template's %s is %q before and after the change, want a new value", configHashAnnotation, annotation(after))
		}
	})
}
