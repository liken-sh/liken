package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"golang.org/x/sys/unix"

	"github.com/liken-sh/liken/liken/cluster"
	"github.com/liken-sh/liken/liken/hardware"
	"github.com/liken-sh/liken/liken/machine"
)

func prepareHost(settled settledBoot) *preparedHost {
	choice, storage, boot := settled.choice, settled.storage, settled.boot
	m := choice.m

	// A kernel crash in an earlier boot leaves a record in pstore.
	// settleCrashRecords copies it to machineState and returns the
	// summary for status.lastCrash (crash.go). It runs after
	// settleStorage because it copies only when machineState is on a
	// partition. An install boot never reaches this line, so the crash
	// records stay for the installed system to read.
	mountPstore()
	lastCrash := settleCrashRecords(machine.MachineStateDir,
		storage.MachineState.Backing == machine.BackingPartition)

	// When failBoot powered off an earlier boot, it saved its reason on
	// machineState, because nothing recorded the console. reportFailStop
	// reads it back for status.lastFailStop (failstop.go).
	lastFailStop := reportFailStop(machine.MachineStateDir)

	// settleSystemRelease finds where this boot is in a release upgrade
	// (proving.go). On the trial boot of a staged release, it returns
	// the staged record, so the proving watch below can promote it. On
	// the fallback boot after a failed release, and on an ordinary boot,
	// it makes the firmware's boot entries agree with the stored state.
	// The actuator edits this machine's firmware boot entries
	// (actuator.go).
	//
	// observeBootOrder runs first because it reads the BootOrder that
	// the firmware kept through the reset, and settleSystemRelease can
	// write BootOrder (handover.go).
	actuator := chooseBootActuator()
	bootOrderKept = observeBootOrder(actuator, machine.MachineStateDir)
	trial := settleSystemRelease(actuator, machine.MachineStateDir, boot.Slot,
		storage.MachineState.Backing == machine.BackingPartition, &boot)

	recovery := startTrialRecovery(plane, actuator, trial, machine.MachineStateDir, factsTree, resetTrial)
	store := machine.MachineManifests(machine.MachineStateDir)
	if choice.networkTrial {
		recovery.networkTrial(choice.hash)
		plane.start("the network trial", networkDeadline(store, choice.hash, recovery))
	}

	// The cluster document lists the leaders, and this machine derives
	// its role from it. Like the Machine manifest, it has a staged, a
	// proven, and a seed copy (cluster.go). A machine that cannot read it
	// cannot tell its role, so the boot stops.
	clusterDoc, clusterRaw, err := chooseCluster(machine.MachineStateDir, cluster.ClusterManifestPath,
		storage.MachineState.Backing == machine.BackingPartition, &boot)
	if err != nil {
		recovery.fail(fmt.Errorf("%w: %v", errIdentity, err))
	}

	flux, err := prepareFluxRetirement(machine.MachineStateDir, storage, clusterDoc, boot.ClusterManifestSource, cluster.ClusterManifestPath)
	if err != nil {
		recovery.fail(fmt.Errorf("checking the Flux sync transfer: %w", err))
	}

	// The registry credentials also have a staged and a proven copy
	// (registries.go). The operator stages them from the
	// registry-credentials Secret. A failure here does not stop the
	// boot, because a machine without credentials pulls images
	// anonymously.
	creds := chooseRegistryCredentials(machine.MachineStateDir,
		storage.MachineState.Backing == machine.BackingPartition, &boot)

	moduleStatuses, featureStatuses := applyHostPolicy(m, clusterDoc, storage, &boot, flux.id != "")
	worldReport()

	conns, radios, err := bringUpNetwork(m.Spec.Network, clusterDoc)
	if err != nil {
		fmt.Fprintf(os.Stderr, "liken: bringing up the network: %v\n", err)
	}
	// With no previous manifest, a first boot has no fallback. Keep
	// the seed after local setup, including a standalone offline boot.
	if choice.source == machine.ManifestSourceSeed && (err == nil || clusterDoc == nil) {
		settleManifests(store, choice, storage, &boot)
	}
	for _, conn := range conns {
		conn.report()
	}

	if _, err := os.Stat(k3sBinary); err != nil {
		if boot.Slot != "" || trial != nil || !os.IsNotExist(err) {
			recovery.fail(fmt.Errorf("checking %s: %w", k3sBinary, err))
		}
		fmt.Println("liken: boot complete, powering off")
		powerOff()
		return nil
	}
	// When the container images that an earlier boot imported were
	// never proven, settleImageImports discards the container store
	// before k3s opens it (imports.go). It stages this boot's image
	// tarballs as a trial for the operator to prove.
	settleImageImports(machine.MachineStateDir,
		storage.MachineState.Backing == machine.BackingPartition,
		storage.ClusterState.Backing == machine.BackingPartition, &boot)
	// A failure here is an identity failure too, because a follower
	// with no address for its cluster must not start as if it had one
	// (k3s.go).
	role, err := writeK3sBootConfig(clusterDoc, m, conns)
	if err != nil {
		recovery.fail(fmt.Errorf("%w: %v", errIdentity, err))
	}
	// k3s reads registries.yaml when it starts. Writing the file also
	// promotes staged credentials, so no other step applies them
	// (registries.go).
	registries := writeRegistriesConfig(clusterDoc, creds,
		machine.RegistryCredentialsStore(machine.MachineStateDir), &boot)
	// k3s creates a node password when the machine first joins. Without
	// it after a reboot, the machine cannot rejoin its own cluster, so a
	// password that cannot be kept on machineState is a boot fault
	// (k3s.go).
	if err := persistNodePassword(storage); err != nil {
		recovery.fail(err)
	}
	// After a proven demotion from leader, purgeLeaderLeftovers deletes
	// the old etcd datastore before k3s starts, because etcd refuses a
	// removed member that rejoins over its old data (k3s.go).
	purgeLeaderLeftovers(role, boot.ClusterManifestSource, k3sServerDB)
	hostname, _ := os.Hostname()
	configureNameResolution(hostname, m.Spec.Network.HostEntries)

	// Seed the network facts before the watch takes ownership. A radio
	// that joins during clock setup can then get an address and update DNS.
	factsTree.WriteNetwork(networkFacts(clusterDoc, conns))
	networkChanges := make(chan []*connection, 1)
	networkReady := make(chan struct{}, 1)
	if radios != nil || declaresRadio(conns) || hasLease(conns) {
		plane.start("the network watch", watchRadios(conns, radios, m.Spec.Network.Interfaces,
			factsTree, clusterDoc, networkChanges, networkReady))
	}

	// Set the clock before k3s starts, when a step cannot disturb a
	// workload and a slow clock could make certificates appear invalid.
	clk := newClock(timeSources(clusterDoc, role, machine.MachineManifestDir))
	firstSync := bootClock(clk, role, networkReady)
	prepareForK3s()
	// bindPodLogs mounts podEphemeral at /var/log/pods, where kubelet
	// writes pod logs. It runs after prepareForK3s, which creates
	// /var/log and sets the mount propagation that the bind mount
	// inherits, and before kubelet opens its first log file (podlogs.go).
	bindPodLogs(storage)
	// The kubelet dials every socket that it finds in plugins_registry
	// when it starts, so the ones from an earlier boot are deleted
	// before k3s starts (pluginsockets.go).
	sweepPluginSockets()
	// rotateBootLogs moves the previous boot's k3s and containerd logs
	// aside. It runs in the boot sequence and not in the machine plane,
	// because the rename is safe only before k3s opens the files
	// (logrotate.go).
	rotateBootLogs()
	// The hardware walk runs here because every declared module has
	// loaded and bound its devices. So a device without a driver at
	// this point lacks one, and is not waiting for a load to run.
	unclaimed := discoverUnclaimed(loadHardwareCatalog(hardware.CatalogPath))
	blockDevices := discoverBlockDevices()
	initialTime := timeStatus(firstSync, clk.sources)
	// Publish the remaining facts after the clock step, so the boot time
	// and the boot ID derived from it reflect the corrected clock.
	boot.Time = publishBootFacts(factsTree, bootFacts{
		clusterDoc:   clusterDoc,
		role:         role,
		storage:      storage,
		boot:         boot,
		modules:      moduleStatuses,
		features:     featureStatuses,
		registries:   registries,
		time:         initialTime,
		blockDevices: blockDevices,
		unclaimed:    unclaimed,
		lastCrash:    lastCrash,
		lastFailStop: lastFailStop,
	})
	publishBootManifest(choice)
	if err := publishBootClusterManifest(clusterRaw); err != nil {
		fmt.Fprintf(os.Stderr, "liken: writing the boot cluster manifest: %v\n", err)
	}
	loader := &moduleLoader{
		tree:     factsTree,
		boot:     boot,
		serio:    serioAttachments,
		statuses: moduleStatuses,
	}
	restarter := newRestartState(machine.MachineStateDir, m, conns, factsTree,
		clusterDoc, clusterRaw, creds, boot.CredentialsSource, boot.CredentialsHash)
	flux.bootID = machine.BootID(boot)
	restarter.flux = flux
	return &preparedHost{
		role: role, loader: loader, restarter: restarter, recovery: recovery,
		networkChanges: networkChanges, clk: clk, initialTime: initialTime,
	}
}

func applyHostPolicy(m *machine.Machine, clusterDoc *cluster.Cluster, storage machine.StorageStatus, boot *machine.BootStatus, fluxRetired bool) ([]machine.ModuleStatus, []machine.FeatureStatus) {
	// This is the second module pass, for the modules that spec.modules
	// declares. The boot record keeps the requested modules, in the
	// manifest's order, and the operator compares them with the spec to
	// tell whether the running kernel matches it
	// (machine-operator/converge.go). The order is the load order, and
	// it decides which driver binds a device, so the record must not be
	// sorted.
	boot.Modules = slices.Clone(m.Spec.Modules)
	boot.ModuleParameters = m.Spec.ModuleParameters
	moduleStatuses := loadSpecModules(moduleBase(), m.Spec)
	// A serio attachment needs its driver loaded, so the attachments are
	// declared after the modules. The serio watch attaches them later
	// (serio.go).
	boot.Serio = slices.Clone(m.Spec.Serio)
	serioAttachments.declare(m.Spec.Serio)

	// actuateFeatures applies the cluster's optional features on this
	// machine and returns a status for each (features.go). A feature
	// bundled in k3s takes effect through the k3s configuration that
	// prepareHost writes. A vendored feature loads its modules, writes
	// its boot files, and creates its workloads here. The boot record has
	// no entry for features, because a change to the features shows
	// in the hash of the whole cluster document.
	featureStatuses := actuateFeatures(clusterDoc, m.Metadata.Name, fluxRetired)

	if name := m.Metadata.Name; name != "" {
		if err := unix.Sethostname([]byte(name)); err != nil {
			fmt.Fprintf(os.Stderr, "liken: setting the hostname to %q: %v\n", name, err)
		} else {
			fmt.Printf("liken: hostname is %s\n", name)
		}
	}

	// The default sysctls apply first and the Machine spec's sysctls
	// second, so a spec value overrides a default. Both apply before k3s
	// starts, so k3s reads the final values, and before the network
	// comes up, so the default queueing discipline applies to the
	// machine's interfaces. The operator applies both sets again when
	// the cluster is up, so an edit takes effect without a reboot.
	// loadSpecModules already applied kernel.panic_on_oops, and these
	// writes end with the same value.
	//
	// The defaults include the sysctls of module parameters
	// (machine.ModuleSysctls). Their files exist only after the module
	// loads, and the declared modules loaded above.
	defaults, _ := machine.DefaultSysctls(sysctlDir, m.Spec.Sysctls)
	applySysctls(defaults)
	applySysctls(m.Spec.Sysctls)

	// The request sizes of the disks apply before k3s starts, so etcd
	// never writes to a clusterState disk with the kernel's larger
	// request size (disksettings.go). The operator applies them again
	// when the cluster is up, so an edit takes effect without a reboot.
	applyRequestSizes(m.Spec.Disks, storage)

	// Resource limits apply in the same order. A process inherits its
	// limits when it forks, so init sets them on itself before it starts
	// k3s, and k3s and every process it starts inherit them. The
	// operator cannot apply a limit live, so an edit to spec.rlimits
	// takes effect at the next reboot.
	applyRlimits(machine.OSRlimits)
	applyRlimits(m.Spec.Rlimits)
	// The boot record keeps the requested limits. status.rlimits reports
	// the limits that the kernel applied, which publishBootFacts reads.
	boot.Rlimits = m.Spec.Rlimits

	return moduleStatuses, featureStatuses
}

// Readers can open these files during a restart or lease renewal.
// Rename a complete file over the old one so a failed write never
// leaves an empty or partially written configuration.
func writeBootFile(path string, raw []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".liken-*")
	if err != nil {
		return fmt.Errorf("creating a temporary file beside %s: %w", path, err)
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return fmt.Errorf("writing the new content of %s: %w", path, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("closing the new content of %s: %w", path, err)
	}
	if err := os.Chmod(tmp.Name(), mode); err != nil {
		return fmt.Errorf("setting the mode of the new content of %s: %w", path, err)
	}
	return os.Rename(tmp.Name(), path)
}
