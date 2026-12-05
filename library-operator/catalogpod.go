package main

// The catalog pods are what a Catalog becomes at run time: one durable
// copy per replica the Catalog asks for, owned by the Catalog, every one
// of them on the store's one claim. The first copy reports
// what it holds over the bus. They are the long-running members of the gossip
// cluster, and every worker Job joins that cluster for the length of its
// run. The agent's write API is loopback only, and the reporter reads it
// from inside its own pod. The agent also answers on the pod network,
// with the Prometheus metrics port Corrosion's own configuration opens
// (corrosion/config.toml), which the catalog PodMonitor scrapes.

import (
	"context"
	"strings"
	"time"

	"github.com/liken-sh/liken/kubernetes/endedpods"
)

// The name every durable copy of the namespace's catalog is numbered
// from. It derives from the Catalog, so every pass names the same pods
// and the operator keeps no record of them.
func catalogStoreName(catalog string) string {
	return catalog + "-catalog"
}

// The label pair the catalog pod carries: the name label that
// tells it from a Job's pod and a screen pod, and the member label the
// namespace's EndpointSlice is written over.
//
// The store label is the third. It tells a durable copy of the catalog
// from every other pod that holds a catalog agent.
func catalogPodLabels() map[string]string {
	return withMemberLabel(map[string]string{
		scannerLabelKey: catalogLabelValue,
		storeLabelKey:   catalogStoreLabelValue,
	})
}

// The pod that the Catalog creates. It is a function of the Catalog
// and the operator's own settings alone, so two passes over an
// unchanged Catalog build the same pod, which is what makes the
// template hash mean anything.
//
// buildCatalogPod builds one copy of the catalog. The index names which
// copy this is, and copies is how many copies of the store the pass
// stands, because a store of two or more runs catchup on every copy.
func buildCatalogPod(catalog *NamespaceCatalog, index, copies int, scannerImage, corrosionImage, busAddress, topicBase string) *Pod {
	store := catalogStoreOf(catalog)
	grace := int64(scannerGracePeriod)
	// The reporter holds no Kubernetes credential; it publishes over
	// the bus, and the operator alone writes a status.
	noToken := false
	sidecars, containers := catalogPodContainers(catalog, index, copies, scannerImage, corrosionImage, busAddress, topicBase)
	return &Pod{
		APIVersion: podAPIVersion,
		Kind:       "Pod",
		Metadata: ObjectMeta{
			Name:            store.replicaName(index),
			Namespace:       catalog.Metadata.Namespace,
			Labels:          catalogPodLabels(),
			OwnerReferences: []OwnerReference{catalogObjectOwner(catalog)},
		},
		Spec: PodSpec{
			// The catalog pod is a long-running service and not a run to
			// completion, so the kubelet restarts a container that
			// exits rather than letting the pod end.
			RestartPolicy:                 "Always",
			TerminationGracePeriodSeconds: &grace,
			AutomountServiceAccountToken:  &noToken,
			Affinity:                      store.antiAffinity(),
			InitContainers:                sidecars,
			Containers:                    containers,
			Volumes: []Volume{
				{Name: catalogVolumeName, PersistentVolumeClaim: &PersistentVolumeClaimVolumeSource{
					ClaimName: catalogClaimFor(catalog),
				}},
			},
		},
	}
}

// The containers one copy of the catalog runs, as the native
// sidecars and the containers beside them. Every copy carries the confirmer
// over its agent, because every copy is a copy a Job can hand off to. The
// first copy carries the reporter as well, because one namespace publishes
// one report. Every copy of a store of two or more carries catchup, which
// judges whether the copy has caught up with its peers.
func catalogPodContainers(catalog *NamespaceCatalog, index, copies int, scannerImage, corrosionImage, busAddress, topicBase string) ([]Container, []Container) {
	agent := catalogSidecar(corrosionImage)
	containers := []Container{confirmerSidecar(scannerImage)}
	if index == 0 {
		reporter := reporterSidecar(catalog, scannerImage, busAddress, topicBase)
		if copies > 1 {
			reporter.Env = append(reporter.Env, EnvVar{Name: catchupReadyVariable, Value: catchupReadyURL})
		}
		containers = append([]Container{reporter}, containers...)
	}
	if copies > 1 {
		containers = append(containers, catchupSidecar(scannerImage, defaultCatalogAPI, agentMetricsURL(catalogMetricsPort)))
	}
	return []Container{agent}, containers
}

// catalogNameVariable names the namespace's Catalog to each container that
// serves it and connects to the broker: the reporter, the progress role,
// and the Jellyfin role and backfill. Each one puts the name in its MQTT
// client identifier (busClientID).
const catalogNameVariable = "LIBRARY_CATALOG_NAME"

// The container that confirms a Job's run against this copy. It runs
// this operator's own image in its confirm role, it reads the agent beside
// it over loopback, and it learns the pod it speaks for from the downward
// API, because the confirmations row is keyed by that name.
func confirmerSidecar(image string) Container {
	return Container{
		Name:    confirmerContainer,
		Image:   image,
		Command: []string{podBinary, confirmMode},
		Env: []EnvVar{
			{Name: catalogAPIVariable, Value: defaultCatalogAPI},
			{Name: podNameVariable, ValueFrom: &EnvVarSource{
				FieldRef: &ObjectFieldSelector{FieldPath: podNameFieldPath},
			}},
		},
		Resources: ResourceRequirements{
			Requests: map[string]string{"cpu": scannerCPURequest, "memory": scannerMemoryRequest},
			Limits:   map[string]string{"memory": scannerMemoryLimit},
		},
		SecurityContext: unprivileged(),
	}
}

// The container that reads the loopback catalog API and
// publishes each library's report over the bus. It runs this operator's
// own image in its report role, and it learns the namespace it reports
// on from its environment alone, because it holds no API credential.
func reporterSidecar(catalog *NamespaceCatalog, image, busAddress, topicBase string) Container {
	return Container{
		Name:    reporterContainer,
		Image:   image,
		Command: []string{podBinary, reportMode},
		Env: []EnvVar{
			{Name: libraryNamespaceVariable, Value: catalog.Metadata.Namespace},
			{Name: catalogNameVariable, Value: catalog.Metadata.Name},
			{Name: busAddressVariable, Value: busAddress},
			{Name: topicBaseVariable, Value: topicBase},
			{Name: catalogAPIVariable, Value: defaultCatalogAPI},
		},
		Resources: ResourceRequirements{
			Requests: map[string]string{"cpu": scannerCPURequest, "memory": scannerMemoryRequest},
			Limits:   map[string]string{"memory": scannerMemoryLimit},
		},
		SecurityContext: unprivileged(),
	}
}

// Reconcile each requested catalog replica in index order, then remove
// replicas above the requested count. On failure, return the error with
// the pod results from the replicas already processed.
//
// Create the claim before the pods, because every replica mounts it.
// With a class other than per-node, run only one replica because the
// claim binds to one node.
func (o *operator) standCatalogPods(ctx context.Context, catalog *NamespaceCatalog, now time.Time) ([]*Pod, error) {
	store := catalogStoreOf(catalog)
	wanted, err := o.storeCopies(ctx, store, catalogReplicaCount(catalog))
	if err != nil {
		return nil, err
	}
	if err := o.standCatalogPodClaim(ctx, catalog); err != nil {
		return nil, err
	}
	desired := make([]*Pod, wanted)
	for index := range wanted {
		desired[index] = buildCatalogPod(catalog, index, wanted, o.scannerImage, o.corrosionImage, o.broker.address, o.topicBase)
		applyGossip(catalog.Metadata.Namespace, &desired[index].Spec, o.gossip)
	}
	pods, err := o.standStoreCopies(ctx, catalog, store, desired, now)
	if err != nil {
		return pods, err
	}
	return pods, o.sweepStoreReplicas(ctx, catalog, store, wanted)
}

// Return the existing pod if it matches the template, or create and
// return a pod if none exists. If this pass deletes an outdated pod,
// return it with a deletionTimestamp, as the operator does for its other
// pods.
func (o *operator) standCatalogPod(ctx context.Context, catalog *NamespaceCatalog, index, copies int, now time.Time) (*Pod, error) {
	desired := buildCatalogPod(catalog, index, copies, o.scannerImage, o.corrosionImage, o.broker.address, o.topicBase)
	applyGossip(catalog.Metadata.Namespace, &desired.Spec, o.gossip)
	return o.standPod(ctx, desired, now)
}

// The copy that reports the namespace's catalog, out of the pods the pass
// listed, or nil when it does not stand yet. It is copy zero, because that
// copy alone carries the reporter.
func catalogPodOf(catalog *NamespaceCatalog, pods []Pod) *Pod {
	if catalog == nil {
		return nil
	}
	name := catalogStoreOf(catalog).replicaName(0)
	for index := range pods {
		pod := &pods[index]
		if pod.Metadata.Namespace == catalog.Metadata.Namespace && pod.Metadata.Name == name {
			return pod
		}
	}
	return nil
}

// The reason and message the Catalog's Ready condition carries
// while its pod is not up, so a person reads one object to find what
// the namespace's catalog waits on.
func catalogPodBlocker(pod *Pod) (string, string) {
	switch {
	case pod == nil:
		return catalogReasonPodPending, "there is no catalog pod yet"
	case deletedThroughTheAPI(pod):
		return catalogReasonPodPending, deletedPodMessage
	case endedpods.Ended(pod.Status.Phase):
		// The pod waits for its replacement, or a finalizer keeps it
		// after the delete (endedpods.go).
		return catalogReasonPodFailed, podFailureMessage(pod)
	case tries(pod) > 0 && (pod.Status.Phase == podPending || pod.Status.Phase == ""):
		// A replacement keeps the reason until it runs. The kubelet can
		// reject each new pod at admission, so it goes from Pending to
		// Failed and never runs, and a reason that changed on each try
		// would post two Events for each retry. A pod that the pass has
		// just created has no phase in the copy it holds. A replacement
		// that runs is judged by the rules below, whatever its count.
		return catalogReasonPodFailed, replacementMessage(pod)
	case pod.Status.Phase != podRunning || !everyContainerReady(pod):
		return catalogReasonPodPending, podPendingMessage(pod)
	}
	return "", ""
}

// The message of a catalog pod that was deleted through the API and is
// still stopping. The operator creates its replacement when the API
// server has removed it.
const deletedPodMessage = "the operator is replacing the catalog pod, and the new pod starts after the old one stops"

// deletedThroughTheAPI reports a pod that the operator, a person, or an
// eviction deleted, and that the kubelet did not end. The kubelet stops
// the containers of a deleted pod and leaves it Failed or Succeeded,
// with no reason, until the API server removes it. So a final phase
// alone does not say that the kubelet ended the pod. When the kubelet
// ends a pod, it writes a reason such as Evicted, OutOfcpu, or
// Terminated, and the pod keeps that reason when the pass then deletes
// it and a finalizer keeps it.
func deletedThroughTheAPI(pod *Pod) bool {
	return pod.Metadata.DeletionTimestamp != "" && pod.Status.Reason == ""
}

// The message of a replacement that is not ready yet, with the kubelet's
// words about it when it has written any.
func replacementMessage(pod *Pod) string {
	message := "the kubelet ended the catalog pod, and its replacement is not ready yet"
	if words := strings.TrimSuffix(pod.Status.Message, "."); words != "" {
		return message + ": " + words
	}
	if pod.Status.Reason != "" {
		return message + ": " + pod.Status.Reason
	}
	return message
}

// An absent claim is created and an existing one is left alone, the
// rule standClaim holds, because a claim's spec is immutable once it
// binds. A Catalog that names a claim of its own creates none: the claim
// is the person's, and the operator mounts it. A person's own claim gets
// no volume either, because the operator writes volumes for its own
// claims alone and removes only those.
func (o *operator) standCatalogPodClaim(ctx context.Context, catalog *NamespaceCatalog) error {
	if catalog.Spec.Storage.ClaimName != "" {
		return nil
	}
	return o.standClaim(ctx, buildCatalogPodClaim(catalog))
}
