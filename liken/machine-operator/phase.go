package main

import (
	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/machine"
)

// The phase is one word that summarizes a machine's conditions for the
// fleet listing, like a Pod's status.phase. The operator computes it
// from the conditions on every pass, so it cannot disagree with them.
//
// This operator never reports Lost, because a machine whose operator
// runs is not lost. The cluster operator writes Lost for a machine
// that stops reporting, and this operator overwrites it when the
// machine reports again.

// phasePrecedence lists the phases from most severe to least severe.
// When conditions indicate different phases, the machine reports the
// first one in this order. Downloading is last because a download
// finishes without help.
//
// Updating comes before Blocked because cluster-operator counts a
// Blocked machine as available (cluster-operator/rollout.go). A machine
// that reboots or restarts k3s while another change is Blocked is out
// of service, and the phase must show it, so that cluster-operator
// keeps its turn and does not grant another machine one.
var phasePrecedence = []api.Phase{
	api.PhaseUnknown,
	api.PhaseBooting,
	api.PhaseUpdating,
	api.PhaseBlocked,
	api.PhaseUpdatePending,
	api.PhaseDegraded,
	api.PhaseDownloading,
}

// conditionPhase returns the phase that one condition indicates, or ""
// when the condition is True, is Ready itself, or is one that
// reportsOnly accepts. It switches on the reason because a False
// status alone does not tell RebootPending, which a reboot clears,
// from RejectedLastBoot, which stays until someone edits the spec.
func conditionPhase(c api.Condition) api.Phase {
	if c.Type == "Ready" || reportsOnly(c.Type) || c.Status == api.ConditionTrue {
		return ""
	}
	switch c.Reason {
	case "Joining":
		// WirelessJoined is False with this reason while a radio is
		// still associating: init joins it in the background when a
		// wired interface reaches the cluster, and the supplicant
		// joins again after it loses an access point. So it is not a
		// fault, and Degraded on every boot would teach people to
		// ignore Degraded.
		return ""
	case "IntentNotDeleted":
		// K3sRestartSettled is False with this reason when init could
		// not delete a restart intent file. The restart itself is not
		// affected, because init acts once on each intent. A phase that
		// is not available would count the machine against the budget
		// and keep cluster-operator from revoking a granted turn
		// (cluster-operator/rollout.go), so the reason gives none.
		return ""
	case "FactsUnreadable":
		return api.PhaseUnknown
	case "FactsIncomplete":
		// The facts file has no boot record yet while init starts.
		return api.PhaseBooting
	case "RejectedLastBoot", "StagingRejected", "BootMismatch", "MachineStateEphemeral",
		"NoSystemSlots", "NotInstalled", "NoReleaseSource", "VersionNotInCatalog", "DigestMismatch", "DeploymentLayerInvalid", "ReturnFailed", "SlotMismatch",
		"CredentialsInvalid", "RetractionBlocked", "FluxSyncIncompatible":
		// The machine differs from its spec and cannot stage the
		// change, and waiting does not fix it. A person has to change
		// the spec, the catalog, the credentials Secret, or the
		// machine. RetractionBlocked means a feature is being turned
		// off while objects that only its controller can delete still
		// exist. DigestMismatch stays until the catalog names other
		// bytes, because fetching again returns the same bytes.
		return api.PhaseBlocked
	case "Downloading", "DownloadRetrying":
		// A release downloads to the inactive slot while the workloads
		// keep running. The cluster operator counts a Downloading
		// machine as available (cluster-operator/rollout.go), so a
		// download uses none of the disruption budget.
		return api.PhaseDownloading
	case "TurnClaimed", "HostBusy", "Held", "RebootRequested", "RestartRequested", "DemotionRebooting", "Draining",
		"Proving", "LoadRequested", "WaitingForK3s", "K3sDidNotStop":
		// A change is in progress. Draining happens only before a
		// reboot, and a k3s restart keeps the pods running. Proving
		// lasts from a proving boot until the node's OS containers are
		// Ready. LoadRequested applies the spec without a reboot.
		// WaitingForK3s lasts from a k3s restart until the new k3s
		// sends READY=1, and K3sDidNotStop until the old k3s exits. So
		// the machine is Updating, and keeps its turn, until the new
		// k3s sends READY=1.
		return api.PhaseUpdating
	case "LoadRetrying":
		// A missing driver can fail indefinitely. The retry uses no
		// disruption budget and must let go of any finished turn.
		return api.PhaseUpdatePending
	case "RebootPending", "RestartPending", "DemotionPending", "AwaitingTurn",
		"StagedForNextBoot", "AwaitingPodRefresh", "ChangeStaged", "FluxSyncTransferPending":
		// A change is staged and waits for a Manual reboot or for the
		// cluster operator to grant this machine its turn.
		// StagedForNextBoot needs no reboot of its own, because any
		// later boot applies it, but the machine does not run the new
		// document yet. AwaitingPodRefresh means the machine runs the
		// new release and this operator's pod still has the old
		// template, until a leader boots the release. ChangeStaged is
		// ClusterProven's report of a staged cluster document, which
		// ClusterConverged reports with one of the reasons above.
		return api.PhaseUpdatePending
	}
	// An unlisted reason is Degraded, so a new reason that someone
	// forgets to add here shows as a fault in the listing and does not
	// pass as Ready.
	return api.PhaseDegraded
}

// readyCondition returns the Ready condition: True when every other
// condition is True, and otherwise False with the phase as its reason
// and the last condition that is not True in its message. So a machine
// that waits for its reboot turn reads Ready=False with reason
// UpdatePending, not Degraded.
//
// It skips the previous Ready, RebootApproved, which grants a reboot
// turn and reports nothing about health, and the conditions that
// reportsOnly accepts.
func readyCondition(conditions []api.Condition) api.Condition {
	ready := api.Condition{Type: "Ready", Status: api.ConditionTrue, Reason: "Reconciled"}
	for _, condition := range conditions {
		if condition.Type == "Ready" || condition.Type == machine.RebootApprovedCondition ||
			reportsOnly(condition.Type) {
			continue
		}
		if condition.Status != api.ConditionTrue {
			ready = api.Condition{
				Type: "Ready", Status: api.ConditionFalse,
				Reason:  string(decidePhase(conditions)),
				Message: condition.Type + " is " + string(condition.Status),
			}
		}
	}
	return ready
}

// decidePhase returns the most severe phase that any condition
// indicates, or Ready when none indicates a phase.
func decidePhase(conditions []api.Condition) api.Phase {
	indicated := map[api.Phase]bool{}
	grant := api.FindCondition(conditions, machine.RebootApprovedCondition)
	for _, c := range conditions {
		// A failed list can hide a hold. Keep an existing turn
		// charged to the budget until the operator can check it.
		if c.Reason == "RequestsUnavailable" && grant != nil && grant.Status == api.ConditionTrue {
			indicated[api.PhaseUpdating] = true
		}
		if phase := conditionPhase(c); phase != "" {
			indicated[phase] = true
		}
	}
	for _, phase := range phasePrecedence {
		if indicated[phase] {
			return phase
		}
	}
	return api.PhaseReady
}

// reportsOnly reports whether the phase and Ready ignore a condition
// type. A machine with an unplugged or refused serio adapter keeps
// working. An outage of the upstream time servers makes every leader
// report ClockSynchronized False at once. An API outage can do the
// same to NodeObserved. A fleet that turns
// Degraded together gets no reboot turns.
func reportsOnly(conditionType string) bool {
	return conditionType == serioAttachedCondition || conditionType == clockSynchronizedCondition ||
		conditionType == nodeObservedCondition || conditionType == inventoryCurrentCondition
}
