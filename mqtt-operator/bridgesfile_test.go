package main

// Every Bridge of a local Broker is one connection in the single file
// bridges.conf of the Secret <broker>-bridges, and Mosquitto reads a
// copy of that file that the broker's pod keeps in memory.

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	corev1 "k8s.io/api/core/v1"
)

// connectionsIn answers the connection names of a bridges.conf, in the
// order of the file.
func connectionsIn(file string) []string {
	var names []string
	for line := range strings.SplitSeq(file, "\n") {
		if name, found := strings.CutPrefix(line, "connection "); found {
			names = append(names, name)
		}
	}
	return names
}

func TestEveryBridgeOfABrokerIsAConnectionInOneFile(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.putBroker(managedBroker("bus"))
		w.putBroker(externalBrokerAt("house", "mqtt://broker.example"))
		for _, name := range []string{"weather", "home-assistant", "lights"} {
			b := bridgeTo("house", "")
			b.Name = name
			w.putBridge(b)
		}
		w.waitForIdle()

		secret := bridgesSecret(t, w, "media", "bus")
		if keys := slices.Sorted(func(yield func(string) bool) {
			for key := range secret.Data {
				if !yield(key) {
					return
				}
			}
		}); fmt.Sprint(keys) != "[bridges.conf]" {
			t.Errorf("the Secret bus-bridges has the keys %v, want bridges.conf alone", keys)
		}
		names := connectionsIn(string(secret.Data[bridgesFile]))
		want := []string{"home-assistant-", "lights-", "weather-"}
		if len(names) != len(want) {
			t.Fatalf("bridges.conf has the connections %v, want one for each of %v in the order of their names", names, want)
		}
		for i, prefix := range want {
			if !strings.HasPrefix(names[i], prefix) {
				t.Errorf("bridges.conf has the connections %v, want one for each of %v in the order of their names", names, want)
			}
		}
	})
}

// A Broker with no Bridge still gets bridges.conf, with no connection,
// so the link of the file in the pod's volume exists from the pod's
// start and the kubelet never removes it.
func TestABrokerWithNoBridgeHasAnEmptyBridgesFile(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.putBroker(managedBroker("bus"))
		w.waitForIdle()
		secret := bridgesSecret(t, w, "media", "bus")
		file, found := secret.Data[bridgesFile]
		if !found || len(secret.Data) != 1 || len(file) != 0 {
			t.Errorf("the Secret of a Broker with no Bridge has %d keys and bridges.conf %q, want bridges.conf alone and empty",
				len(secret.Data), file)
		}
	})
}

// Mosquitto reads its bridges from a copy of bridges.conf in a memory
// volume of the pod, which it makes as it starts and which the
// reloader replaces before each SIGHUP. So Mosquitto never reads the
// kubelet's links in the Secret's volume. A Secret that an earlier
// release of the operator wrote has no bridges.conf, and Mosquitto
// then starts with an empty copy, so the pod runs until the operator
// writes the Secret again.
func TestMosquittoReadsACopyOfTheBridgesFile(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		statefulSet, _, config := storedBroker(t, w, managedBroker("bus"))
		pod := statefulSet.Spec.Template.Spec
		var loaded *corev1.EmptyDirVolumeSource
		for _, volume := range pod.Volumes {
			if volume.Name == "loaded" {
				loaded = volume.EmptyDir
			}
		}
		if loaded == nil || loaded.Medium != corev1.StorageMediumMemory {
			t.Fatalf("the pod's volumes are %+v, want an emptyDir loaded in memory, because the copy contains passwords", pod.Volumes)
		}
		for _, container := range pod.Containers {
			mounted := false
			for _, mount := range container.VolumeMounts {
				mounted = mounted || (mount.Name == "loaded" && mount.MountPath == "/mosquitto/loaded" && !mount.ReadOnly)
			}
			if !mounted {
				t.Errorf("the container %s mounts %+v, want loaded at /mosquitto/loaded, writable", container.Name, container.VolumeMounts)
			}
		}
		if got := config.Data[mosquittoConfigFile]; !strings.HasSuffix(got, "\ninclude_dir /mosquitto/loaded\n") {
			t.Errorf("mosquitto.conf is\n%s\nwant it to end with include_dir /mosquitto/loaded", got)
		}
		mosquitto := pod.Containers[0]
		wantCommand := "if [ -e /mosquitto/bridges/bridges.conf ]" +
			"; then cp /mosquitto/bridges/bridges.conf /mosquitto/loaded/.bridges.conf.mosquitto" +
			"; else echo \"mosquitto: found no /mosquitto/bridges/bridges.conf, so Mosquitto starts with no bridge\"" +
			" && : > /mosquitto/loaded/.bridges.conf.mosquitto; fi" +
			" && mv -f /mosquitto/loaded/.bridges.conf.mosquitto /mosquitto/loaded/bridges.conf" +
			" && exec /usr/sbin/mosquitto -c /mosquitto/config/mosquitto.conf"
		if got := fmt.Sprint(mosquitto.Command); got != fmt.Sprint([]string{"/bin/sh", "-c", wantCommand}) {
			t.Errorf("Mosquitto's command is %s, want a copy of bridges.conf, or an empty copy when the Secret has none, and then Mosquitto", got)
		}
		if got := strings.Join(pod.Containers[1].Command[4:], " "); got != "/mosquitto/certificate /mosquitto/bridges /mosquitto/loaded" {
			t.Errorf("the reloader's arguments are %q, want the certificate's directory, the Secret's, and the copy's", got)
		}
	})
}
