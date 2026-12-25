package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/store"
)

// TestAConfirmedEditThatThePowerCutTook has a disk that did not keep a synced edit. /run is
// empty, and the number on the disk is from before the edit, so nothing on this node shows
// the loss. The other node gives the edit back.
//
// WentBack comes only in the same boot, where no power cut can explain it. With
// synchronous=NORMAL, a program's edit can be confirmed before its own disk has it, so an
// ordinary power cut takes some, and an alarm after each new boot would be false.
func TestAConfirmedEditThatThePowerCutTook(t *testing.T) {
	for boot, told := range map[string]int{"boot-1": 1, "boot-2": 0} {
		t.Run(boot, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, "a-keeper", "b-keeper")
			a, b := w.nodes["a-keeper"].start().use(), w.nodes["b-keeper"]
			b.start().use()
			b.set("early", 1)
			a.sees("early", 1)
			b.stop()
			check(t, b.exec("PRAGMA wal_checkpoint(TRUNCATE)"))
			name := filepath.Join(b.copyDir(), store.FileName)
			before, err := os.ReadFile(name)
			check(t, err)
			reached := b.saved().Reached[presentFile]
			b.start().use()
			b.notify().durable(b.set("late", 1))
			b.stop()
			b.program.kill()
			check(t, os.Remove(name+"-wal"))
			check(t, os.WriteFile(name, before, 0o600))
			b.changeSaved(func(f *facts) { f.Reached[presentFile] = reached })
			check(t, os.Remove(filepath.Join(b.path("run"), databaseUID+".counter")))
			b.boot = boot
			b.start().use().sees("late", 1)
			b.becomesWhole()
			b.stop() // Every Event is there.
			equal(t, w.api.posted("WentBack"), told)
		})
	}
}
