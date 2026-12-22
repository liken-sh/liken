package main

import (
	"bytes"
	"math"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

type limitCall struct {
	PID      int
	Resource int
	Limit    unix.Rlimit
}

// The kernel lets only a privileged process raise a limit, so the test
// records the call that the hook makes.
func TestTheHookRaisesTheLimitOfTheContainersProcess(t *testing.T) {
	// The state that runc 1.5.3 writes to a createRuntime hook.
	const state = `{"ociVersion": "1.3.0", "id": "recorder", "status": "creating", "pid": 4711,
	  "bundle": "/run/k3s/containerd/recorder", "annotations": {"io.kubernetes.cri.container-type": "container"}}`
	var calls []limitCall
	var stderr bytes.Buffer

	allowRealtime(strings.NewReader(state), &stderr, func(pid, resource int, limit, _ *unix.Rlimit) error {
		calls = append(calls, limitCall{PID: pid, Resource: resource, Limit: *limit})
		return nil
	})

	want := []limitCall{{PID: 4711, Resource: unix.RLIMIT_RTPRIO, Limit: unix.Rlimit{Cur: 83, Max: 83}}}
	if !reflect.DeepEqual(calls, want) {
		t.Errorf("the hook set %+v, want %+v", calls, want)
	}
	if stderr.Len() != 0 {
		t.Errorf("the hook wrote %q, want nothing", stderr.String())
	}
}

// allowRealtime returns after each of these errors, so the hook exits
// with 0 and the container starts. The calls go to the real kernel.
func TestTheHookReportsAnErrorInOneLine(t *testing.T) {
	cases := []struct {
		name  string
		state string
		want  string
	}{
		{name: "no state", state: "", want: "reading the container's state"},
		{name: "a state that is not JSON", state: "pid 4711", want: "reading the container's state"},
		// prlimit takes the process id 0 as the calling process, so the
		// hook would raise its own limit and report nothing.
		{name: "a state with no process", state: `{"id": "recorder"}`, want: "no process id"},
		{name: "a negative process id", state: `{"pid": -1}`, want: "no process id"},
		{
			// The kernel gives no process an id this high.
			name:  "a process that has ended",
			state: `{"pid": ` + strconv.Itoa(math.MaxInt32) + `}`,
			want:  "no such process",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var stderr bytes.Buffer
			allowRealtime(strings.NewReader(c.state), &stderr, unix.Prlimit)
			line := stderr.String()
			if !strings.Contains(line, c.want) {
				t.Errorf("the hook wrote %q, want it to contain %q", line, c.want)
			}
			if strings.Count(line, "\n") != 1 || !strings.HasSuffix(line, "\n") {
				t.Errorf("the hook wrote %q, want one line", line)
			}
		})
	}
}
