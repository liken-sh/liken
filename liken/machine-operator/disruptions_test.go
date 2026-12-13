package main

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/machine"
)

func TestAStagedChangeWaitsForTheNodeBeforeRebooting(t *testing.T) {
	client := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("the gate sent %s %s, want nothing", r.Method, r.URL.Path)
	}))
	m := labMachine()
	m.Spec.RebootPolicy = machine.RebootAuto
	m.Spec.Network.Interfaces[1].Address = "10.10.0.9/24"
	store, runDir := machine.MachineManifests(t.TempDir()), t.TempDir()
	conv := decideConvergence(m, labFacts(), nil, "", turnGranted)
	var d disruptions

	conv = d.gate(&reader{client: client}, nil, context.DeadlineExceeded, turnGranted, drainNow, conv)
	got := carryOutConvergence(conv, store, runDir, "spec", drainNow, nil)

	if got.Status != api.ConditionFalse || got.Reason != "Draining" || !strings.Contains(got.Message, "Node") {
		t.Errorf("SpecConverged = %+v, want False with reason Draining and the failed Node read", got)
	}
	if hash := readStagedHash(store); conv.pending == nil || hash == "" || hash != conv.pending.Hash {
		t.Errorf("staged hash = %q, pending = %+v, want the staged change pending", hash, conv.pending)
	}
	if intent, err := machine.ReadRebootIntent(runDir); err != nil || intent != nil {
		t.Errorf("reboot intent = %+v (%v), want none until the Node can be read", intent, err)
	}
}

// When the pass read the Node, a granted reboot goes through the drain
// first, and a drain that cannot list the Node's pods holds the reboot.
func TestAGrantedRebootWithANodeWaitsForTheDrain(t *testing.T) {
	fake := &drainAPI{listFail: true}
	var d disruptions

	conv := d.gate(&reader{client: testClient(t, fake.handler())}, drainNode(true, true, drainNow.Format(time.RFC3339)), nil, turnGranted, drainNow, rebootingConvergence())

	if conv.requestReboot || !d.draining || d.rebooting {
		t.Errorf("requestReboot is %v, draining is %v, and rebooting is %v, want the drain to hold the reboot", conv.requestReboot, d.draining, d.rebooting)
	}
}

// A reboot that an earlier document requested drops the restart of a
// later document, and a restart does not drop a later reboot.
func TestAnEarlierRebootSilencesALaterRestart(t *testing.T) {
	var d disruptions

	first := d.gate(nil, nil, errors.New("no Node"), turnStandalone, drainNow, convergence{requestReboot: true})
	second := d.gate(nil, nil, errors.New("no Node"), turnStandalone, drainNow, convergence{requestRestart: true})

	if !first.requestReboot || second.requestRestart {
		t.Errorf("the first requestReboot is %v and the second requestRestart is %v, want the reboot and no restart", first.requestReboot, second.requestRestart)
	}
}
