package main

import (
	"time"

	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/cluster"
	"github.com/liken-sh/liken/liken/machine"
)

// RELEASE GATE. Only an activation release may turn this on. The
// preparation release must still finish an approved transfer when a
// machine boots it as the fallback.
const approveFluxTransfers = false
const fluxTransferCondition = "FluxSyncTransferReady"

type fluxGate struct {
	holder   string
	term     fluxTerm
	approve  bool
	wake     func()
	pruned   bool
	prunedAt int64
}

type fluxDecision struct {
	status         cluster.FluxSyncTransferStatus
	sync, transfer *api.Condition
}

func (d fluxDecision) report(status api.ConditionStatus, reason, message string) fluxDecision {
	d.transfer = &api.Condition{Type: fluxTransferCondition, Status: status, Reason: reason, Message: message}
	return d
}

func (d fluxDecision) blocked(message string) fluxDecision {
	return d.report(api.ConditionFalse, "FluxTransferBlocked", message)
}

func (d fluxDecision) waitForRetirement() fluxDecision {
	return d.report(api.ConditionUnknown, "FluxTransferApproved", "Waiting for every participating machine to retire its local Flux sync file")
}

func (d fluxDecision) adopted() fluxDecision {
	return d.report(api.ConditionTrue, "FluxTransferAdopted", "The elected cluster operator owns the Flux sync objects")
}

func fluxActive(doc *cluster.Cluster) bool {
	req, s := doc.Spec.FluxSyncTransfer, doc.Status.FluxSyncTransfer
	return req != nil && s.Consistent(req.ID) && s.ActiveID == req.ID
}

// Retracting Flux during the handoff would destroy the very UIDs
// the operator must adopt. The immutable request may be absent on
// an older API server even while a decision survives in status.
func fluxTeardownAllowed(doc *cluster.Cluster) bool {
	req, s := doc.Spec.FluxSyncTransfer, doc.Status.FluxSyncTransfer
	if req == nil {
		return s.ApprovedID == "" && s.ActiveID == "" && s.AdoptedID == ""
	}
	return req.Validate() == nil && s.Consistent(req.ID) && s.AdoptedID == req.ID
}

// The Cluster's status is the commit record. This pass proposes only
// one new ID and cannot act on it until a later pass reads it back.
func (r *fleetReader) decideFlux(doc *cluster.Cluster, machines []machine.Machine, changedAt map[string]time.Time, turns []cluster.RebootTurn, now time.Time) fluxDecision {
	req, g := doc.Spec.FluxSyncTransfer, &r.gate
	d := fluxDecision{status: doc.Status.FluxSyncTransfer, sync: r.fluxSync(doc)}
	enabled := doc.FeatureEnabled(cluster.FeatureFlux)
	if g.pruned && g.prunedAt == doc.Metadata.Generation {
		if req != nil {
			return d.blocked("The API server dropped the Flux transfer status. Install the current Cluster schema and restart the cluster operator")
		}
		return d
	}
	if enabled && g.holder != "" && g.term.Holder == "" {
		// A missing downward API field is normal on the older template.
		// Election, heartbeat checks and reboot grants still work.
		g.term, _ = currentFluxTerm(r.client, g.holder)
	}
	d.status.Protocol, d.status.PodUID = "", ""
	if enabled && g.term.PodUID != "" && g.term.Holder != "" && g.term.LeaseUID != "" {
		d.status.Protocol, d.status.PodUID = machine.FluxSyncProtocol, g.term.PodUID
	}
	if req == nil {
		if !fluxTeardownAllowed(doc) {
			return d.blocked("Restore the immutable Flux transfer request matching the recorded decision")
		}
		return d
	}
	if req.Validate() != nil || doc.Metadata.ResourceVersion == "" || doc.Metadata.UID == "" {
		return d.blocked("Check the transfer request and the Cluster identity")
	}
	if !d.status.Consistent(req.ID) {
		return d.blocked("The recorded Flux transfer IDs disagree with the request")
	}
	if !enabled {
		if d.status.AdoptedID == req.ID {
			return d.adopted()
		}
		return d.blocked("Restore the Flux declaration before finishing the transfer")
	}
	if d.status.Protocol == "" {
		if fluxActive(doc) {
			d.sync = fluxBlocked("Cannot confirm the elected Flux writer")
		}
		return d.blocked("Wait for an elected cluster operator with a pod UID and a current Lease")
	}
	if fluxActive(doc) {
		d.sync = r.writeFluxSync(doc, g.term)
		if d.status.AdoptedID == req.ID {
			return d.adopted()
		}
		switch d.sync.Status {
		case api.ConditionTrue:
			d.status.AdoptedID = req.ID
			return d.adopted()
		case api.ConditionFalse:
			return d.blocked(d.sync.Message)
		default:
			return d.report(api.ConditionUnknown, "FluxTransferActive", "The elected operator is stamping the original Flux sync objects")
		}
	}
	approved := d.status.ApprovedID == req.ID
	if !approved && !g.approve {
		return d.blocked("This preparation release cannot approve a new Flux transfer")
	}
	if len(doc.Status.RebootTurns) > 0 || len(turns) > 0 {
		if approved {
			return d.waitForRetirement()
		}
		return d.blocked("Wait for the current reboot turns to finish")
	}
	if err := r.checkFluxParticipants(doc, machines, changedAt, now); err != nil {
		return d.blocked(err.Error())
	}
	if approved {
		for i := range machines {
			if machines[i].Status.FluxSyncTransfer.RetiredID != req.ID {
				return d.waitForRetirement()
			}
		}
	}
	if err := r.confirmFluxTransfer(doc, changedAt, now, approved); err != nil {
		return d.blocked(err.Error())
	}
	if !approved {
		d.status.ApprovedID = req.ID
		return d.waitForRetirement()
	}
	d.status.ActiveID = req.ID
	return d.report(api.ConditionUnknown, "FluxTransferActive", "The elected operator is stamping the original Flux sync objects")
}

// Cluster status changes do not wake the fleet watch. Start the next
// step explicitly, and only if the API server kept the submitted IDs.
// An older schema may silently prune the entire field. Retry after a
// spec edit or new election, instead of rewriting it every pass.
func (g *fluxGate) stored(doc, stored *cluster.Cluster, want cluster.FluxSyncTransferStatus) bool {
	if stored == nil || stored.Status.FluxSyncTransfer != want {
		if want != (cluster.FluxSyncTransferStatus{}) {
			g.pruned = true
			g.prunedAt = doc.Metadata.Generation
		}
		return false
	}
	if g.wake != nil && want != doc.Status.FluxSyncTransfer {
		g.wake()
	}
	return true
}
