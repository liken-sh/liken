package main

import (
	"strings"
	"testing"
	"testing/synctest"

	meta "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/sqlite-operator/sqlite"
)

// aCopy is the report that the agent of a node makes.
func aCopy(d sqlite.Database, node string, status sqlite.DatabaseCopyStatus) sqlite.DatabaseCopy {
	return sqlite.DatabaseCopy{
		TypeMeta: meta.TypeMeta{APIVersion: sqlite.APIVersion, Kind: "DatabaseCopy"},
		ObjectMeta: meta.ObjectMeta{Name: sqlite.CopyName(d.Name, node), Namespace: d.Namespace, UID: "copy",
			OwnerReferences: []meta.OwnerReference{{APIVersion: sqlite.APIVersion, Kind: "Database", Name: d.Name, UID: d.UID, Controller: new(true)}}},
		Spec:   sqlite.DatabaseCopySpec{Node: node, DatabaseUID: d.UID},
		Status: status,
	}
}

func TestTheReportOfANodeGoesWithTheNode(t *testing.T) {
	for _, tc := range []struct {
		name   string
		unsent int64
		warned bool
	}{
		{"with edits that no other node has", 7, true},
		{"with nothing to lose", 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d := example()
				a := startControl(t, d, node("a", "x"), node("b", "x"))
				a.change("databasecopies", aCopy(d, "a", sqlite.DatabaseCopyStatus{UnsentEdits: tc.unsent}))
				equal(t, len(a.all("databasecopies")), 1)
				a.remove("nodes", "a")
				equal(t, len(a.all("databasecopies")), 0)
				equal(t, strings.Contains(strings.Join(a.reasons(), " "), "NodeLeftWithUnsentEdits"), tc.warned)
			})
		})
	}
}

// TestANodeThatTheWatchDoesNotHaveYet has a new node whose agent already made its report.
// Without the report, a copy that catches up at that moment would not count this node.
func TestANodeThatTheWatchDoesNotHaveYet(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := example()
		a := startControl(t, d, node("a", "x"))
		a.late.Store("nodes")
		a.change("nodes", node("b", "x"))
		a.change("databasecopies", aCopy(d, "b", sqlite.DatabaseCopyStatus{}))
		equal(t, len(a.all("databasecopies")), 1)
		a.late.Store("")
		a.change("nodes", node("c", "x"))
		equal(t, len(a.all("databasecopies")), 1)
		a.remove("nodes", "b")
		equal(t, len(a.all("databasecopies")), 0)
	})
}

// TestADeletionThatHadToWait has a copy whose agent says that it can go now.
func TestADeletionThatHadToWait(t *testing.T) {
	safe := func(status conditions.Status, reason string) sqlite.DatabaseCopyStatus {
		return sqlite.DatabaseCopyStatus{UnsentEdits: 3, Conditions: []sqlite.Condition{{Type: sqlite.SafeToRemove, Status: status, Reason: reason}}}
	}
	for _, tc := range []struct {
		name    string
		status  sqlite.DatabaseCopyStatus
		mounted bool // the object changed after the operator read it
		left    int
	}{
		{"it can go", safe(conditions.True, sqlite.DeletedBefore), false, 0},
		{"a mount was first", safe(conditions.True, sqlite.DeletedBefore), true, 1},
		{"it cannot go", safe(conditions.False, sqlite.DeletedBefore), false, 1},
		{"nobody deleted it", safe(conditions.True, "HeldElsewhere"), false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d := example()
				a := startControl(t, d, node("a", "x"), node("b", "x"))
				a.staleDelete.Store(tc.mounted)
				a.change("databasecopies", aCopy(d, "a", tc.status))
				equal(t, len(a.all("databasecopies")), tc.left)
				equal(t, strings.Contains(strings.Join(a.reasons(), " "), "NodeLeftWithUnsentEdits"), false)
			})
		})
	}
}
