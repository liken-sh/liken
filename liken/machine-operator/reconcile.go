package main

import (
	"fmt"
	"slices"
	"time"

	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/cluster"
	"github.com/liken-sh/liken/liken/machine"
	"github.com/liken-sh/liken/liken/profile"
)

// factsTree reads the facts that init publishes, through the
// operator's read-only /run/liken hostPath. A test points it at a
// temporary directory.
var factsTree = machine.FactsTree{Dir: machine.FactsDir}

// operatorRunDir is the directory the pass writes its reboot and
// restart intents to, for init to read. A test of a whole pass points
// it at a temporary directory.
var operatorRunDir = machine.OperatorRunDir
var stateDir = machine.MachineStateDir
var systemSlotDir = machine.SystemSlotDir
var runningClusterPath = cluster.BootClusterManifestPath

// sysctlRoot is the directory the pass writes kernel parameters to.
// A test of a whole pass points it at a temporary directory, so the
// test does not change the host's kernel parameters.
var sysctlRoot = machine.SysctlDir

// reconcile runs one pass. It reads the facts that init published,
// applies the spec's sysctls and the other live settings, reads back
// the values, and publishes the result as the Machine's status. It
// keeps the last observations of the Node when it cannot read the
// Node on this pass (observedgeneration.go).
//
// A failure in a step before the status write becomes a condition,
// because it describes the machine. reconcile returns only the error
// of the status write, because after that failure nobody outside this
// pod can see what the pass read. metrics.go counts those errors.
//
// out records each step that did not finish, each write the pass made,
// and the earliest time a step must run again (outcome.go). The loop
// reads it to decide when to retry the pass (retry.go).
func reconcile(r *reader, m *machine.Machine, clusterName string, f *fetcher, mm *machineMetrics, out *passOutcome) error {
	now := time.Now()
	if r.inventory == nil {
		r.inventory = &inventoryMemory{}
	}
	if r.hardware == nil {
		r.hardware = &hardwareMemory{}
	}
	quiet := r
	r = r.observedBy(out)
	c := r.client

	notes := machineEvents{r.recorder, machineReference(m)}

	// Unreadable facts cannot establish that a leader stopped voting.
	status := &machine.MachineStatus{Role: m.Status.Role}

	defer profile.Label("")
	mm.begin("facts")
	host, intentErr := hostBusy()
	facts, err := factsTree.ReadHost()
	if err == nil {
		*status = *facts
		if facts.Role != api.RoleFollower && facts.Role != api.RoleLeader {
			status.Role = m.Status.Role
		}
		if intentErr == nil {
			intentErr = host.checkLoad(facts.Boot)
		}
	}
	if intentErr != nil {
		out.failSoon("reading the host requests", intentErr)
		host = hostRequest{message: "Cannot check the current host request: " + intentErr.Error()}
	}
	busy := host.message
	out.failSoon("reading the facts", err)
	profile.Label("")
	// The pass keeps only the conditions that this release owns, so a
	// condition that a newer release wrote is dropped (ownedconditions.go).
	status.Conditions = api.SetCondition(ownedConditions(m.Status.Conditions), factsCondition(err), now)

	// A running operator proves that the machine joined its cluster
	// with the cluster document that it runs, so the pass makes that
	// document the proven one (cluster.go). It also promotes the system
	// release that the facts say this boot ran (release.go).
	//
	// The pass reads the running cluster document once, here, and the
	// promotion and the cluster document's convergence below both use
	// this read. Init publishes a new running document during a k3s
	// restart, and a pass that read it twice could promote nothing
	// under the first read and withdraw the staged copy under the
	// second.
	running := readRunningCluster(runningClusterPath)
	var clusterErr, releaseErr error
	if busy == "" {
		clusterErr = settleClusterLifecycle(stateDir, facts, running, notes, out)
		releaseErr = settleSystemReleaseLifecycle(stateDir, facts, out)
	}

	// The pass promotes the record of the image tarballs that this boot
	// imported only when every container on this node that runs a
	// liken.sh/ image is Ready (imports.go).
	status.Conditions = api.SetCondition(status.Conditions,
		settleImportsLifecycle(r, stateDir, m.Metadata.Name, facts, out), now)

	// Every pass applies both the default sysctls and the spec's, so a
	// parameter that something else changed returns to its value within
	// one pass, with no reboot. status.sysctls reports both sets.
	//
	// A parameter of machine.ModuleSysctls whose file does not exist
	// yet is not a failure. It goes in the missing list, and the sysctl
	// check (backstop.go) starts a pass when the module loads and the
	// file appears.
	mm.begin("settings")
	defaults, absent := machine.DefaultSysctls(sysctlRoot, m.Spec.Sysctls)
	sysctls, missing, defaultsErr, specErr := applySysctls(sysctlRoot, defaults, m.Spec.Sysctls, out, r.sysctls)
	missing = append(missing, absent...)
	status.Sysctls = sysctls
	if out != nil {
		out.sysctls, out.sysctlsMissing = sysctls, missing
	}
	status.Conditions = api.SetCondition(status.Conditions, sysctlsCondition(defaultsErr, specErr), now)

	// Only this pass's disk list can authorize writes or staging.
	// The previous list, if needed, belongs in status alone.
	mm.begin("disks")
	inventory := inventoryErrors{serial: err}
	disks := inventory.applyDisks(m.Spec.Disks, facts, &status.Hardware, out, r.requestSizes)
	status.Conditions = api.SetCondition(status.Conditions, diskSettingsCondition(disks), now)
	profile.Label("")

	// podStale is true when this pod's template is older than the
	// release it runs. A follower that reboots into a new release
	// before a leader does runs the new binary in the old pod spec
	// until a leader's boot rewrites the manifests (staleness.go).
	// hostEntriesCondition then reports a missing mount as that delay
	// and not as a fault.
	podStale := ownPodIsStale(r, m.Metadata.Name, status.Version.Liken)

	// The hostname for the host entries is the Machine's name, not read
	// from the host. init sets the kernel's hostname from the same name
	// (unix.Sethostname in init/main.go), and an object's name cannot
	// change, so the two agree. Reading the host's hostname would work
	// only while the pod shares the host's UTS namespace.
	hostEntries, hostsErr := applyHostEntries(hostsPath, m.Metadata.Name, m.Spec.Network.HostEntries, out)
	status.HostEntries = hostEntries
	status.Conditions = api.SetCondition(status.Conditions,
		hostEntriesCondition(m.Spec.Network.HostEntries, hostsErr, podStale), now)

	// A failed live addition never entered the boot record. Init
	// keeps the outcome until another load, but once the person
	// withdraws the edit it no longer describes a requested driver.
	status.Modules = slices.DeleteFunc(slices.Clone(status.Modules), func(s machine.ModuleStatus) bool {
		return (s.State == machine.ModuleMissing || s.State == machine.ModuleFailed) &&
			!slices.Contains(m.Spec.Modules, s.Name) && !slices.Contains(status.Boot.Modules, s.Name)
	})
	status.Conditions = api.SetCondition(status.Conditions,
		modulesCondition(status.Modules), now)

	// Module parameters have their own condition, so a failed parameter
	// does not make ModulesLoaded False.
	status.Conditions = api.SetCondition(status.Conditions,
		moduleParametersCondition(m.Spec.ModuleParameters, status.Modules), now)

	// The serio condition reads the attachments that init has now, not
	// at boot, because init rewrites status.serio when an adapter is
	// plugged in or unplugged. An entry declared since the last pass
	// has no status yet, and SpecConverged reports it as pending until
	// init attaches it in a live module load (converge.go).
	status.Conditions = api.SetCondition(status.Conditions,
		serioCondition(status.Serio), now)

	// The features condition also reads what the boot reported.
	// ClusterConverged shows that this boot used the cluster document
	// that enables a feature, and this condition shows whether the
	// booted image can run it. During a rollout the machines run
	// different releases, so this condition can differ between them.
	status.Conditions = api.SetCondition(status.Conditions,
		featuresCondition(status.Features), now)

	// The machine joins wireless networks only at boot, so the wireless
	// condition also reads the boot's report, and SpecConverged reports
	// an entry declared since the boot as pending until a reboot. A
	// machine whose wireless join failed but that still runs this
	// operator reached the cluster over another interface.
	status.Conditions = api.SetCondition(status.Conditions,
		wirelessCondition(status.Network.Interfaces), now)

	status.Conditions = api.SetCondition(status.Conditions,
		clockCondition(status.Time), now)

	// init writes the facts of a k3s restart only after the new k3s
	// sends READY=1. Until then the documents that the restart applies
	// show drift, and this condition says that the restart waits for
	// k3s and not for a turn (k3srestartcondition.go).
	status.Conditions = api.SetCondition(status.Conditions,
		readK3sRestartCondition(factsTree), now)

	// The storage condition compares the spec's storage roles with the
	// disks that init assigned to them at boot, as the facts report
	// them. A live disk listing cannot establish a role assignment.
	status.Conditions = api.SetCondition(status.Conditions,
		storageCondition(m.Spec.Storage, status.Storage), now)

	// t says whether this machine may reboot. A machine with no
	// cluster reboots whenever it needs to. A cluster member reboots
	// only when it has a reboot turn: an entry in the Cluster's
	// status.rebootTurns and cluster-operator's RebootApproved
	// condition on the Machine (turn.go). This operator keeps that
	// condition in its status writes and never sets or clears it.
	t := turnStandalone
	if clusterName != "" {
		t = turnAwaiting
		if holdsTurn(r, clusterName, m) {
			t = turnGranted
		}
	}
	// claim writes the status once before the pass's first drain,
	// reboot intent, or restart intent on a granted turn. When the
	// Machine changed after holdsTurn read it, the API server refuses
	// the write, and the pass writes no intent (turn.go).
	claim := &turnClaim{r: r, m: m, out: out}

	// The pass reads the machine's Node once, for the NodeHealthy
	// condition, the demotion cleanup, and the cordon that the drain
	// uses. The read can fail on a healthy machine. During a demotion
	// the Node is deleted and not yet registered again, and while the
	// API server is down the read fails (watches.go). A pass whose read
	// fails skips the steps that need the Node, and a later pass runs
	// them.
	node, networkWait, nodeErr := r.nodeForBoot(m.Metadata.Name, &status.Boot, out)
	status.Conditions = api.SetCondition(status.Conditions, nodeObserved(m.Metadata.Name, nodeErr), now)
	if m.Status.Role == api.RoleLeader && status.Role == api.RoleFollower && (nodeErr != nil || busy != "") {
		status.Conditions = api.SetCondition(status.Conditions, convergenceUnknown("NodeCurrent", "CheckingDemotion", "Waiting to check the Node after the leader booted as a follower"), now)
	}
	node = drainForTurn(node, status.Boot.Time, m.Status.Conditions, now)

	// The pass publishes the devices it finds in sysfs as this node's
	// ResourceSlice (dra.go). The Node owns the slice, so the publish
	// needs the Node's UID and runs only when the Node read succeeds.
	// During a demotion there is no Node, and the old slice is
	// garbage-collected with the old Node.
	//
	// The DRA plugin reads the same serio list and disk protection, so
	// the slice and the claims that the plugin prepares leave out the
	// same serial lines and disks. The protected disks are those that
	// back a storage role, or every disk when the facts could not be
	// read (protection.go).
	serio := serioInEffect(m.Spec.Serio, facts)
	setDeclaredSerio(serio)
	setPlatformProtection(protectionOf(facts))
	// A device that enumerates again gets new device nodes, so the pass
	// also rewrites the CDI files of claims that the kubelet already
	// prepared (cdi.go). The files are on this machine, so this needs no
	// Node. It runs before the slice is published, because it marks the
	// claims whose device was unplugged, and the publish taints those
	// devices (unplugged.go).
	mm.begin("devices")
	devices := refreshDeviceInventory(draSysfsRoot, out, notes)
	offered := devices.offered(facts, serio)
	if nodeErr == nil {
		_ = devices.publishDeviceInventory(r, node, offered, mm)
	}
	// Every pass records which hardware is missing, also while the Node
	// cannot be read, so the delay before a label becomes absent counts
	// from the pass that first missed the device (hardwarelabels.go).
	// The time is read after the observation, because the reads can take
	// many seconds while the API server is slow. With the time that the
	// pass began, a slice that was withdrawn just before its read would
	// count as missing for those seconds already.
	observed := observeHardware(r, m.Metadata.Name, devices, offered, facts)
	hardware := r.hardware.decide(observed, time.Now())
	inventory.buses, inventory.delivery = devices.busErr, devices.deliveryErr
	inventory.reportDevices(devices.buses, r.inventory, &status.Hardware, m.Status.Hardware, status.Boot.Serio, now)
	status.Conditions = api.SetCondition(status.Conditions, inventory.condition(out), now)
	profile.Label("")

	// A standalone machine can accept an explicit request but never
	// depends on a Disruption API to apply its own edits.
	mm.begin("converge")
	requests, requestsErr := quiet.requests(m.Metadata.Name)
	if clusterName == "" {
		requestsErr = nil
	} else if requestsErr != nil {
		fmt.Printf("reading the Disruptions of Machine %s: %v\n", m.Metadata.Name, requestsErr)
		out.fail("reading the Disruptions", requestsErr)
	}
	bootID := machine.BootID(status.Boot)
	disr := &disruptions{events: notes, out: out, claim: claim,
		holding:  holdingRequests(requests, m.Spec.RebootPolicyOrDefault(), bootID),
		handover: handoverRequest(requests, m.Spec.RebootPolicyOrDefault(), bootID)}
	if busy != "" {
		status.Pending = slices.Clone(m.Status.Pending)
		p := proposals{bootID: bootID, load: host.load, recovery: &host}
		p.decideRecovery(m, facts, status, t, requests, requestsErr)
		if p.person.requestReboot {
			p.recoveryInputs(r, clusterName, m, facts, networkWait)
		}
		p.apply(r, m, facts, node, nodeErr, t, requestsErr, disr, now)
		status.Conditions = api.SetCondition(status.Conditions, p.person.condition, now)
	} else {
		p := proposals{bootID: bootID}
		p.machine(m, facts, networkWait, t, out)
		if clusterName != "" {
			p.cluster(r, clusterName, m, facts, running, clusterErr, releaseErr, f, t, out)
		}
		p.decide(m, facts, node, t, requests, requestsErr)
		p.apply(r, m, facts, node, nodeErr, t, requestsErr, disr, now)
		p.report(status, now)
		if clusterName != "" && nodeErr == nil && requestsErr == nil && facts != nil && p.live != nil && !slices.ContainsFunc(p.docs, func(d document) bool { return d.err != nil }) {
			syncOwnRequest(r, m, requests, p.own)
		}
	}
	if clusterName != "" {
		var proven api.Condition
		status.NextBoot, proven = nextBootOfCluster(machine.ClusterManifests(stateDir), cluster.ClusterManifestPath, facts, running)
		status.Conditions = api.SetCondition(status.Conditions, proven, now)
	}

	if nodeErr == nil {
		// NodeHealthy copies the Node's Ready condition to the
		// Machine. This operator runs on the host network and calls
		// the API server directly, so it can keep running after the
		// kubelet has died. The kubelet reports Ready, and the node
		// controller sets it to Unknown when the kubelet stops
		// renewing its node lease, so Ready shows that the kubelet
		// still runs.
		status.Conditions = api.SetCondition(status.Conditions, nodeHealthyCondition(node), now)

		// The taints patch sends the resourceVersion that this pass
		// read, so it goes first, while that version is still current
		// (taints.go). The labels patch sends no resourceVersion, so
		// the version change that the taints patch causes cannot make
		// it conflict.
		status.Conditions = api.SetCondition(status.Conditions,
			carryOutNodeTaints(c, m.Metadata.Name, decideNodeTaints(m.Spec.NodeTaints, node)), now)

		// The pass sets the spec's labels on the Node again on every
		// pass and removes the labels that the spec dropped, which the
		// kubelet does not do (labels.go). The same patch sets the
		// labels of the machine's hardware (hardwarelabels.go).
		status.Conditions = api.SetCondition(status.Conditions,
			carryOutNodeLabels(c, m.Metadata.Name, decideNodeLabels(m.Spec.NodeLabels, hardware, node), notes), now)
		hardware.wakeWhenDue(node, out)

		if busy == "" && requestsErr == nil && !disr.rebooting && !disr.draining && len(disr.holding) == 0 {
			finishDrain(c, node, status.Boot.Time, notes, out)
		}
	}

	if requestsErr == nil && facts != nil {
		settlePeopleRequests(quiet, m, requests, bootID, now)
		settleHolds(quiet, requests, disr.holding, disr.drained, now)
	}

	// Ready is True when every other condition is True, and False
	// otherwise. It skips RebootApproved and the conditions that
	// reportsOnly lists. Its reason matches the phase (phase.go).
	mm.begin("status")
	status.Conditions = api.SetCondition(status.Conditions, readyCondition(status.Conditions), now)

	// Each condition that this pass set records the generation of the
	// spec it evaluated, so a reader can tell a result for the current
	// spec from a result for an older one. A condition that this pass
	// kept from an earlier pass, and cluster-operator's RebootApproved,
	// keep their own (observedgeneration.go).
	status.ObservedGeneration = m.Metadata.Generation
	if busy != "" {
		status.ObservedGeneration = m.Status.ObservedGeneration
	}
	stampObservedGeneration(status.Conditions, m.Metadata.Generation, nodeErr == nil, busy != "")

	status.Phase = decidePhase(status.Conditions)

	// The metrics read the status that this pass publishes, so they
	// match `kubectl get machine -o yaml` (metrics.go).
	mm.observeStatus(status)

	err = publishFullStatus(r, m, status, inventory)
	if err != nil {
		fmt.Printf("publishing the status of Machine %s: %v\n", m.Metadata.Name, err)
		return err
	}
	r.inventory.last = status.Hardware
	return nil
}
