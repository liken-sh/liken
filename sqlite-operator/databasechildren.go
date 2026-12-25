package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/sqlite-operator/sqlite"
)

func childMeta(d *sqlite.Database, name string) meta.ObjectMeta {
	// Garbage collection follows the UID even when the name is reused.
	// Blocking owner deletion would also require delete on Databases.
	return meta.ObjectMeta{Name: name, Namespace: d.Namespace, Labels: map[string]string{keeperLabel: string(d.UID)},
		OwnerReferences: []meta.OwnerReference{{Kind: "Database", APIVersion: sqlite.APIVersion, Name: d.Name, UID: d.UID, Controller: new(true)}}}
}

// A repair must preserve finalizers and metadata managed by others.
func repairMeta(previous meta.ObjectMeta, d *sqlite.Database) meta.ObjectMeta {
	if previous.Labels == nil {
		previous.Labels = make(map[string]string)
	}
	previous.Labels[keeperLabel] = string(d.UID)
	return previous
}

// removeCopies deletes the report of each node that is gone, because its
// agent cannot. An agent makes the object of its own copy. When somebody deleted
// that at a time at which the copy could not go, the agent says when it can.
func (o *operator) removeCopies(ctx context.Context, dbs []sqlite.Database, nodes []core.Node) error {
	owners := map[types.UID]*sqlite.Database{}
	for i := range dbs {
		owners[dbs[i].UID] = &dbs[i]
	}
	present := map[string]bool{}
	for _, node := range nodes {
		present[node.Name] = true
	}
	var failures []error
	isThere := func(name string) (bool, error) {
		if present[name] {
			return true, nil
		}
		// The watch of the nodes can be behind the one of the copies, and a new node would
		// lose its report. A copy that catches up at that moment would not count the node.
		node, err := apiclient.Get[core.Node](o.client, "/api/v1/nodes/"+name)
		if errors.Is(err, apiclient.ErrNotFound) {
			return false, nil
		}
		return err == nil && node.DeletionTimestamp == nil, err
	}
	for _, cp := range informer.CachedList[sqlite.DatabaseCopy](o.copies) {
		if ctx.Err() != nil {
			break
		}
		if cp.DeletionTimestamp != nil {
			continue
		}
		there, err := isThere(cp.Spec.Node)
		if err != nil {
			failures = append(failures, fmt.Errorf("looking whether the node %s of the DatabaseCopy %s exists: %w", cp.Spec.Node, cp.Name, err))
			continue
		}
		unwanted := there && cp.IsUnwanted()
		if there && !unwanted {
			continue
		}
		var body []byte
		if unwanted {
			// A mount changes the object before a pod can write, so the version counts.
			body, _ = json.Marshal(meta.DeleteOptions{Preconditions: &meta.Preconditions{UID: &cp.UID, ResourceVersion: &cp.ResourceVersion}})
		}
		path := "/apis/" + sqlite.APIVersion + "/namespaces/" + cp.Namespace + "/databasecopies/" + cp.Name
		err = o.client.RequestJSON("DELETE", path, body, nil)
		if errors.Is(err, apiclient.ErrNotFound) || unwanted && errors.Is(err, apiclient.ErrConflict) {
			continue
		}
		if err != nil {
			failures = append(failures, fmt.Errorf("deleting DatabaseCopy %s of the node %s: %w", cp.Name, cp.Spec.Node, err))
			continue
		}
		owner := meta.GetControllerOf(&cp)
		if unwanted || cp.Status.UnsentEdits == 0 || owner == nil || owners[owner.UID] == nil {
			continue
		}
		o.recorder.Warning(reference(owners[owner.UID]), "NodeLeftWithUnsentEdits",
			fmt.Sprintf("The node %s is gone. Edits that no other node had, in its last report: about %d. They are only on its disk", cp.Spec.Node, cp.Status.UnsentEdits))
	}
	return errors.Join(failures...)
}

func (o *operator) writeChild(d *sqlite.Database, path string, m meta.ObjectMeta, desired any, kind string) error {
	method, action, reason := "POST", "Created", kind+"Created"
	if m.ResourceVersion != "" {
		method, action, reason = "PUT", "Repaired", kind+"Repaired"
		path += "/" + m.Name
	}
	body, err := json.Marshal(desired)
	if err != nil {
		return err
	}
	err = o.client.RequestJSON(method, path, body, nil)
	// A preceding create may still be in flight on the watch. Never
	// overwrite a conflicting object, including an unrelated namesake.
	if errors.Is(err, apiclient.ErrConflict) && method == "POST" {
		return nil
	}
	if err != nil {
		return fmt.Errorf("writing %s %s: %w", kind, m.Name, err)
	}
	o.recorder.Normal(reference(d), reason, fmt.Sprintf("%s %s %s", action, kind, m.Name))
	return nil
}
