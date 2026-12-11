package main

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/machine"
)

func TestK3sRestartCondition(t *testing.T) {
	waiting := machine.K3sRestart{State: machine.K3sRestartWaiting}
	stuck := machine.K3sRestart{State: machine.K3sRestartDidNotStop, StuckPID: 4242}
	notDeleted := "remove /run/liken/operator/restart-intent.yaml: read-only file system"
	cases := []struct {
		name             string
		restart          machine.K3sRestart
		intentNotDeleted string
		readErr          error
		status           api.ConditionStatus
		reason           string
		inMessage        []string
	}{
		{"a boot that has not restarted k3s", machine.K3sRestart{}, "", nil,
			api.ConditionTrue, "NoRestart", nil},
		{"a restart whose k3s sent READY=1", machine.K3sRestart{State: machine.K3sRestartReady}, "", nil,
			api.ConditionTrue, "Ready", nil},
		{"a restart that waits for READY=1", waiting, "", nil,
			api.ConditionFalse, "WaitingForK3s", []string{"READY=1"}},
		{"an old k3s that did not exit", stuck, "", nil,
			api.ConditionFalse, "K3sDidNotStop", []string{"4242"}},
		{"an intent file that init could not delete", machine.K3sRestart{}, notDeleted, nil,
			api.ConditionFalse, "IntentNotDeleted", []string{notDeleted}},
		{"a wait and an intent file that init could not delete", waiting, notDeleted, nil,
			api.ConditionFalse, "WaitingForK3s", []string{"READY=1", notDeleted}},
		{"an old k3s that did not exit and an intent file that init could not delete", stuck, notDeleted, nil,
			api.ConditionFalse, "K3sDidNotStop", []string{"4242", notDeleted}},
		{"facts that do not parse", machine.K3sRestart{}, "", errors.New(`strconv.Atoi: parsing "x": invalid syntax`),
			api.ConditionUnknown, "FactsUnreadable", []string{"invalid syntax"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := k3sRestartCondition(c.restart, c.intentNotDeleted, c.readErr)

			if got.Type != k3sRestartSettledCondition || got.Status != c.status || got.Reason != c.reason {
				t.Errorf("the condition is %s %s %s, want %s %s %s", got.Type, got.Status, got.Reason,
					k3sRestartSettledCondition, c.status, c.reason)
			}
			for _, want := range c.inMessage {
				if !strings.Contains(got.Message, want) {
					t.Errorf("the message is %q, want it to name %q", got.Message, want)
				}
			}
			if got.Message == "" {
				t.Error("the message is empty, want what is true now")
			}
		})
	}
}

// A k3s that has not sent READY=1, or an old k3s that does not exit,
// keeps the machine Updating, so it keeps its turn. An
// intent file that init cannot delete leaves the restart unaffected,
// so it gives no phase: a phase that is not available would count the
// machine against the budget.
func TestTheRestartReasonsGiveTheirPhase(t *testing.T) {
	cases := []struct {
		reason string
		want   api.Phase
	}{
		{"WaitingForK3s", api.PhaseUpdating},
		{"K3sDidNotStop", api.PhaseUpdating},
		{"IntentNotDeleted", api.PhaseReady},
	}
	for _, c := range cases {
		t.Run(c.reason, func(t *testing.T) {
			got := decidePhase([]api.Condition{condition(k3sRestartSettledCondition, "False", c.reason)})
			if got != c.want {
				t.Errorf("decidePhase returns %s for K3sRestartSettled False %s, want %s", got, c.reason, c.want)
			}
		})
	}
}

func TestK3sRestartSettledIsOwned(t *testing.T) {
	if !ownsCondition(k3sRestartSettledCondition) {
		t.Errorf("%s is not an owned condition type, want each pass to keep it", k3sRestartSettledCondition)
	}
	owned := ownedConditions([]api.Condition{condition(k3sRestartSettledCondition, "True", "Ready")})
	if !slices.ContainsFunc(owned, func(c api.Condition) bool { return c.Type == k3sRestartSettledCondition }) {
		t.Errorf("ownedConditions dropped %s, want it kept", k3sRestartSettledCondition)
	}
}
