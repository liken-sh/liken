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

func TestAnAgentCarriesTheMutualTLSContract(t *testing.T) {
	pod := buildCatalogPod(housekeepingCatalog(), 0, 1, testScannerImage, testCorrosionImage, testBusAddress, defaultTopicBase)
	applyGossip(pod.Metadata.Namespace, &pod.Metadata, &pod.Spec, defaultGossipSettings())

	agent := containerNamed(pod.Spec, catalogContainer)
	credentials := "/var/run/library.liken.sh/gossip/credentials/credentials.pem"
	want := map[string]string{
		"GOSSIP__PLAINTEXT":                "false",
		"GOSSIP__TLS__MODE":                "mutual",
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
	if !projectsStore(pod, gossipCatalogStore) {
		t.Error("the pod has no certificate volume for the catalog")
	}
	if gossipsInPlaintext(pod) {
		t.Error("the pod counts as a plaintext member")
	}
	// An operator of the 2026.12.03 releases counts a pod without the
	// label as plaintext, so a rollback to it would start a switch.
	if got := pod.Metadata.Labels["library.liken.sh/gossip-mode"]; got != "MutualTLS" {
		t.Errorf("gossip-mode label = %q, want MutualTLS", got)
	}
}

func TestAScreenHasACertificateForEachStore(t *testing.T) {
	player := &Player{Metadata: ObjectMeta{Name: "den", Namespace: testLibraryNamespace}}
	pod := buildScreenPod(player, nil, nil, testBrowserImage, testCorrosionImage, defaultTopicBase, nil)
	applyGossip(pod.Metadata.Namespace, &pod.Metadata, &pod.Spec, defaultGossipSettings())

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
	applyGossip(testLibraryNamespace, &meta, &spec, defaultGossipSettings())
	if meta.Labels != nil || len(spec.Volumes) != 0 || len(spec.Containers[0].Env) != 0 {
		t.Errorf("a pod with no agent was changed: %+v %+v", meta, spec)
	}
}
