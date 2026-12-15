package main

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/cluster"
	"github.com/liken-sh/liken/liken/disruption"
	"github.com/liken-sh/liken/liken/kubernetes"
	"github.com/liken-sh/liken/liken/machine"
)

// The order in docs is the order of status.pending. It has no bearing
// on which request reaches init.
type proposals struct {
	flux     *machine.FluxSyncTransferStatus
	recovery *hostRequest
	load     *machine.ModuleLoad
	docs     []document
	person   convergence
	demotion demotion
	live     *cluster.Cluster
	secret   *kubernetes.Secret
	own      *disruption.Spec
	bootID   string
}

func (p *proposals) machine(m *machine.Machine, facts *machine.MachineStatus, networkWait *api.Condition, t turn, out *passOutcome) {
	d := readDocument(machineFiles.store, "spec", "SpecConverged", nil)
	defer func() { p.docs = append(p.docs, d) }()
	if d.err != nil {
		return
	}
	if networkWait != nil {
		d.condition = *networkWait
		return
	}
	if facts == nil {
		d.condition = factsIncomplete("SpecConverged").condition
		return
	}
	load, err := factsTree.ReadModuleLoad()
	if err != nil {
		d.err = err
		return
	}
	p.load = load
	if load != nil && load.Pending(facts.Boot, load.RequestedHash) {
		d.convergence = convergence{condition: notConverged("SpecConverged", "HostBusy",
			fmt.Sprintf("Init is recording the result of loading spec %.12s (%s)", load.RequestedHash, load.Outcome))}
		return
	}
	d.decideMachine(m, facts, load, t)
	if d.err != nil {
		return
	}
	if load.Matches(facts.Boot, d.hash) && load.Outcome == machine.ModuleLoadIncomplete && d.requestLoad {
		d.condition = notConverged("SpecConverged", "LoadRetrying", fmt.Sprintf("The host could not apply every addition in spec %.12s. It will retry the missing changes", d.hash))
		out.failSoon("loading the staged spec", errors.New("init could not apply every addition"))
	}
	// Init can publish the new module list and finish proof between
	// two reads of the facts tree. Never withdraw a stage based on
	// modules from one load and a manifest hash from another.
	if d.withdraw || d.stage || d.requestReboot || d.requestLoad {
		d.err = p.checkRunningBoot(facts.Boot)
	}
}

func (p *proposals) checkRunningBoot(boot machine.BootStatus) error {
	current, err := factsTree.ReadHost()
	if err != nil {
		return err
	}
	if machine.BootID(current.Boot) != machine.BootID(boot) || current.Boot.ManifestHash != boot.ManifestHash ||
		current.Boot.ClusterManifestHash != boot.ClusterManifestHash || current.Boot.CredentialsHash != boot.CredentialsHash {
		return errors.New("the running boot or its applied documents changed")
	}
	// A partial load can change any of these files without advancing
	// boot/manifest. A comparison made between writes could mistake
	// an undelivered parameter for a change requiring a reboot.
	load, err := factsTree.ReadModuleLoad()
	if err != nil {
		return err
	}
	if !slices.Equal(current.Boot.Modules, boot.Modules) ||
		!maps.Equal(current.Boot.ModuleParameters, boot.ModuleParameters) ||
		!slices.Equal(current.Boot.Serio, boot.Serio) ||
		(load == nil) != (p.load == nil) || (load != nil && *load != *p.load) {
		return errors.New("the result of a live load changed")
	}
	return nil
}

func (p *proposals) cluster(r *reader, name string, m *machine.Machine, facts *machine.MachineStatus,
	running runningCluster, clusterErr, releaseErr error, f *fetcher, t turn, out *passOutcome) {
	c := readDocument(machine.ClusterManifests(stateDir), "cluster document", "ClusterConverged", clusterErr)
	c.convergence, p.live, p.flux = convergeClusterDocument(r, &c, name, m, facts, running, f, t)
	p.docs = append(p.docs, c)
	if p.live != nil {
		store := machine.SystemReleases(stateDir)
		// Starting a download can withdraw the superseded record before
		// reusing the slot. Snapshot the remaining stage afterwards.
		var v convergence
		if releaseErr == nil {
			if waitForFluxWithdrawal(c, p.live, facts, running) {
				// prepare withdraws the transfer after this comparison.
				// Wait for a fresh read before touching the fallback.
				v.condition = notConverged("VersionConverged", "FluxSyncTransferPending", "Waiting for the staged Flux transfer to clear before replacing the fallback")
				if c.withdraw {
					out.wakeBy(time.Now().Add(fetchFirstRetry))
				}
			} else {
				v = convergeSystemRelease(store, p.live, m, facts, f, t, out)
			}
		}
		d := readDocument(store, "system release", "VersionConverged", releaseErr)
		if d.err == nil {
			d.convergence = v
		}
		p.docs = append(p.docs, d)
	}
	credentials := readDocument(machine.RegistryCredentialsStore(stateDir), "registry credentials", "CredentialsConverged", nil)
	credentials.convergence = p.convergeRegistryCredentials(r, &credentials, m, facts, running, t)
	p.docs = append(p.docs, credentials)
}

func (p *proposals) decide(m *machine.Machine, facts *machine.MachineStatus, node *nodeObject, t turn, requests []disruption.Disruption, listErr error) {
	p.person = decideRebootRequest(m, facts, t, requests)
	if listErr != nil {
		p.person = convergence{condition: convergenceUnknown(rebootRequestCondition, "RequestsUnavailable",
			fmt.Sprintf("Cannot check Disruptions for holds or approvals: %v", listErr))}
	}
	if node == nil || facts == nil {
		return
	}
	p.demotion = decideDemotion(facts.Role, node.Metadata.Labels, m.Spec.RebootPolicyOrDefault(), t)
	var pending []machine.PendingDisruption
	for _, d := range p.docs {
		if d.pending != nil {
			pending = append(pending, *d.pending)
		}
	}
	p.own = ownRequest(m.Metadata.Name, pending, p.demotion.condition, p.docs...)
	if m.Spec.RebootPolicyOrDefault() == machine.RebootAuto || !approvedRequest(p.own, requests) {
		return
	}
	p.demotion = decideDemotion(facts.Role, node.Metadata.Labels, machine.RebootAuto, t)
	for i := range p.docs {
		d := &p.docs[i]
		if d.pending == nil {
			continue
		}
		if t == turnAwaiting {
			d.condition = notConverged(d.condition.Type, "AwaitingTurn", d.awaiting)
			continue
		}
		d.requestReboot = d.pending.Kind == machine.DisruptionReboot
		d.requestRestart = !d.requestReboot
		reason := "RestartRequested"
		if d.requestReboot {
			reason = "RebootRequested"
		}
		d.condition = notConverged(d.condition.Type, reason, d.requested)
	}
}

func (p *proposals) report(status *machine.MachineStatus, now time.Time) {
	status.FluxSyncTransfer = p.flux
	add := func(c convergence) {
		if c.condition.Type != "" {
			status.Conditions = api.SetCondition(status.Conditions, c.condition, now)
		}
		if c.pending != nil {
			status.Pending = append(status.Pending, *c.pending)
		}
	}
	for _, d := range p.docs {
		add(d.convergence)
	}
	add(p.person)
	add(convergence{condition: p.demotion.condition})
}
