package main

// What these tests read: the Catalog's CopiesCaughtUp condition, and the
// hold it puts on the Jobs of a Library that read the catalog.

import (
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestCopiesCaughtUpNamesTheCopiesThatAreBehind(t *testing.T) {
	refused := copyRefusedFor("house-catalog-2", time.Hour)
	cases := []struct {
		name         string
		catalogPods  []*Pod
		progressPods []*Pod
		suspend      bool
		status       ConditionStatus
		reason       string
		message      []string
	}{
		{
			name:        "every copy caught up",
			catalogPods: []*Pod{seededCopy(catalogCopyOf, 0, true), seededCopy(catalogCopyOf, 1, true)},
			status:      ConditionTrue, reason: catalogReasonCaughtUp,
		},
		{
			name:        "a catalog copy behind",
			catalogPods: []*Pod{seededCopy(catalogCopyOf, 0, true), seededCopy(catalogCopyOf, 1, false)},
			status:      ConditionFalse, reason: catalogReasonCatalogCopiesBehind,
			message: []string{"house-catalog-1 has not caught up"},
		},
		{
			name:         "a progress copy behind",
			catalogPods:  []*Pod{seededCopy(catalogCopyOf, 0, true)},
			progressPods: []*Pod{seededCopy(progressCopyOf, 0, false)},
			status:       ConditionFalse, reason: catalogReasonProgressCopiesBehind,
			message: []string{"house-progress-0 has not caught up"},
		},
		{
			name:        "a copy that has not started",
			catalogPods: []*Pod{seededCopy(catalogCopyOf, 0, true), startingCopy(catalogCopyOf, 1, 3, 0)},
			status:      ConditionFalse, reason: catalogReasonCatalogCopiesBehind,
			message: []string{"house-catalog-1 has not caught up"},
		},
		{
			name:        "a copy refused for the grace that has not started",
			catalogPods: []*Pod{seededCopy(catalogCopyOf, 0, true), startingCopy(catalogCopyOf, 1, 3, time.Hour)},
			status:      ConditionTrue, reason: catalogReasonCaughtUp,
			message: []string{"leave out house-catalog-1"},
		},
		{
			name:        "the one copy of a store of one, starting",
			catalogPods: []*Pod{startingCopy(catalogCopyOf, 0, 1, 0)},
			status:      ConditionTrue, reason: catalogReasonCaughtUp,
		},
		{
			name:        "a copy the scheduler cannot place",
			catalogPods: []*Pod{seededCopy(catalogCopyOf, 0, true), refused},
			status:      ConditionTrue, reason: catalogReasonCaughtUp,
			message: []string{"leave out house-catalog-2"},
		},
		{
			name:        "suspended budgets",
			catalogPods: []*Pod{seededCopy(catalogCopyOf, 0, true)}, suspend: true,
			status: ConditionTrue, reason: catalogReasonCaughtUp,
			message: []string{"suspended by " + suspendBudgetsAnnotation + ": a drain"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			catalog := housekeepingCatalog()
			if c.suspend {
				catalog.Metadata.Annotations = map[string]string{suspendBudgetsAnnotation: "a drain"}
			}

			condition := copiesCaughtUpCondition(catalog, c.catalogPods, c.progressPods, testNow)

			if condition.Status != c.status || condition.Reason != c.reason {
				t.Errorf("condition = %+v, want %s with %s", condition, c.status, c.reason)
			}
			for _, part := range c.message {
				if !strings.Contains(condition.Message, part) {
					t.Errorf("message = %q, want it to say %q", condition.Message, part)
				}
			}
		})
	}
}

// A copy of a store of the given number of copies that has not started,
// which the scheduler has refused for the time given, or not at all for
// zero.
func startingCopy(build storeCopyBuilder, index, copies int, refused time.Duration) *Pod {
	pod := build(housekeepingCatalog(), index, copies)
	pod.Status.Phase = podPending
	if refused > 0 {
		pod.Status.Conditions = copyRefusedFor(pod.Metadata.Name, refused).Status.Conditions
	}
	return pod
}

// One running copy of a store of three, with its catchup container ready
// or not.
func seededCopy(build storeCopyBuilder, index int, caughtUp bool) *Pod {
	pod := build(housekeepingCatalog(), index, 3)
	pod.Status.Phase = podRunning
	for _, container := range pod.Spec.Containers {
		pod.Status.ContainerStatuses = append(pod.Status.ContainerStatuses,
			ContainerStatus{Name: container.Name, Ready: caughtUp || container.Name != catchupContainer})
	}
	return pod
}

// The namespace's Catalog with its pod up and a catalog copy behind since
// the given time before testNow. The condition turned False long before,
// for a progress copy, so the hold reads its own start and not the
// condition's.
func catalogBehindFor(age time.Duration) catalogChoice {
	choice := standingCatalog()
	choice.catalog.Status.Conditions = []Condition{{
		Type: catalogConditionCopiesCaughtUp, Status: ConditionFalse, Reason: catalogReasonCatalogCopiesBehind,
		LastTransitionTime: testNow.Add(-3 * time.Hour),
	}}
	choice.catalog.Status.CatalogBehind = &CatalogBehindStatus{Since: testNow.Add(-age)}
	return choice
}

// The start of a spell of catalog copies behind holds over a flap that
// recovers within the grace, and a spell that stays caught up past the
// grace ends.
func TestTheHoldKeepsItsStartOverAFlap(t *testing.T) {
	start := testNow.Add(-20 * time.Minute)
	cases := []struct {
		name   string
		held   *CatalogBehindStatus
		behind bool
		want   *CatalogBehindStatus
	}{
		{name: "a copy falls behind", behind: true, want: &CatalogBehindStatus{Since: testNow}},
		{name: "it stays behind", held: &CatalogBehindStatus{Since: start}, behind: true,
			want: &CatalogBehindStatus{Since: start}},
		{name: "it catches up", held: &CatalogBehindStatus{Since: start},
			want: &CatalogBehindStatus{Since: start, CaughtUp: testNow}},
		{name: "it falls behind again within the grace", behind: true,
			held: &CatalogBehindStatus{Since: start, CaughtUp: testNow.Add(-behindFlapGrace + time.Minute)},
			want: &CatalogBehindStatus{Since: start}},
		{name: "it stays caught up within the grace",
			held: &CatalogBehindStatus{Since: start, CaughtUp: testNow.Add(-behindFlapGrace + time.Minute)},
			want: &CatalogBehindStatus{Since: start, CaughtUp: testNow.Add(-behindFlapGrace + time.Minute)}},
		{name: "it stays caught up past the grace",
			held: &CatalogBehindStatus{Since: start, CaughtUp: testNow.Add(-behindFlapGrace)}, want: nil},
		{name: "nothing is behind", want: nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := nextCatalogBehind(c.held, c.behind, testNow)

			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("catalogBehind = %+v, want %+v", got, c.want)
			}
		})
	}
}

// The Catalog's status records the spell of the catalog copies alone: a
// progress copy behind starts none.
func TestTheStatusRecordsTheSpellOfTheCatalogCopiesAlone(t *testing.T) {
	cases := []struct {
		name         string
		catalogPods  []*Pod
		progressPods []*Pod
		want         *CatalogBehindStatus
	}{
		{name: "a catalog copy behind", catalogPods: []*Pod{seededCopy(catalogCopyOf, 1, false)},
			want: &CatalogBehindStatus{Since: testNow}},
		{name: "a progress copy behind", catalogPods: []*Pod{seededCopy(catalogCopyOf, 1, true)},
			progressPods: []*Pod{seededCopy(progressCopyOf, 1, false)}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			status := standingCatalogStatus(housekeepingCatalog(), c.catalogPods, c.progressPods, nil, blocker{}, testNow)

			if !reflect.DeepEqual(status.CatalogBehind, c.want) {
				t.Errorf("catalogBehind = %+v, want %+v", status.CatalogBehind, c.want)
			}
		})
	}
}

func TestADueWalkWaitsWhileACatalogCopyIsBehind(t *testing.T) {
	cases := []struct {
		name    string
		choice  catalogChoice
		created int
		ready   string
		posted  bool
	}{
		{name: "every copy caught up", choice: standingCatalog(), created: 1, posted: false},
		{name: "a copy behind for ten minutes", choice: catalogBehindFor(10 * time.Minute), created: 0,
			ready: reasonCatalogCopiesBehind},
		{name: "a copy behind for over an hour", choice: catalogBehindFor(behindCopiesHold + time.Minute), created: 1,
			posted: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cluster := newFakeCluster()
				library := boundHouse(cluster)

				if err := testOperator(t, cluster).reconcile(t.Context(), library, c.choice, nil, nil, nil, testNow); err != nil {
					t.Fatal(err)
				}

				if got := cluster.countRequests(http.MethodPost, "jobs"); got != c.created {
					t.Errorf("Jobs created = %d, want %d", got, c.created)
				}
				ready := conditionOf(t, cluster.heldLibrary("movies").Status, conditionReady)
				if c.ready != "" && ready.Reason != c.ready {
					t.Errorf("Ready = %+v, want %s", ready, c.ready)
				}
				if c.ready != "" && !strings.Contains(ready.Message, "they start anyway at 2026-08-29T12:50:00Z") {
					t.Errorf("message = %q, want the time the Jobs start anyway", ready.Message)
				}
				started := slices.Contains(postedAbout(cluster, "Library", "movies"), posted{"Warning", reasonStartedBehindCopies,
					"a copy of the catalog has not caught up with its peers, and the hold ended at 2026-08-29T11:59:00Z, so the Job started anyway"})
				if started != c.posted {
					t.Errorf("StartedBehindCopies posted = %v, want %v", started, c.posted)
				}
			})
		})
	}
}

// A Job created while every copy has caught up is told so, and every
// container of it that reads the catalog takes the flag.
func TestAJobIsToldWhetherTheCopiesHadCaughtUp(t *testing.T) {
	cases := []struct {
		name   string
		status ConditionStatus
		want   string
	}{
		{name: "caught up", status: ConditionTrue, want: "true"},
		{name: "behind", status: ConditionFalse, want: "false"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cluster := newFakeCluster()
			library := boundHouse(cluster)
			cluster.catalogs["house"].Status.Conditions = []Condition{{
				Type: catalogConditionCopiesCaughtUp, Status: c.status, Reason: catalogReasonCaughtUp,
			}}

			if err := testOperator(t, cluster).runLibrary(t.Context(), library, nil, nil, nil, providerSet{}, testNow); err != nil {
				t.Fatal(err)
			}

			jobs := sortedNames(cluster.jobs)
			if len(jobs) != 1 {
				t.Fatalf("jobs = %v, want the walk", jobs)
			}
			for _, container := range cluster.jobs[jobs[0]].Spec.Template.Spec.Containers {
				if got := containerEnvironment(container)[copiesCaughtUpVariable]; got != c.want {
					t.Errorf("%s: %s = %q, want %q", container.Name, copiesCaughtUpVariable, got, c.want)
				}
			}
		})
	}
}
