package main

// catalogreconcile.go makes a namespace's one Catalog into its pods, and writes
// the Catalog's status. In a namespace with more than one Catalog, the operator
// makes nothing new, every Catalog in it is marked Blocked, and what is there
// stays.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"sort"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/memo"
)

// reconcileCatalogs makes the reporter and the recorder of each namespace, on
// the Databases that standDatabases read. A failure in one namespace is
// reported, and the pass goes on with the rest.
//
// A Catalog that names a Jellyfin server also gets the jellyfin pod, its
// Service, and once a Job that copies what Jellyfin already had into the
// progress store. The pass deletes them when the Catalog names none.
//
// The operator does not watch a Job's pod or a screen here: neither decides
// whether the namespace's catalog is served. screens is for the status alone.
func (o *operator) reconcileCatalogs(ctx context.Context, byNamespace map[string][]*NamespaceCatalog,
	screens []Pod, jobs []Job, now time.Time) {
	// Without the nodes, no pod is deleted as stranded in this pass.
	nodes, err := o.watched.readNodes()
	if err != nil {
		fmt.Fprintf(os.Stderr, "reading the nodes: %v\n", err)
		nodes = &NodeList{}
	}
	stranded := strandedNodes(nodes.Items, now)
	for _, namespace := range slices.Sorted(maps.Keys(byNamespace)) {
		catalogs := byNamespace[namespace]
		if len(catalogs) != 1 {
			for _, catalog := range catalogs {
				compose := func(held *NamespaceCatalog) CatalogStatus { return blockedCatalogStatus(held, catalogs, now) }
				if err := o.writeCatalogStatus(ctx, catalog, compose); err != nil {
					fmt.Fprintf(os.Stderr, "marking the catalog %s/%s blocked: %v\n",
						catalog.Metadata.Namespace, catalog.Metadata.Name, err)
				}
			}
			continue
		}
		o.reconcileCatalog(ctx, catalogs[0], screens, jobs, stranded, now)
	}
}

func (o *operator) reconcileCatalog(ctx context.Context, catalog *NamespaceCatalog, screens []Pod, jobs []Job,
	stranded map[string]bool, now time.Time) {
	namespace := catalog.Metadata.Namespace
	databases := o.databases[namespace]
	report := func(doing string, err error) {
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s in %s: %v\n", doing, namespace, err)
		}
	}
	// The pods are created before the status is written, so a new Catalog
	// reports its own pods on the pass that made them.
	o.deleteStrandedPods(ctx, catalog, stranded)
	reporter, err := o.standReporter(ctx, catalog, databases, now)
	report("creating the reporter", err)
	recorder, err := o.standRecorder(ctx, catalog, databases, now)
	report("creating the recorder", err)
	report("deleting the pods of an earlier release", o.deleteOldStorePods(ctx, catalog, reporter, recorder))
	report("creating the jellyfin role", o.standJellyfin(ctx, catalog, now))
	// The backfill reports where it is rather than failing, because a
	// backfill that cannot run costs the Catalog nothing else.
	backfill := o.standJellyfinBackfill(ctx, catalog, jobs, recorder, now)
	// While no pod that connects to the broker can start, the pods run as
	// they were, and Ready gives the reason.
	clients, err := o.clientsBlocked(ctx, namespace)
	report("creating the MQTT clients", err)
	oldClaim, err := o.oldProgressClaim(ctx, catalog)
	report("reading the claim of an earlier release", err)

	blocked := firstBlocker(databases.catalog.blocked, databases.progress.blocked)
	recording := o.recorderBlocker(catalog, databases.progress.name, oldClaim)
	if blocked.reason == "" && recording.reason == catalogReasonProgressNotImported {
		blocked = recording
	}
	blocked = firstBlocker(blocked, clients, storePodBlocker(reporter, "reporter"), storePodBlocker(recorder, "recorder"), recording)
	if blocked.reason == "" && !o.reporters.onlineFor(namespace) {
		blocked = blocker{reason: catalogReasonCatchingUp, message: "The reporter has not reported the Database " +
			databases.catalog.name + " yet, because its copy still catches up"}
	}
	compose := func(held *NamespaceCatalog) CatalogStatus {
		status := standingCatalogStatus(held, databases, screens, blocked, now)
		status.Jellyfin = backfill
		return status
	}
	if err := o.writeCatalogStatus(ctx, catalog, compose); err != nil {
		report("writing the catalog status", err)
	}
}

// catalogObjectOwner is the ownerReference of what the operator makes for a
// Catalog, so the garbage collector removes it when the Catalog is deleted.
func catalogObjectOwner(catalog *NamespaceCatalog) OwnerReference {
	return OwnerReference{
		APIVersion: catalogAPIVersion,
		Kind:       "Catalog",
		Name:       catalog.Metadata.Name,
		UID:        catalog.Metadata.UID,
		Controller: true,
	}
}

// standingCatalogStatus reports the two Databases of the Catalog and the
// screens. Ready is True when the rows of both Databases can be used and the
// reporter and the recorder have them.
func standingCatalogStatus(catalog *NamespaceCatalog, databases catalogDatabases, screens []Pod,
	blocked blocker, now time.Time) CatalogStatus {
	condition := Condition{
		Type:               catalogConditionReady,
		Status:             ConditionTrue,
		ObservedGeneration: catalog.Metadata.Generation,
		Reason:             catalogReasonStanding,
		Message: fmt.Sprintf("The Databases %s and %s are served, and the reporter and the recorder use them",
			databases.catalog.name, databases.progress.name),
	}
	if blocked.reason != "" {
		condition.Status = ConditionFalse
		condition.Reason = blocked.reason
		condition.Message = blocked.message
	}
	return CatalogStatus{
		Catalog:    databases.catalog.status(),
		Progress:   databases.progress.status(),
		Screens:    catalogScreens(catalog.Metadata.Namespace, screens),
		Conditions: SetCondition(withoutOldConditions(catalog.Status.Conditions), condition, now),
	}
}

// blocker is one verdict on why a Catalog is not Ready: the reason a
// program matches on, and the message a person reads. An empty reason is
// no verdict.
type blocker struct {
	reason  string
	message string
}

// firstBlocker is the first verdict that holds one, so a condition names one
// thing to do.
func firstBlocker(verdicts ...blocker) blocker {
	for _, verdict := range verdicts {
		if verdict.reason != "" {
			return verdict
		}
	}
	return blocker{}
}

// The screen pods of the namespace, in Player order.
func catalogScreens(namespace string, pods []Pod) []CatalogScreen {
	screens := []CatalogScreen{}
	for index := range pods {
		pod := &pods[index]
		if pod.Metadata.Namespace != namespace {
			continue
		}
		screens = append(screens, CatalogScreen{
			Player:   pod.Metadata.Labels[playerLabelKey],
			ArtClaim: screenClaimOf(pod, artCacheVolumeName),
			Node:     pod.Spec.NodeName,
			Phase:    pod.Status.Phase,
		})
	}
	sort.Slice(screens, func(one, other int) bool {
		return screens[one].Player < screens[other].Player
	})
	return screens
}

// The claim behind one of a screen pod's volumes, read off the pod
// itself, because the pod is what states which volume it has. A volume
// that is an emptyDir names no claim.
func screenClaimOf(pod *Pod, volumeName string) string {
	for _, volume := range pod.Spec.Volumes {
		if volume.Name == volumeName && volume.PersistentVolumeClaim != nil {
			return volume.PersistentVolumeClaim.ClaimName
		}
	}
	return ""
}

// BlockedCatalogStatus marks a Catalog Blocked when its namespace holds more
// than one, with a condition that names the conflict.
func blockedCatalogStatus(catalog *NamespaceCatalog, catalogs []*NamespaceCatalog, now time.Time) CatalogStatus {
	condition := Condition{
		Type:               catalogConditionReady,
		Status:             ConditionFalse,
		ObservedGeneration: catalog.Metadata.Generation,
		Reason:             catalogReasonManyCatalogs,
		Message:            manyCatalogsMessage(catalogs),
	}
	return CatalogStatus{
		Conditions: SetCondition(withoutOldConditions(catalog.Status.Conditions), condition, now),
	}
}

// WriteCatalogStatus writes the status compose derives from the Catalog,
// and only when it differs from the one the Catalog carries, the rule
// writeLibraryStatus also follows, so a pass that finds nothing changed
// writes nothing. A write that another writer's change refused with a 409
// reads the Catalog again, composes the status from the fresh copy, and
// writes once more (memo.SettleStatus).
func (o *operator) writeCatalogStatus(ctx context.Context, catalog *NamespaceCatalog,
	compose func(*NamespaceCatalog) CatalogStatus) error {
	var before []Condition
	written, err := memo.SettleStatus(o.client.WithContext(ctx), o.versions.catalogs,
		catalogPath(catalog.Metadata.Namespace, catalog.Metadata.Name), catalog,
		func(held *NamespaceCatalog) bool {
			desired := compose(held)
			if same, err := sameCatalogStatus(held.Status, desired); err == nil && same {
				return false
			}
			before = held.Status.Conditions
			held.Status = desired
			return true
		})
	if written {
		postTransitions(o.recorder, catalogReference(catalog), before, catalog.Status.Conditions)
	}
	// A Catalog deleted during the pass has no status left to write.
	if errors.Is(err, apiclient.ErrNotFound) {
		return nil
	}
	return err
}

// SameCatalogStatus compares the marshaled form, because that is what the
// API server stores and what each field's omitempty decides.
func sameCatalogStatus(current, desired CatalogStatus) (bool, error) {
	was, err := json.Marshal(current)
	if err != nil {
		return false, err
	}
	wants, err := json.Marshal(desired)
	if err != nil {
		return false, err
	}
	return string(was) == string(wants), nil
}
