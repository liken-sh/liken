package main

// What these tests prove: the operator makes the two Databases of a Catalog, or
// takes over the ones that a person made, and what the pods get from them.

import (
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
)

var controlPlane = DurableCopies{Copies: 1,
	NodeSelector: &LabelSelector{MatchExpressions: []LabelSelectorRequirement{{Key: controlPlaneLabel, Operator: "Exists"}}},
	Tolerations:  []Toleration{{Key: controlPlaneLabel, Operator: "Exists"}}}

func on(copies int, label string) DurableCopies {
	return DurableCopies{Copies: copies, NodeSelector: &LabelSelector{MatchLabels: map[string]string{label: "yes"}},
		Tolerations: []Toleration{{Key: label, Operator: "Exists"}}}
}

func TestWhereTheDatabasesKeepTheirCopies(t *testing.T) {
	cases := []struct {
		name              string
		storage, progress DurableCopies
		catalog, history  DurableCopies
	}{
		{name: "a Catalog that names nothing", catalog: controlPlane, history: controlPlane},
		{name: "the progress Database is on the nodes of the catalog", storage: on(2, "large"),
			catalog: on(2, "large"), history: on(1, "large")},
		{name: "each on its own nodes", storage: on(1, "large"), progress: on(3, "safe"),
			catalog: on(1, "large"), history: on(3, "safe")},
		{name: "a count alone", progress: DurableCopies{Copies: 3}, catalog: controlPlane,
			history: DurableCopies{Copies: 3, NodeSelector: controlPlane.NodeSelector, Tolerations: controlPlane.Tolerations}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			catalog := housekeepingCatalog()
			catalog.Spec.Storage, catalog.Spec.Progress = c.storage, c.progress

			if got := buildCatalogDatabase(catalog, nil).Spec.Durable; !reflect.DeepEqual(got, c.catalog) {
				t.Errorf("the catalog is on %+v, want %+v", got, c.catalog)
			}
			if got := buildProgressDatabase(catalog, nil).Spec.Durable; !reflect.DeepEqual(got, c.history) {
				t.Errorf("the watch history is on %+v, want %+v", got, c.history)
			}
		})
	}
}

// sqlite-operator refuses an empty key, and a toleration without one is for
// every taint.
func TestATolerationOfEveryTaintHasNoKey(t *testing.T) {
	catalog := housekeepingCatalog()
	catalog.Spec.Storage.Tolerations = []Toleration{{Operator: "Exists"}}

	body, err := json.Marshal(buildCatalogDatabase(catalog, nil).Spec.Durable.Tolerations)
	if err != nil {
		t.Fatal(err)
	}

	if want := `[{"operator":"Exists"}]`; string(body) != want {
		t.Errorf("tolerations = %s, want %s", body, want)
	}
}

// Nothing makes the watch history again, so it stays when a person deletes the
// Catalog. A rescan makes the catalog again.
func TestOnlyTheCatalogDatabaseHasAnOwner(t *testing.T) {
	cluster := newFakeCluster()
	catalog := seedCatalog(cluster, "house", "house")

	testOperator(t, cluster).standDatabases(t.Context(), oneNamespace("house", catalog))

	if got := cluster.heldDatabase("house-catalog"); got == nil || got.Spec.Schema != catalogSchema ||
		!slices.Equal(got.Metadata.OwnerReferences, []OwnerReference{catalogObjectOwner(catalog)}) {
		t.Errorf("the catalog Database = %+v, want the schema of the catalog and the Catalog as owner", got)
	}
	if got := cluster.heldDatabase("house-progress"); got == nil || got.Spec.Schema != progressSchema ||
		len(got.Metadata.OwnerReferences) != 0 {
		t.Errorf("the progress Database = %+v, want the schema of the progress store and no owner", got)
	}
}

// madeByAPerson is a Database that a person made before the operator did, with
// its copies on nodes that the Catalog does not name.
func madeByAPerson(cluster *fakeCluster, name string) *Database {
	database := &Database{Metadata: ObjectMeta{Name: name, Namespace: "house", UID: name + "-by-hand",
		Labels: map[string]string{"made-by": "a-person"}},
		Spec: DatabaseSpec{Schema: "CREATE TABLE plays (play TEXT PRIMARY KEY NOT NULL)", Durable: on(2, "storage")}}
	cluster.holdDatabaseLocked(database)
	return database
}

// The operator takes a Database over with the rows that it has: the same object,
// with its copies where they are.
func TestTheOperatorTakesOverADatabase(t *testing.T) {
	cluster := newFakeCluster()
	catalog := seedCatalog(cluster, "house", "house")
	names := []string{"house-catalog", "house-progress"}
	for _, name := range names {
		madeByAPerson(cluster, name)
	}
	operator := testOperator(t, cluster)

	operator.standDatabases(t.Context(), oneNamespace("house", catalog))
	operator.standDatabases(t.Context(), oneNamespace("house", catalog))

	for _, name := range names {
		got := cluster.heldDatabase(name)
		if got.Metadata.UID != name+"-by-hand" || got.Metadata.Labels["made-by"] != "a-person" {
			t.Errorf("%s = %+v, want the object that the person made", name, got.Metadata)
		}
		if !reflect.DeepEqual(got.Spec.Durable, on(2, "storage")) {
			t.Errorf("%s keeps its copies on %+v, want them where they were", name, got.Spec.Durable)
		}
		if !strings.Contains(got.Spec.Schema, "-- ") {
			t.Errorf("%s has the schema %q, want that of this release", name, got.Spec.Schema)
		}
	}
	// A film saves its position every second, and small pages make that cheap.
	for name, want := range map[string]int{"house-catalog": 0, "house-progress": 1024} {
		if got := cluster.heldDatabase(name).Spec.PageSize; got != want {
			t.Errorf("%s asks for pages of %d bytes, want %d", name, got, want)
		}
	}
	if applied := cluster.countRequests(http.MethodPatch, "databases"); applied != 2 {
		t.Errorf("two passes applied %d times, want once for each Database", applied)
	}
	if !operator.databases["house"].stand() {
		t.Error("the operator does not use the Databases that it took over")
	}
}

// The API server can refuse the write, for example by an admission policy. The
// pods that run keep the Database, and the Catalog says what is wrong.
func TestATakeOverThatIsRefused(t *testing.T) {
	cluster := newFakeCluster()
	catalog := seedCatalog(cluster, "house", "house")
	held := madeByAPerson(cluster, "house-catalog").Spec.Schema
	cluster.broken["PATCH "+databasePath("house", "house-catalog")] = http.StatusForbidden
	operator := testOperator(t, cluster)

	operator.standDatabases(t.Context(), oneNamespace("house", catalog))

	got := operator.databases["house"].catalog
	if got.live == nil || got.live.Spec.Schema != held {
		t.Errorf("the pass knows the Database as %+v, want the one that is there", got.live)
	}
	if got.blocked.reason != catalogReasonDatabaseNotReady || !strings.Contains(got.blocked.message, "403") {
		t.Errorf("blocker = %+v, want the refusal", got.blocked)
	}
}

// What the Catalog names wins over what the Database has. Of the selector of
// the person nothing stays, or the two together would select no node.
func TestTheCatalogMovesADatabase(t *testing.T) {
	cluster := newFakeCluster()
	catalog := seedCatalog(cluster, "house", "house")
	madeByAPerson(cluster, "house-catalog")
	catalog.Spec.Storage = on(1, "large")

	testOperator(t, cluster).standDatabases(t.Context(), oneNamespace("house", catalog))

	if got := cluster.heldDatabase("house-catalog").Spec.Durable; !reflect.DeepEqual(got, on(1, "large")) {
		t.Errorf("the copies are on %+v, want what the Catalog names", got)
	}
}

// The rows of a Database are not the operator's to delete, whatever becomes of
// the Catalog or of the Database.
func TestTheOperatorDeletesNoDatabase(t *testing.T) {
	cases := map[string]func(*fakeCluster){
		"a Database that is not ready": func(cluster *fakeCluster) { cluster.databaseMessage = "No node has a copy yet" },
		"no Catalog any more":          func(cluster *fakeCluster) { delete(cluster.catalogs, "house") },
		"two Catalogs":                 func(cluster *fakeCluster) { seedCatalog(cluster, "second", "house") },
		"a Library that departs":       func(cluster *fakeCluster) { departingMovies(cluster) },
		"a Database that a person deletes": func(cluster *fakeCluster) {
			cluster.databases["house/house-progress"].Metadata.DeletionTimestamp = "2026-12-25T00:00:00Z"
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			cluster := newFakeCluster()
			boundHouse(cluster)
			operator := testOperator(t, cluster)
			operator.pass()
			change(cluster)

			operator.pass()
			operator.pass()

			if len(cluster.databases) != 2 || cluster.countRequests(http.MethodDelete, "databases") != 0 {
				t.Errorf("the operator deleted a Database: %v are left", len(cluster.databases))
			}
		})
	}
}

func TestADatabaseThatCannotBeUsedYet(t *testing.T) {
	cases := []struct {
		name   string
		change func(*Database)
		says   string
	}{
		{name: "one that is ready", change: func(*Database) {}},
		{name: "one that nobody has reported on", says: "has not reported on it yet",
			change: func(d *Database) { d.Status = DatabaseStatus{} }},
		{name: "a report on an older spec", says: "has not reported on it yet",
			change: func(d *Database) { d.Metadata.Generation++ }},
		{name: "a schema that was refused", says: "a column changed its type",
			change: func(d *Database) {
				d.Status.Conditions[0].Status, d.Status.Conditions[0].Message = ConditionFalse, "a column changed its type"
			}},
		{name: "one that is not ready", says: "No node has a copy yet",
			change: func(d *Database) {
				d.Status.Conditions[1].Status, d.Status.Conditions[1].Message = ConditionFalse, "No node has a copy yet"
			}},
		{name: "one that a person deletes", says: "it is being deleted",
			change: func(d *Database) { d.Metadata.DeletionTimestamp = "2026-12-25T00:00:00Z" }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cluster := newFakeCluster()
			database := buildCatalogDatabase(housekeepingCatalog(), nil)
			cluster.holdDatabaseLocked(database)
			c.change(database)

			got := databaseBlocker(database)

			if c.says == "" && got != (blocker{}) || c.says != "" && (got.reason != catalogReasonDatabaseNotReady || !strings.Contains(got.message, c.says)) {
				t.Errorf("blocker = %+v, want %q", got, c.says)
			}
		})
	}
}

// Without sqlite-operator, the kubelet could mount no Database, so the operator
// makes no pod that names one. What runs already keeps running.
func TestNoPodIsMadeWithoutTheDatabases(t *testing.T) {
	cluster := newFakeCluster()
	operator := houseOfClients(t, cluster, brokerState{found: true, address: testBusAddress})
	cluster.noDatabases = true

	operator.pass()

	if len(cluster.pods)+len(cluster.jobs) != 0 {
		t.Errorf("the operator made the pods %v and the Jobs %v", cluster.pods, cluster.jobs)
	}
	if ready := conditionOf(t, cluster.heldLibrary("movies").Status, conditionReady); ready.Reason != reasonCatalogNotDurable ||
		!strings.Contains(ready.Message, "Install sqlite-operator") {
		t.Errorf("the Library's Ready = %+v, want %s and what to install", ready, reasonCatalogNotDurable)
	}

	cluster.noDatabases = false
	operator.pass()
	operator.pass()
	before := len(cluster.pods)
	cluster.noDatabases = true
	operator.pass()

	if before == 0 || len(cluster.pods) != before {
		t.Errorf("%d pods run after the Databases went, want the %d from before", len(cluster.pods), before)
	}
}
