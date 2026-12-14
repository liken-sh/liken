package machine

import "testing"

func TestRestartFactsSurviveOperatorReplacement(t *testing.T) {
	host := FactsTree{Dir: t.TempDir()}
	pod := FactsTree{Dir: host.Dir}
	if protocol, err := pod.ReadRestartProtocol(); err != nil || protocol != "" {
		t.Fatalf("older host advertised %q (%v)", protocol, err)
	}
	if state, err := pod.ReadK3sRestart(); err != nil || state != (K3sRestart{}) {
		t.Fatalf("before restart: %+v, %v", state, err)
	}
	if err := host.WriteRestartProtocol(); err != nil {
		t.Fatal(err)
	}
	if protocol, err := pod.ReadRestartProtocol(); err != nil || protocol != "1" {
		t.Fatalf("restart protocol %q (%v)", protocol, err)
	}
	for _, want := range []K3sRestart{{State: K3sRestartDidNotStop, StuckPID: 86}, {State: K3sRestartWaiting}, {State: K3sRestartReady}} {
		if err := host.WriteK3sRestart(want); err != nil {
			t.Fatal(err)
		}
		if got, err := pod.ReadK3sRestart(); err != nil || got != want {
			t.Errorf("got %+v, %v, want %+v", got, err, want)
		}
	}
}

func TestRestartCleanupFailureClearsOnRetry(t *testing.T) {
	tree := FactsTree{Dir: t.TempDir()}
	for _, want := range []string{"read-only file system", ""} {
		if err := tree.WriteRestartIntentNotDeleted(want); err != nil {
			t.Fatal(err)
		}
		if got, err := tree.ReadRestartIntentNotDeleted(); err != nil || got != want {
			t.Errorf("cleanup error %q, %v, want %q", got, err, want)
		}
	}
}
