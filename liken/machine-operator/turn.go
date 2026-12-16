package main

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/cluster"
	"github.com/liken-sh/liken/liken/kubernetes"
	"github.com/liken-sh/liken/liken/machine"
)

// A cluster member reboots or restarts k3s only on its turn.
// cluster-operator gives the machine a turn in two writes. It first
// adds the machine's entry to the Cluster's status.rebootTurns, when
// the budgets and the leader limit allow it. That write sends the Cluster's resourceVersion,
// so a second cluster-operator that read the same Cluster gets 409
// Conflict. Only after the API server stored the entry does
// cluster-operator write the RebootApproved grant to the Machine.
// It ends the turn in the opposite order: it removes the grant first,
// and the entry in a later pass (cluster-operator/rollout.go).
//
// So a machine has its turn only while it has both the entry and the
// grant. An entry with no grant gives no turn. After cluster-operator
// removes the grant, the entry stays until a later pass of
// cluster-operator, and cluster-operator also keeps an entry while the
// machine waits for its turn again. A grant with no entry gives no turn
// either. Such a grant comes from a cluster-operator of a release from
// before status.rebootTurns, which wrote grants with no entry. A
// cluster-operator of this release writes a grant only after the API
// server stored the entry, and the grant write sends the Machine's
// resourceVersion from the entry. cluster-operator removes an entry
// only when the Machine is gone or at another version, so a late grant
// from a removed entry gets 409 Conflict.
//
// A pass reads the turn at its start, and it drains the Node and writes
// its reboot or restart intent later. cluster-operator can end the turn
// in between. So the pass writes the Machine's status once more before
// the drain or the first intent (turnClaim), with the resourceVersion
// of the Machine that it read the grant from. cluster-operator removes
// the grant with the resourceVersion that it read too, and the API
// server accepts only one of two writes from the same version. When it
// accepts the pass's write, the Machine shows the phase Updating, and
// cluster-operator does not end the turn of a machine that is not
// available. When it accepts cluster-operator's write first, the pass's
// write gets 409 Conflict and the pass writes no intent.

// holdsTurn reports whether this machine has its reboot turn: the
// RebootApproved grant on the Machine that the pass read, and an entry
// in the Cluster's status.rebootTurns.
//
// When the Machine has the grant, holdsTurn reads the Cluster from the
// API server and not from the watch's copy. The Cluster watch starts a
// pass only on an edit of the spec, so its copy can lack an entry that
// cluster-operator added, or still have one that it removed. A Machine
// with no grant gets false with no read, so a fleet with no reboots in
// progress sends no reads.
func holdsTurn(r *reader, clusterName string, m *machine.Machine) bool {
	if !granted(m) {
		return false
	}
	fresh, err := kubernetes.GetCluster(r.client, clusterName)
	if err != nil {
		fmt.Printf("reading Cluster %s for the reboot turn of Machine %s: %v\n", clusterName, m.Metadata.Name, err)
		return false
	}
	return hasEntry(fresh, m.Metadata.Name)
}

func granted(m *machine.Machine) bool {
	grant := api.FindCondition(m.Status.Conditions, machine.RebootApprovedCondition)
	return grant != nil && grant.Status == api.ConditionTrue
}

func hasEntry(c *cluster.Cluster, machineName string) bool {
	return slices.ContainsFunc(c.Status.RebootTurns, func(turn cluster.RebootTurn) bool { return turn.Machine == machineName })
}

// A turnClaim is the write that a pass makes on a granted turn before
// it drains the Node or writes its first reboot or restart intent
// (disruptions.gate, carryOutDemotion). m is the Machine
// that the pass read its grant from, and the claim sends its
// resourceVersion. read is m's status as the pass read it, because
// the pass changes m.Status.Conditions in place.
//
// The write contains read, with TurnClaimed on the selected change and the
// phase that follows from it. That phase is Updating, because an intent
// comes before every phase that cluster-operator counts as available
// (phasePrecedence in phase.go). A cluster-operator that reads the
// Machine after the claim counts it as out of service and keeps its
// grant. A pass sends the claim at most once, because after the claim
// every read of the Machine shows Updating.
//
// When read already has the phase Updating, the claim sends no write.
// cluster-operator removes a grant only from a machine that it read as
// available, and only this operator writes a phase that is available.
// So no version after read can have lost the grant. The pass's own
// reads are never older than its last write (informer.ReadSelected),
// so read is not older than a write of an available phase by this
// operator. A drain or a k3s restart that lasts several passes then
// costs one status write a pass.
//
// After the claim, m has the version that the API server stored, so
// the pass's own status write at the end does not conflict with the
// claim. The final write reports what happened after the claim.
type turnClaim struct {
	r     *reader
	m     *machine.Machine
	read  machine.MachineStatus
	out   *passOutcome
	state claimState

	// message is the condition message of each intent that the pass
	// did not write because the claim was refused.
	message string
}

type claimState int

const (
	claimNotSent claimState = iota
	claimHeld
	claimRefused
)

// settle returns conv unchanged unless conv writes a reboot or restart
// intent on a granted turn. Then the claim is sent once, and when the
// API server refuses it, settle returns conv with no intent and the
// reason AwaitingTurn.
func (c *turnClaim) settle(conv convergence, t turn, now time.Time) convergence {
	if t != turnGranted || !(conv.requestReboot || conv.requestRestart) || c.hold(conv.condition, now) {
		return conv
	}
	conv.requestReboot, conv.requestRestart, conv.keepBootNext = false, false, ""
	conv.condition = notConverged(conv.condition.Type, "AwaitingTurn", c.message)
	return conv
}

// settleDemotion is settle for the reboot that completes a demotion.
func (c *turnClaim) settleDemotion(d demotion, t turn, now time.Time) demotion {
	if t != turnGranted || !d.cleanup || c.hold(d.condition, now) {
		return d
	}
	return demotion{condition: api.Condition{Type: d.condition.Type, Status: api.ConditionFalse,
		Reason: "AwaitingTurn", Message: c.message}}
}

const (
	machineChangedMessage = "The Machine changed after this pass read its reboot turn, so the pass wrote no reboot or restart intent. " +
		"The next pass reads the turn again"
	writeFailedMessage = "The status write before the reboot or restart failed, so the pass wrote no reboot or restart intent. " +
		"The pass is retried"
)

// hold sends the claim once in a pass and reports whether the API
// server accepted it.
func (c *turnClaim) hold(condition api.Condition, now time.Time) bool {
	if c.state != claimNotSent {
		return c.state == claimHeld
	}
	if c.read.Phase == api.PhaseUpdating {
		c.state = claimHeld
		return true
	}
	// The drain and final input checks can still stop the request.
	condition = notConverged(condition.Type, "TurnClaimed", "The operator has claimed this turn and is checking the change before asking the host to act")
	condition.ObservedGeneration = c.m.Metadata.Generation
	status := c.read
	status.Conditions = api.SetCondition(slices.Clone(c.read.Conditions), condition, now)
	status.Phase = decidePhase(status.Conditions)
	version, err := c.r.writeStatus(c.m, &status)
	switch {
	case errors.Is(err, apiclient.ErrConflict):
		// The final status write can clear a conflict on this same
		// URL. Keep the claim's retry separate because an annotation
		// edit can win the write without waking the Machine watch.
		c.out.failSoon("claiming the reboot turn", err)
		fmt.Printf("Machine %s changed after this pass read its reboot turn, so the pass writes no reboot or restart intent\n", c.m.Metadata.Name)
		c.state, c.message = claimRefused, machineChangedMessage
	case err != nil:
		// No event follows a write that failed, so the pass is retried.
		fmt.Printf("writing the status of Machine %s before its reboot or restart: %v\n", c.m.Metadata.Name, err)
		c.out.fail("writing the status before the reboot or restart", err)
		c.state, c.message = claimRefused, writeFailedMessage
	default:
		if version != "" {
			c.m.Metadata.ResourceVersion = version
		}
		c.state = claimHeld
	}
	return c.state == claimHeld
}
