package main

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"time"

	"github.com/liken-sh/liken/liken/disruption"
	"github.com/liken-sh/liken/liken/kubernetes"
	"github.com/liken-sh/liken/liken/machine"
)

// The condition belongs to the proposal whose intent will be sent.
// Only the selected proposal goes through the claim and the drain.
type action struct {
	*convergence
	what     string
	demoting bool
}

func (p *proposals) selectAction(holding bool) action {
	if p.demotion.cleanup && !holding {
		return action{convergence: &convergence{requestReboot: true, condition: p.demotion.condition}, demoting: true}
	}
	var selected action
	for i := range p.docs {
		d := &p.docs[i]
		switch {
		case d.requestReboot:
			return action{convergence: &d.convergence, what: d.what}
		case d.requestRestart && (selected.convergence == nil || selected.requestLoad):
			selected = action{convergence: &d.convergence, what: d.what}
		case d.requestLoad && selected.convergence == nil:
			selected = action{convergence: &d.convergence, what: d.what}
		}
	}
	if p.person.requestReboot {
		return action{convergence: &p.person}
	}
	return selected
}

// The other proposals keep their pending entries. They cannot report
// a separate request even if the selected action covers them.
func (p *proposals) deferOthers(selected action) {
	for i := range p.docs {
		d := &p.docs[i]
		if d.err == nil && &d.convergence != selected.convergence && (d.requestReboot || d.requestRestart || d.requestLoad) {
			d.condition = notConverged(d.condition.Type, "ChangeStaged", fmt.Sprintf("The %s (%.12s) is staged. The operator will check it again after the current change", d.what, d.hash))
		}
	}
	if p.person.requestReboot && selected.convergence != &p.person {
		p.person.condition = notConverged(rebootRequestCondition, "RebootPending", "The requested reboot waits for the other changes on this machine")
	}
	if p.demotion.cleanup && !selected.demoting {
		p.demotion.condition = notConverged("NodeCurrent", "DemotionPending", "The demotion waits for the held turn")
	}
}

func (d document) appliesOnRestart() bool {
	return d.condition.Type == "ClusterConverged" || d.condition.Type == "CredentialsConverged"
}

func (a action) consumes(d document) bool {
	return a.requestReboot || (a.requestRestart && d.appliesOnRestart()) || (a.requestLoad && d.condition.Type == "SpecConverged")
}

func (a action) ready(docs []document) error {
	for _, d := range docs {
		if !a.consumes(d) {
			continue
		}
		if d.err != nil {
			return d.err
		}
		switch d.condition.Reason {
		case "StagingFailed", "Proving", "HostBusy", "SecretUnavailable", "ClusterUnavailable":
			return errors.New(d.condition.Message)
		}
		// A rejected edit or a download still in progress cannot
		// authorize consumption of an older stage.
		want := ""
		if len(d.manifest) != 0 {
			want = d.hash
		}
		if err := d.checkStage(want); err != nil {
			return err
		}
	}
	return nil
}

func (p *proposals) waitingForTurn() bool {
	if p.person.condition.Reason == "AwaitingTurn" || p.demotion.condition.Reason == "AwaitingTurn" {
		return true
	}
	for _, d := range p.docs {
		if d.condition.Reason == "AwaitingTurn" {
			return true
		}
	}
	return false
}

func (p *proposals) apply(r *reader, m *machine.Machine, facts *machine.MachineStatus, node *nodeObject, nodeErr error,
	t turn, listErr error, d *disruptions, now time.Time) {
	if p.recovery == nil {
		for i := range p.docs {
			p.docs[i].prepare(d.out)
		}
	}
	// Once a requester has the drained machine, keep the turn
	// charged to the budget even if a policy edit leaves no approved
	// action. Only the requester can release its hold.
	if !p.person.requestReboot && slices.ContainsFunc(d.holding, func(h disruption.Disruption) bool { return h.Held() }) {
		p.person = holdForRequesters(p.person, d.holding)
	}
	holding := t == turnGranted && len(d.holding) > 0
	a := p.selectAction(holding)
	if a.convergence == nil {
		return
	}
	// Retrying a failed load keeps the machine Updating. The cluster
	// would never grant the turn that can recover it.
	if a.requestLoad && p.load.Matches(facts.Boot, a.hash) && p.load.Outcome == machine.ModuleLoadIncomplete && p.waitingForTurn() {
		a.condition = notConverged(a.condition.Type, "ChangeStaged", "The live load did not finish. The machine will retry the remaining changes after its turn")
		return
	}
	p.deferOthers(a)
	if a.demoting {
		defer func() { p.demotion.condition = a.condition }()
	}
	wait := func(reason string, err error) {
		a.condition = notConverged(a.condition.Type, reason, "The requested change waits because "+err.Error())
	}
	if listErr != nil {
		wait("RequestsUnavailable", listErr)
		return
	}
	if err := a.ready(p.docs); err != nil {
		d.out.fail("checking the staged documents", err)
		wait("StagingFailed", err)
		return
	}
	if a.demoting {
		p.demotion = d.claim.settleDemotion(p.demotion, t, now)
		a.condition = p.demotion.condition
		if !p.demotion.cleanup {
			return
		}
	} else {
		*a.convergence = d.gate(r, node, nodeErr, t, now, *a.convergence)
		if !a.requestReboot && !a.requestRestart && !a.requestLoad {
			return
		}
	}
	if err := p.validate(r, m, facts, t, a, d); err != nil {
		d.out.failSoon("checking the inputs before requesting a change", err)
		wait("InputsChanged", err)
		return
	}
	switch {
	case a.demoting:
		d.rebooting = true
		p.demotion.keepBootNext = d.handover
		a.condition = carryOutDemotion(r.client, nil, t, operatorRunDir, node, p.demotion, now, d.out)
	case a.convergence == &p.person:
		a.condition = carryOutRebootRequest(operatorRunDir, *a.convergence, now, d.out)
	default:
		a.condition = publishIntent(*a.convergence, operatorRunDir, a.what, now, d.out)
	}
}

// A claim protects the grant. The documents and Disruptions can
// still change while the operator drains the Node.
func (p *proposals) validate(r *reader, m *machine.Machine, facts *machine.MachineStatus, t turn, a action, d *disruptions) error {
	if facts == nil || p.bootID == "" {
		return errors.New("the running boot is unknown")
	}
	current, err := r.freshMachine(m.Metadata.Name)
	if err != nil {
		return err
	}
	if current.Metadata.ResourceVersion != m.Metadata.ResourceVersion {
		return errors.New("the Machine changed")
	}
	if t == turnGranted && !a.requestLoad {
		if p.live == nil {
			return errors.New("the Cluster is unavailable")
		}
		live, err := kubernetes.GetCluster(r.client, p.live.Metadata.Name)
		if err != nil {
			return err
		}
		if !granted(current) || !hasEntry(live, m.Metadata.Name) || !reflect.DeepEqual(live.Spec, p.live.Spec) {
			return errors.New("the Cluster or reboot turn changed")
		}
		if live.Status.FluxSyncTransfer.ApprovedID != p.live.Status.FluxSyncTransfer.ApprovedID ||
			live.Status.FluxSyncTransfer.ActiveID != p.live.Status.FluxSyncTransfer.ActiveID ||
			live.Status.FluxSyncTransfer.AdoptedID != p.live.Status.FluxSyncTransfer.AdoptedID {
			return errors.New("the Flux sync transfer decision changed")
		}
		secret, err := kubernetes.GetRegistryCredentialsSecret(r.client)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(secret, p.secret) {
			return errors.New("the registry credentials changed")
		}
		requests, err := kubernetes.List[disruption.Disruption](r.client, requestsPath(m.Metadata.Name))
		if err != nil {
			return err
		}
		policy := m.Spec.RebootPolicyOrDefault()
		if len(holdingRequests(requests, policy, p.bootID)) != 0 || handoverRequest(requests, policy, p.bootID) != d.handover {
			return errors.New("a hold or firmware handover changed")
		}
		if a.convergence == &p.person {
			if !decideRebootRequest(m, facts, t, requests).requestReboot {
				return errors.New("the request for this boot changed")
			}
		} else if policy != machine.RebootAuto && !approvedRequest(p.own, requests) {
			return errors.New("the approval changed")
		}
	}
	busy, err := hostBusy()
	if err != nil {
		return err
	}
	if err = busy.checkLoad(facts.Boot); err != nil {
		return err
	}
	if p.recovery != nil {
		if !busy.recoverable || !reflect.DeepEqual(*p.recovery, busy) {
			return errors.New("the host request changed during recovery")
		}
	} else if busy.message != "" {
		return errors.New(busy.message)
	}
	if err := p.checkRunningBoot(facts.Boot); err != nil {
		return err
	}
	if err := a.ready(p.docs); err != nil {
		return err
	}
	if a.requestReboot {
		for _, doc := range p.docs {
			if doc.returnsToProven() {
				return validateReleaseReturn(doc.store, doc.convergence, p.live, p.bootID)
			}
		}
	}
	return nil
}
