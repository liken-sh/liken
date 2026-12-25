package main

import (
	"context"
	"errors"
	"testing"

	"k8s.io/apimachinery/pkg/types"

	"github.com/liken-sh/liken/sqlite-operator/mounts"
	"github.com/liken-sh/liken/sqlite-operator/sqlite"
)

// refusedWith is the reason that the plugin gets for a mount, or nothing.
func (m *machine) refusedWith(database string, wait int64) string {
	ctx, cancel := context.WithTimeout(context.Background(), within)
	defer cancel()
	_, err := m.plugin().Mount(ctx, mounts.MountRequest{Namespace: "test", Database: database, PodUID: "pod", WaitForDataSeconds: wait})
	if refused, ok := errors.AsType[*mounts.Error](err); ok {
		return refused.Reason
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

func TestMounts(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "a", "b-keeper", "c-keeper")
	for _, m := range w.nodes {
		m.start().use()
	}
	w.play([]scenario{
		{"a Database that cannot be mounted", mountsWithoutADatabase},
		{"the edits that a drain waits for", theEditsOfADrain},
		{"a schema that the copy cannot take", aSchemaThatDoesNotFit},
		{"the API server goes away", mountsWithoutTheAPIServer},
		{"the data does not come", aMountWithoutData},
	})
}

func mountsWithoutADatabase(t *testing.T, w *world) {
	a := w.nodes["a"]
	equal(t, a.refusedWith("films", 0), mounts.NoSuchDatabase)
	fresh := aDatabase(firstSchema)
	fresh.Name, fresh.UID, fresh.Status.Schema = "fresh", types.UID(otherUID), ""
	w.api.put("databases", fresh)
	eventually(t, "a Database without an accepted schema is refused", func() bool { return a.refusedWith("fresh", 0) == mounts.SchemaNotAccepted })
	w.api.remove("databases", "fresh")
}

// theEditsOfADrain has the node cut off, and then a copy that is busy.
func theEditsOfADrain(t *testing.T, w *world) {
	a := w.nodes["a"]
	ask := func(uid string, seconds int64) (mounts.ReleaseResponse, error) {
		return a.plugin().Release(t.Context(), mounts.ReleaseRequest{DatabaseUID: uid, WaitSeconds: seconds})
	}
	reply, err := ask(otherUID, 10)
	check(t, err)
	equal(t, reply.Unsent, 0) // Nobody waits for the edits of a copy that is gone.
	_, err = ask("databases/progress", 0)
	refused, _ := errors.AsType[*mounts.Error](err)
	equal(t, refused.Reason, mounts.NoSuchDatabase)

	w.net.split([]string{"a"}, []string{"b-keeper", "c-keeper"}, true)
	a.set("not sent", 1)
	reply, err = ask(databaseUID, 1)
	check(t, err)
	equal(t, reply.Unsent, 1)
	w.net.split([]string{"a"}, []string{"b-keeper", "c-keeper"}, false)
	reply, err = ask(databaseUID, 20)
	check(t, err)
	equal(t, reply.Unsent, 0)

	busy := make(chan struct{})
	a.ask(func(*live) error { <-busy; return nil })
	_, err = ask(databaseUID, 0)
	close(busy)
	refused, _ = errors.AsType[*mounts.Error](err)
	equal(t, refused.Reason, mounts.Unavailable)
}

// aSchemaThatDoesNotFit has an accepted schema without a table of the copy, as
// after somebody wrote the status by hand. The program that has the copy goes on.
func aSchemaThatDoesNotFit(t *testing.T, w *world) {
	a := w.nodes["a"]
	other := "CREATE TABLE films (id TEXT NOT NULL PRIMARY KEY);"
	w.api.put("databases", aDatabase(other))
	a.hasCondition(sqlite.Ready, "False", "SchemaRefused")
	equal(t, a.refusedWith("progress", 0), mounts.SchemaNotAccepted)
	a.notify().durable(a.set("with the old schema", 2))
	a.stop()
	a.start()
	a.hasCondition(sqlite.Ready, "False", "SchemaRefused") // It opens with its own schema.
	a.notify().durable(a.set("after a restart", 3))
	w.api.put("databases", aDatabase(firstSchema))
	a.hasCondition(sqlite.Ready, "True", "")
	equal(t, a.refusedWith("progress", 0), "")
}

func mountsWithoutTheAPIServer(t *testing.T, w *world) {
	a := w.nodes["a"]
	w.api.setAway(true)
	eventually(t, "the watch ended", func() bool { return !a.agent.Load().cluster.databases.Ready() })
	equal(t, a.refusedWith("progress", 0), "") // Its copy is here.
	equal(t, a.refusedWith("films", 0), mounts.Unavailable)
	w.api.setAway(false)
	a.stop()
	a.start().use()
}

func aMountWithoutData(t *testing.T, w *world) {
	d := w.add("d")
	w.net.split([]string{"d"}, []string{"a", "b-keeper", "c-keeper"}, true)
	d.start()
	eventually(t, "the agent of d answers", func() bool { return d.refusedWith("films", 0) == mounts.NoSuchDatabase })
	equal(t, d.refusedWith("progress", 1), mounts.StillFilling)
}
