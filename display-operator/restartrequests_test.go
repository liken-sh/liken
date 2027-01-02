package main

import (
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	corev1 "k8s.io/api/core/v1"
)

// The compositor's first process looks for the file when weston ends, so
// the file must be there before the signal.
func TestTheRequestIsThereBeforeTheSignal(t *testing.T) {
	requests := restartRequests(t.TempDir())
	var sent []syscall.Signal
	plugin := &draPlugin{
		restartRequests: requests,
		signal: func(pid int, signal syscall.Signal) error {
			if !requests.exists(pid) {
				t.Errorf("pid %d got a signal with no restart request file", pid)
			}
			sent = append(sent, signal)
			return nil
		},
	}

	if err := plugin.endCompositor(14, syscall.SIGTERM); err != nil {
		t.Fatalf("ending the compositor: %v", err)
	}

	if !slices.Equal(sent, []syscall.Signal{syscall.SIGTERM}) {
		t.Errorf("the compositor got %v, want one SIGTERM", sent)
	}
	if left, err := os.ReadDir(string(requests)); err != nil || len(left) != 1 || left[0].Name() != "14" {
		t.Errorf("the restart request files are %v (%v), want one named 14", left, err)
	}
}

func TestAnEndThatFindsNoProcessLeavesNoRequestFile(t *testing.T) {
	requests := restartRequests(t.TempDir())
	plugin := &draPlugin{
		restartRequests: requests,
		signal:          func(int, syscall.Signal) error { return os.ErrProcessDone },
	}

	if err := plugin.endCompositor(14, syscall.SIGTERM); err == nil {
		t.Fatal("endCompositor returned no error for a process that was gone, want one")
	}
	if requests.exists(14) {
		t.Error("the restart request file for a process that was gone remains, want none")
	}
}

func TestEndingTheCompositorsReportsThatItFoundNone(t *testing.T) {
	cases := []struct {
		name    string
		running []int
		signal  error
	}{
		{"no compositor runs", nil, nil},
		{"every compositor exited before the signal", []int{14}, os.ErrProcessDone},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			plugin := &draPlugin{
				compositors:     func() []int { return c.running },
				signal:          func(int, syscall.Signal) error { return c.signal },
				restartRequests: restartRequests(t.TempDir()),
			}

			if err := plugin.endCompositors(syscall.SIGTERM); err == nil {
				t.Fatal("endCompositors returned no error when it ended no compositor, want one")
			}
		})
	}
}

// display-compositor reads the request at the path that is in its own
// source. With another path, each planned restart would end the container.
func TestTheWestonContainerReadsTheRestartRequests(t *testing.T) {
	containers := daemonSetIn(t, "deploy/operator.yaml").Spec.Template.Spec.InitContainers
	at := slices.IndexFunc(containers, func(container corev1.Container) bool { return container.Name == compositorContainer })
	if at < 0 {
		t.Fatalf("the DaemonSet has no container %s", compositorContainer)
	}
	weston := containers[at]
	if !slices.Equal(weston.Command, []string{"/display-compositor"}) || len(weston.Args) != 0 {
		t.Errorf("the container runs %q %q, want /display-compositor", weston.Command, weston.Args)
	}
	source, err := os.ReadFile("compositor/src/lib.rs")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{restartRequestsPath, westonConfigPath} {
		if !strings.Contains(string(source), strconv.Quote(path)) {
			t.Errorf("display-compositor does not read %s", path)
		}
	}
}
