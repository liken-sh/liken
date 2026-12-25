package main

import (
	"testing"
	"testing/synctest"
	"time"

	apps "k8s.io/api/apps/v1"

	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/sqlite-operator/sqlite"
)

// warnings are the reasons of the Warnings about the Database.
func (a *controlAPI) warnings() (reasons []string) {
	for _, e := range a.recorded.About("Database", "example") {
		if e.Type == events.TypeWarning {
			reasons = append(reasons, e.Reason)
		}
	}
	return reasons
}

func TestANewDatabaseStartsWithoutAWarning(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := example()
		d.Spec.Durable.Copies = 2
		a := startControl(t, d, node("a", "x"), node("b", "x"))
		reason := func(key string) string {
			return condition(t, only[sqlite.Database](t, a, "databases"), key).Reason
		}
		equal(t, reason(sqlite.Ready), "Starting")
		equal(t, reason(sqlite.EvictionSafe), "Starting")
		dep := only[apps.Deployment](t, a, "deployments")
		a.ready(dep, "a")
		equal(t, reason(sqlite.Ready), "Starting")
		equal(t, reason(sqlite.EvictionSafe), "Starting")
		a.ready(dep, "a", "b")
		equal(t, reason(sqlite.Ready), "KeepersReady")
		equal(t, reason(sqlite.EvictionSafe), "SpareKeeperReady")
		equal(t, len(a.warnings()), 0)
		a.ready(dep, "a") // Something was there now, and it is gone.
		equal(t, reason(sqlite.Ready), "WaitingForKeepers")
		equal(t, reason(sqlite.EvictionSafe), "NoSpareKeeper")
		equal(t, len(a.warnings()), 2)
	})
}

func TestAStartThatTakesTooLong(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := example()
		d.Spec.Durable.Copies = 2
		a := startControl(t, d, node("a", "x"), node("b", "x"))
		time.Sleep(startLimit + time.Second)
		synctest.Wait()
		equal(t, condition(t, only[sqlite.Database](t, a, "databases"), sqlite.Ready).Reason, "WaitingForKeepers")
		equal(t, len(a.warnings()), 2)
	})
}
