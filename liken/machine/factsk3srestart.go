package machine

// Init restarts k3s in place to apply a staged change that needs no
// reboot (cluster/changes.go). The restart ends when the new k3s sends
// READY=1 on its notify socket. These facts tell machine-operator how
// far the last restart got. machine-operator sets its K3sRestartSettled
// condition from them, and the condition keeps the machine's phase
// Updating until the new k3s sends READY=1. cluster-operator does not
// end the turn of a machine that is Updating.
//
// The facts are not part of MachineStatus. The condition reports them,
// and its message includes the pid of a k3s that did not stop and the
// error of a delete that failed, so a status field would only repeat
// the message. Each file has its own owner, as the table
// in factstree.go lists, so the supervisor and the intent watch never
// replace each other's facts.

import (
	"strconv"
	"time"
)

// K3sKillDeadline is how long init waits for k3s to exit after it
// sends SIGKILL. When k3s has not exited by then, init records
// K3sRestartDidNotStop. machine-operator states the deadline in the
// message of the condition, so both programs read it from here.
const K3sKillDeadline = 30 * time.Second

// K3sRestartState says how far the last in-place restart of k3s got.
// The empty state means that this boot has not restarted k3s.
type K3sRestartState string

const (
	// K3sRestartWaiting means that init started the new k3s and has
	// not received READY=1 from it. Until then, init writes none of
	// the facts of the restart, so the operator still sees drift.
	K3sRestartWaiting K3sRestartState = "WaitingForK3s"
	// K3sRestartReady means that the k3s of the last restart sent
	// READY=1 and init wrote the facts of the restart.
	K3sRestartReady K3sRestartState = "Ready"
	// K3sRestartDidNotStop means that the old k3s did not exit by the
	// deadline after SIGKILL, and init waits for it to exit before it
	// starts the new one.
	K3sRestartDidNotStop K3sRestartState = "K3sDidNotStop"
)

// K3sRestart is the state of the last in-place restart of k3s.
type K3sRestart struct {
	State K3sRestartState
	// StuckPID is the pid of the old k3s while State is
	// K3sRestartDidNotStop, and zero otherwise.
	StuckPID int
}

// WriteK3sRestart writes the state of the last restart. The
// supervisor is its only writer. State and pid are one record, so a
// reader never sees the pid of one state with another state.
func (t FactsTree) WriteK3sRestart(r K3sRestart) error {
	pid := ""
	if r.StuckPID != 0 {
		pid = strconv.Itoa(r.StuckPID)
	}
	return t.report(t.writeRecordFact("k3sRestart/state", [][2]string{
		{"state", string(r.State)},
		{"stuckPid", pid},
	}))
}

// ReadK3sRestart reads the state of the last restart. A missing file
// reads as the empty state, which a boot that has not restarted k3s
// leaves.
func (t FactsTree) ReadK3sRestart() (K3sRestart, error) {
	record, err := t.readRecordFact("k3sRestart/state")
	if err != nil || record == nil {
		return K3sRestart{}, err
	}
	r := K3sRestart{State: K3sRestartState(record["state"])}
	if raw := record["stuckPid"]; raw != "" {
		if r.StuckPID, err = strconv.Atoi(raw); err != nil {
			return K3sRestart{}, err
		}
	}
	return r, nil
}

// WriteRestartIntentNotDeleted writes the error of the last restart
// intent file that init could not delete, or removes the fact when
// the last delete succeeded. The intent watch is its only writer.
func (t FactsTree) WriteRestartIntentNotDeleted(deleteError string) error {
	return t.report(t.writeFact("k3sRestart/intentNotDeleted", deleteError))
}

// ReadRestartIntentNotDeleted reads the error that
// WriteRestartIntentNotDeleted wrote, or the empty string when the
// last delete succeeded.
func (t FactsTree) ReadRestartIntentNotDeleted() (string, error) {
	return t.readFact("k3sRestart/intentNotDeleted")
}

// WriteRestartProtocol tells the operator that init keeps each request
// visible until it has published the replacement's running configuration.
func (t FactsTree) WriteRestartProtocol() error {
	return t.report(t.writeFact("boot/restartProtocol", "1"))
}

// ReadRestartProtocol returns an empty string on older hosts.
func (t FactsTree) ReadRestartProtocol() (string, error) {
	return t.readFact("boot/restartProtocol")
}
