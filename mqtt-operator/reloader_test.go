package main

// The reloader container's command, as the kubelet runs it.

import (
	"strings"
	"testing"
	"testing/synctest"
)

// expandLikeTheKubelet applies the kubelet's variable expansion to one
// argument of a container's command, for a container with no env: "$$"
// becomes "$", and "$(NAME)" stays as it is because no variable has
// that name. Docker does no such expansion, so a script that runs
// correctly in Docker can still run differently in a pod.
func expandLikeTheKubelet(argument string) string {
	var out strings.Builder
	for i := 0; i < len(argument); i++ {
		if argument[i] == '$' && i+1 < len(argument) && argument[i+1] == '$' {
			out.WriteByte('$')
			i++
			continue
		}
		out.WriteByte(argument[i])
	}
	return out.String()
}

func TestTheReloaderRunsItsScriptAsWrittenAfterTheKubeletsExpansion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		statefulSet, _, _ := storedBroker(t, w, managedBroker("bus"))
		var command []string
		for _, container := range statefulSet.Spec.Template.Spec.Containers {
			if container.Name == reloaderContainer {
				command = container.Command
			}
		}
		if len(command) < 3 {
			t.Fatalf("the reloader's command is %q, want /bin/sh -c and the script", command)
		}
		if got := expandLikeTheKubelet(command[2]); got != reloaderScript {
			t.Errorf("after the kubelet's expansion, the reloader runs a script that differs from reloaderScript:\n%s", got)
		}
	})
}

// The script waits until Mosquitto handles SIGHUP before it sends one.
// SIGHUP is signal 1, so it is the lowest bit of the SigCgt mask in
// /proc.
func TestTheReloaderChecksTheSIGHUPBitOfMosquittosSignalMask(t *testing.T) {
	if !strings.Contains(reloaderScript, "$((0x$caught & 1))") {
		t.Errorf("the script does not test bit 0 of SigCgt, the bit of SIGHUP")
	}
}
