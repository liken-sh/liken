package main

// The boot's device waits read sysfs again on each block uevent, and
// these fakes stand in for the kernel's uevent socket. A real socket
// would stop the clock of a synctest bubble.

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/liken/disks"
)

// Every test of the package gets a listener that never wakes, so no
// test opens the kernel's uevent socket. A test that attaches a disk
// installs fakeBlockUevents and wakes the wait itself.
func init() {
	listenForBlockUevents = func(context.Context) (<-chan struct{}, error) {
		return make(chan struct{}), nil
	}
}

// blockUevents records each listener that a wait opens, so the test can
// wake every open listener after it changes the fake sysfs, as the
// kernel sends a uevent after it adds a device.
type blockUevents struct {
	mu       sync.Mutex
	channels []chan struct{}
	opened   int
}

// fakeBlockUevents installs a blockUevents until the test ends. Each
// listener's channel is made by the code that opens it, so it belongs
// to the same synctest bubble.
func fakeBlockUevents(t *testing.T) *blockUevents {
	t.Helper()
	u := &blockUevents{}
	orig := listenForBlockUevents
	listenForBlockUevents = func(context.Context) (<-chan struct{}, error) {
		u.mu.Lock()
		defer u.mu.Unlock()
		ch := make(chan struct{}, 1)
		u.channels = append(u.channels, ch)
		u.opened++
		return ch, nil
	}
	t.Cleanup(func() { listenForBlockUevents = orig })
	return u
}

// wake sends one uevent to every listener.
func (u *blockUevents) wake() {
	u.mu.Lock()
	defer u.mu.Unlock()
	for _, ch := range u.channels {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// stop closes every listener, as the reader does when its socket
// fails.
func (u *blockUevents) stop() {
	u.mu.Lock()
	defer u.mu.Unlock()
	for _, ch := range u.channels {
		close(ch)
	}
	u.channels = nil
}

func (u *blockUevents) opens() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.opened
}

// A partition that appears after the table was written wakes the wait
// with its uevent.
func TestWaitForPartitionsReadsSysfsAgainOnAUevent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sys, dev := fakeMachine(t)
		uevents := fakeBlockUevents(t)
		addDisk(t, sys, dev, "vda", 1<<30, nil)
		addPartition(t, sys, "staged", "vda1", "liken:clusterState", 1<<20)

		published := make(chan error, 1)
		go func() {
			time.Sleep(20 * time.Millisecond)
			err := os.Rename(filepath.Join(sys, "staged", "vda1"), filepath.Join(sys, "vda", "vda1"))
			uevents.wake()
			published <- err
		}()

		parts := []disks.Partition{
			{Name: "liken:clusterState", FirstLBA: 2_048, LastLBA: 2_048 + (1<<20)/disks.SectorSize - 1},
		}
		begin := time.Now()
		err := waitForPartitions(parts)
		if err := <-published; err != nil {
			t.Fatalf("publishing the partition: %v", err)
		}
		if err != nil {
			t.Errorf("waitForPartitions returned %v, want nil once the partition appears", err)
		}
		if elapsed := time.Since(begin); elapsed != 20*time.Millisecond {
			t.Errorf("the wait took %s, want 20ms, when the uevent of the partition arrived", elapsed)
		}
	})
}

// A stick that usb-storage scans late wakes the wait with its uevent.
func TestAwaitInstallStickReadsSysfsAgainOnAUevent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sys, dev := fakeMachine(t)
		uevents := fakeBlockUevents(t)
		staged := t.TempDir()
		addDisk(t, staged, dev, "sdb", 1<<30, nil)
		addPartition(t, staged, "sdb", "sdb1", "liken:install", 1<<30)

		published := make(chan error, 1)
		go func() {
			time.Sleep(1500 * time.Millisecond)
			err := os.Rename(filepath.Join(staged, "sdb"), filepath.Join(sys, "sdb"))
			uevents.wake()
			published <- err
		}()

		begin := time.Now()
		found := awaitInstallStick()
		if err := <-published; err != nil {
			t.Fatalf("attaching the stick: %v", err)
		}
		if found.Disk != "sdb" {
			t.Errorf("the stick is %+v, want disk sdb", found)
		}
		if elapsed := time.Since(begin); elapsed != 1500*time.Millisecond {
			t.Errorf("the wait took %s, want 1.5s, when the uevent of the stick arrived", elapsed)
		}
	})
}

// A listener that stops loses every later uevent, so the wait opens a
// new one and reads sysfs again, as the hardware watch does.
func TestABlockDeviceWaitOpensItsListenerAgainWhenItStops(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sys, dev := fakeMachine(t)
		uevents := fakeBlockUevents(t)
		addDisk(t, sys, dev, "mmcblk0", 58<<30, nil)
		addPartition(t, sys, "mmcblk0", "mmcblk0p1", "liken:systemA", 1<<30)

		published := make(chan error, 1)
		go func() {
			time.Sleep(20 * time.Millisecond)
			err := os.WriteFile(filepath.Join(dev, "mmcblk0p1"), nil, 0o600)
			uevents.stop()
			published <- err
		}()

		begin := time.Now()
		got, err := awaitSlotDevice("A")
		if err := <-published; err != nil {
			t.Fatalf("publishing the node: %v", err)
		}
		if err != nil || got != dev+"/mmcblk0p1" {
			t.Errorf("got %q, %v, want %s/mmcblk0p1", got, err, dev)
		}
		if elapsed := time.Since(begin); elapsed != 20*time.Millisecond {
			t.Errorf("the wait took %s, want 20ms, when its listener stopped", elapsed)
		}
		if opens := uevents.opens(); opens != 2 {
			t.Errorf("the wait opened %d listeners, want 2: one at the start and one after the first stopped", opens)
		}
	})
}
