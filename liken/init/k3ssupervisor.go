package main

// The k3s supervisor runs k3s, starts it again when it exits, and
// carries out the reboot and restart intents that the intent watch
// sends (reboot.go). Kubernetes orders and restarts everything above
// k3s, so init needs no service manager.
//
// k3s tells init when it is ready with the service readiness protocol
// of systemd: it sends READY=1 on the socket that NOTIFY_SOCKET names
// (readiness.go). init writes the facts of a restart only when the k3s
// that the restart started sends READY=1 (restart.go).
// machine-operator ends the restart's turn when it reads those facts,
// so the turn lasts until the new k3s is ready.

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"time"

	"golang.org/x/sys/unix"

	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/cluster"
	"github.com/liken-sh/liken/liken/machine"
)

// k3sProcess is one k3s process that the supervisor started. Tests
// give the supervisor a fake, so that it runs in a synctest bubble,
// where a real child process would stop the bubble's clock.
type k3sProcess interface {
	pid() int
	// signal sends a signal through the process handle, which holds a
	// pidfd. After the reaper collects the process, the signal returns
	// os.ErrProcessDone, and does not reach another process that
	// reuses the pid.
	signal(os.Signal) error
	// died receives the exit status that the reaper collects.
	died() <-chan unix.WaitStatus
	// release frees the process handle and drains the output pipe.
	release()
}

// The deadlines of stopK3s. k3s gets 30 seconds to stop on SIGTERM,
// and then SIGKILL. A process in uninterruptible sleep, such as on
// hung storage, does not end on SIGKILL, so the wait after it has a
// deadline too. Without it, a requested reboot would never reach the
// reboot syscall.
const (
	k3sStopGrace    = 30 * time.Second
	k3sKillDeadline = machine.K3sKillDeadline
)

// k3sSupervisor holds what superviseK3s needs. Tests replace its
// function fields with fakes.
type k3sSupervisor struct {
	reboots        <-chan machine.RebootIntent
	restarts       <-chan restartRequest
	networkChanges <-chan []*connection
	offline        bool
	retryNetwork   <-chan time.Time
	pendingNetwork []*connection
	// ready receives the pid of each process that sends READY=1.
	ready     <-chan int
	restarter *restartState
	tree      machine.FactsTree

	start func() (k3sProcess, error)
	// reboot never returns in production.
	reboot func(machine.RebootIntent)
	// firstReady runs once, at the first READY=1 of the boot.
	firstReady func()
	// oneShot powers the machine off at the first exit of k3s.
	oneShot bool

	// waiting is true from the start of a restart until the k3s that
	// the restart started sends READY=1.
	waiting       bool
	restartResult chan<- error
	retryFacts    <-chan time.Time
	// readied is true after the first READY=1 of the boot.
	readied bool
}

// superviseK3s runs k3s and starts it again whenever it exits. While
// it waits, it also handles reboot requests from the operator and
// restart requests. A restart request applies staged changes that k3s
// reads only at start (cluster/changes.go): superviseK3s stops k3s
// with SIGTERM and starts it again while the machine stays up. The
// containerd shims keep the containers running while k3s is down, so
// the pods stay up too. superviseK3s returns only on a one-shot boot.
//
// `apply` runs while k3s still serves, so the new configuration is
// written before k3s stops. It returns false for a request that
// changes nothing, such as a duplicate, and k3s keeps running. A
// restart starts k3s again at once, with no backoff and no one-shot
// check, because those exist for k3s failures.
//
// `removeQueuedRetractions` runs after a restart stops k3s and before
// it starts again. It deletes the queued manifest files of a removed
// feature while k3s cannot act on the deletion
// (retractFeatureManifests gives the reason).
//
// When k3s exits on its own, superviseK3s starts it again after a
// backoff, so a k3s that crashes at once does not flood the console.
// The backoff waits in the same select as the request channels, so a
// request during the wait takes effect at once. A restart that waits
// for READY=1 stays pending across such an exit. The next k3s runs the
// same configuration, so its READY=1 completes the restart.
//
// With the `liken.oneshot` boot parameter, the first exit of k3s
// powers the machine off, so QEMU exits with the whole boot on the
// console, for debugging and for automated test runs. A reboot request
// still works, and under QEMU's -no-reboot flag it is a clean exit.
func superviseK3s(role api.Role, reboots <-chan machine.RebootIntent,
	restarts <-chan restartRequest, ready <-chan int, restarter *restartState,
	tree machine.FactsTree, firstReady func(), networkChanges <-chan []*connection) {
	s := &k3sSupervisor{
		networkChanges: networkChanges, reboots: reboots, restarts: restarts, ready: ready,
		restarter: restarter, tree: tree,
		start:      func() (k3sProcess, error) { return startK3s(role) },
		reboot:     rebootMachine,
		firstReady: firstReady,
		oneShot:    bootParam("liken.oneshot"),
	}
	s.run(context.Background())
}

// k3sOutcome is how the supervision of one k3s process ended.
type k3sOutcome int

const (
	// k3sExited means that k3s exited on its own.
	k3sExited k3sOutcome = iota
	// k3sRestarted means that a restart stopped k3s to start it again.
	k3sRestarted
	// k3sEnded means that the supervisor stops: the machine reboots,
	// or a test cancelled the context.
	k3sEnded
)

// run is the loop of superviseK3s. It returns when ctx ends, after a
// reboot in a test, or on a one-shot boot.
func (s *k3sSupervisor) run(ctx context.Context) {
	backoff := time.Second
	for {
		for s.offline {
			select {
			case <-ctx.Done():
				return
			case intent := <-s.reboots:
				s.reboot(intent)
				return
			case conns := <-s.networkChanges:
				s.updateNetwork(conns)
			case <-s.retryNetwork:
				s.updateNetwork(s.pendingNetwork)
			case <-s.ready:
			}
		}
		// Recovery can queue a reboot before supervision takes over.
		// Starting a child first would delay the reset through its stop.
		select {
		case <-ctx.Done():
			return
		case intent := <-s.reboots:
			s.reboot(intent)
			return
		default:
		}
		// A lease can change while the old child is stopping. Consume
		// the newest snapshot before starting its replacement.
		select {
		case conns := <-s.networkChanges:
			s.updateNetwork(conns)
			continue
		default:
		}
		started := time.Now()
		var p k3sProcess
		err := s.restarter.repairBootConfig()
		if err == nil {
			err = s.restarter.prepareFluxLaunch()
		}
		if err == nil {
			p, err = s.start()
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "liken: k3s: %v\n", err)
		} else {
			switch s.supervise(ctx, p) {
			case k3sEnded:
				return
			case k3sRestarted:
				continue // skips the one-shot check and the backoff
			}
		}
		if s.oneShot {
			postMortem()
			fmt.Println("liken: one-shot boot, not restarting k3s; powering off")
			powerOff()
			return
		}

		// A k3s that ran for more than a minute resets the backoff to one
		// second. Otherwise the backoff doubles up to 32 seconds.
		// withJitter adds up to half of the backoff to each wait, so at
		// the cap init waits 32 to 48 seconds, and a k3s with a broken
		// configuration still starts again more than once a minute.
		if time.Since(started) > time.Minute {
			backoff = time.Second
		} else if backoff < 30*time.Second {
			backoff *= 2
		}
		delay := withJitter(backoff)
		fmt.Printf("liken: restarting k3s in %s\n", delay.Round(time.Millisecond))
		if !s.waitOut(ctx, delay) {
			return
		}
	}
}

// Stop the child while the machine has no address or its settings
// still name an expired address. Neither recovery needs the API.
func (s *k3sSupervisor) updateNetwork(conns []*connection) bool {
	changed, err := s.restarter.readdress(conns)
	s.offline = err != nil || !anyAddressed(conns)
	s.pendingNetwork, s.retryNetwork = nil, nil
	if err != nil {
		fmt.Fprintf(os.Stderr, "liken: writing k3s settings after address change: %v\n", err)
		s.pendingNetwork = conns
		s.retryNetwork = time.After(10 * time.Second)
	}
	return changed
}

// waitOut waits out the backoff while k3s is down. It returns false
// when the supervisor stops.
func (s *k3sSupervisor) waitOut(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return false
		case <-timer.C:
			return true
		case intent := <-s.reboots:
			s.reboot(intent) // k3s has already exited
			return false
		case conns := <-s.networkChanges:
			if s.updateNetwork(conns) {
				return true
			}
		case intent := <-s.restartRequests():
			// k3s is already down, so a restart that applies a change
			// starts it without waiting out the backoff. An intent that
			// applies nothing keeps the backoff so repeated requests
			// cannot start a crashing k3s again and again with no wait.
			if !s.applyRestart(intent) {
				continue
			}
			s.restarter.removeQueuedRetractions()
			return true
		case <-s.ready:
			// READY=1 from the k3s that exited. It completes no
			// restart, because that k3s no longer runs.
		}
	}
}

// supervise waits on one running k3s until it exits, a reboot stops
// it, or a restart stops it to start it again.
func (s *k3sSupervisor) supervise(ctx context.Context, p k3sProcess) k3sOutcome {
	// If this child exits before publication succeeds, the next child
	// has to report its own readiness before it can finish the restart.
	defer func() { s.retryFacts = nil }()
	for {
		select {
		case <-ctx.Done():
			return k3sEnded
		case status := <-p.died():
			p.release()
			fmt.Printf("liken: k3s exited (%s)\n", describeExit(status))
			return k3sExited
		case <-s.retryFacts:
			s.finishRestart()
			continue
		case pid := <-s.ready:
			s.readyFrom(pid, p)
			continue
		case intent := <-s.reboots:
			// When k3s does not stop, stopK3s prints it, and the
			// reboot continues, because rebooting the machine ends
			// every process.
			stopK3s(p)
			// rebootMachine unmounts clusterState, and the open log
			// file there would make the unmount fail with EBUSY.
			p.release()
			s.reboot(intent)
			return k3sEnded
		case conns := <-s.networkChanges:
			if !s.updateNetwork(conns) {
				continue
			}
			fmt.Println("liken: restarting k3s after a network address change")
		case intent := <-s.restartRequests():
			if !s.applyRestart(intent) {
				continue
			}
			fmt.Println("liken: restarting k3s to apply the staged changes")
		}
		if !stopK3s(p) && !s.awaitStuck(ctx, p) {
			return k3sEnded
		}
		s.restarter.removeQueuedRetractions()
		p.release()
		return k3sRestarted
	}
}

func (s *k3sSupervisor) restartRequests() <-chan restartRequest {
	if s.waiting {
		return nil
	}
	return s.restarts
}

// applyRestart applies a restart intent, and reports whether k3s must
// restart. When it must, applyRestart writes the restart state
// WaitingForK3s to the facts. The state stays WaitingForK3s until the
// new k3s sends READY=1, except while the old k3s does not exit after
// SIGKILL: awaitStuck writes K3sDidNotStop then, and WaitingForK3s
// again when the old k3s exits.
func (s *k3sSupervisor) applyRestart(request restartRequest) bool {
	restart, err := s.restarter.apply(request.RestartIntent)
	if !restart {
		request.result <- err
		return false
	}
	s.restartResult = request.result
	s.waiting = true
	s.tree.WriteK3sRestart(machine.K3sRestart{State: machine.K3sRestartWaiting})
	return true
}

// readyFrom handles READY=1 from pid. It acts only on READY=1 from the
// k3s that the supervisor runs at that moment. An earlier k3s can send
// READY=1 late. A process that k3s starts before it clears
// NOTIFY_SOCKET inherits the variable, and can send READY=1 too.
func (s *k3sSupervisor) readyFrom(pid int, p k3sProcess) {
	if pid != p.pid() {
		fmt.Printf("liken: ignoring READY=1 from pid %d, which is not the running k3s (pid %d)\n", pid, p.pid())
		return
	}
	fmt.Printf("liken: k3s (pid %d) is ready\n", pid)
	if !s.readied {
		s.readied = true
		if s.firstReady != nil {
			s.firstReady()
		}
	}
	if s.waiting && fault == "restart-never-ready" {
		fmt.Println("liken: fault injection: ignoring READY=1 after a restart, so the restart never finishes")
		return
	}
	s.finishRestart()
}

func (s *k3sSupervisor) finishRestart() {
	var err error
	if s.waiting {
		err = s.restarter.complete()
	}
	flux := &s.restarter.flux
	if err == nil && flux.launchID != "" {
		err = s.tree.WriteFluxSyncTransfer(machine.FluxSyncAck{ID: flux.launchID, BootID: flux.bootID})
		if err == nil {
			flux.launchID = ""
		}
	}
	if err == nil && s.waiting {
		err = s.tree.WriteK3sRestart(machine.K3sRestart{State: machine.K3sRestartReady})
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "liken: retrying publication of the restart in 10s: %v\n", err)
		s.retryFacts = time.After(10 * time.Second)
		return
	}
	s.waiting, s.retryFacts = false, nil
	// A stuck k3s also enters WaitingForK3s after an address change.
	// Only an operator request has an intent to acknowledge.
	if s.restartResult != nil {
		s.restartResult <- nil
		s.restartResult = nil
	}
}

// awaitStuck waits for a k3s that did not exit by the deadline after
// SIGKILL, and reports whether it exited. The supervisor never starts
// a second k3s beside it, because the two would share the data
// directory and the ports. A storage hang often clears in a minute or
// two, so the wait has no deadline. A person who does not want to wait
// reboots the machine, and a reboot intent is still carried out.
// Restart intents wait until the old k3s exits, because a restart
// has to stop the same process.
func (s *k3sSupervisor) awaitStuck(ctx context.Context, p k3sProcess) bool {
	s.tree.WriteK3sRestart(machine.K3sRestart{State: machine.K3sRestartDidNotStop, StuckPID: p.pid()})
	fmt.Fprintf(os.Stderr, "liken: init waits for the old k3s (pid %d) to exit before it starts k3s again\n", p.pid())
	for {
		select {
		case <-ctx.Done():
			return false
		case status := <-p.died():
			fmt.Printf("liken: the old k3s exited (%s), so init starts k3s again\n", describeExit(status))
			s.waiting = true
			s.tree.WriteK3sRestart(machine.K3sRestart{State: machine.K3sRestartWaiting})
			return true
		case intent := <-s.reboots:
			p.release()
			s.reboot(intent)
			return false
		case <-s.ready:
		}
	}
}

// stopK3s sends SIGTERM to k3s and waits for the reaper's status. It
// sends SIGKILL after k3sStopGrace, and gives up k3sKillDeadline after
// that. It reports whether k3s exited.
func stopK3s(p k3sProcess) bool {
	fmt.Printf("liken: stopping k3s (pid %d)\n", p.pid())
	_ = p.signal(unix.SIGTERM)
	select {
	case status := <-p.died():
		fmt.Printf("liken: k3s exited (%s)\n", describeExit(status))
		return true
	case <-time.After(k3sStopGrace):
	}
	fmt.Fprintf(os.Stderr, "liken: k3s ignored SIGTERM for %s; killing it\n", k3sStopGrace)
	_ = p.signal(unix.SIGKILL)
	select {
	case status := <-p.died():
		fmt.Printf("liken: k3s exited (%s)\n", describeExit(status))
		return true
	case <-time.After(k3sKillDeadline):
		fmt.Fprintf(os.Stderr, "liken: k3s (pid %d) did not exit %s after SIGKILL. A process in uninterruptible sleep, such as one that waits on hung storage, does not end on SIGKILL\n",
			p.pid(), k3sKillDeadline)
		return false
	}
}

func describeExit(status unix.WaitStatus) string {
	switch {
	case status.Exited():
		return fmt.Sprintf("status %d", status.ExitStatus())
	case status.Signaled():
		return fmt.Sprintf("signal %s", status.Signal())
	default:
		return fmt.Sprintf("wait status %#x", uint32(status))
	}
}

// k3sRuntimeEnv returns the GOMEMLIMIT and GOGC variables for k3s,
// from the cluster's spec.runtime.k3s and this machine's memory
// (cluster/runtime.go). A field that is unset or "off" adds no
// variable, and k3s uses Go's default for it.
//
// GOMEMLIMIT is a soft limit. Near it, the Go collector runs more
// often. Above it, the collector uses at most half of the process's
// CPU time and the heap keeps growing, so a memory spike makes k3s slow
// and does not crash it. GOGC sets how far the heap grows, as a
// percent, before a collection below the limit.
//
// Go reads both variables only at startup. containerd and the shims
// that k3s starts inherit them, and are far below the limit. Workload
// containers do not inherit them, because their environment comes from
// the pod spec.
func k3sRuntimeEnv(spec cluster.K3sRuntimeSpec, memoryBytes uint64) []string {
	var env []string
	if limit, off, err := spec.GoMemoryLimitBytes(memoryBytes); err == nil && !off {
		env = append(env, fmt.Sprintf("GOMEMLIMIT=%dMiB", limit/(1<<20)))
	}
	if gc, ok := spec.GoGCPercent(); ok {
		env = append(env, fmt.Sprintf("GOGC=%d", gc))
	}
	return env
}

// k3sMemoryDiscipline is the output of k3sRuntimeEnv, which startK3s
// adds to the environment of each k3s it starts. writeK3sBootConfig
// sets it at boot and on each applied restart, so a restart that
// changes spec.runtime.k3s takes effect.
var k3sMemoryDiscipline []string

// execK3s is a k3s that startK3s started.
type execK3s struct {
	cmd    *exec.Cmd
	output *k3sOutput
	exit   chan unix.WaitStatus
}

func (k *execK3s) pid() int                     { return k.cmd.Process.Pid }
func (k *execK3s) signal(sig os.Signal) error   { return k.cmd.Process.Signal(sig) }
func (k *execK3s) died() <-chan unix.WaitStatus { return k.exit }
func (k *execK3s) release() {
	_ = k.cmd.Process.Release()
	k.output.drain()
}

// startK3s starts k3s for the machine's role.
func startK3s(role api.Role) (k3sProcess, error) {
	// The log relay tails this file into the cluster. The cap keeps a
	// verbose k3s from filling the filesystem that etcd also uses
	// (logrotate.go).
	logf, err := openCappedLog(k3sLog, k3sLogCap)
	if err != nil {
		return nil, err
	}

	// A leader runs `k3s server`, which reads
	// /etc/rancher/k3s/config.yaml by default. A follower runs
	// `k3s agent` with its own file, because the agent would also read
	// the default file and reject the server's keys as unknown flags.
	// k3s.go writes both files before startK3s runs.
	args := []string{"server"}
	if role == api.RoleFollower {
		args = []string{"agent", "--config", k3sAgentConfig}
	}
	cmd := exec.Command(k3sBinary, args...)
	// NOTIFY_SOCKET is set on every k3s, so that every k3s sends
	// READY=1 to init (readiness.go).
	cmd.Env = append(os.Environ(), "NOTIFY_SOCKET="+k3sNotifySocket)
	cmd.Env = append(cmd.Env, k3sMemoryDiscipline...)
	output, err := startWithK3sOutput(cmd, logf, console)
	if err != nil {
		return nil, fmt.Errorf("starting k3s: %w", err)
	}
	fmt.Printf("liken: k3s %s started (pid %d), logs in %s\n", role, cmd.Process.Pid, k3sLog)
	k := &execK3s{cmd: cmd, output: output, exit: make(chan unix.WaitStatus, 1)}
	// The goroutine turns the blocking await into a channel for the
	// supervisor's select.
	go func() { k.exit <- deaths.await(cmd.Process.Pid) }()
	return k, nil
}
