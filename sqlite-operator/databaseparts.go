package main

import (
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/sqlite-operator/sqlite"
)

// databaseParts is what the cluster has of one Database.
type databaseParts struct {
	deployments []apps.Deployment
	pods        []core.Pod // each one that mounts it, the keepers too
	copies      []sqlite.DatabaseCopy
}

// keepers are the pods of the keepers that can still run.
func (p databaseParts) keepers(d *sqlite.Database) (keepers []core.Pod) {
	for _, pod := range p.pods {
		if isKeeper(d, pod) && pod.DeletionTimestamp == nil && !ended(pod) {
			keepers = append(keepers, pod)
		}
	}
	return keepers
}

func isKeeper(d *sqlite.Database, p core.Pod) bool { return p.Labels[keeperLabel] == string(d.UID) }

// allParts has the parts of every Database, so that a pass reads each cache
// once.
type allParts struct {
	deployments map[types.UID][]apps.Deployment
	copies      map[types.UID][]sqlite.DatabaseCopy
	pods        map[types.NamespacedName][]core.Pod
}

func (a allParts) of(d *sqlite.Database) databaseParts {
	return databaseParts{a.deployments[d.UID], a.pods[types.NamespacedName{Namespace: d.Namespace, Name: d.Name}], a.copies[d.UID]}
}

func (o *operator) parts() allParts {
	a := allParts{map[types.UID][]apps.Deployment{}, map[types.UID][]sqlite.DatabaseCopy{}, map[types.NamespacedName][]core.Pod{}}
	ownerOf := func(m meta.Object) types.UID {
		if owner := meta.GetControllerOf(m); owner != nil && owner.Kind == "Database" && owner.APIVersion == sqlite.APIVersion {
			return owner.UID
		}
		return ""
	}
	for _, dep := range informer.CachedList[apps.Deployment](o.deployments) {
		a.deployments[ownerOf(&dep)] = append(a.deployments[ownerOf(&dep)], dep)
	}
	for _, c := range informer.CachedList[sqlite.DatabaseCopy](o.copies) {
		a.copies[ownerOf(&c)] = append(a.copies[ownerOf(&c)], c)
	}
	for _, pod := range informer.CachedList[core.Pod](o.pods) {
		for _, name := range mounted(pod) {
			a.pods[name] = append(a.pods[name], pod)
		}
	}
	return a
}
