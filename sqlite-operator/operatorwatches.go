package main

import (
	"maps"
	"slices"

	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/tools/cache"

	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/sqlite-operator/sqlite"
)

// watchOptions says what the operator keeps of each kind, and which changes
// start a pass.
func watchOptions(kind string, signal func()) informer.Options {
	matters := func(old, next any) bool { return true }
	options := informer.Options{Synced: signal, Recovered: signal, UnreadyOnWatchError: true}
	var filter func(any) bool
	switch kind {
	case "databases":
		// The operator writes the status itself.
		matters = changed(specChanged)
	case "nodes":
		matters = changed(func(a, b core.Node) bool {
			return !maps.Equal(a.Labels, b.Labels) || !equality.Semantic.DeepEqual(a.Spec.Taints, b.Spec.Taints)
		})
		// The images cached on each node do not affect keeper placement.
		options.Transform = func(obj *unstructured.Unstructured) { delete(obj.Object, "status") }
	case "databasecopies":
		// The agents report often, and most of it changes nothing here.
		matters = changed(func(a, b sqlite.DatabaseCopy) bool {
			return a.CanBeAway() != b.CanBeAway() || a.IsRepairing() != b.IsRepairing() || a.WaitsForPerson() != b.WaitsForPerson() || a.Behind() != b.Behind() ||
				b.IsUnwanted() // The object can have changed since the operator tried to delete it.
		})
		options.Transform = trimCopy
	case "pods":
		filter = mountsDatabase
		matters = changed(podChanged)
		options.Transform = trimPod
	case "deployments", "poddisruptionbudgets":
		// Keep watching if a user removes all labels from a child.
		filter = ownedByDatabase
		options.Transform = func(obj *unstructured.Unstructured) {
			if !ownedByDatabase(obj) {
				delete(obj.Object, "spec")
				delete(obj.Object, "status")
			}
		}
	}
	options.Handler = cache.ResourceEventHandlerFuncs{
		AddFunc:    func(any) { signal() },
		DeleteFunc: func(any) { signal() },
		UpdateFunc: func(old, next any) {
			if matters(old, next) {
				signal()
			}
		},
	}
	if filter != nil {
		options.Handler = cache.FilteringResourceEventHandler{FilterFunc: filter, Handler: options.Handler}
	}
	return options
}

// changed compares two versions of an object. A new object with the same name
// always matters, and so does a deletion.
func changed[T any](differ func(old, next T) bool) func(old, next any) bool {
	return func(old, next any) bool {
		a, e1 := informer.Convert[metaOnly](old)
		b, e2 := informer.Convert[metaOnly](next)
		if e1 != nil || e2 != nil || a.UID != b.UID || b.DeletionTimestamp != nil {
			return true
		}
		was, e1 := informer.Convert[T](old)
		is, e2 := informer.Convert[T](next)
		return e1 != nil || e2 != nil || differ(was, is)
	}
}

func specChanged(a, b sqlite.Database) bool {
	return a.Generation != b.Generation || !slices.Equal(a.Finalizers, b.Finalizers)
}

// trimCopy keeps what the operator reads: the warning about a lost node needs
// the unsent edits, EvictionSafe and the budget the conditions SafeToEvict and
// CaughtUp, and removeCopies the reason of SafeToRemove.
func trimCopy(obj *unstructured.Unstructured) {
	unsent, found, _ := unstructured.NestedFieldNoCopy(obj.Object, "status", "unsentEdits")
	list, _, _ := unstructured.NestedFieldNoCopy(obj.Object, "status", "conditions")
	status := map[string]any{}
	if found {
		status["unsentEdits"] = unsent
	}
	conditions, _ := list.([]any)
	status["conditions"] = slices.DeleteFunc(slices.Clone(conditions), func(c any) bool {
		fields, _ := c.(map[string]any)
		return fields["type"] != sqlite.SafeToEvict && fields["type"] != sqlite.CaughtUp && fields["reason"] != sqlite.DeletedBefore
	})
	obj.Object["status"] = status
}

func ownedByDatabase(obj any) bool {
	m, err := informer.Convert[metaOnly](obj)
	if err != nil {
		informer.Report("a possible keeper workload", err)
		return true
	}
	owner := meta.GetControllerOf(&m)
	return owner != nil && owner.Kind == "Database" && owner.APIVersion == sqlite.APIVersion
}
