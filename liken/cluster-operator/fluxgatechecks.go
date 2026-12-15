package main

import (
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/cluster"
	"github.com/liken-sh/liken/liken/disruption"
	"github.com/liken-sh/liken/liken/kubernetes"
	"github.com/liken-sh/liken/liken/machine"
)

// A watch can lag a new Machine or Disruption. Make these live reads
// only when the cached evidence would authorize an irreversible step.
func (r *fleetReader) confirmFluxTransfer(doc *cluster.Cluster, changedAt map[string]time.Time, now time.Time, approved bool) error {
	members, err := kubernetes.List[struct {
		Metadata fluxMetadata          `json:"metadata"`
		Status   machine.MachineStatus `json:"status"`
	}](r.client, kubernetes.MachinesPath)
	if err != nil {
		return errors.New("cannot verify current Machine membership")
	}
	machines := make([]machine.Machine, len(members))
	bootIDs := map[string]string{}
	for i, m := range members {
		if m.Metadata.DeletionTimestamp != "" {
			return fmt.Errorf("machine %s is leaving the fleet", m.Metadata.Name)
		}
		machines[i] = machine.Machine{Metadata: m.Metadata.ObjectMeta, Status: m.Status}
		bootIDs[m.Metadata.Name] = machine.BootID(m.Status.Boot)
	}
	if err := r.checkFluxParticipants(doc, machines, changedAt, now); err != nil {
		return err
	}
	leases, err := kubernetes.List[kubernetes.Lease](r.client, fluxLeaseCollection)
	if err != nil {
		return errors.New("cannot verify current Machine heartbeats")
	}
	// A new boot can renew its Lease before its first status write.
	// The previous boot's proof may still be in the Machine.
	live := kubernetes.Renewals(leases)
	for _, l := range leases {
		name := l.Metadata.Name
		if l.Spec.HolderIdentity != "boot-"+bootIDs[name] || !slices.ContainsFunc(l.Metadata.OwnerReferences, func(owner kubernetes.OwnerReference) bool {
			return owner.Kind == machineKind && owner.Name == name && owner.UID == doc.Spec.FluxSyncTransfer.Machines[name]
		}) {
			delete(live, name)
		}
	}
	for i := range machines {
		m := &machines[i]
		if live[m.Metadata.Name].IsZero() {
			return fmt.Errorf("machine %s lacks a heartbeat Lease for the reported boot and UID", m.Metadata.Name)
		}
		if approved && m.Status.FluxSyncTransfer.RetiredID != doc.Spec.FluxSyncTransfer.ID {
			return fmt.Errorf("machine %s has not confirmed retirement on its current boot", m.Metadata.Name)
		}
	}
	requests, err := kubernetes.List[disruption.Disruption](r.client, kubernetes.DisruptionsPath)
	if err != nil {
		return errors.New("cannot check current Disruptions")
	}
	for i := range requests {
		req := &requests[i]
		if !req.Done(bootIDs[req.Spec.Machine]) {
			return fmt.Errorf("wait for the Disruption on Machine %s to finish", req.Spec.Machine)
		}
	}
	// A compatible fallback can resume the transfer with the original
	// permissions. Only initial approval needs these fleet-wide lists.
	if !approved {
		if err := r.checkFluxApproval(doc.Spec.FluxSyncTransfer); err != nil {
			return err
		}
	}
	if err := checkFluxAdoption(r.client, doc); err != nil {
		return err
	}
	return r.gate.term.confirm(r.client, doc)
}

func (r *fleetReader) checkFluxApproval(req *cluster.FluxSyncTransfer) error {
	// A Node can run the installed operator even if its Machine was
	// deleted or its machine operator never created one.
	nodes, err := kubernetes.List[struct {
		Metadata fluxMetadata `json:"metadata"`
	}](r.client, "/api/v1/nodes?labelSelector="+url.QueryEscape("liken.sh/machine=true"))
	if err != nil {
		return errors.New("cannot list Nodes with liken.sh/machine=true before approving Flux transfer")
	}
	missing := maps.Clone(req.Machines)
	for _, node := range nodes {
		name := node.Metadata.Name
		if node.Metadata.DeletionTimestamp != "" {
			return fmt.Errorf("the Node %s is leaving the fleet", name)
		}
		if req.Machines[name] == "" {
			return fmt.Errorf("the Node %s can run the cluster operator but has no participating Machine", name)
		}
		delete(missing, name)
	}
	for _, name := range slices.Sorted(maps.Keys(missing)) {
		return fmt.Errorf("machine %s has no Node with liken.sh/machine=true", name)
	}

	// Removing the ownership labels from either object leaves it
	// in its owner's inventory, where Flux can still prune it.
	owners, err := kubernetes.List[fluxTarget](r.client, "/apis/kustomize.toolkit.fluxcd.io/v1/kustomizations")
	if err != nil {
		return errors.New("cannot list Flux Kustomizations in all namespaces before approving Flux transfer")
	}
	for i := range owners {
		if err := owners[i].checkInventory(); err != nil {
			return err
		}
	}
	return nil
}

func (r *fleetReader) checkFluxParticipants(doc *cluster.Cluster, machines []machine.Machine, changedAt map[string]time.Time, now time.Time) error {
	req := doc.Spec.FluxSyncTransfer
	if len(doc.Spec.Leaders) == 0 {
		return errors.New("the Cluster must name its leaders")
	}
	for _, name := range doc.Spec.Leaders {
		if req.Machines[name] == "" {
			return fmt.Errorf("leader %s is missing from the Flux transfer", name)
		}
	}
	trust := r.sightings.trust()
	seen := map[string]bool{}
	for i := range machines {
		m := &machines[i]
		name := m.Metadata.Name
		if req.Machines[name] == "" || req.Machines[name] != m.Metadata.UID || seen[name] {
			return fmt.Errorf("machine %s does not match the transfer membership", name)
		}
		seen[name] = true
		if !trust.heard[name] || changedAt[name].IsZero() || now.Sub(changedAt[name]) > kubernetes.HeartbeatStaleAfter {
			return fmt.Errorf("waiting for Machine %s to renew its heartbeat", name)
		}
		if err := checkFluxMachine(doc, m); err != nil {
			return fmt.Errorf("machine %s: %w", name, err)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(req.Machines)) {
		if !seen[name] {
			return fmt.Errorf("machine %s is missing from the fleet", name)
		}
	}
	return nil
}

func checkFluxMachine(doc *cluster.Cluster, m *machine.Machine) error {
	s := &m.Status
	if s.Role != doc.Role(m.Metadata.Name) || s.ObservedGeneration != m.Metadata.Generation || (s.Phase != api.PhaseReady && s.Phase != api.PhaseUpdatePending) {
		return errors.New("wait for a current, healthy status and the declared role")
	}
	if api.FindCondition(s.Conditions, machine.RebootApprovedCondition) != nil || len(s.Pending) > 0 || s.Boot.ManifestSource == machine.ManifestSourceStaged {
		return errors.New("wait for staged edits and trials to finish")
	}
	p := s.FluxSyncTransfer
	if p == nil || p.Protocol != machine.FluxSyncProtocol || p.BootID == "" || p.BootID != machine.BootID(s.Boot) {
		return errors.New("the current boot has no compatible Flux transfer proof")
	}
	if p.Problem != "" {
		return errors.New(p.Problem)
	}
	if p.CheckedID != doc.Spec.FluxSyncTransfer.ID {
		return errors.New("waiting for verification of the slot contents for this transfer")
	}
	if p.RetiredID != "" && p.RetiredID != doc.Spec.FluxSyncTransfer.ID {
		return errors.New("the machine retired a different Flux transfer")
	}
	for _, slot := range []struct{ name, digest string }{{"A", p.SlotA}, {"B", p.SlotB}} {
		if !strings.HasPrefix(slot.digest, "sha256:") || len(slot.digest) != 71 || !slices.ContainsFunc(doc.Spec.Releases.Catalog, func(e cluster.ReleaseCatalogEntry) bool { return e.Digest == slot.digest }) {
			return fmt.Errorf("slot %s has no matching release in the Cluster catalog", slot.name)
		}
	}
	current := doc.Spec.Releases.Entry(s.Version.Liken)
	if current == nil || (doc.Spec.Version != "" && s.Version.Liken != doc.Spec.Version) ||
		!(s.Boot.Slot == "A" && current.Digest == p.SlotA || s.Boot.Slot == "B" && current.Digest == p.SlotB) {
		return errors.New("the running release and boot slot disagree with the Cluster catalog")
	}
	return nil
}
