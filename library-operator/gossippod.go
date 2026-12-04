package main

// What a pod with a Corrosion agent carries so that its agent gossips
// over mutual TLS (plan 104). The kubelet asks this operator's signer for
// a certificate for each agent's store, and writes the key and the
// certificate to one file in a projected volume. A second projected
// volume holds the CAs of the signer's ClusterTrustBundles. Only the
// agent's container mounts them, and never with subPath, because the
// kubelet does not update a file that a subPath mount names.
//
// The image's configuration sets plaintext, and that setting wins over a
// tls section, so the agent's environment sets GOSSIP__PLAINTEXT=false
// and the TLS settings, which Corrosion reads over its configuration
// file. The TLS settings name the pod's namespace and store, so they
// cannot be in the image's file.

import (
	"maps"
	"slices"
)

// The signer name the projections name and the signer answers for.
const gossipSignerName = "library.liken.sh/gossip"

// The label that tells an operator of the 2026.12.03 releases that a pod
// gossips over mutual TLS. That operator counts a member without it as
// plaintext, so after a rollback to it, a pod without the label would
// start a switch that replaces each copy twice and each screen once.
// This operator reads the label nowhere. It is not part of the template
// hash, so stamping it replaces no pod.
const (
	gossipModeLabelKey   = "library.liken.sh/gossip-mode"
	gossipModeLabelValue = "MutualTLS"
)

// The key of the request's user annotation that names the store. The
// kubelet copies it from the projection into each request.
const gossipStoreAnnotation = "library.liken.sh/store"

// The annotation in which the signer records when the certificate of one
// store expires, on the pod it issued for. The pass reads it for
// GossipSecured, so the fact survives a restart of the operator.
func notAfterAnnotation(store gossipStore) string {
	return "library.liken.sh/gossip-certificate-not-after-" + string(store)
}

// The annotation in which the signer records when the certificate of one
// store starts, so the pass reads each leaf's own lifetime and not the
// setting, which can have changed since the signer issued it.
func notBeforeAnnotation(store gossipStore) string {
	return "library.liken.sh/gossip-certificate-not-before-" + string(store)
}

// refusedAnnotation records on a member pod that the signer refused the
// certificate of one store, as the reason and the time. The API server
// deletes each request 15 minutes after its creation, and the kubelet
// does not ask again, so the pod records the refusal for as long as the
// pod lives, and GossipSecured reads it there.
func refusedAnnotation(store gossipStore) string {
	return "library.liken.sh/gossip-certificate-refused-" + string(store)
}

// The label every ClusterTrustBundle of the signer carries, which the
// trust projection selects on. A projection that names a signer selects
// nothing without a selector.
const (
	gossipBundleLabelKey   = scannerLabelKey
	gossipBundleLabelValue = "library-gossip-ca"
)

// The paths of the contract with the agent (plan 104's build contract).
const (
	gossipCredentialsDir  = "/var/run/library.liken.sh/gossip/credentials"
	gossipCredentialsFile = "credentials.pem"
	gossipTrustDir        = "/var/run/library.liken.sh/gossip/trust"
	gossipTrustFile       = "ca.pem"
	gossipTrustVolume     = "gossip-trust"
)

// The variables of the contract. Corrosion reads a variable over the
// matching setting of its configuration file.
const (
	gossipPlaintextVariable   = "GOSSIP__PLAINTEXT"
	gossipTLSModeVariable     = "GOSSIP__TLS__MODE"
	gossipCertFileVariable    = "GOSSIP__TLS__CERT_FILE"
	gossipKeyFileVariable     = "GOSSIP__TLS__KEY_FILE"
	gossipCAFileVariable      = "GOSSIP__TLS__CA_FILE"
	gossipPeerURISANVariable  = "GOSSIP__TLS__PEER_URI_SAN"
	gossipKeyExchangeVariable = "GOSSIP__TLS__KEY_EXCHANGE_GROUPS"
)

// gossipStore names one of the namespace's two Corrosion clusters, and
// the identity a member of it has.
type gossipStore string

const (
	gossipCatalogStore  gossipStore = catalogStoreLabelValue
	gossipProgressStore gossipStore = progressStoreLabelValue
)

// The agent container of each store, by its name in every pod the
// operator builds.
var gossipAgentContainers = map[string]gossipStore{
	catalogContainer:  gossipCatalogStore,
	progressContainer: gossipProgressStore,
}

// gossipIdentity is the URI SAN of one store's members. An agent accepts
// a peer only with its own store's identity, so a member of one store or
// one namespace cannot join another.
func gossipIdentity(namespace string, store gossipStore) string {
	return "spiffe://library.liken.sh/ns/" + namespace + "/store/" + string(store)
}

// The volume of one store's certificate. A screen pod has one for each
// store, and the name of each is in the kubelet's messages about it.
func gossipCertificateVolume(store gossipStore) string {
	return "gossip-certificate-" + string(store)
}

// The member label of each store, which the signer checks on the pod.
func gossipMemberLabel(store gossipStore) string {
	if store == gossipProgressStore {
		return progressMemberLabelKey
	}
	return memberLabelKey
}

// applyGossip gives each agent container of a pod its certificate, the
// CAs, and its settings, and labels the pod. A pod with no agent is left as it is. The
// namespace is the pod's, which a Job's pod template does not state.
func applyGossip(namespace string, meta *ObjectMeta, spec *PodSpec, settings gossipSettings) {
	if !runsAgent(spec) {
		return
	}
	meta.Labels = maps.Clone(meta.Labels)
	if meta.Labels == nil {
		meta.Labels = map[string]string{}
	}
	meta.Labels[gossipModeLabelKey] = gossipModeLabelValue
	stores := applyGossipToContainers(spec.InitContainers, namespace, settings)
	stores = append(stores, applyGossipToContainers(spec.Containers, namespace, settings)...)
	spec.Volumes = slices.Clone(spec.Volumes)
	for _, store := range stores {
		spec.Volumes = append(spec.Volumes, gossipCertificateVolumeSource(store, settings))
	}
	signer := gossipSignerName
	spec.Volumes = append(spec.Volumes, Volume{Name: gossipTrustVolume, Projected: &ProjectedVolumeSource{
		Sources: []VolumeProjection{{ClusterTrustBundle: &ClusterTrustBundleProjection{
			SignerName:    &signer,
			LabelSelector: &LabelSelector{MatchLabels: map[string]string{gossipBundleLabelKey: gossipBundleLabelValue}},
			Path:          gossipTrustFile,
		}}},
	}})
}

// runsAgent reports whether any container of the pod is an agent.
func runsAgent(spec *PodSpec) bool {
	for _, containers := range [][]Container{spec.InitContainers, spec.Containers} {
		for index := range containers {
			if _, agent := gossipAgentContainers[containers[index].Name]; agent {
				return true
			}
		}
	}
	return false
}

// applyGossipToContainers gives each agent in the list its mounts and its
// settings, and returns the stores of the agents it found.
func applyGossipToContainers(containers []Container, namespace string, settings gossipSettings) []gossipStore {
	var stores []gossipStore
	for index := range containers {
		container := &containers[index]
		store, agent := gossipAgentContainers[container.Name]
		if !agent {
			continue
		}
		stores = append(stores, store)
		credentials := gossipCredentialsDir + "/" + gossipCredentialsFile
		container.Env = append(slices.Clone(container.Env),
			EnvVar{Name: gossipPlaintextVariable, Value: "false"},
			EnvVar{Name: gossipTLSModeVariable, Value: "mutual"},
			EnvVar{Name: gossipCertFileVariable, Value: credentials},
			EnvVar{Name: gossipKeyFileVariable, Value: credentials},
			EnvVar{Name: gossipCAFileVariable, Value: gossipTrustDir + "/" + gossipTrustFile},
			EnvVar{Name: gossipPeerURISANVariable, Value: gossipIdentity(namespace, store)},
			EnvVar{Name: gossipKeyExchangeVariable, Value: settings.keyExchangeGroups},
		)
		container.VolumeMounts = append(slices.Clone(container.VolumeMounts),
			VolumeMount{Name: gossipCertificateVolume(store), MountPath: gossipCredentialsDir, ReadOnly: true},
			VolumeMount{Name: gossipTrustVolume, MountPath: gossipTrustDir, ReadOnly: true},
		)
	}
	return stores
}

// The projected volume of one store's certificate. The lifetime the
// projection asks for is the setting, so the signer issues the full
// lifetime.
func gossipCertificateVolumeSource(store gossipStore, settings gossipSettings) Volume {
	expiration := settings.leafMaxExpirationSeconds()
	return Volume{Name: gossipCertificateVolume(store), Projected: &ProjectedVolumeSource{
		Sources: []VolumeProjection{{PodCertificate: &PodCertificateProjection{
			SignerName:           gossipSignerName,
			KeyType:              settings.leafKeyType,
			MaxExpirationSeconds: &expiration,
			CredentialBundlePath: gossipCredentialsFile,
			UserAnnotations:      map[string]string{gossipStoreAnnotation: string(store)},
		}}},
	}}
}

// projectsStore reports whether the pod has a podCertificate projection
// of this signer for the store.
func projectsStore(pod *Pod, store gossipStore) bool {
	for _, volume := range pod.Spec.Volumes {
		if volume.Projected == nil {
			continue
		}
		for _, source := range volume.Projected.Sources {
			projection := source.PodCertificate
			if projection != nil && projection.SignerName == gossipSignerName &&
				projection.UserAnnotations[gossipStoreAnnotation] == string(store) {
				return true
			}
		}
	}
	return false
}

// gossipsInPlaintext reports whether a pod runs an agent with no
// certificate volume. Only an operator from before plan 104 built such a
// pod, and its agent cannot gossip with a member that this operator
// built.
func gossipsInPlaintext(pod *Pod) bool {
	return runsAgent(&pod.Spec) && !projectsStore(pod, gossipCatalogStore) && !projectsStore(pod, gossipProgressStore)
}
