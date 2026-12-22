package main

// The hook that lets a consumer's container use realtime priority.
//
// PipeWire's client library runs a thread that must finish its work in
// each cycle of the graph. It gives that thread the priority SCHED_FIFO
// 83 when the process's RLIMIT_RTPRIO allows it, and otherwise the
// thread waits for a busy CPU like any other. A pod has no field for the
// limit, so the container runtime runs this program for each container
// that has a device of a DeviceClass with the realtime parameter. A
// limit survives an exec, so the container's program and its children
// inherit it.
//
// The runtime runs the program as root on the machine, outside every
// container. It is a createRuntime hook: the container's process exists
// by then, and its program has not started. Keep the program to this one
// system call.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"golang.org/x/sys/unix"
)

const allowRealtimeMode = "allow-realtime"

// clientPriority is the realtime priority that PipeWire's client library
// asks for by default. PipeWire's own thread has 88, so a client cannot
// hold it up.
const clientPriority = 83

// allowRealtime sets the soft and the hard limit of the container's
// process. It returns nothing, so that the program always exits with 0,
// because the runtime refuses to start the container after any other
// code. The container then runs at normal priority.
//
// runc discards what a hook prints when the hook exits with 0. The line
// on stderr is for a person who runs the program by hand, and for a
// runtime that logs it.
func allowRealtime(state io.Reader, stderr io.Writer, prlimit func(pid, resource int, limit, old *unix.Rlimit) error) {
	pid, err := containerProcess(state)
	if err == nil {
		err = prlimit(pid, unix.RLIMIT_RTPRIO, &unix.Rlimit{Cur: clientPriority, Max: clientPriority}, nil)
		if err != nil {
			err = fmt.Errorf("setting RLIMIT_RTPRIO of process %d: %w", pid, err)
		}
	}
	if err != nil {
		fmt.Fprintf(stderr, "%s: the container starts without realtime priority: %v\n", DriverName, err)
	}
}

// containerProcess returns the process id in the state that the runtime
// writes to a hook's standard input. The runtime's state.pid is the id
// on the machine, where the hook runs too. A missing id is an error,
// because prlimit reads 0 as the calling process.
func containerProcess(state io.Reader) (int, error) {
	var container struct {
		PID int `json:"pid"`
	}
	if err := json.NewDecoder(state).Decode(&container); err != nil {
		return 0, fmt.Errorf("reading the container's state: %w", err)
	}
	if container.PID <= 0 {
		return 0, errors.New("the container's state has no process id")
	}
	return container.PID, nil
}
