package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"

	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/kubernetes/memo"
	"github.com/liken-sh/liken/sqlite-operator/sqlite"
)

// mountProtection keeps a deleted Database until no pod mounts it, as
// Kubernetes does for a PersistentVolumeClaim in use. The agents mount a
// Database only after its schema is accepted, and the operator accepts none
// before the finalizer is there.
const mountProtection = sqlite.Group + "/mount-protection"

func (o *operator) setFinalizers(d *sqlite.Database, finalizers []string) error {
	// The version keeps the finalizers that others add at the same time.
	body, err := json.Marshal(map[string]any{"metadata": map[string]any{"resourceVersion": d.ResourceVersion, "finalizers": finalizers}})
	if err != nil {
		return err
	}
	next, err := memo.Written[sqlite.Database](o.databases.Versions, memo.Key(d), func() (*sqlite.Database, error) {
		written := new(sqlite.Database)
		return written, o.client.Request(http.MethodPatch, databasePath(d.Namespace, d.Name), "application/merge-patch+json", body, written)
	})
	if err != nil {
		return fmt.Errorf("writing the finalizers: %w", err)
	}
	*d = *next
	return nil
}

// release lets a deleted Database go when no pod mounts it. The keepers do
// not count: garbage collection removes them after the Database.
func (o *operator) release(_ context.Context, d *sqlite.Database, _ []core.Node, parts databaseParts) error {
	if !slices.Contains(d.Finalizers, mountProtection) {
		return nil
	}
	users := usersOf(d, parts.pods)
	if len(users) == 0 {
		// The watch can be behind a pod that has just been scheduled.
		var list struct {
			Items []core.Pod `json:"items"`
		}
		if err := o.client.RequestJSON(http.MethodGet, "/api/v1/namespaces/"+d.Namespace+"/pods", nil, &list); err != nil {
			return fmt.Errorf("looking for pods that mount the Database: %w", err)
		}
		users = usersOf(d, list.Items)
	}
	if len(users) == 0 {
		delete(o.written, d.UID)
		err := o.setFinalizers(d, slices.DeleteFunc(slices.Clone(d.Finalizers), func(f string) bool { return f == mountProtection }))
		if apiclient.Stale(err) {
			return nil // The watch brings the newer one, or it is gone.
		}
		return err
	}
	waits := conditions.Condition{Type: sqlite.Ready, Status: conditions.False, Reason: "DeletionWaitsForPods", ObservedGeneration: d.Generation,
		Message: "The Database is being deleted, and stays until these pods are gone: " + short(users)}
	uid, transitioned := d.UID, false
	_, err := informer.SettleStatus[sqlite.Database](o.client, o.databases.Versions, databasePath(d.Namespace, d.Name), d, func(held *sqlite.Database) bool {
		next := slices.Clone(held.Status.Conditions)
		transitioned = conditions.Set(&next, waits)
		if held.UID != uid || slices.Equal(next, held.Status.Conditions) {
			transitioned = false
			return false
		}
		held.APIVersion, held.Kind, held.Status.Conditions = sqlite.APIVersion, "Database", next
		return true
	})
	if errors.Is(err, apiclient.ErrNotFound) {
		return nil
	}
	if err == nil && transitioned {
		o.recorder.Transition(reference(d), waits, "")
	}
	return err
}

// usersOf names the pods that can have a mount. The kubelet mounts nothing
// for a pod that has no node yet, and the agent refuses a new mount of a
// deleted Database.
func usersOf(d *sqlite.Database, pods []core.Pod) (names []string) {
	for _, p := range pods {
		mounts := slices.ContainsFunc(mounted(p), func(m types.NamespacedName) bool { return m.Namespace == d.Namespace && m.Name == d.Name })
		if mounts && p.Spec.NodeName != "" && !ended(p) && !isKeeper(d, p) {
			names = append(names, p.Name)
		}
	}
	slices.Sort(names)
	return names
}
