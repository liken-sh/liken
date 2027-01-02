package main

// reporterpod.go builds the reporter's pod, one for each Catalog. It mounts the
// catalog's Database read-only and publishes what the Database holds, because
// the operator mounts no Database itself.

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/liken-sh/liken/kubernetes/endedpods"
)

// The mode of the program that reports the namespace's libraries.
const reportMode = "report"

// databaseNameVariable names the Database that the reporter's catalog is, which
// every report carries, so the operator knows what the report is of.
const databaseNameVariable = "LIBRARY_CATALOG_DATABASE_NAME"

func reporterPodName(catalog string) string { return catalog + "-reporter" }

// buildReporterPod is a function of the Catalog, the Database, and the
// operator's own settings alone, so two passes over an unchanged Catalog build
// the same pod, which is what makes the template hash mean anything.
func buildReporterPod(catalog *NamespaceCatalog, database storeDatabase, image, busAddress, topicBase string) *Pod {
	return buildStorePod(catalog, reporterPodName(catalog.Metadata.Name), catalogLabelValue, database,
		databaseVolumeName, reporterContainerOf(catalog, database.name, image, busAddress, topicBase))
}

// buildStorePod is the pod of the one container that serves a Database: the
// reporter for the catalog, and the recorder for the watch history. It runs on
// the nodes that keep the Database, where the rows are already.
func buildStorePod(catalog *NamespaceCatalog, name, label string, database storeDatabase, volume string, container Container) *Pod {
	grace := int64(scannerGracePeriod)
	// The container holds no Kubernetes credential; it speaks over the bus, and
	// the operator alone writes a status.
	noToken := false
	durable := database.durable()
	return &Pod{
		APIVersion: podAPIVersion,
		Kind:       "Pod",
		Metadata: ObjectMeta{
			Name:            name,
			Namespace:       catalog.Metadata.Namespace,
			Labels:          map[string]string{scannerLabelKey: label},
			OwnerReferences: []OwnerReference{catalogObjectOwner(catalog)},
		},
		Spec: PodSpec{
			// The kubelet restarts a container that exits rather than letting
			// the pod end.
			RestartPolicy:                 "Always",
			TerminationGracePeriodSeconds: &grace,
			AutomountServiceAccountToken:  &noToken,
			Affinity:                      nodesOf(durable.NodeSelector),
			Tolerations:                   durable.Tolerations,
			Containers:                    []Container{container},
			Volumes:                       []Volume{databaseVolume(volume, database.name)},
		},
	}
}

// nodesOf is the selector of a Database as the affinity of a pod, and nil for
// one that selects every node.
func nodesOf(selector *LabelSelector) *Affinity {
	if selector == nil || len(selector.MatchLabels)+len(selector.MatchExpressions) == 0 {
		return nil
	}
	term := NodeSelectorTerm{}
	for _, key := range slices.Sorted(maps.Keys(selector.MatchLabels)) {
		term.MatchExpressions = append(term.MatchExpressions,
			LabelSelectorRequirement{Key: key, Operator: "In", Values: []string{selector.MatchLabels[key]}})
	}
	term.MatchExpressions = append(term.MatchExpressions, selector.MatchExpressions...)
	return &Affinity{NodeAffinity: &NodeAffinity{
		RequiredDuringSchedulingIgnoredDuringExecution: &NodeSelector{NodeSelectorTerms: []NodeSelectorTerm{term}}}}
}

// catalogNameVariable names the namespace's Catalog to each container that
// serves it and connects to the broker: the reporter, the recorder,
// and the Jellyfin role and backfill. Each one puts the name in its MQTT
// client identifier (busClientID).
const catalogNameVariable = "LIBRARY_CATALOG_NAME"

// The container that reads the catalog and publishes each library's report over
// the bus. It runs the image of the programs in its report role, and it learns
// the namespace it reports on from its environment alone, because it holds no
// API credential.
func reporterContainerOf(catalog *NamespaceCatalog, database, image, busAddress, topicBase string) Container {
	return Container{
		Name:    reporterContainer,
		Image:   image,
		Command: []string{programsBinary, reportMode},
		Env: []EnvVar{
			{Name: libraryNamespaceVariable, Value: catalog.Metadata.Namespace},
			{Name: catalogNameVariable, Value: catalog.Metadata.Name},
			{Name: busAddressVariable, Value: busAddress},
			{Name: topicBaseVariable, Value: topicBase},
			{Name: catalogDatabaseVariable, Value: databaseMountPath},
			{Name: databaseNameVariable, Value: database},
		},
		VolumeMounts: []VolumeMount{{Name: databaseVolumeName, MountPath: databaseMountPath, ReadOnly: true}},
		Resources: ResourceRequirements{
			Requests: map[string]string{"cpu": scannerCPURequest, "memory": reporterMemoryRequest},
			Limits:   map[string]string{"memory": scannerMemoryLimit},
		},
		SecurityContext: unprivileged(),
	}
}

// standReporter returns the pod after this pass. While a Database is missing,
// the operator creates no pod that mounts one, and a live pod stays.
func (o *operator) standReporter(ctx context.Context, catalog *NamespaceCatalog, databases catalogDatabases, now time.Time) (*Pod, error) {
	if !databases.stand() {
		return o.keptPod(ctx, catalog.Metadata.Namespace, reporterPodName(catalog.Metadata.Name))
	}
	return o.standPod(ctx, buildReporterPod(catalog, databases.catalog, o.programsImage, o.broker.address, o.topicBase), now)
}

// storePodBlocker is why a pod of the Catalog is not up. what names the pod:
// the reporter or the recorder.
func storePodBlocker(pod *Pod, what string) blocker {
	switch {
	case pod == nil:
		return blocker{catalogReasonPodPending, "there is no " + what + " pod yet"}
	case deletedThroughTheAPI(pod):
		return blocker{catalogReasonPodPending, "the operator is replacing the " + what +
			" pod, and the new pod starts after the old one stops"}
	case endedpods.Ended(pod.Status.Phase):
		// The pod waits for its replacement, or a finalizer keeps it
		// after the delete (endedpods.go).
		return blocker{catalogReasonPodFailed, podFailureMessage(pod, what)}
	case tries(pod) > 0 && (pod.Status.Phase == podPending || pod.Status.Phase == ""):
		// A replacement keeps the reason until it runs. The kubelet can
		// reject each new pod at admission, so it goes from Pending to
		// Failed and never runs, and a reason that changed on each try
		// would post two Events for each retry. A pod that the pass has
		// just created has no phase in the copy it holds. A replacement
		// that runs is judged by the rules below, whatever its count.
		return blocker{catalogReasonPodFailed, replacementMessage(pod, what)}
	case pod.Status.Phase != podRunning || !everyContainerReady(pod):
		return blocker{catalogReasonPodPending, podPendingMessage(pod, what)}
	}
	return blocker{}
}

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
func replacementMessage(pod *Pod, what string) string {
	message := "the kubelet ended the " + what + " pod, and its replacement is not ready yet"
	if words := strings.TrimSuffix(pod.Status.Message, "."); words != "" {
		return message + ": " + words
	}
	if pod.Status.Reason != "" {
		return message + ": " + pod.Status.Reason
	}
	return message
}
