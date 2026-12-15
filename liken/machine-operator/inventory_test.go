package main

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/hardware"
	"github.com/liken-sh/liken/liken/kubernetes"
	"github.com/liken-sh/liken/liken/machine"
)

func TestIncompleteInventoryLeavesAHealthyMachineReady(t *testing.T) {
	conditions := []api.Condition{condition("InventoryCurrent", api.ConditionUnknown, "InventoryIncomplete")}
	if ready := readyCondition(conditions); ready.Status != api.ConditionTrue || decidePhase(conditions) != api.PhaseReady {
		t.Errorf("Ready = %+v and phase = %s, want True and Ready", ready, decidePhase(conditions))
	}
}

func writeInventoryCatalog(t *testing.T) {
	t.Helper()
	aliases, err := hardware.LoadAliasTable(seedFile(t, "alias pci:v00008086d000054C8 snd_hda_intel\n"))
	if err != nil {
		t.Fatal(err)
	}
	c := &hardware.Catalog{Aliases: aliases, Shipped: map[string]bool{"snd_hda_intel": true}, Builtin: map[string]bool{}}
	if err := c.Write(catalogPath, hardware.KernelRelease()); err != nil {
		t.Fatal(err)
	}
}

func unbindSoundCard(t *testing.T, address string) {
	t.Helper()
	if err := os.Remove(filepath.Join(draSysfsRoot, "bus/pci/devices", address, "driver")); err != nil {
		t.Fatal(err)
	}
}

func TestBindingMovesTheSoundCardFromSuggestionsToOffers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		isolatePass(t)
		plugInSoundCard(t, draSysfsRoot)
		unbindSoundCard(t, "0000:00:1f.3")
		client, _ := passClients(t, newPassAPI())
		r := &reader{client: client}
		l := &loop{objects: r}

		m, _ := rebootPass(t, r)
		if got := m.Status.Hardware.Unclaimed; len(got) != 1 || !slices.Equal(got[0].Candidates, []string{"snd_hda_intel"}) {
			t.Errorf("unclaimed = %+v, want the unbound sound card", got)
		}
		if got := sliceDevices(t, l); len(got) != 0 {
			t.Errorf("offers = %+v, want none", got)
		}
		path := filepath.Join(draSysfsRoot, "bus/pci")
		if err := os.Symlink(filepath.Join(path, "drivers/snd_hda_intel"), filepath.Join(path, "devices/0000:00:1f.3/driver")); err != nil {
			t.Fatal(err)
		}
		m, _ = rebootPass(t, r)
		if got := m.Status.Hardware.Unclaimed; len(got) != 0 {
			t.Errorf("unclaimed = %+v, want none", got)
		}
		if got := sliceDevices(t, l); !slices.Equal(got, []string{"pci-0000-00-1f-3"}) {
			t.Errorf("offers = %+v, want the sound card", got)
		}
	})
}

func TestIdenticalCardsShareOneDriverSuggestion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		isolatePass(t)
		plugInSoundCard(t, draSysfsRoot)
		plugInSoundCardAt(t, draSysfsRoot, "0000:00:1f.4", 1)
		unbindSoundCard(t, "0000:00:1f.3")
		unbindSoundCard(t, "0000:00:1f.4")
		client, _ := passClients(t, newPassAPI())

		m, _ := rebootPass(t, &reader{client: client})
		if got := m.Status.Hardware.Unclaimed; len(got) != 1 || got[0].Modalias != "pci:v00008086d000054C8" {
			t.Errorf("unclaimed = %+v, want one entry per modalias", got)
		}
	})
}

func TestCatalogFailureRetainsOnlyDriverSuggestions(t *testing.T) {
	for _, tc := range []struct {
		name   string
		damage func(string) error
	}{
		{"missing", os.Remove},
		{"corrupt", func(path string) error { return os.WriteFile(path, []byte("bad"), 0o600) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				isolatePass(t)
				writeAppliedSysctls(t)
				plugInSoundCard(t, draSysfsRoot)
				unbindSoundCard(t, "0000:00:1f.3")
				client, recorder, recorded := recordingClient(t, newPassAPI())
				r := &reader{client: client, recorder: recorder}
				first, _ := rebootPass(t, r)
				observed := time.Now()
				time.Sleep(time.Minute)
				again, _ := rebootPass(t, r)
				if !reflect.DeepEqual(first.Status.Hardware, again.Status.Hardware) {
					t.Fatal("an unchanged pass advanced an observation time")
				}
				latest := time.Now()

				if err := tc.damage(catalogPath); err != nil {
					t.Fatal(err)
				}
				if err := os.RemoveAll(filepath.Join(draSysfsRoot, "bus/pci/devices")); err != nil {
					t.Fatal(err)
				}
				plugInSoundCard(t, draSysfsRoot)
				attachDisk(t, "vdc")
				time.Sleep(time.Minute)
				stale, out := rebootPass(t, r)
				c := api.FindCondition(stale.Status.Conditions, "InventoryCurrent")
				if c == nil || c.Reason != "InventoryIncomplete" || !strings.Contains(c.Message, "catalog") || c.Status != api.ConditionUnknown {
					t.Fatalf("InventoryCurrent = %+v, want Unknown and the catalog error", c)
				}
				h := stale.Status.Hardware
				if len(h.Unclaimed) != 1 || h.UnclaimedObservedAt == nil || !h.UnclaimedObservedAt.Equal(latest) || latest.Equal(observed) {
					t.Errorf("stale suggestions = %+v, want the observation at %v", h, latest)
				}
				if len(h.BlockDevices) != 1 || h.BlockDevices[0].Name != "vdc" || h.BlockDevicesObservedAt == nil || !h.BlockDevicesObservedAt.Equal(time.Now()) {
					t.Errorf("disks = %+v, want vdc now", h)
				}
				if got := sliceDevices(t, &loop{objects: r}); !slices.Equal(got, []string{"pci-0000-00-1f-3"}) {
					t.Errorf("offers = %+v, want the sound card", got)
				}
				if len(out.failures) != 1 || !strings.Contains(out.failures[0].step, "catalog") {
					t.Errorf("failures = %+v, want a catalog retry", out.failures)
				}
				rebootPass(t, r)
				writeInventoryCatalog(t)
				recovered, _ := rebootPass(t, r)
				if got := recovered.Status.Hardware.Unclaimed; len(got) != 0 {
					t.Errorf("unclaimed after recovery = %+v, want none", got)
				}
				restored := api.FindCondition(recovered.Status.Conditions, "InventoryCurrent")
				if restored == nil || restored.Status != api.ConditionTrue {
					t.Fatalf("after recovery InventoryCurrent = %+v, want True", restored)
				}
				synctest.Wait()
				changes := slices.DeleteFunc(recorded.About(machineKind, "node-1"), func(e events.Event) bool {
					return !strings.HasPrefix(e.Message, "InventoryCurrent is")
				})
				if len(changes) != 2 ||
					changes[0].Type != "Normal" || changes[0].Reason != "InventoryObserved" || changes[0].Count != 2 || changes[0].Message != "InventoryCurrent is True: "+restored.Message ||
					changes[1].Type != "Warning" || changes[1].Reason != "InventoryIncomplete" || changes[1].Count != 1 || changes[1].Message != "InventoryCurrent is Unknown: "+c.Message {
					t.Errorf("inventory Events = %+v, want two successful observations and one warning", changes)
				}
			})
		})
	}
}

func TestAStatusConflictKeepsTheLastConfirmedInventory(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		isolatePass(t)
		attachDisk(t, "vdc")
		plugInSoundCard(t, draSysfsRoot)
		unbindSoundCard(t, "0000:00:1f.3")
		server := newPassAPI()
		server.CheckVersions()
		client, _ := passClients(t, server)
		r := &reader{client: client}
		// A failed Machine read can leave the loop holding a copy
		// from before the previous status write.
		old, err := r.machine("node-1")
		if err != nil {
			t.Fatal(err)
		}
		current, _ := rebootPass(t, r)
		want := current.Status.Hardware
		if len(want.BlockDevices) != 1 || len(want.Unclaimed) != 1 {
			t.Fatalf("want one disk and one suggestion before the failure, got %+v", want)
		}
		time.Sleep(time.Minute)
		if err := os.Remove(filepath.Join(sysBlockRoot(), "vdc", "size")); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(catalogPath); err != nil {
			t.Fatal(err)
		}
		after, _ := rebootPassFrom(t, r, old)
		got := after.Status.Hardware
		if c := api.FindCondition(after.Status.Conditions, inventoryCurrentCondition); c == nil || c.Status != api.ConditionUnknown {
			t.Errorf("InventoryCurrent = %+v, want Unknown", c)
		}
		if !got.DevicesObservedAt.After(*want.DevicesObservedAt) {
			t.Errorf("devices observed at %v, want a fresh observation", got.DevicesObservedAt)
		}
		want.DevicesObservedAt = got.DevicesObservedAt
		if !reflect.DeepEqual(got, want) {
			t.Errorf("inventory after the retry = %+v, want %+v", got, want)
		}
	})
}

func TestAConflictKeepsNewerSuggestionsAndFreshDiskObservations(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		isolatePass(t)
		server := newPassAPI()
		server.CheckVersions()
		client, _ := passClients(t, server)
		r := &reader{client: client}
		old, _ := rebootPass(t, r)
		time.Sleep(time.Minute)
		plugInSoundCard(t, draSysfsRoot)
		unbindSoundCard(t, "0000:00:1f.3")
		fresh, _ := rebootPass(t, &reader{client: client})
		if len(fresh.Status.Hardware.Unclaimed) != 1 {
			t.Fatal("the newer Machine should suggest a sound driver")
		}

		time.Sleep(time.Minute)
		attachDisk(t, "vdc")
		if err := os.Remove(catalogPath); err != nil {
			t.Fatal(err)
		}
		after, _ := rebootPassFrom(t, r, old)
		got, want := after.Status.Hardware, fresh.Status.Hardware
		if !reflect.DeepEqual(got.Unclaimed, want.Unclaimed) || !got.UnclaimedObservedAt.Equal(*want.UnclaimedObservedAt) {
			t.Errorf("retained %v at %v, want %v at %v", got.Unclaimed, got.UnclaimedObservedAt, want.Unclaimed, want.UnclaimedObservedAt)
		}
		if len(got.BlockDevices) != 1 || got.BlockDevices[0].Name != "vdc" || !got.BlockDevicesObservedAt.Equal(time.Now()) {
			t.Errorf("retained %v at %v, want the current disk", got.BlockDevices, got.BlockDevicesObservedAt)
		}
	})
}

func TestAMissingCatalogDoesNotHoldAPromotionOrAHeartbeat(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		isolatePass(t)
		writeAppliedSysctls(t)
		facts := slotBackedFacts("0.2.0", "B")
		factsTree = writeFacts(t, facts)
		store := machine.SystemReleases(stateDir)
		raw, _, err := machine.RenderSystemRelease("0.2.0", "B", "")
		if err != nil {
			t.Fatal(err)
		}
		if err = store.WriteStaged(raw); err != nil {
			t.Fatal(err)
		}
		if err = os.Remove(catalogPath); err != nil {
			t.Fatal(err)
		}
		watch := &fakeFactsWatch{wake: make(chan struct{}, 1)}
		leases := &leaseLog{next: newPassAPI()}
		l, _ := testLoop(t, leases, watch)
		start := time.Now()

		runLoop(t, l, time.Minute)

		if passes := watch.syncs.Load(); passes < 2 {
			t.Errorf("got %d passes, want a retry after the missing catalog", passes)
		}
		if gap := leases.longestGap(start, time.Now()); gap > renewEvery+kubernetes.HeartbeatRenewAfter {
			t.Errorf("longest heartbeat gap = %v, want at most 12s", gap)
		}
		if got, err := store.LoadProven(); err != nil || !slices.Equal(got, raw) {
			t.Errorf("proven record = %q (%v), want %q", got, err, raw)
		}
	})
}
