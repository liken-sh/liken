package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/sys/unix"

	"github.com/liken-sh/liken/liken/machine"
)

func TestLiveLoadRetriesOnlyMissingDrivers(t *testing.T) {
	staged := liveLoadable()
	staged.Modules = []string{"zebra", "aardvark"}
	staged.ModuleParameters = map[string]string{"zebra.mode": "3", "aardvark.mode": "4"}
	store, base, loader, hash := liveLoadFixture(t, staged, nil)
	if err := store.WriteProven([]byte("previous")); err != nil {
		t.Fatal(err)
	}
	fakeModuleTree(t, base, "zebra")
	calls := fakeFinitModule(t)

	loader.apply(machine.ModulesIntent{ManifestHash: hash}, store, base)

	assertLoadResult(t, loader, hash, hash, machine.ModuleLoadIncomplete)
	assertLiveManifests(t, store, loader, hash, machine.ManifestHash([]byte("previous")), "before")
	facts, err := loader.tree.Read()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(facts.Boot.Modules, []string{"zebra"}) || len(facts.Boot.ModuleParameters) != 1 || facts.Boot.ModuleParameters["zebra.mode"] != "3" {
		t.Fatalf("boot recorded %+v, want only zebra and its parameter", facts.Boot)
	}
	if len(facts.Modules) != 2 || facts.Modules[0].State != machine.ModuleMissing || facts.Modules[1].State != machine.ModuleLoaded {
		t.Fatalf("module statuses are %+v, want aardvark missing and zebra loaded", facts.Modules)
	}

	fakeModuleTree(t, base, "zebra", "aardvark")
	loader.apply(machine.ModulesIntent{ManifestHash: hash}, store, base)

	assertLoadResult(t, loader, hash, hash, "")
	assertLiveManifests(t, store, loader, hash, hash, hash)
	want := [][2]string{{"zebra.ko.zst", "mode=3"}, {"aardvark.ko.zst", "mode=4"}}
	if !slices.Equal(*calls, want) {
		t.Errorf("loads were %v, want %v", *calls, want)
	}
}

func TestLiveLoadDoesNotClaimParametersAfterEEXIST(t *testing.T) {
	staged := liveLoadable()
	staged.Modules = []string{"zebra"}
	staged.ModuleParameters = map[string]string{"zebra.mode": "3"}
	store, base, loader, hash := liveLoadFixture(t, staged, nil)
	fakeModuleTree(t, base, "zebra")
	old := finitModule
	t.Cleanup(func() { finitModule = old })
	finitModule = func(int, string, int) error { return unix.EEXIST }

	loader.apply(machine.ModulesIntent{ManifestHash: hash}, store, base)

	assertLoadResult(t, loader, hash, hash, machine.ModuleLoadIncomplete)
	assertLiveManifests(t, store, loader, hash, "", "before")
	boot := bootManifestRecord(t, loader)
	if !slices.Equal(boot.Modules, staged.Modules) || len(boot.ModuleParameters) != 0 {
		t.Errorf("boot recorded %+v, want zebra with no parameters", boot)
	}
}

func TestLiveLoadRetainsProofAcrossWriteFailures(t *testing.T) {
	for _, tc := range []struct {
		name     string
		obstruct func(machine.ManifestStore, machine.FactsTree) string
	}{
		{"proven", func(s machine.ManifestStore, _ machine.FactsTree) string {
			return filepath.Join(s.Dir(), "proven.yaml")
		}},
		{"module facts", func(_ machine.ManifestStore, tree machine.FactsTree) string {
			return filepath.Join(tree.Dir, "boot", "modules")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				staged := liveLoadable()
				staged.Modules = []string{"zebra"}
				store, base, loader, hash := liveLoadFixture(t, staged, nil)
				fakeModuleTree(t, base, "zebra")
				calls := fakeFinitModule(t)
				blocked := tc.obstruct(store, loader.tree)
				if err := os.Mkdir(blocked, 0755); err != nil {
					t.Fatal(err)
				}

				intents := make(chan machine.ModulesIntent, 1)
				intents <- machine.ModulesIntent{ManifestHash: hash}
				p := newMachinePlane()
				defer p.shutdown(time.Second)
				p.start("test module loader", func(ctx context.Context) error { return loader.run(ctx, intents, store, base) })
				synctest.Wait()
				if err := os.Remove(blocked); err != nil {
					t.Fatal(err)
				}
				assertLoadResult(t, loader, hash, hash, machine.ModuleLoadWriteFailed)
				if boot := bootManifestRecord(t, loader); boot.ManifestHash != "before" {
					t.Errorf("boot/manifest acknowledged %.12s before facts succeeded", boot.ManifestHash)
				}

				replacement := []byte("a different staged document")
				if err := store.WriteStaged(replacement); err != nil {
					t.Fatal(err)
				}
				time.Sleep(3 * time.Second)
				synctest.Wait()
				assertLoadResult(t, loader, hash, hash, "")
				assertLiveManifests(t, store, loader, machine.ManifestHash(replacement), hash, hash)
				if len(*calls) != 1 {
					t.Errorf("loads were %v, want one load across the retry", *calls)
				}
			})
		})
	}
}
