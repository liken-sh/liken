package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/sqlite-operator/sqlite"
	"github.com/liken-sh/liken/sqlite-operator/store"
)

type metaOnly struct {
	meta.ObjectMeta `json:"metadata"`
}

type schemaCheck func(accepted, proposed string) error

func (check schemaCheck) validate(d *sqlite.Database) error {
	if len(d.Spec.Schema) > store.MaxSchema {
		return fmt.Errorf("spec.schema exceeds %d KiB", store.MaxSchema>>10)
	}
	if d.Spec.Schema == "" {
		return errors.New("spec.schema is empty")
	}
	if d.Status.Schema == d.Spec.Schema {
		return nil
	}
	// Refuse changes until the store supplies its SQLite validator.
	if check == nil {
		return errors.New("the SQLite schema checker is missing from this build")
	}
	return check(d.Status.Schema, d.Spec.Schema)
}

func databasePath(ns, name string) string {
	return "/apis/" + sqlite.APIVersion + "/namespaces/" + ns + "/databases/" + name
}

func reference(d *sqlite.Database) events.ObjectReference {
	return events.ObjectReference{Kind: "Database", APIVersion: sqlite.APIVersion, Namespace: d.Namespace, Name: d.Name, UID: string(d.UID)}
}

func (o *operator) reconcile(ctx context.Context, d *sqlite.Database, nodes []core.Node, parts databaseParts) error {
	if !slices.Contains(d.Finalizers, mountProtection) {
		if err := o.setFinalizers(d, append(slices.Clone(d.Finalizers), mountProtection)); apiclient.Stale(err) {
			return nil // The watch brings the newer one.
		} else if err != nil {
			return err
		}
	}
	running := parts.keepers(d)
	waits := stuck(parts.copies)
	plan, selectorErr := placement(d, nodes, running, waits)
	before := d.Status
	next := before
	next.Conditions = slices.Clone(before.Conditions)
	next.ObservedGeneration = d.Generation
	var transitions []sqlite.Condition
	set := func(key string, value conditions.Status, reason, message string) {
		c := conditions.Condition{Type: key, Status: value, Reason: reason, Message: message, ObservedGeneration: d.Generation}
		if conditions.Set(&next.Conditions, c) {
			transitions = append(transitions, c)
		}
	}
	if err := o.check.validate(d); err != nil {
		set(sqlite.SchemaAccepted, conditions.False, "SchemaRejected", fmt.Sprintf("Cannot apply spec.schema: %.4096s", err))
	} else {
		next.Schema = d.Spec.Schema
		set(sqlite.SchemaAccepted, conditions.True, "SchemaValidated", "The proposed schema is accepted")
	}
	if selectorErr != nil {
		set(sqlite.InsufficientNodes, conditions.Unknown, "CannotCountNodes", "Fix spec.durable.nodeSelector to count matching nodes")
	} else if plan.count < plan.copies {
		set(sqlite.InsufficientNodes, conditions.True, "TooFewMatchingNodes",
			fmt.Sprintf("Nodes that can run a keeper: %d. spec.durable asks for copies on %d. Check the labels and the taints of the nodes", plan.count, plan.copies))
	} else {
		set(sqlite.InsufficientNodes, conditions.False, "EnoughMatchingNodes", "Keepers can run on enough nodes")
	}

	current, old := keepers(d, plan, parts.deployments)
	ready, misplaced := plan.ready(running), plan.misplaced(running)
	if selectorErr == nil {
		next.ReadyKeepers = int32(len(ready))
	}
	available := o.agentsAvailable()
	few := next.ReadyKeepers < plan.copies
	start := func(string) bool { return false }
	if next.Schema != "" && selectorErr == nil {
		start = o.starting(d, current)
	}
	switch repaired := repairing(parts.copies); {
	case len(repaired) > 0:
		set(sqlite.EvictionSafe, conditions.False, "CopyRepairing",
			"The agents repair the copies on these nodes, and need the rows of the other copies. Wait before draining a node: "+short(repaired))
	case len(waits) > 0 && len(ready) <= 1:
		set(sqlite.EvictionSafe, conditions.False, "CopyClosed",
			"Evicting a keeper can leave no available durable copy, because the copies on these nodes stay closed until a person acts. "+whatToDo+short(waits))
	case len(waits) == 0 && start(sqlite.EvictionSafe) && (few || !available):
		set(sqlite.EvictionSafe, conditions.False, starting, "The Database is new, and its keepers start. Wait before draining a node")
	case next.ReadyKeepers <= 1 && !canBeAway(ready, parts.copies):
		late, message := behind(parts.copies), "Evicting the last ready keeper can leave no available durable copy. Check SafeToRemove before removing a disk"
		if len(late) > 0 {
			message += ". A keeper is ready when its copy has caught up. What the copies on these nodes wait for: " + short(late)
		}
		set(sqlite.EvictionSafe, conditions.False, "NoSpareKeeper", message)
	case !available:
		set(sqlite.EvictionSafe, conditions.False, "AgentsUnavailable",
			"Wait for the node agents to become available before draining a node")
	case len(old) > 0:
		set(sqlite.EvictionSafe, conditions.False, "PlacementChanging", "Wait for the new placement before draining a node")
	case next.ReadyKeepers == 1:
		set(sqlite.EvictionSafe, conditions.True, "HeldElsewhere",
			"Durable copies on other nodes have every edit of the only ready keeper, or the node that wrote it is connected and sends it. Check SafeToRemove before removing a disk")
	case len(waits) > 0:
		set(sqlite.EvictionSafe, conditions.True, "SpareKeeperReady",
			"Another keeper can remain ready during one eviction. The copies on these nodes stay closed until a person acts. "+whatToDo+short(waits))
	default:
		set(sqlite.EvictionSafe, conditions.True, "SpareKeeperReady",
			"Another keeper can remain ready during one eviction. Check SafeToRemove before removing a disk")
	}
	switch {
	case selectorErr != nil:
		set(sqlite.Ready, conditions.False, "InvalidNodeSelector", fmt.Sprintf("Cannot place keepers: %.4096s", selectorErr))
	case next.Schema == "":
		set(sqlite.Ready, conditions.False, "NoAcceptedSchema", "No schema has been accepted")
	case len(old) > 0:
		set(sqlite.Ready, conditions.False, "MovingKeepers",
			"The keepers of the previous spec.durable stay until every new keeper and every node agent is available")
	case len(misplaced) > 0:
		set(sqlite.Ready, conditions.False, "MovingKeepers",
			"Moving the keepers from nodes that spec.durable no longer matches: "+short(nodesOf(misplaced)))
	case few && start(sqlite.Ready):
		set(sqlite.Ready, conditions.False, starting,
			fmt.Sprintf("The Database is new. Ready keepers: %d of %d", next.ReadyKeepers, plan.copies))
	case few:
		set(sqlite.Ready, conditions.False, "WaitingForKeepers",
			fmt.Sprintf("Ready keepers: %d of %d", next.ReadyKeepers, plan.copies))
	default:
		set(sqlite.Ready, conditions.True, "KeepersReady", "All requested keepers are ready for the accepted schema")
	}

	// After a conflict, a new generation or UID needs a new placement and
	// schema decision. Never apply the previous decision to the replacement.
	uid, generation := d.UID, d.Generation
	stale := false
	written, err := informer.SettleStatus[sqlite.Database](o.client, o.databases.Versions, databasePath(d.Namespace, d.Name), d, func(held *sqlite.Database) bool {
		stale = held.UID != uid || held.Generation != generation ||
			held.DeletionTimestamp != nil || held.Status.Schema != before.Schema
		if stale || sameStatus(held.Status, next) {
			return false
		}
		held.APIVersion, held.Kind, held.Status = sqlite.APIVersion, "Database", next
		return true
	})
	if err != nil || stale {
		return err
	}
	if written {
		for _, c := range transitions {
			bad := conditions.False
			if c.Type == sqlite.InsufficientNodes {
				bad = conditions.True
			}
			if c.Reason == starting {
				bad = "" // Every Database starts like this, so nobody has to act.
			}
			o.recorder.Transition(reference(d), c, bad)
		}
	}
	if next.Schema == "" || selectorErr != nil {
		return nil
	}
	// Before the Deployment, because fewer keepers need the smaller number.
	if err := o.ensureBudget(d, plan.unavailable(o.replicas(current))); err != nil {
		return err
	}
	return o.ensureKeepers(d, plan, current, old, running, available)
}

// starting is the reason of the conditions of a new Database, whose keepers need
// some seconds.
const starting = "Starting"

// startLimit is longer than a node needs for the image and for its first copy.
// After it, the conditions name what is missing.
const startLimit = 5 * time.Minute

// starting tells for a condition whether the Database is still at its start. It
// is not when the condition had another reason before, because then something was
// there and is gone. No event comes at the end of the time, so the operator
// looks again then.
func (o *operator) starting(d *sqlite.Database, keepers *apps.Deployment) func(string) bool {
	left := startLimit
	if keepers != nil {
		left = time.Until(keepers.CreationTimestamp.Add(startLimit))
	}
	return func(condition string) bool {
		was, known := conditions.Find(d.Status.Conditions, condition)
		if left <= 0 || known && was.Reason != starting && d.Status.Schema != "" {
			return false
		}
		if at := time.Now().Add(left); o.look.IsZero() || at.Before(o.look) {
			o.look = at
		}
		return true
	}
}

func sameStatus(a, b sqlite.DatabaseStatus) bool {
	return a.Schema == b.Schema && a.ObservedGeneration == b.ObservedGeneration && a.ReadyKeepers == b.ReadyKeepers && slices.Equal(a.Conditions, b.Conditions)
}

// whatToDo ends with the nodes. The reason of SafeToEvict has the name of the
// condition, or a reason of the condition Damaged.
const whatToDo = "The conditions Damaged, DiskFull, and DiskFailed of their DatabaseCopies say what to do: "

// behind lists the nodes whose copy waits for other durable copies, and what each says.
func behind(copies []sqlite.DatabaseCopy) (nodes []string) {
	for _, c := range copies {
		if why := c.Behind(); c.DeletionTimestamp == nil && why != "" {
			nodes = append(nodes, fmt.Sprintf("%s (%.500s)", c.Spec.Node, why))
		}
	}
	slices.Sort(nodes)
	return nodes
}

// repairing lists the nodes whose copy is damaged and not open again yet.
func repairing(copies []sqlite.DatabaseCopy) (nodes []string) {
	for _, c := range copies {
		if c.DeletionTimestamp == nil && c.IsRepairing() {
			nodes = append(nodes, c.Spec.Node)
		}
	}
	slices.Sort(nodes)
	return nodes
}

// canBeAway reports whether the node of the only ready keeper can go offline.
func canBeAway(ready []string, copies []sqlite.DatabaseCopy) bool {
	return len(ready) == 1 && slices.ContainsFunc(copies, func(c sqlite.DatabaseCopy) bool {
		return c.Spec.Node == ready[0] && c.DeletionTimestamp == nil && c.CanBeAway()
	})
}
