package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/hardware"
	"github.com/liken-sh/liken/liken/machine"
)

// The supervisor owns one set of watches and queues across child exits.
// Each restart uses the current configuration held by restartState.
type preparedHost struct {
	role         api.Role
	loader       *moduleLoader
	restarter    *restartState
	recovery     *trialRecovery
	radios       *radioPass
	clk          *clock
	initialTime  machine.TimeStatus
	catalog      *hardware.Catalog
	unclaimed    []machine.UnclaimedDevice
	blockDevices []machine.BlockDevice
}

func (h *preparedHost) startWatches(networkChanges chan []*connection) {
	conns, radios := h.restarter.conns, h.radios
	m, clusterDoc := h.restarter.m, h.restarter.clusterDoc
	catalog, unclaimed, blockDevices := h.catalog, h.unclaimed, h.blockDevices
	role, clk, initialTime := h.role, h.clk, h.initialTime
	// The network watch renews DHCP leases, reports wireless joins,
	// and then keeps each radio's access point current (radiowatch.go).
	// It starts after publishBootFacts, because that call writes the
	// whole network subtree and would overwrite an earlier result with
	// the pending state.
	if radios != nil || declaresRadio(conns) || hasLease(conns) {
		plane.start("the network watch", watchRadios(conns, radios, m.Spec.Network.Interfaces, factsTree, clusterDoc, networkChanges))
	}
	// The hardware watch reads uevents and updates the published
	// hardware report when a device is plugged in or removed
	// (hardware.go). Without the catalog, init cannot tell which devices
	// lack a driver, so it starts no watch.
	if catalog != nil {
		for _, line := range hardwareTransitions(nil, unclaimed, nil) {
			fmt.Println(line)
		}
		plane.start("the hardware watch", watchHardware(catalog, factsTree, unclaimed, blockDevices))
	}
	// The disk links watch writes the /dev/disk/by-path, by-id, and
	// by-uuid links that CSI drivers, mount tools, and people use to find
	// a disk or a filesystem (disklinks.go). It runs on every machine,
	// with or without the catalog, because the links need no device
	// database. A machine can also get its first iSCSI disk long after
	// boot, when a workload requests a volume.
	plane.start("the disk links", watchDiskLinks)
	// The serio watch attaches the serial lines that spec.serio declares
	// (serio.go). It starts before k3s, so an adapter plugged in at boot
	// already has its devices when machine-operator publishes its first
	// ResourceSlice. It runs on every machine, because a live module
	// load can declare the first entry at any time.
	plane.start("the serio watch", watchSerio(serioAttachments, factsTree))
	// A machine with no time sources has no clock to follow, and its
	// time status already says so.
	if len(clk.sources) > 0 {
		plane.start("the clock", disciplineClock(clk, factsTree, machine.ClockDir, initialTime))
	}
	// Followers sync their clocks from the leaders, so only a leader
	// serves time. A leader serves time even with no upstream source, so
	// the machines of a fleet with no source still agree with each other
	// (responder.go).
	if role == api.RoleLeader {
		plane.start("the time responder", serveTime(clk))
	}
}

func (h *preparedHost) supervise() {
	networkChanges := make(chan []*connection, 1)
	h.startWatches(networkChanges)
	role, loader, restarter := h.role, h.loader, h.restarter
	// machine-operator writes intent files into machine.OperatorRunDir,
	// and the intent watch sends each one to the channel for it
	// (reboot.go). The watch stops after its first reboot intent, so a
	// boot sends at most one reboot request.
	if err := os.MkdirAll(machine.OperatorRunDir, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "liken: creating %s: %v\n", machine.OperatorRunDir, err)
	}
	rebootRequests := make(chan machine.RebootIntent, 1)
	restartRequests := make(chan machine.RestartIntent, 1)
	loadRequests := make(chan machine.ModulesIntent, 1)
	intentRecord := &restartIntentRecord{tree: factsTree}
	plane.start("the intent watch", func(ctx context.Context) error {
		return watchForOperatorIntents(ctx, machine.OperatorRunDir, intentRecord, rebootRequests, restartRequests, loadRequests)
	})
	// The module loader loads the modules that an edit adds to
	// spec.modules into the running kernel, with no reboot and no k3s
	// restart (liveload.go). It runs apart from the k3s supervisor,
	// because the load does not touch k3s.
	plane.start("the module loader", func(ctx context.Context) error {
		store := machine.MachineManifests(machine.MachineStateDir)
		moduleBase := filepath.Join("/lib/modules", kernelRelease())
		for {
			select {
			case <-ctx.Done():
				return nil
			case intent := <-loadRequests:
				loader.apply(intent, store, moduleBase)
			}
		}
	})
	// The wedge fault never starts k3s, so the release is never proven
	// (fault.go). The machine plane keeps running, so the proving
	// watchdog can still ask for the reboot that ends the drill.
	if fault == "wedge-k3s" {
		h.recovery.supervise(rebootRequests)
		fmt.Println("liken: fault injection: not starting k3s, and staying up")
		rebootMachine(<-rebootRequests) // never returns
	}
	// Each k3s reports READY=1 on the notify socket (readiness.go). The
	// socket exists before the first k3s starts, so no message is lost.
	ready := make(chan int)
	if fd, err := openNotifySocket(k3sNotifySocket); err != nil {
		fmt.Fprintf(os.Stderr, "liken: %v, so no k3s restart can finish until a reboot\n", err)
	} else {
		plane.start("the notify socket", func(ctx context.Context) error {
			return readNotifications(ctx, fd, ready)
		})
	}
	// Only a leader prints the node report, because k3s writes the admin
	// kubeconfig only on a server. A follower's join shows on the
	// leader's console and in the follower's own k3s log. The report
	// starts when k3s is ready, so its first read finds an API server.
	firstReady := func() {
		if role == api.RoleLeader {
			plane.start("the node report", reportWhenReady)
		}
	}
	h.recovery.supervise(rebootRequests)
	superviseK3s(role, rebootRequests, restartRequests, ready, restarter,
		factsTree, firstReady, networkChanges) // returns only when a one-shot boot fails to power off
}
