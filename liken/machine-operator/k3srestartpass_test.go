package main

// The credentials steps of a pass while init waits for the k3s that it
// restarted to send READY=1. init writes the facts of a restart only
// after READY=1, so until then the facts name the credentials of the
// previous run, and the staged copy is still staged.

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/disruption"
	"github.com/liken-sh/liken/liken/kubernetes"
	"github.com/liken-sh/liken/liken/machine"
)

const waitingCredentialsConfig = `{"auths":{"mirror.example:5000":{"username":"puller","password":"hunter2"}}}`

func TestAPassWhileTheRestartedK3sIsNotReadyKeepsItsTurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newChangePass(t, expiredDrainNode())
		p.withdrawReboot(t)
		p.declareCredentials(t)
		if err := factsTree.WriteRestartProtocol(); err != nil {
			t.Fatal(err)
		}
		check := observeIntents(t)
		rebootPass(t, p.reader)
		check("restart-intent.yaml")
		if err := machine.TakeRestartIntent(operatorRunDir); err != nil {
			t.Fatal(err)
		}
		check(machine.RestartInProgressFile)
		if err := factsTree.WriteK3sRestart(machine.K3sRestart{State: machine.K3sRestartWaiting}); err != nil {
			t.Fatal(err)
		}
		store := machine.RegistryCredentialsStore(stateDir)
		path := filepath.Join(store.Dir(), "staged.yaml")
		before, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		request := p.own(t)
		if err := p.client.RequestJSON(http.MethodDelete, kubernetes.RegistryCredentialsSecretPath, nil, nil); err != nil {
			t.Fatal(err)
		}

		m, out := rebootPass(t, &reader{client: p.client})

		check()
		if m.Status.Phase != api.PhaseUpdating || out.failureCount() != 0 {
			t.Errorf("phase = %s, failures = %v, want Updating without a retry", m.Status.Phase, out.failures)
		}
		if c := api.FindCondition(m.Status.Conditions, k3sRestartSettledCondition); c == nil || c.Reason != "WaitingForK3s" {
			t.Errorf("K3sRestartSettled = %+v, want WaitingForK3s", c)
		}
		if got := p.own(t); got.Spec.Kind != disruption.KindRestart || got.Spec.Hash != request.Spec.Hash {
			t.Errorf("request = %+v, want to keep the original restart", got.Spec)
		}
		if after, err := os.Stat(path); err != nil || !os.SameFile(before, after) {
			t.Errorf("the operator changed the credentials before readiness (%v)", err)
		}
	})
}
