package main

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/kubernetes"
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

func TestAnUnreadableRequestListKeepsTheCordonAndDefersTheReboot(t *testing.T) {
	for _, code := range []int{http.StatusInternalServerError, http.StatusForbidden, http.StatusNotFound} {
		t.Run(http.StatusText(code), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				prepareReboot(t)
				fake := newGrantedTurnAPI(t, expiredDrainNode())
				c := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path == kubernetes.DisruptionsPath {
						http.Error(w, http.StatusText(code), code)
						return
					}
					fake.ServeHTTP(w, r)
				}))

				m, out := rebootPass(t, &reader{client: c})

				if slices.Contains(fake.Requests(), "PATCH /api/v1/nodes/node-1") {
					t.Error("the operator changed the cordon without checking for holds")
				}
				if out.failureCount() == 0 {
					t.Error("the failed list scheduled no retry")
				}
				if c := api.FindCondition(m.Status.Conditions, rebootRequestCondition); c == nil || c.Status != api.ConditionUnknown {
					t.Errorf("RebootRequestHonored = %+v, want Unknown", c)
				}
			})
		})
	}
}
