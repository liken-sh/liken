package main

import (
	"fmt"

	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/machine"
)

// k3sRestartSettledCondition reports how far init got with the last
// in-place restart of k3s (machine/factsk3srestart.go). init writes the
// facts of a restart only after the new k3s sends READY=1, so the
// documents that the restart applies still show drift until then, and
// this condition tells a person why the machine stays Updating.
const k3sRestartSettledCondition = "K3sRestartSettled"

// k3sRestartCondition builds the condition from the facts. When a
// restart waits for k3s, or an old k3s does not exit, the condition
// takes that reason and not IntentNotDeleted, because the wait keeps
// the machine Updating. The message then names both faults, so a
// person still sees the intent file that init could not delete.
func k3sRestartCondition(restart machine.K3sRestart, intentNotDeleted string, readErr error) api.Condition {
	c := api.Condition{Type: k3sRestartSettledCondition}
	if readErr != nil {
		c.Status, c.Reason = api.ConditionUnknown, "FactsUnreadable"
		c.Message = "The facts of the last k3s restart cannot be read: " + readErr.Error()
		return c
	}
	intentFault := ""
	if intentNotDeleted != "" {
		intentFault = fmt.Sprintf("init could not delete a restart intent file: %s. init acts on each intent only once, and the next delete that succeeds, or the next boot, clears this", intentNotDeleted)
	}
	switch restart.State {
	case machine.K3sRestartWaiting:
		c.Status, c.Reason = api.ConditionFalse, "WaitingForK3s"
		c.Message = "init restarted k3s to apply a staged change, and the new k3s has not sent READY=1, so init has not written the facts of the restart"
	case machine.K3sRestartDidNotStop:
		c.Status, c.Reason = api.ConditionFalse, "K3sDidNotStop"
		c.Message = fmt.Sprintf("The old k3s (pid %d) did not exit within %s of SIGKILL, and init waits for it to exit before it starts the new k3s. A reboot of the machine clears this", restart.StuckPID, machine.K3sKillDeadline)
	default:
		if intentFault != "" {
			c.Status, c.Reason = api.ConditionFalse, "IntentNotDeleted"
			c.Message = intentFault
			return c
		}
		c.Status = api.ConditionTrue
		if restart.State == machine.K3sRestartReady {
			c.Reason = "Ready"
			c.Message = "The k3s of the last restart sent READY=1, and init wrote the facts of the restart"
		} else {
			c.Reason = "NoRestart"
			c.Message = "This boot has not restarted k3s"
		}
		return c
	}
	if intentFault != "" {
		c.Message += ". Also, " + intentFault
	}
	return c
}

// readK3sRestartCondition reads the restart facts from the facts tree
// and builds the condition.
func readK3sRestartCondition(tree machine.FactsTree) api.Condition {
	restart, err := tree.ReadK3sRestart()
	intentNotDeleted, intentErr := tree.ReadRestartIntentNotDeleted()
	if err == nil {
		err = intentErr
	}
	return k3sRestartCondition(restart, intentNotDeleted, err)
}
