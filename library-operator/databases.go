package main

// databases.go makes the two Databases of a Catalog, <catalog>-catalog and
// <catalog>-progress, which sqlite-operator keeps on the machines of the
// cluster. A Database of that name that is already there is taken over with a
// server-side apply. The operator deletes neither of them: a rescan makes the
// catalog again, but nothing makes the watch history again.

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"slices"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/memo"
)

const databaseAPIVersion = "sqlite.liken.sh/v1alpha1"

// The tables of the two Databases.
var (
	//go:embed schema/catalog.sql
	catalogSchema string
	//go:embed schema/progress.sql
	progressSchema string
)

// Database is the part of sqlite-operator's Database that this operator writes
// and reads.
type Database struct {
	APIVersion string         `json:"apiVersion,omitempty"`
	Kind       string         `json:"kind,omitempty"`
	Metadata   ObjectMeta     `json:"metadata"`
	Spec       DatabaseSpec   `json:"spec"`
	Status     DatabaseStatus `json:"status,omitzero"`
}

func (d *Database) GetObjectMeta() memo.Meta { return &d.Metadata }

type DatabaseSpec struct {
	Schema   string        `json:"schema"`
	Durable  DurableCopies `json:"durable,omitzero"`
	PageSize int           `json:"pageSize,omitempty"`
}

// DurableCopies is on how many machines a Database keeps a copy for good, and
// on which. A Catalog states it for each of its two Databases in the same form.
// A nil selector is not stated, and an empty one selects every node.
type DurableCopies struct {
	Copies       int            `json:"copies,omitempty"`
	NodeSelector *LabelSelector `json:"nodeSelector,omitempty"`
	Tolerations  []Toleration   `json:"tolerations,omitzero"`
}

type DatabaseStatus struct {
	ObservedGeneration int64       `json:"observedGeneration,omitempty"`
	ReadyKeepers       int         `json:"readyKeepers,omitempty"`
	Conditions         []Condition `json:"conditions,omitempty"`
}

const (
	databaseConditionReady          = "Ready"
	databaseConditionSchemaAccepted = "SchemaAccepted"
)

func databasePath(namespace, name string) string {
	return "/apis/" + databaseAPIVersion + "/namespaces/" + namespace + "/databases/" + name
}

func catalogDatabaseName(catalog string) string { return catalog + "-catalog" }

func progressDatabaseName(catalog string) string { return catalog + "-progress" }

// storeDatabase is what a pass knows of one Database. live is nil while there
// is none, and the operator then creates no pod that mounts it.
type storeDatabase struct {
	name    string
	live    *Database
	blocked blocker
}

// catalogDatabases is the two Databases of a namespace's one Catalog.
type catalogDatabases struct{ catalog, progress storeDatabase }

func (d catalogDatabases) stand() bool { return d.catalog.live != nil && d.progress.live != nil }

func (d storeDatabase) durable() DurableCopies {
	if d.live == nil {
		return DurableCopies{}
	}
	return d.live.Spec.Durable
}

// status is nil for a Database that the operator could not read.
func (d storeDatabase) status() *CatalogDatabase {
	if d.live == nil {
		return nil
	}
	return &CatalogDatabase{Database: d.name, ReadyKeepers: d.live.Status.ReadyKeepers}
}

// The node label and taint of a control-plane node. Its nodes keep a Database
// where neither the Catalog nor the Database names others, because every
// cluster has one and it stays.
const controlPlaneLabel = "node-role.kubernetes.io/control-plane"

// or takes from other each field that this one does not state.
func (d DurableCopies) or(other DurableCopies) DurableCopies {
	if d.Copies == 0 {
		d.Copies = other.Copies
	}
	if d.NodeSelector == nil {
		d.NodeSelector = other.NodeSelector
	}
	if d.Tolerations == nil {
		d.Tolerations = other.Tolerations
	}
	return d
}

// durableCopies is where a Database keeps its copies. What the Catalog leaves
// out stays as the Database has it, because another selector would move the
// copies. The defaults are for a Database that the operator creates.
func durableCopies(stated DurableCopies, live *Database) DurableCopies {
	if live != nil {
		settled := stated.or(live.Spec.Durable)
		settled.Copies = max(settled.Copies, 1)
		return settled
	}
	defaults := DurableCopies{Copies: 1}
	if stated.NodeSelector == nil {
		defaults.NodeSelector = &LabelSelector{MatchExpressions: []LabelSelectorRequirement{
			{Key: controlPlaneLabel, Operator: "Exists"}}}
		defaults.Tolerations = []Toleration{{Key: controlPlaneLabel, Operator: "Exists"}}
	}
	return stated.or(defaults)
}

// progressCopies is what the Catalog states for its progress Database, which is
// on the nodes of the catalog unless it names its own.
func progressCopies(catalog *NamespaceCatalog) DurableCopies {
	storage := catalog.Spec.Storage
	return catalog.Spec.Progress.or(DurableCopies{NodeSelector: storage.NodeSelector, Tolerations: storage.Tolerations})
}

func buildDatabase(catalog *NamespaceCatalog, name, schema string, stated DurableCopies, live *Database) *Database {
	return &Database{
		APIVersion: databaseAPIVersion,
		Kind:       "Database",
		Metadata:   ObjectMeta{Name: name, Namespace: catalog.Metadata.Namespace},
		Spec:       DatabaseSpec{Schema: schema, Durable: durableCopies(stated, live)},
	}
}

func buildCatalogDatabase(catalog *NamespaceCatalog, live *Database) *Database {
	database := buildDatabase(catalog, catalogDatabaseName(catalog.Metadata.Name), catalogSchema, catalog.Spec.Storage, live)
	database.Metadata.OwnerReferences = []OwnerReference{catalogObjectOwner(catalog)}
	return database
}

// progressPageSize is the smallest page of SQLite that sqlite-operator allows. A playing
// film saves its position every second, which is a few bytes, and each copy of the history
// writes whole pages for it.
const progressPageSize = 1024

// buildProgressDatabase names no owner, so the watch history stays when a
// person deletes the Catalog.
func buildProgressDatabase(catalog *NamespaceCatalog, live *Database) *Database {
	database := buildDatabase(catalog, progressDatabaseName(catalog.Metadata.Name), progressSchema, progressCopies(catalog), live)
	database.Spec.PageSize = progressPageSize
	return database
}

// standDatabases makes and reads the Databases of each namespace with one
// Catalog, before any step of the pass that builds a pod.
func (o *operator) standDatabases(ctx context.Context, catalogs map[string][]*NamespaceCatalog) {
	o.databases = map[string]catalogDatabases{}
	for namespace, held := range catalogs {
		catalog := singleCatalog(held).catalog
		if catalog == nil {
			continue
		}
		o.databases[namespace] = catalogDatabases{
			catalog:  o.standDatabase(ctx, func(live *Database) *Database { return buildCatalogDatabase(catalog, live) }),
			progress: o.standDatabase(ctx, func(live *Database) *Database { return buildProgressDatabase(catalog, live) }),
		}
	}
}

func (o *operator) standDatabase(ctx context.Context, build func(live *Database) *Database) storeDatabase {
	wanted := build(nil)
	namespace, name := wanted.Metadata.Namespace, wanted.Metadata.Name
	stood := storeDatabase{name: name}
	live, err := o.watched.readDatabase(ctx, namespace, name)
	if err == nil && databaseStands(build(live), live) {
		stood.live, stood.blocked = live, databaseBlocker(live)
		return stood
	}
	// The copy of the watch can be old, and what the Catalog does not state
	// must be as the Database has it now.
	if err == nil || errors.Is(err, apiclient.ErrNotFound) {
		live, err = apiclient.Get[Database](o.client.WithContext(ctx), databasePath(namespace, name))
		switch {
		case errors.Is(err, apiclient.ErrNotFound):
			live, err = o.applyDatabase(ctx, build(nil))
		case err == nil && !databaseStands(build(live), live):
			var applied *Database
			if applied, err = o.applyDatabase(ctx, build(live)); err == nil {
				live = applied
			}
		}
	}
	stood.live = live
	switch {
	case err == nil:
		stood.blocked = databaseBlocker(live)
	case errors.Is(err, errDatabasesNotServed) || errors.Is(err, apiclient.ErrNotFound):
		stood.blocked = blocker{reason: catalogReasonDatabasesNotServed, message: fmt.Sprintf(
			"The operator cannot read or make the Database %s. Install sqlite-operator, which serves Databases", name)}
	default:
		stood.blocked = blocker{reason: catalogReasonDatabaseNotReady,
			message: fmt.Sprintf("The operator could not write the Database %s: %v", name, err)}
	}
	return stood
}

// errDatabasesNotServed is the answer for a Database while the API server
// serves none.
var errDatabasesNotServed = errors.New("the API server serves no Databases")

// databaseStands says whether a Database needs no write. One that a person
// deletes gets none.
func databaseStands(desired, live *Database) bool {
	if live.Metadata.deleting() {
		return true
	}
	for _, owner := range desired.Metadata.OwnerReferences {
		if !slices.Contains(live.Metadata.OwnerReferences, owner) {
			return false
		}
	}
	if desired.Spec.PageSize != 0 && live.Spec.PageSize != desired.Spec.PageSize {
		return false
	}
	return live.Spec.Schema == desired.Spec.Schema && reflect.DeepEqual(live.Spec.Durable, desired.Spec.Durable)
}

// The name of this operator in the managed fields of what it applies.
const fieldManager = "library-operator"

// applyDatabase takes the fields that it states from any other writer (force),
// so a Database that a person made becomes this operator's with the rows that
// it has.
func (o *operator) applyDatabase(ctx context.Context, desired *Database) (*Database, error) {
	body, err := json.Marshal(struct {
		APIVersion string       `json:"apiVersion"`
		Kind       string       `json:"kind"`
		Metadata   ObjectMeta   `json:"metadata"`
		Spec       DatabaseSpec `json:"spec"`
	}{desired.APIVersion, desired.Kind, desired.Metadata, desired.Spec})
	if err != nil {
		return nil, err
	}
	applied := &Database{}
	path := databasePath(desired.Metadata.Namespace, desired.Metadata.Name) + "?fieldManager=" + fieldManager
	client := o.client.WithContext(ctx)
	if err := client.Request(http.MethodPatch, path+"&force=true", "application/apply-patch+yaml", body, applied); err != nil {
		return nil, err
	}
	// An apply leaves the labels of a selector that another writer owns beside
	// the new ones, and the two together can select no node.
	if !reflect.DeepEqual(applied.Spec.Durable, desired.Spec.Durable) {
		body, err := json.Marshal([]map[string]any{{"op": "add", "path": "/spec/durable", "value": desired.Spec.Durable}})
		if err != nil {
			return nil, err
		}
		applied = &Database{}
		if err := client.Request(http.MethodPatch, path, "application/json-patch+json", body, applied); err != nil {
			return nil, err
		}
	}
	o.logf("catalog %s: applied the Database %s", desired.Metadata.Namespace, desired.Metadata.Name)
	return applied, nil
}

// databaseBlocker is why the rows of a Database cannot be used yet. A schema
// that sqlite-operator refused leaves the Database Ready with its old tables,
// which this release cannot use.
func databaseBlocker(database *Database) blocker {
	name := database.Metadata.Name
	because := func(why string) blocker {
		return blocker{reason: catalogReasonDatabaseNotReady, message: fmt.Sprintf("The Database %s is not ready: %s", name, why)}
	}
	if database.Metadata.deleting() {
		return because("it is being deleted, and the operator makes it again when it is gone")
	}
	if accepted, found := conditions.Find(database.Status.Conditions, databaseConditionSchemaAccepted); found &&
		accepted.Status == ConditionFalse {
		return because(accepted.Message)
	}
	ready, found := conditions.Find(database.Status.Conditions, databaseConditionReady)
	switch {
	case !found || database.Status.ObservedGeneration < database.Metadata.Generation:
		return because("sqlite-operator has not reported on it yet")
	case ready.Status != ConditionTrue:
		return because(ready.Message)
	}
	return blocker{}
}
