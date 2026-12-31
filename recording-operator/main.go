// recording-operator records the sessions of a studio. For each
// Recording, it runs one recorder on the machine that has the audio
// interface, and moves the finished files to the archive when the session
// ends. With the argument control, it is the part of a Recorder's screen
// that reads the keyboard, with the argument tuner, it finds the pitch of what
// people play, and with the argument follow-clock, it tells the conductor of a
// MidiClock what its Recorder says. With the argument name-chords, it writes the
// chords of a session into the archive.
package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
	// The image has no time zone files, so the program carries them for
	// spec.timeZone.
	_ "time/tzdata"

	"k8s.io/client-go/rest"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/election"
	"github.com/liken-sh/liken/kubernetes/informer"
)

// The Deployment sets these from the downward API. The election creates
// the Lease in the pod's namespace, and uses the pod name as the start of
// this process's holder identity in it.
const (
	podNameVariable      = "POD_NAME"
	podNamespaceVariable = "POD_NAMESPACE"
)

func main() {
	command := operate
	switch {
	case len(os.Args) == 2 && os.Args[1] == controlCommand:
		command = runControl
	case len(os.Args) > 1 && os.Args[1] == tunerCommand:
		command = runTuner
	case len(os.Args) > 1 && os.Args[1] == chordsCommand:
		command = runChords
	case len(os.Args) == 2 && os.Args[1] == followClockCommand:
		command = runFollowClock
	case len(os.Args) > 1 && os.Args[1] == nameChordsCommand:
		os.Exit(runNameChords(os.Args[2:], terminationLog, os.Stdout, os.Stderr))
	}
	if err := command(); err != nil {
		fmt.Fprintf(os.Stderr, "recording-operator: %v\n", err)
		os.Exit(1)
	}
}

// operate builds the in-cluster clients and runs the operator's
// process (leader.go). On SIGTERM the process finishes the object in
// progress, closes its connections, and releases the Lease.
func operate() error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()

	name, namespace := os.Getenv(podNameVariable), os.Getenv(podNamespaceVariable)
	if name == "" || namespace == "" {
		return fmt.Errorf("%s and %s must be set", podNameVariable, podNamespaceVariable)
	}
	client, err := apiclient.InCluster(apiclient.InClusterOptions{Timeout: election.RequestTimeout})
	if err != nil {
		return fmt.Errorf("building the API client: %w", err)
	}
	watcher, err := informer.InCluster()
	if err != nil {
		return fmt.Errorf("building the watch client: %w", err)
	}
	lease, err := rest.InClusterConfig()
	if err != nil {
		return fmt.Errorf("reading the in-cluster configuration for the Lease: %w", err)
	}
	return process{
		client:    client.WithWaitContext(ctx),
		watcher:   watcher,
		lease:     lease,
		transport: recorderTransport(),
		pod:       name,
		namespace: namespace,
		report:    func(line string) { fmt.Fprintf(os.Stderr, "recording-operator: %s\n", line) },
		exit:      os.Exit,
	}.operate(ctx)
}

// runControl builds the in-cluster clients and runs control (control.go) in
// the pod of a Recorder's screen.
func runControl() error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()

	recorder, namespace := os.Getenv(recorderNameVariable), os.Getenv(podNamespaceVariable)
	if recorder == "" || namespace == "" {
		return fmt.Errorf("%s and %s must be set", recorderNameVariable, podNamespaceVariable)
	}
	client, err := apiclient.InCluster(apiclient.InClusterOptions{Timeout: pressTimeout})
	if err != nil {
		return fmt.Errorf("building the API client: %w", err)
	}
	watcher, err := informer.InCluster()
	if err != nil {
		return fmt.Errorf("building the watch client: %w", err)
	}
	listener, err := net.Listen("tcp", screenAddress)
	if err != nil {
		return fmt.Errorf("listening for the screen: %w", err)
	}
	c := newControl(client, recorderTransport(), openKeyboards, namespace, recorder, func(line string) {
		fmt.Fprintf(os.Stderr, "recording-operator control: %s\n", line)
	})
	patient := recorderTransport()
	patient.ResponseHeaderTimeout = soundsPatience
	c.patient = patient
	go func() {
		if err := c.serve(ctx, listener); err != nil {
			fmt.Fprintf(os.Stderr, "recording-operator control: serving the screen: %v\n", err)
			os.Exit(1)
		}
	}()
	c.run(ctx, watcher)
	return nil
}

// runTuner runs the tuner (tunerprogram.go) in a pod of its own.
func runTuner() error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()

	wish, err := readSoundArguments(tunerCommand, os.Args[2:])
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", fmt.Sprintf(":%d", statePort))
	if err != nil {
		return fmt.Errorf("listening for the screen: %w", err)
	}
	return newTunerProgram(ctx, wish, clusterAudio(), func(line string) {
		fmt.Fprintf(os.Stderr, "recording-operator tuner: %s\n", line)
	}).serve(listener)
}

// runChords runs the chord finder (chordsprogram.go) in a pod of its own.
func runChords() error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()

	wish, err := readSoundArguments(chordsCommand, os.Args[2:])
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", fmt.Sprintf(":%d", statePort))
	if err != nil {
		return fmt.Errorf("listening for the screen: %w", err)
	}
	return newChordsProgram(ctx, wish, clusterAudio(), recorderTransport(), func(line string) {
		fmt.Fprintf(os.Stderr, "recording-operator chords: %s\n", line)
	}).serve(listener)
}

// runFollowClock runs follow-clock (followclock.go) in the pod of a conductor.
func runFollowClock() error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()

	recorder, namespace := os.Getenv(recorderNameVariable), os.Getenv(podNamespaceVariable)
	if recorder == "" || namespace == "" {
		return fmt.Errorf("%s and %s must be set", recorderNameVariable, podNamespaceVariable)
	}
	watcher, err := informer.InCluster()
	if err != nil {
		return fmt.Errorf("building the watch client: %w", err)
	}
	listener, err := net.Listen("tcp", fmt.Sprintf(":%d", statePort))
	if err != nil {
		return fmt.Errorf("listening for the operator: %w", err)
	}
	return newClockFollower(dialConductor, func(line string) {
		fmt.Fprintf(os.Stderr, "recording-operator follow-clock: %s\n", line)
	}).run(ctx, watcher, namespace, recorder, listener)
}

// recorderTransport connects to the recorders' pods. The deadlines bound
// only the connection and the headers, because the body is a stream that
// lasts as long as the session.
func recorderTransport() *http.Transport {
	return &http.Transport{
		DialContext:           (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
		ResponseHeaderTimeout: 10 * time.Second,
		DisableKeepAlives:     true,
	}
}
