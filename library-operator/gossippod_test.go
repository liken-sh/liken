package main

import (
	"slices"
	"testing"
)

func containerNamed(spec PodSpec, name string) Container {
	for _, container := range append(slices.Clone(spec.InitContainers), spec.Containers...) {
		if container.Name == name {
			return container
		}
	}
	return Container{}
}

func TestAnAgentInAModeWithTLSCarriesTheContract(t *testing.T) {
	tests := []struct {
		mode    gossipMode
		tlsMode string
	}{
		{gossipPermissive, "permissive"},
		{gossipMutualTLS, "mutual"},
	}
	for _, test := range tests {
		t.Run(string(test.mode), func(t *testing.T) {
			pod := buildCatalogPod(housekeepingCatalog(), 0, 1, testScannerImage, testCorrosionImage, testBusAddress, defaultTopicBase)
			applyGossip(pod.Metadata.Namespace, &pod.Metadata, &pod.Spec, test.mode, defaultGossipSettings())

			agent := containerNamed(pod.Spec, catalogContainer)
			credentials := "/var/run/library.liken.sh/gossip/credentials/credentials.pem"
			want := map[string]string{
				"GOSSIP__PLAINTEXT":                "false",
				"GOSSIP__TLS__MODE":                test.tlsMode,
				"GOSSIP__TLS__CERT_FILE":           credentials,
				"GOSSIP__TLS__KEY_FILE":            credentials,
				"GOSSIP__TLS__CA_FILE":             "/var/run/library.liken.sh/gossip/trust/ca.pem",
				"GOSSIP__TLS__PEER_URI_SAN":        "spiffe://library.liken.sh/ns/" + pod.Metadata.Namespace + "/store/catalog",
				"GOSSIP__TLS__KEY_EXCHANGE_GROUPS": "X25519MLKEM768,SECP256R1MLKEM768",
			}
			for name, value := range want {
				if got := envOf(agent)[name]; got != value {
					t.Errorf("%s = %q, want %q", name, got, value)
				}
			}
			for _, mount := range agent.VolumeMounts {
				if mount.SubPath != "" {
					t.Errorf("the mount %s uses subPath", mount.Name)
				}
			}
			if _, found := envOf(containerNamed(pod.Spec, confirmerContainer))["GOSSIP__TLS__MODE"]; found {
				t.Error("a container that is not the agent has the TLS settings")
			}
			if got := pod.Metadata.Labels[gossipModeLabelKey]; got != string(test.mode) {
				t.Errorf("label = %q, want %s", got, test.mode)
			}
			if !projectsStore(pod, gossipCatalogStore) {
				t.Error("the pod has no certificate volume for the catalog")
			}
		})
	}
}

func TestAPlaintextPodCarriesNoCertificate(t *testing.T) {
	pod := buildCatalogPod(housekeepingCatalog(), 0, 1, testScannerImage, testCorrosionImage, testBusAddress, defaultTopicBase)
	volumes := len(pod.Spec.Volumes)
	applyGossip(pod.Metadata.Namespace, &pod.Metadata, &pod.Spec, gossipPlaintext, defaultGossipSettings())

	if len(pod.Spec.Volumes) != volumes {
		t.Errorf("volumes = %d, want %d", len(pod.Spec.Volumes), volumes)
	}
	if _, found := envOf(containerNamed(pod.Spec, catalogContainer))["GOSSIP__PLAINTEXT"]; found {
		t.Error("a plaintext agent has GOSSIP__PLAINTEXT")
	}
	if got := pod.Metadata.Labels[gossipModeLabelKey]; got != string(gossipPlaintext) {
		t.Errorf("label = %q, want Plaintext", got)
	}
}

func TestAScreenHasACertificateForEachStore(t *testing.T) {
	player := &Player{Metadata: ObjectMeta{Name: "den", Namespace: testLibraryNamespace}}
	pod := buildScreenPod(player, nil, nil, testBrowserImage, testCorrosionImage, defaultTopicBase, nil)
	applyGossip(pod.Metadata.Namespace, &pod.Metadata, &pod.Spec, gossipMutualTLS, defaultGossipSettings())

	for _, store := range []gossipStore{gossipCatalogStore, gossipProgressStore} {
		if !projectsStore(pod, store) {
			t.Errorf("no certificate volume for the %s store", store)
		}
	}
	progress := containerNamed(pod.Spec, progressContainer)
	if got := envOf(progress)["GOSSIP__TLS__PEER_URI_SAN"]; got != gossipIdentity(testLibraryNamespace, gossipProgressStore) {
		t.Errorf("the progress agent's identity = %q", got)
	}
	if !slices.ContainsFunc(progress.VolumeMounts, func(mount VolumeMount) bool {
		return mount.Name == "gossip-certificate-progress"
	}) {
		t.Error("the progress agent does not mount its own store's certificate")
	}
}

func TestAPodWithNoAgentIsLeftAlone(t *testing.T) {
	meta := ObjectMeta{}
	spec := PodSpec{Containers: []Container{{Name: "jellyfin"}}}
	applyGossip(testLibraryNamespace, &meta, &spec, gossipMutualTLS, defaultGossipSettings())
	if meta.Labels != nil || len(spec.Volumes) != 0 {
		t.Errorf("a pod with no agent was changed: %+v %+v", meta, spec)
	}
}
