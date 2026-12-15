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

	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/machine"
)

func attachDisk(t *testing.T, name string) {
	t.Helper()
	path := filepath.Join(sysBlockRoot(), name)
	for _, dir := range []string{"device", "queue"} {
		if err := os.MkdirAll(filepath.Join(path, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(path, "size"), []byte("4096\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeQueue(t, sysBlockRoot(), name, "max_sectors_kb", "4096")
	writeQueue(t, sysBlockRoot(), name, "max_hw_sectors_kb", "32767")
}

func passWithNoPodEphemeralDisk(t *testing.T) *reader {
	t.Helper()
	isolatePass(t)
	facts := labFacts()
	facts.Storage.PodEphemeral = machine.AllRolesInMemory().PodEphemeral
	facts.Storage.ClusterState = machine.AllRolesInMemory().ClusterState
	facts.Boot.Storage.ClusterState = nil
	facts.Boot.Storage.PodEphemeral = nil
	factsTree = writeFacts(t, facts)
	if err := factsTree.WriteBootNetwork(facts.Boot.Network); err != nil {
		t.Fatal(err)
	}
	client, _ := passClients(t, newPassAPI())
	return &reader{client: client}
}

func requestPodEphemeralDisk(t *testing.T, r *reader) {
	t.Helper()
	changeMachine(t, r, func(s *machine.MachineSpec) {
		*s = labMachine().Spec
		s.Storage.PodEphemeral.Device = "/dev/vdc"
		s.Storage.ClusterState = nil
		s.Disks = []machine.DiskSettings{{Device: "/dev/vdc", MaxRequestSize: "512Ki"}}
	})
}

func TestALateDiskReceivesItsSettingAndCanBeStaged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := passWithNoPodEphemeralDisk(t)
		requestPodEphemeralDisk(t, r)

		missing, _ := rebootPass(t, r)
		if c := api.FindCondition(missing.Status.Conditions, "SpecConverged"); c == nil || c.Reason != "StagingRejected" {
			t.Fatalf("before attaching vdc, SpecConverged = %+v, want StagingRejected", c)
		}
		attachDisk(t, "vdc")
		attached, _ := rebootPass(t, r)
		if c := api.FindCondition(attached.Status.Conditions, "SpecConverged"); c == nil || c.Reason != "RebootPending" {
			t.Errorf("after attaching vdc, SpecConverged = %+v, want RebootPending", c)
		}
		if got := readQueue(t, sysBlockRoot(), "vdc"); got != "512" {
			t.Errorf("vdc has max_sectors_kb %s, want 512", got)
		}
		if disks := attached.Status.Hardware.BlockDevices; len(disks) != 1 || disks[0].Name != "vdc" || disks[0].MaxRequestSize != "512Ki" {
			t.Errorf("the inventory is %+v, want only vdc at 512Ki", disks)
		}
	})
}

func TestUnreadableBootInventoryCannotHideTheHostFacts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		isolatePass(t)
		facts := labFacts()
		factsTree = writeFacts(t, facts)
		if err := os.WriteFile(filepath.Join(factsTree.Dir, "hardware/blockDevices/vda/sizeBytes"), []byte("bad"), 0o644); err != nil {
			t.Fatal(err)
		}
		client, _ := passClients(t, newPassAPI())

		m, _ := rebootPass(t, &reader{client: client})
		if c := api.FindCondition(m.Status.Conditions, "FactsPublished"); c == nil || c.Status != api.ConditionTrue {
			t.Errorf("FactsPublished = %+v, want True", c)
		}
		if m.Status.Storage.MachineState != facts.Storage.MachineState {
			t.Errorf("machineState = %+v, want %+v", m.Status.Storage.MachineState, facts.Storage.MachineState)
		}
	})
}

func TestAPartialDiskListCannotSetRequestSizes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		isolatePass(t)
		factsTree = writeFacts(t, labFacts())
		client, _ := passClients(t, newPassAPI())
		r := &reader{client: client}
		attachDisk(t, "vda")
		attachDisk(t, "vdb")
		changeMachine(t, r, func(s *machine.MachineSpec) {
			s.Disks = []machine.DiskSettings{{Device: "/dev/vda", MaxRequestSize: "512Ki"}}
		})
		if err := os.Remove(filepath.Join(sysBlockRoot(), "vdb", "size")); err != nil {
			t.Fatal(err)
		}

		m, out := rebootPass(t, r)
		if got := readQueue(t, sysBlockRoot(), "vda"); got != "4096" {
			t.Errorf("vda has max_sectors_kb %s, want 4096", got)
		}
		if got := m.Status.Hardware.BlockDevices; len(got) != 0 {
			t.Errorf("reported disks = %+v, want none", got)
		}
		if c := api.FindCondition(m.Status.Conditions, "InventoryCurrent"); c == nil || c.Status != api.ConditionUnknown || !strings.Contains(c.Message, "disks") {
			t.Errorf("InventoryCurrent = %+v, want Unknown with the disk error", c)
		}
		if !slices.ContainsFunc(out.failures, func(f passFailure) bool { return strings.Contains(f.step, "disks") }) {
			t.Errorf("failures = %+v, want to retry the disk read", out.failures)
		}
	})
}

func TestARetainedDiskCannotAuthorizeStagingOrAWrite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := passWithNoPodEphemeralDisk(t)
		attachDisk(t, "vdc")
		before, _ := rebootPass(t, r)
		time.Sleep(time.Second)
		if err := os.Remove(filepath.Join(sysBlockRoot(), "vdc", "size")); err != nil {
			t.Fatal(err)
		}
		requestPodEphemeralDisk(t, r)
		m, _ := rebootPass(t, r)
		got, want := m.Status.Hardware, before.Status.Hardware
		if len(want.BlockDevices) != 1 || !reflect.DeepEqual(got.BlockDevices, want.BlockDevices) || !reflect.DeepEqual(got.BlockDevicesObservedAt, want.BlockDevicesObservedAt) {
			t.Errorf("retained %v at %v, want %v at %v", got.BlockDevices, got.BlockDevicesObservedAt, want.BlockDevices, want.BlockDevicesObservedAt)
		}
		for _, name := range []string{"SpecConverged", "DiskSettingsApplied"} {
			if c := api.FindCondition(m.Status.Conditions, name); c == nil || c.Reason != "DiskInventoryUnavailable" || c.Status != api.ConditionUnknown {
				t.Errorf("%s = %+v, want Unknown until the disk list recovers", name, c)
			}
		}
		if value := readQueue(t, sysBlockRoot(), "vdc"); value != "4096" {
			t.Errorf("vdc has max_sectors_kb %s, want 4096", value)
		}

		if err := os.RemoveAll(filepath.Join(sysBlockRoot(), "vdc")); err != nil {
			t.Fatal(err)
		}
		after, _ := rebootPass(t, r)
		if len(after.Status.Hardware.BlockDevices) != 0 || !after.Status.Hardware.BlockDevicesObservedAt.After(*want.BlockDevicesObservedAt) {
			t.Errorf("after removal, got %v at %v, want a fresh empty list", after.Status.Hardware.BlockDevices, after.Status.Hardware.BlockDevicesObservedAt)
		}
		if c := api.FindCondition(after.Status.Conditions, "SpecConverged"); c == nil || c.Reason != "StagingRejected" {
			t.Errorf("after removal, SpecConverged = %+v, want StagingRejected", c)
		}
	})
}
