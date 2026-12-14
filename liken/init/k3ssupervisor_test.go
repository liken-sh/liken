package main

// Tests of the k3s supervisor: when a restart writes its facts, which
// READY=1 counts, and what happens when k3s does not stop. Each runs in
// a synctest bubble with fake k3s processes, because a real child
// process or a real socket stops the bubble's clock.

import (
	"context"
	"os"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/sys/unix"
	"sigs.k8s.io/yaml"

	"github.com/liken-sh/liken/liken/cluster"
	"github.com/liken-sh/liken/liken/machine"
)

// fakeK3s is a k3s process that exits on its first signal, unless it is
// stuck, as in uninterruptible sleep, when no signal ends it.
type fakeK3s struct {
	number int
	stuck  bool
	exit   chan unix.WaitStatus

	mu      sync.Mutex
	signals []os.Signal
}

func (k *fakeK3s) pid() int                     { return k.number }
func (k *fakeK3s) died() <-chan unix.WaitStatus { return k.exit }
func (k *fakeK3s) release()                     {}

func (k *fakeK3s) signal(sig os.Signal) error {
	k.mu.Lock()
	k.signals = append(k.signals, sig)
	stuck := k.stuck
	k.mu.Unlock()
	if !stuck {
		k.end()
	}
	return nil
}

// hang makes the process ignore every signal from now on.
func (k *fakeK3s) hang() {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.stuck = true
}

// end makes the process exit, once.
func (k *fakeK3s) end() {
	select {
	case k.exit <- unix.WaitStatus(0):
	default:
	}
}

func (k *fakeK3s) received() []os.Signal {
	k.mu.Lock()
	defer k.mu.Unlock()
	return slices.Clone(k.signals)
}

// supervisorWorld is a supervisor over a restart fixture whose machine
// runs a previous cluster document and previous credentials, as the
// facts and the stores record them.
type supervisorWorld struct {
	*restartFixture
	networkChanges chan []*connection
	restarts       chan machine.RestartIntent
	reboots        chan machine.RebootIntent
	ready          chan int
	rebooted       chan machine.RebootIntent

	previousCluster []byte
	previousCreds   string

	mu           sync.Mutex
	started      []*fakeK3s
	firstReadies int
}

func startSupervisor(t *testing.T) *supervisorWorld {
	t.Helper()
	w := &supervisorWorld{
		restartFixture: newRestartFixture(t),
		networkChanges: make(chan []*connection, 1),
		restarts:       make(chan machine.RestartIntent, 1),
		reboots:        make(chan machine.RebootIntent, 1),
		ready:          make(chan int),
		rebooted:       make(chan machine.RebootIntent, 1),
	}
	w.previousRun(t)

	s := &k3sSupervisor{
		networkChanges: w.networkChanges, reboots: w.reboots, restarts: w.restarts, ready: w.ready,
		restarter: w.state, tree: w.state.tree,
		start: func() (k3sProcess, error) {
			w.mu.Lock()
			defer w.mu.Unlock()
			k := &fakeK3s{number: 100 + len(w.started), exit: make(chan unix.WaitStatus, 1)}
			w.started = append(w.started, k)
			return k, nil
		},
		reboot: func(intent machine.RebootIntent) { w.rebooted <- intent },
		firstReady: func() {
			w.mu.Lock()
			defer w.mu.Unlock()
			w.firstReadies++
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	synctest.Wait()
	return w
}

// previousRun records that the machine runs the fixture's current
// cluster document and a previous set of credentials.
func (w *supervisorWorld) previousRun(t *testing.T) {
	t.Helper()
	raw, err := yaml.Marshal(w.state.clusterDoc)
	if err != nil {
		t.Fatalf("marshalling the current cluster document: %v", err)
	}
	w.previousCluster = raw
	w.state.clusterRaw = raw
	if err := os.WriteFile(w.published, raw, 0o644); err != nil {
		t.Fatalf("publishing the previous cluster document: %v", err)
	}
	w.state.tree.WriteBootClusterManifest(machine.ManifestSourceProven, machine.ManifestHash(raw))

	creds, hash, err := machine.RenderRegistryCredentials([]machine.RegistryCredential{
		{Host: "mirror.example:5000", Username: "liken", Password: "previous"},
	})
	if err != nil {
		t.Fatalf("rendering the previous credentials: %v", err)
	}
	if err := machine.RegistryCredentialsStore(w.root).WriteProven(creds); err != nil {
		t.Fatalf("writing the previous credentials: %v", err)
	}
	w.previousCreds = hash
	w.state.credsHash = hash
	w.state.tree.WriteBootCredentials(machine.ManifestSourceProven, hash)
}

func (w *supervisorWorld) k3s(t *testing.T, i int) *fakeK3s {
	t.Helper()
	w.mu.Lock()
	defer w.mu.Unlock()
	if i >= len(w.started) {
		t.Fatalf("%d k3s processes started, want at least %d", len(w.started), i+1)
	}
	return w.started[i]
}

func (w *supervisorWorld) starts() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.started)
}

// restart sends a restart intent and waits until the supervisor has
// acted on it.
func (w *supervisorWorld) restart(reason string) {
	w.restarts <- machine.RestartIntent{Reason: reason, RequestedAt: time.Now()}
	synctest.Wait()
}

// sendReady sends READY=1 from pid.
func (w *supervisorWorld) sendReady(pid int) {
	w.ready <- pid
	synctest.Wait()
}

// record reads one fact file of the restart's tree.
func (w *supervisorWorld) record(t *testing.T, rel string) string {
	t.Helper()
	return w.factFile(t, rel)
}

func (w *supervisorWorld) restartState(t *testing.T) machine.K3sRestart {
	t.Helper()
	r, err := w.state.tree.ReadK3sRestart()
	if err != nil {
		t.Fatalf("reading the restart state: %v", err)
	}
	return r
}

// stageChange stages credentials and a feature toggle, and returns the
// hashes of the staged credentials and the staged cluster document.
func (w *supervisorWorld) stageChange(t *testing.T) (string, string) {
	t.Helper()
	creds := w.stageCredentials(t)
	doc := w.stageCluster(t, func(s *cluster.ClusterSpec) {
		s.Features = map[string]*cluster.FeatureConfig{"traefik": {}}
	})
	return creds, doc
}

// assertPreviousRun checks that the facts, the published cluster
// document, and the stores still describe the previous run.
func (w *supervisorWorld) assertPreviousRun(t *testing.T, when string) {
	t.Helper()
	if got := w.record(t, "boot/credentials"); got != "source=Proven\nhash="+w.previousCreds {
		t.Errorf("%s, boot/credentials is %q, want the previous hash %s", when, got, w.previousCreds)
	}
	previous := machine.ManifestHash(w.previousCluster)
	if got := w.record(t, "boot/clusterManifest"); got != "source=Proven\nhash="+previous {
		t.Errorf("%s, boot/clusterManifest is %q, want the previous hash %s", when, got, previous)
	}
	if got := w.record(t, "boot/restarts"); got != "" {
		t.Errorf("%s, boot/restarts is %q, want none", when, got)
	}
	if published, _ := os.ReadFile(w.published); string(published) != string(w.previousCluster) {
		t.Errorf("%s, the published cluster document is %q, want the previous bytes", when, published)
	}
	store := machine.RegistryCredentialsStore(w.root)
	if proven, err := store.LoadProven(); err != nil || machine.ManifestHash(proven) != w.previousCreds {
		t.Errorf("%s, want the previous credentials to remain proven, got hash %s and error %v", when, machine.ManifestHash(proven), err)
	}
	if staged, _ := store.LoadStaged(); staged == nil {
		t.Errorf("%s, no credentials are staged, want them staged until the restarted k3s is ready", when)
	}
}

func (w *supervisorWorld) assertRestartReady(t *testing.T, credsHash, clusterHash string) {
	t.Helper()
	store := machine.RegistryCredentialsStore(w.root)
	if staged, _ := store.LoadStaged(); staged != nil {
		t.Error("after READY=1, the credentials are still staged, want them promoted")
	}
	if proven, _ := store.LoadProven(); machine.ManifestHash(proven) != credsHash {
		t.Errorf("after READY=1, the proven credentials have hash %s, want the staged %s", machine.ManifestHash(proven), credsHash)
	}
	if got := w.record(t, "boot/credentials"); got != "source=Staged\nhash="+credsHash {
		t.Errorf("after READY=1, boot/credentials is %q, want the staged hash %s", got, credsHash)
	}
	if got := w.record(t, "boot/clusterManifest"); got != "source=Staged\nhash="+clusterHash {
		t.Errorf("after READY=1, boot/clusterManifest is %q, want the staged hash %s", got, clusterHash)
	}
	if got := w.record(t, "boot/restarts"); got != "1" {
		t.Errorf("after READY=1, boot/restarts is %q, want 1", got)
	}
	if got := w.record(t, "features/traefik/state"); got != "Active" {
		t.Errorf("after READY=1, features/traefik/state is %q, want Active", got)
	}
	if published, _ := os.ReadFile(w.published); machine.ManifestHash(published) != clusterHash {
		t.Error("after READY=1, the published cluster document is not the staged one, want it published")
	}
	if got := w.restartState(t); got.State != machine.K3sRestartReady {
		t.Errorf("after READY=1, the restart state is %q, want Ready", got.State)
	}
}

func TestARestartWritesItsFactsWhenTheNewK3sIsReady(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startSupervisor(t)
		credsHash, clusterHash := w.stageChange(t)
		var atPublish string
		w.onPublish = func() {
			atPublish = w.record(t, "boot/credentials") + "|" + w.record(t, "boot/clusterManifest")
		}

		w.restart("credentials and a feature")

		if got := w.k3s(t, 0).received(); !slices.Equal(got, []os.Signal{unix.SIGTERM}) {
			t.Errorf("the first k3s received %v, want SIGTERM", got)
		}
		if w.starts() != 2 {
			t.Fatalf("%d k3s processes started, want 2 after the restart", w.starts())
		}
		w.assertPreviousRun(t, "before READY=1")

		w.sendReady(w.k3s(t, 1).pid())

		w.assertRestartReady(t, credsHash, clusterHash)
		// boot/clusterManifest is the last write, because the operator
		// promotes the staged document when that record matches it.
		wantAtPublish := "source=Staged\nhash=" + credsHash + "|source=Proven\nhash=" + machine.ManifestHash(w.previousCluster)
		if atPublish != wantAtPublish {
			t.Errorf("when the cluster document was published, the records were %q, want the new credentials and the previous cluster document", atPublish)
		}
	})
}

func TestADuplicateIntentDuringTheWaitRestartsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startSupervisor(t)
		w.stageChange(t)
		w.restart("the first pass")

		w.restart("the next pass, with the same staged documents")

		if w.starts() != 2 {
			t.Errorf("%d k3s processes started, want 2, because the second intent stages nothing new", w.starts())
		}
		if got := w.k3s(t, 1).received(); len(got) != 0 {
			t.Errorf("the restarted k3s received %v, want no signal", got)
		}
		w.assertPreviousRun(t, "after the second intent")
	})
}

func TestAnIntentThatAppliesNothingKeepsTheBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startSupervisor(t)
		w.stageChange(t)
		w.restart("credentials and a feature")
		w.k3s(t, 1).end()
		synctest.Wait()

		w.restart("the next pass, with the same staged documents")

		if w.starts() != 2 {
			t.Errorf("%d k3s processes started, want 2, because an intent that applies nothing does not end the backoff after k3s exits", w.starts())
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if w.starts() != 3 {
			t.Errorf("%d k3s processes started a minute after the exit, want 3 after the backoff", w.starts())
		}
	})
}

func TestANewerStagedDocumentDuringTheWaitRestartsK3sAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startSupervisor(t)
		w.stageChange(t)
		w.restart("credentials and a feature")
		newer := w.stageCluster(t, func(s *cluster.ClusterSpec) {
			s.Features = map[string]*cluster.FeatureConfig{"traefik": {}, "servicelb": {}}
		})

		w.restart("a newer cluster document")

		if got := w.k3s(t, 1).received(); !slices.Equal(got, []os.Signal{unix.SIGTERM}) {
			t.Errorf("the k3s of the first restart received %v, want SIGTERM for the newer document", got)
		}
		if w.starts() != 3 {
			t.Fatalf("%d k3s processes started, want 3 after the second restart", w.starts())
		}
		w.assertPreviousRun(t, "before READY=1 from the k3s of the second restart")

		w.sendReady(w.k3s(t, 2).pid())

		if got := w.record(t, "boot/clusterManifest"); got != "source=Staged\nhash="+newer {
			t.Errorf("after READY=1, boot/clusterManifest is %q, want the newer hash %s", got, newer)
		}
		if got := w.record(t, "boot/restarts"); got != "1" {
			t.Errorf("after READY=1, boot/restarts is %q, want 1, because one READY=1 completed both restarts", got)
		}
	})
}

func TestReadyPromotesOnlyTheCredentialsThatTheRestartApplied(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startSupervisor(t)
		applied, _ := w.stageChange(t)
		w.restart("credentials and a feature")
		later := w.stageCredentialsWithPassword(t, "later")

		w.sendReady(w.k3s(t, 1).pid())

		store := machine.RegistryCredentialsStore(w.root)
		if staged, _ := store.LoadStaged(); machine.ManifestHash(staged) != later {
			t.Errorf("after READY=1, the staged credentials have hash %q, want the later %s left staged for its own restart", machine.ManifestHash(staged), later)
		}
		if proven, _ := store.LoadProven(); machine.ManifestHash(proven) != w.previousCreds {
			t.Errorf("after READY=1, the proven credentials have hash %s, want the previous %s, because k3s never ran the later ones", machine.ManifestHash(proven), w.previousCreds)
		}
		if got := w.record(t, "boot/credentials"); got != "source=Staged\nhash="+applied {
			t.Errorf("after READY=1, boot/credentials is %q, want the applied hash %s", got, applied)
		}
	})
}

func TestAK3sThatNeverSendsReadyLeavesThePreviousFacts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startSupervisor(t)
		_, clusterHash := w.stageChange(t)
		w.restart("credentials and a feature")

		time.Sleep(time.Hour)
		synctest.Wait()

		w.assertPreviousRun(t, "an hour after the restart")
		store := machine.ClusterManifests(w.root)
		if staged, _ := store.LoadStaged(); machine.ManifestHash(staged) != clusterHash {
			t.Error("an hour after the restart, the staged cluster document is not staged, want it staged for the operator or the next boot")
		}
		if attempted, _ := store.LoadAttempted(); attempted != clusterHash {
			t.Errorf("an hour after the restart, the attempted marker is %q, want %s, so the next boot rejects it", attempted, clusterHash)
		}
		if got := w.restartState(t); got.State != machine.K3sRestartWaiting {
			t.Errorf("an hour after the restart, the restart state is %q, want WaitingForK3s", got.State)
		}
	})
}

func TestReadyFromAnotherProcessDoesNotEndTheWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startSupervisor(t)
		w.stageChange(t)
		w.restart("credentials and a feature")

		w.sendReady(w.k3s(t, 0).pid())
		w.sendReady(4242)

		w.assertPreviousRun(t, "after READY=1 from the old k3s and from pid 4242")
		if got := w.restartState(t); got.State != machine.K3sRestartWaiting {
			t.Errorf("the restart state is %q, want WaitingForK3s", got.State)
		}
	})
}

func TestARestartWaitsAcrossAnExitOfTheNewK3s(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startSupervisor(t)
		credsHash, clusterHash := w.stageChange(t)
		w.restart("credentials and a feature")

		exited := w.k3s(t, 1)
		exited.end()
		time.Sleep(time.Minute)
		synctest.Wait()
		replacement := w.k3s(t, 2)

		w.sendReady(exited.pid())
		w.assertPreviousRun(t, "after READY=1 from the exited k3s")
		if got := w.restartState(t); got.State != machine.K3sRestartWaiting {
			t.Errorf("after READY=1 from the exited k3s, the restart state is %q, want WaitingForK3s", got.State)
		}

		w.sendReady(replacement.pid())
		w.assertRestartReady(t, credsHash, clusterHash)
	})
}

func TestTheFaultRestartNeverReadyIgnoresReadyAfterARestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		original := fault
		fault = "restart-never-ready"
		t.Cleanup(func() { fault = original })
		w := startSupervisor(t)
		w.stageChange(t)
		w.restart("credentials and a feature")

		w.sendReady(w.k3s(t, 1).pid())

		w.assertPreviousRun(t, "after READY=1 under the fault")
	})
}

func TestOnlyTheFirstReadyOfTheBootStartsTheConsoleReport(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startSupervisor(t)
		w.sendReady(4242)
		w.sendReady(w.k3s(t, 0).pid())
		w.stageChange(t)
		w.restart("credentials and a feature")
		w.sendReady(w.k3s(t, 1).pid())

		w.mu.Lock()
		defer w.mu.Unlock()
		if w.firstReadies != 1 {
			t.Errorf("the console report started %d times, want once, at the first READY=1 of the running k3s", w.firstReadies)
		}
	})
}

func TestStopK3sReturnsAnHourAfterSIGKILL(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		k := &fakeK3s{number: 100, stuck: true, exit: make(chan unix.WaitStatus, 1)}
		stopped := make(chan bool, 1)
		go func() { stopped <- stopK3s(k) }()

		time.Sleep(time.Hour)
		synctest.Wait()

		if len(stopped) != 1 {
			t.Fatal("stopK3s still waits an hour after SIGKILL for a death that the reaper never reports, want it to return")
		}
		if <-stopped {
			t.Error("stopK3s reported that k3s exited, want false for a process that never exited")
		}
		if got := k.received(); !slices.Equal(got, []os.Signal{unix.SIGTERM, unix.SIGKILL}) {
			t.Errorf("k3s received %v, want SIGTERM and then SIGKILL", got)
		}
	})
}

func TestStopK3sReturnsOnTheReapersStatus(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		k := &fakeK3s{number: 100, exit: make(chan unix.WaitStatus, 1)}
		started := time.Now()
		if !stopK3s(k) {
			t.Error("stopK3s reported that k3s did not exit, want true for a k3s that exits on SIGTERM")
		}
		if waited := time.Since(started); waited != 0 {
			t.Errorf("stopK3s waited %s, want no wait for a k3s that exits on SIGTERM", waited)
		}
	})
}

func TestARestartWaitsForAK3sThatDoesNotStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startSupervisor(t)
		w.k3s(t, 0).hang()
		w.stageChange(t)
		w.restart("credentials and a feature")

		time.Sleep(2 * time.Minute)
		synctest.Wait()
		if got := w.restartState(t); got.State != machine.K3sRestartDidNotStop || got.StuckPID != 100 {
			t.Errorf("two minutes after SIGKILL, the restart state is %+v, want K3sDidNotStop for pid 100", got)
		}
		if w.starts() != 1 {
			t.Errorf("%d k3s processes started while the old k3s has not exited, want 1", w.starts())
		}

		w.stageCredentials(t)
		w.restart("a restart intent while the old k3s has not exited")
		time.Sleep(time.Hour)
		synctest.Wait()
		if w.starts() != 1 {
			t.Errorf("%d k3s processes started an hour later, want 1, because a restart intent is ignored until the old k3s exits", w.starts())
		}

		w.k3s(t, 0).end()
		synctest.Wait()
		if w.starts() != 2 {
			t.Errorf("%d k3s processes started after the old k3s exited, want 2", w.starts())
		}
		if got := w.restartState(t); got.State != machine.K3sRestartWaiting {
			t.Errorf("after the old k3s exited, the restart state is %q, want WaitingForK3s", got.State)
		}
	})
}

func TestARebootIntentRebootsWhileAStuckK3sHasNotExited(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startSupervisor(t)
		w.k3s(t, 0).hang()
		w.stageChange(t)
		w.restart("credentials and a feature")
		time.Sleep(2 * time.Minute)

		w.reboots <- machine.RebootIntent{Reason: "a person reboots the machine"}
		synctest.Wait()

		if len(w.rebooted) != 1 {
			t.Errorf("the supervisor rebooted %d times, want once", len(w.rebooted))
		}
	})
}

func TestARebootGoesOnWhenK3sDoesNotStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startSupervisor(t)
		w.k3s(t, 0).hang()

		w.reboots <- machine.RebootIntent{Reason: "an operator's reboot intent"}
		time.Sleep(time.Minute + time.Second)
		synctest.Wait()

		if len(w.rebooted) != 1 {
			t.Errorf("the supervisor rebooted %d times a minute after SIGTERM to a stuck k3s, want once", len(w.rebooted))
		}
	})
}

// Recovery may already have requested a reset when the supervisor
// takes over. Starting a child first can leave that request waiting
// behind the child's startup and stop deadlines.
func TestAQueuedTrialRebootPrecedesTheFirstChild(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reboots := make(chan machine.RebootIntent, 1)
		reboots <- machine.RebootIntent{Reason: "expired trial"}
		var started, rebooted bool
		s := k3sSupervisor{
			reboots: reboots,
			start:   func() (k3sProcess, error) { started = true; return &fakeK3s{exit: make(chan unix.WaitStatus, 1)}, nil },
			reboot:  func(intent machine.RebootIntent) { rebooted = true },
		}
		s.run(t.Context())
		if started || !rebooted {
			t.Fatalf("child started %t, rebooted %t", started, rebooted)
		}
	})
}
