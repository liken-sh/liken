package main

import (
	"io"
	"os"
	"os/exec"
	"time"
)

// A descendant can inherit the pipe and keep it open across a restart.
const k3sDrainDeadline = time.Second

type k3sOutput struct {
	pipe io.ReadCloser
	done chan struct{}
}

// The reaper collects the exit status, so init cannot use cmd.Wait
// to join the copier that os/exec would start for an io.Writer.
func startWithK3sOutput(cmd *exec.Cmd, logf io.WriteCloser, console io.Writer) (*k3sOutput, error) {
	r, w, err := os.Pipe()
	if err != nil {
		logf.Close()
		return nil, err
	}
	defer w.Close()
	cmd.Stdout, cmd.Stderr = w, w
	if err := deaths.start(cmd); err != nil {
		r.Close()
		logf.Close()
		return nil, err
	}
	return teeOutput(r, logf, console), nil
}

// Only the copier rotates or closes the log, even if a blocked write
// outlasts the supervisor's deadline.
func teeOutput(pipe io.ReadCloser, logf io.WriteCloser, console io.Writer) *k3sOutput {
	out := &k3sOutput{pipe: pipe, done: make(chan struct{})}
	go func() {
		defer close(out.done)
		defer pipe.Close()
		defer logf.Close()
		dest := io.MultiWriter(logf, &lineWriter{dest: console, prefix: "k3s | "})
		_, _ = io.Copy(dest, pipe)
	}()
	return out
}

func (out *k3sOutput) drain() {
	select {
	case <-out.done:
	case <-time.After(k3sDrainDeadline):
		out.pipe.Close()
	}
}
