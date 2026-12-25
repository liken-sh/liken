package main

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/sqlite-operator/sqlite"
)

func (m *machine) conditionOf(kind string) conditions.Condition {
	c, _ := conditions.Find(m.api.copies(m.w.t)[m.name].Status.Conditions, kind)
	return c
}

// anEviction has a mounted copy, a node that writes all the time, and edits
// that the other durable copies do not get.
func anEviction(t *testing.T, w *world) {
	a, b := w.nodes["a"], w.nodes["b-keeper"]
	b.hasCondition(sqlite.SafeToRemove, "True", "")
	b.hasCondition(sqlite.SafeToEvict, "True", "")

	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
				if _, err := a.trySet(fmt.Sprintf("while-b-is-evicted-%d", i), i); err != nil {
					t.Error(err)
				}
			}
		}
	}()
	for range 3 {
		b.hasCondition(sqlite.SafeToRemove, "False", "NotHeldElsewhere")
		equal(t, b.conditionOf(sqlite.SafeToEvict).Status, conditions.True)
	}
	close(stop)
	<-stopped
	b.hasCondition(sqlite.SafeToRemove, "True", "") // No timer of this test compares.

	record := b.path("state/mounts/one.json")
	check(t, os.WriteFile(record, []byte(`{"UID":"`+databaseUID+`"}`), 0o600))
	b.hasCondition(sqlite.SafeToRemove, "False", sqlite.Mounted)
	equal(t, b.conditionOf(sqlite.SafeToEvict).Status, conditions.True)
	check(t, os.Remove(record))
	b.hasCondition(sqlite.SafeToRemove, "True", "")

	others := slices.DeleteFunc([]string{"a", "b-keeper", "c-keeper", "d-keeper"}, func(name string) bool { return name == b.name })
	w.net.split([]string{b.name}, others, true)
	b.set("only-on-b", 1)
	b.hasCondition(sqlite.SafeToEvict, "False", "NotHeldElsewhere")
	w.net.split([]string{b.name}, others, false)
	b.hasCondition(sqlite.SafeToEvict, "True", "")
}

func TestAMessageWithManyNodes(t *testing.T) {
	names := strings.Split("a b c d e f g h i j k l", " ")
	equal(t, short(names[:2]), "a, b")
	equal(t, short(names), "a, b, c, d, e, f, g, h, i, j, and 2 more")
}
