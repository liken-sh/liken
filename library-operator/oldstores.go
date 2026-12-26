package main

// oldstores.go takes away what release 2026.12.25-002 and older ones made for
// a Catalog and this one does not use: the pods of their two stores, and the
// conditions about them. Their claims stay, because they can have the only copy
// of the watch history, and a person deletes them.

import (
	"context"
	"slices"
)

// oldStoreLabelKey is on each pod of the old stores and on no pod of this
// release.
const oldStoreLabelKey = "library.liken.sh/store"

// oldReporterName is the pod that reported the catalog's Database beside the old
// stores.
func oldReporterName(catalog string) string { return catalog + "-catalog-trial" }

// deleteOldStorePods waits until the pods of this release run, so the screens
// and the status have a source at any time.
func (o *operator) deleteOldStorePods(ctx context.Context, catalog *NamespaceCatalog, reporter, recorder *Pod) error {
	if o.reads == nil || !runs(reporter) || !runs(recorder) {
		return nil
	}
	namespace := catalog.Metadata.Namespace
	for _, pod := range o.reads.podList {
		if pod.Metadata.Namespace != namespace || pod.Metadata.deleting() ||
			pod.Metadata.Labels[oldStoreLabelKey] == "" && pod.Metadata.Name != oldReporterName(catalog.Metadata.Name) {
			continue
		}
		if err := DeletePod(ctx, o.client, namespace, pod.Metadata.Name); err != nil {
			return err
		}
		o.forgetPod(namespace, pod.Metadata.Name)
		o.logf("catalog %s/%s: deleted the pod %s of an earlier release", namespace, catalog.Metadata.Name, pod.Metadata.Name)
	}
	return nil
}

func runs(pod *Pod) bool {
	return pod != nil && !pod.Metadata.deleting() && pod.Status.Phase == podRunning && everyContainerReady(pod)
}

var oldCatalogConditions = []string{"CopiesCaughtUp", "GossipSecured", "ProgressInDatabase"}

func withoutOldConditions(held []Condition) []Condition {
	return slices.DeleteFunc(slices.Clone(held), func(each Condition) bool {
		return slices.Contains(oldCatalogConditions, each.Type)
	})
}
