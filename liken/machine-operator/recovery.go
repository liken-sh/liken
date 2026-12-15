package main

import (
	"errors"
	"fmt"
	"reflect"
	"slices"

	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/cluster"
	"github.com/liken-sh/liken/liken/disruption"
	"github.com/liken-sh/liken/liken/machine"
)

// A personal reboot names a boot, so it can recover a stuck host
// without replacing the files init is using. Keep it visible for
// approval even while the remaining proposals are frozen.
func (p *proposals) decideRecovery(m *machine.Machine, facts, status *machine.MachineStatus, t turn, requests []disruption.Disruption, listErr error) {
	p.person.condition = notConverged(rebootRequestCondition, "HostBusy", p.recovery.message)
	if p.recovery.queued != nil && p.load != nil && p.load.Outcome == machine.ModuleLoadIncomplete {
		p.person.condition = notConverged(rebootRequestCondition, "LoadRetrying", p.recovery.message)
	}
	if !p.recovery.recoverable || facts == nil {
		return
	}
	if listErr != nil {
		p.person.condition = convergenceUnknown(rebootRequestCondition, "RequestsUnavailable", "Cannot check the recovery request: "+listErr.Error())
		return
	}
	status.Pending = slices.DeleteFunc(status.Pending, func(entry machine.PendingDisruption) bool { return entry.Condition == rebootRequestCondition })
	request := decideRebootRequest(m, facts, t, requests)
	if request.pending == nil {
		return
	}
	p.person = request
	// approve-reboot picks the first pending reboot. An approval
	// for an earlier edit cannot recover a stuck host.
	status.Pending = slices.Insert(status.Pending, 0, *request.pending)
	// A live load uses no turn. If LoadRequested still made the
	// machine Updating here, the cluster would wait for the load
	// to finish before granting the reboot that can recover it.
	if t == turnAwaiting && p.recovery.restart == nil && p.load != nil && p.load.Pending(facts.Boot, p.load.RequestedHash) {
		if spec := api.FindCondition(status.Conditions, "SpecConverged"); spec != nil && (spec.Reason == "LoadRequested" || spec.Reason == "HostBusy") {
			spec.Reason = "ChangeStaged"
			spec.Message = fmt.Sprintf("The module load for spec %.12s has not finished", p.load.RequestedHash)
		}
	}
}

func (p *proposals) recoveryInputs(r *reader, clusterName string, m *machine.Machine, facts *machine.MachineStatus, networkWait *api.Condition) {
	spec := readDocument(machineFiles.store, "spec", "SpecConverged", nil)
	if networkWait != nil {
		spec.err = errors.New(networkWait.Message)
	}
	if spec.err == nil && spec.before != "" {
		_, desired, err := renderManifest(m.Metadata.Name, m.Spec)
		spec.err = err
		if p.load.Pending(facts.Boot, spec.before) {
			if p.load.ObservedHash != "" && p.load.ObservedHash != spec.before {
				spec.err = errors.New("init observed a different staged spec during the load")
			}
			desired = p.load.RequestedHash
		}
		spec.checkReserved(m, desired)
		if spec.err == nil {
			spec.err = validateRecoverySpec(spec.manifest, m, facts)
		}
	}
	p.docs = append(p.docs, spec)
	if clusterName == "" {
		return
	}

	var err error
	p.live, err = r.cluster(clusterName)
	c := readDocument(machine.ClusterManifests(stateDir), "cluster document", "ClusterConverged", err)
	if c.err == nil && c.before != "" {
		_, desired, err := renderCluster(p.live.Metadata.Name, p.live.Spec)
		c.err = err
		c.checkReserved(m, desired)
		if c.err == nil {
			staged, err := cluster.ParseCluster(c.manifest)
			if err != nil {
				c.err = fmt.Errorf("invalid staged Cluster: %w", err)
			} else if staged.Metadata.Name != clusterName {
				c.err = errors.New("the staged document belongs to another Cluster")
			} else if staged.Spec.FluxSyncTransfer != nil && (!reflect.DeepEqual(staged.Spec.FluxSyncTransfer, p.live.Spec.FluxSyncTransfer) ||
				fluxApprovalWait(p.live, m) != "") {
				c.err = errors.New("the staged Flux sync transfer lacks approval")
			}
		}
	}
	p.docs = append(p.docs, c)

	p.secret, err = r.registryCredentials()
	credentials := readDocument(machine.RegistryCredentialsStore(stateDir), "registry credentials", "CredentialsConverged", err)
	if credentials.err == nil && credentials.before != "" {
		hosts, err := desiredRegistryCredentials(p.secret)
		_, desired, renderErr := machine.RenderRegistryCredentials(hosts)
		credentials.err = errors.Join(err, renderErr)
		credentials.checkReserved(m, desired)
		if credentials.err == nil {
			if _, err := machine.ParseRegistryCredentials(credentials.manifest); err != nil {
				credentials.err = errors.New("the staged registry credentials are invalid")
			}
		}
	}
	p.docs = append(p.docs, credentials)
	release := readDocument(machine.SystemReleases(stateDir), "system release", "VersionConverged", nil)
	if release.err == nil && release.before != "" && p.live != nil {
		release.err = release.checkRecoveryRelease(p.live, facts)
	}
	p.docs = append(p.docs, release)
}

// A later API edit stays in the API until init finishes. Accept the
// exact input that the operator had already listed before the restart
// or the current desired bytes if its final status write never landed.
func (d *document) checkReserved(m *machine.Machine, desired string) {
	if d.err != nil {
		return
	}
	if d.before != desired && !slices.ContainsFunc(m.Status.Pending, func(entry machine.PendingDisruption) bool {
		return entry.Condition == d.condition.Type && entry.Hash == d.before
	}) {
		d.err = fmt.Errorf("the staged %s %.12s matches neither the pending change nor the current input %.12s", d.what, d.before, desired)
		return
	}
	if d.rejection != nil && d.rejection.Hash == d.before {
		d.err = fmt.Errorf("init rejected the staged %s %.12s", d.what, d.before)
		return
	}
	d.manifest, d.err = d.store.LoadStaged()
	if d.err == nil && (len(d.manifest) == 0 || machine.ManifestHash(d.manifest) != d.before) {
		d.err = fmt.Errorf("the staged %s changed while checking recovery", d.what)
	}
	d.hash = d.before
}

func validateRecoverySpec(raw []byte, m *machine.Machine, facts *machine.MachineStatus) error {
	staged, err := machine.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid staged spec: %w", err)
	}
	if staged.Metadata.Name != m.Metadata.Name {
		return errors.New("the staged spec belongs to another Machine")
	}
	s := staged.Spec
	return errors.Join(s.Network.Validate(), machine.ValidateRlimits(s.Rlimits),
		machine.ValidateSerio(s.Serio), validateFluxStorage(s.Storage, m.Status.FluxSyncTransfer), validateStaging(s.Storage, facts))
}

// A release is never an input of a live load or restart. A recovery
// reboot must not arm a trial the Cluster has since withdrawn. Check
// the existing record without starting a download or changing slots.
func (d *document) checkRecoveryRelease(live *cluster.Cluster, facts *machine.MachineStatus) error {
	target, _, ok := releaseToFetch(live, facts)
	if !ok {
		return fmt.Errorf("the staged release %.12s has no eligible target in the Cluster", d.before)
	}
	raw, hash, err := machine.RenderSystemRelease(target.version, target.slot, target.digest)
	if err != nil {
		return err
	}
	if hash != d.before || (d.rejection != nil && d.rejection.Hash == hash) {
		return fmt.Errorf("staged release %.12s cannot be used for target %s on slot %s", d.before, target.version, target.slot)
	}
	if needsFluxProtocol(live) {
		if err := checkFluxTrial(raw); err != nil {
			return err
		}
	}
	proven, err := d.store.LoadProven()
	if err != nil {
		return err
	}
	record, err := machine.ParseSystemRelease(proven)
	if err != nil {
		return err
	}
	if record.Slot != facts.Boot.Slot || record.Version != facts.Version.Liken {
		return errors.New("the running release is not the proven release")
	}
	attempted, err := d.store.LoadAttempted()
	if err != nil {
		return err
	}
	if attempted != "" {
		return errors.New("a release trial is still outstanding")
	}
	d.manifest, d.hash = raw, hash
	return nil
}
