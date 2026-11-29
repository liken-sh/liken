package main

import (
	"context"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

// These tests run one fact container against a catalog loaded with
// the shipped schema, so the wait for the copy runs over real rows and the
// cr-sqlite bookkeeping a real agent holds.

// SyncingEnricher builds one fact container with the bound on its
// wait the operator gives it, and a target another agent wrote.
func syncingEnricher(t *testing.T, catalog *Catalog) *enricher {
	t.Helper()
	work, _ := testEnricher(t, libraryKindMovies, t.TempDir(), catalog)
	work.syncTimeout = scanTestTimeout
	work.sync = syncTarget{actor: otherAgent, version: 1}
	return work
}

// Another agent's run, which a copy has to receive before it holds it: the
// target a Job carries, from the run the last Job of the Library confirmed.
const otherAgent = "1a2b3c4d-5e6f-4a7b-8c9d-0e1f2a3b4c5d"

// A copy waits until the target's agent reaches its version, and a sync
// from that agent is what ends the wait.
func TestAContainerWaitsUntilItsCopyHoldsTheTarget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, agent := newSQLiteCatalog(t)
		work := syncingEnricher(t, catalog)
		work.sync = syncTarget{actor: otherAgent, version: 40}
		agent.holdVersion(t, otherAgent, 12)
		done := make(chan error, 1)
		go func() { done <- work.awaitCatalogSync(t.Context()) }()

		select {
		case err := <-done:
			t.Fatalf("the wait ended on a copy that had not reached the target: %v", err)
		case <-time.After(100 * time.Millisecond):
		}

		agent.holdVersion(t, otherAgent, 40)

		if err := <-done; err != nil {
			t.Fatalf("the wait failed after the copy reached the target: %v", err)
		}
	})
}

// What the wait reads: no target, a target the copy holds, a version it
// does not hold, and a hole in the target's own agent.
func TestWhichCopyHoldsTheTarget(t *testing.T) {
	cases := []struct {
		name   string
		target syncTarget
		held   int64
		gap    bool
		want   bool
	}{
		{name: "a Library with no confirmed run", want: true},
		{name: "a copy that holds the version", target: syncTarget{actor: otherAgent, version: 40},
			held: 41, want: true},
		{name: "a copy behind the version", target: syncTarget{actor: otherAgent, version: 40}, held: 39},
		{name: "a hole that reaches back over the version", target: syncTarget{actor: otherAgent, version: 40},
			held: 41, gap: true},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				catalog, agent := newSQLiteCatalog(t)
				agent.holdVersion(t, otherAgent, one.held)
				if one.gap {
					agent.recordGap(t, otherAgent, 1, 30)
				}

				synced, err := catalogSynced(t.Context(), catalog, one.target)

				if err != nil {
					t.Fatal(err)
				}
				if synced != one.want {
					t.Errorf("catalogSynced = %v, want %v", synced, one.want)
				}
			})
		})
	}
}

// Ranges left by agents that died with versions unsent never fill, and
// they say nothing about the target.
func TestAnotherWritersHoleDoesNotBlockTheWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, agent := newSQLiteCatalog(t)
		work := syncingEnricher(t, catalog)
		work.sync = syncTarget{actor: otherAgent, version: 40}
		agent.holdVersion(t, otherAgent, 40)
		agent.recordGap(t, "5a6b7c8d-5e6f-4a7b-8c9d-0e1f2a3b4c5d", 1, 136)

		if err := work.awaitCatalogSync(t.Context()); err != nil {
			t.Fatalf("the wait held on another writer's missing range: %v", err)
		}
	})
}

// The target is the newest finished run that names a version, whatever its
// worker, and no target where no run names one.
func TestTheSyncTargetIsTheNewestConfirmedRun(t *testing.T) {
	cases := []struct {
		name string
		runs []libraryRun
		want syncTarget
	}{
		{name: "no runs"},
		{name: "runs with no version", runs: []libraryRun{
			{Worker: workerScan, Finished: time.Unix(20, 0)},
		}},
		{name: "the newest of two", want: syncTarget{actor: otherAgent, version: 90}, runs: []libraryRun{
			{Worker: workerScan, Finished: time.Unix(20, 0), Actor: sqliteAgentActor, Version: 12},
			{Worker: workerEnrich, Finished: time.Unix(40, 0), Actor: otherAgent, Version: 90},
		}},
		{name: "a run in flight", want: syncTarget{actor: sqliteAgentActor, version: 12}, runs: []libraryRun{
			{Worker: workerScan, Finished: time.Unix(20, 0), Actor: sqliteAgentActor, Version: 12},
			{Worker: workerEnrich, Started: time.Unix(40, 0), Actor: otherAgent, Version: 90},
		}},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				if got := syncTargetFor(one.runs); got != one.want {
					t.Errorf("syncTargetFor = %+v, want %+v", got, one.want)
				}
			})
		})
	}
}

// The target reaches a container through two variables, and a version no
// reader can parse is zero.
func TestTheSyncTargetComesOffTheEnvironment(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		if got := syncTargetOf(otherAgent, "40"); got != (syncTarget{actor: otherAgent, version: 40}) {
			t.Errorf("syncTargetOf = %+v, want the agent and version 40", got)
		}
		if got := syncTargetOf(otherAgent, "soon"); got != (syncTarget{actor: otherAgent}) {
			t.Errorf("syncTargetOf = %+v, want version zero", got)
		}
	})
}

func TestAContainerThatCannotReachItsAgentFailsTheWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		work := syncingEnricher(t, NewCatalog(unreachableAddress, refusedClient()))

		if err := work.awaitCatalogSync(t.Context()); err == nil {
			t.Error("the wait ended with no read of its own, want the unreachable agent's error")
		}
	})
}

func TestAStoppedContainerEndsItsWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, _ := newSQLiteCatalog(t)
		work := syncingEnricher(t, catalog)
		ctx, stop := context.WithCancel(t.Context())
		stop()

		if err := work.awaitCatalogSync(ctx); err == nil {
			t.Error("the wait ended cleanly on a stopped container, want a failure")
		}
	})
}

func TestAFactContainerFailsWhereTheCopyNeverSyncs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, _ := newSQLiteCatalog(t)
		work := syncingEnricher(t, catalog)
		work.sync = syncTarget{actor: otherAgent, version: 40}
		work.syncTimeout = 100 * time.Millisecond

		if err := work.runFacts(t.Context(), likenFacts); err == nil {
			t.Error("the container read its gap off an unsynced copy")
		}
	})
}

// the probe the probe fact makes, answered for the life of one test.
func answering(t *testing.T, probe mediaProbe) {
	t.Helper()
	was := probeFile
	t.Cleanup(func() { probeFile = was })
	probeFile = probe
}

func TestTheProbeContainerFillsItsGapOnceTheCopyIsSynced(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, agent := newSQLiteCatalog(t)
		work := syncingEnricher(t, catalog)
		folder := "The Long Survey (1982)"
		seedProbeGap(t, catalog, work.root, folder, "The Long Survey (1982).mkv")
		agent.holdVersion(t, otherAgent, 1)
		answering(t, answeringProbe(ffprobeOfOneFile))

		if err := work.runFacts(t.Context(), []string{factProbe}); err != nil {
			t.Fatalf("the probe container failed: %v", err)
		}

		nfo := readFileString(t, filepath.Join(work.root, folder, movieNFOName))
		if !strings.Contains(nfo, "<codec>h264</codec>") {
			t.Errorf("the .nfo file holds no stream details:\n%s", nfo)
		}
	})
}

// The provider the identity fact asks, answered by a fake TMDb. The fake's
// transport answers every address, so the container's client reaches it at
// TMDb's own address.
func answeringTMDb(t *testing.T, work *enricher, client *tmdbClient) {
	t.Helper()
	work.providerTransport = client.http.Transport
	t.Setenv(tmdbTokenVariable, "a-token")
}

func TestTheIdentityContainerFillsItsGapOnceTheCopyIsSynced(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, agent := newSQLiteCatalog(t)
		work := syncingEnricher(t, catalog)
		folder := "The Long Survey (1982)"
		writeFile(t, filepath.Join(work.root, folder, "survey.mkv"), "video")
		seedIdentityGap(t, catalog, libraryKindMovies, folder, "1982", 0)
		agent.holdVersion(t, otherAgent, 1)
		client, _ := newFakeTMDb(t, map[string]string{
			tmdbKey("/3/search/movie", "The Long Survey", "1982"): `{"results":[` +
				tmdbResultJSON(1101, "The Long Survey", "1982-06-01") + `]}`,
		})
		answeringTMDb(t, work, client)

		if err := work.runFacts(t.Context(), []string{factIdentity}); err != nil {
			t.Fatalf("the identity container failed: %v", err)
		}

		nfo := readFileString(t, filepath.Join(work.root, folder, movieNFOName))
		if !strings.Contains(nfo, `<uniqueid type="tmdb" default="true">1101</uniqueid>`) {
			t.Errorf("the .nfo file holds no id:\n%s", nfo)
		}
	})
}

func TestTheSyncTimeoutComesOffTheEnvironment(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want time.Duration
	}{
		{name: "the environment names none", raw: "", want: defaultSyncTimeout},
		{name: "the environment names a wait", raw: "90s", want: 90 * time.Second},
		{name: "a value no reader can parse", raw: "soon", want: defaultSyncTimeout},
		{name: "a wait of no time at all", raw: "0s", want: defaultSyncTimeout},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				if got := syncTimeout(one.raw); got != one.want {
					t.Errorf("syncTimeout(%q) = %s, want %s", one.raw, got, one.want)
				}
			})
		})
	}
}

// A container that starts with the Job waits for the sync target first,
// and then for the verdict on its own agent, within the one timeout. The
// gap count comes from the copy's own bookkeeping, and the counters from
// the agent's metrics.
func TestAFirstContainerWaitsForTheVerdictAfterTheSyncTarget(t *testing.T) {
	cases := []struct {
		name string
		// held is the version of the target the copy holds, out of 40.
		held   int64
		agent  *fakeAgent
		failed string
		least  time.Duration
	}{
		{name: "a copy that is caught up", held: 40, agent: &fakeAgent{metrics: agentMetrics(1, 0, 0)}, least: time.Minute},
		{name: "a copy that keeps receiving", held: 40, agent: &fakeAgent{riseBy: catchupQuietChanges},
			failed: "did not catch up with its peers within 10m0s: it is Receiving, 0 versions missing", least: 10 * time.Minute},
		{name: "a copy short of the target", held: 39, agent: &fakeAgent{metrics: agentMetrics(1, 0, 0)},
			failed: "did not reach version 40", least: 10 * time.Minute},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				catalog, agent := newSQLiteCatalog(t)
				agent.holdVersion(t, otherAgent, testCase.held)
				agent.recordMember(t, aliveWriter, "Alive")
				metrics := apiservertest.Start(t, testCase.agent)
				reader := agentReader{client: metrics.Client(), metrics: apiservertest.Host + "/metrics", catalog: catalog}
				started := time.Now()

				err := awaitSyncedCopy(t.Context(), catalog, syncTarget{actor: otherAgent, version: 40}, reader, defaultSyncTimeout)

				if waited := time.Since(started); waited < testCase.least {
					t.Errorf("the wait ended after %s, want at least %s", waited, testCase.least)
				}
				if testCase.failed == "" && err != nil {
					t.Fatalf("the wait failed on a caught-up copy: %v", err)
				}
				if testCase.failed != "" && (err == nil || !strings.Contains(err.Error(), testCase.failed)) {
					t.Fatalf("the wait ended with %v, want %q", err, testCase.failed)
				}
			})
		})
	}
}

// A container that starts after another phase reads an agent that holds
// what its peers had, so it waits for the target alone.
func TestALaterContainerWaitsForTheTargetAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, agent := newSQLiteCatalog(t)
		agent.holdVersion(t, otherAgent, 40)
		started := time.Now()

		err := awaitSyncedCopy(t.Context(), catalog, syncTarget{actor: otherAgent, version: 40}, agentReader{}, defaultSyncTimeout)

		if err != nil || time.Since(started) != 0 {
			t.Errorf("the wait took %s and ended with %v, want no wait", time.Since(started), err)
		}
	})
}

func TestAStoppedContainerEndsItsVerdictWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, _ := newSQLiteCatalog(t)
		metrics := apiservertest.Start(t, &fakeAgent{riseBy: catchupQuietChanges})
		reader := agentReader{client: metrics.Client(), metrics: apiservertest.Host + "/metrics", catalog: catalog}
		ctx, stop := context.WithTimeout(t.Context(), time.Minute)
		defer stop()

		if err := awaitSyncedCopy(ctx, catalog, syncTarget{}, reader, defaultSyncTimeout); err == nil {
			t.Error("the wait ended cleanly on a stopped container, want a failure")
		}
	})
}

// A phase that waits for no other phase starts with the Job, and it alone
// waits for the verdict on the Job's agent.
func TestOnlyAPhaseThatStartsWithTheJobWaitsForTheVerdict(t *testing.T) {
	cases := []struct {
		name  string
		needs string
		want  string
	}{
		{name: "a phase that waits for none", want: agentMetricsURL(catalogMetricsPort)},
		{name: "a phase that waits for the scan", needs: scanPhase},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Setenv(libraryWorkerVariable, workerEnrich)
			t.Setenv(libraryPhaseNeedsVariable, testCase.needs)

			work, err := newEnricher(io.Discard)

			if err != nil {
				t.Fatal(err)
			}
			if work.verdictAgent.metrics != testCase.want {
				t.Errorf("the verdict's metrics address = %q, want %q", work.verdictAgent.metrics, testCase.want)
			}
		})
	}
}

// The scan reads the catalog before the walk twice, and a copy that never
// reaches its target costs it one timeout.
func TestTheScanWaitsForItsCopyOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, _ := newSQLiteCatalog(t)
		metrics := apiservertest.Start(t, &fakeAgent{metrics: agentMetrics(1, 0, 0)})
		scan := &scanner{catalog: catalog, syncTimeout: time.Minute, sync: syncTarget{actor: otherAgent, version: 40},
			verdictAgent: agentReader{client: metrics.Client(), metrics: apiservertest.Host + "/metrics", catalog: catalog}}
		started := time.Now()

		first, second := scan.awaitSyncedCopy(t.Context()), scan.awaitSyncedCopy(t.Context())

		if first == nil || second != first || time.Since(started) != time.Minute {
			t.Errorf("the waits ended with %v and %v after %s, want one failure after a minute", first, second, time.Since(started))
		}
	})
}

// The writer whose gaps a copy counts, as an Alive member.
const aliveWriter = "0a0a0a0a-0000-4000-8000-000000000001"

// A copy that holds the sync target, with the members and the gaps given.
func syncedCopy(t *testing.T, member bool, gaps int64) *Catalog {
	t.Helper()
	catalog, agent := newSQLiteCatalog(t)
	agent.holdVersion(t, otherAgent, 40)
	if member {
		agent.recordMember(t, aliveWriter, "Alive")
	}
	if gaps > 0 {
		agent.recordGap(t, aliveWriter, 1, gaps)
	}
	return catalog
}

// A Job created while every durable copy had caught up waits for the sync
// target, and then for its own gap count beside an Alive member and two
// handshakes after its first with a quiet rise between them, with no
// quiet minute. A Job told nothing takes the whole verdict. An agent that
// does not answer fails both at the timeout.
func TestAJobOfCaughtUpCopiesChecksTheGapsAlone(t *testing.T) {
	cases := []struct {
		name        string
		caughtUp    bool
		member      bool
		gaps        int64
		agent       *fakeAgent
		unreachable bool
		failed      string
		waited      time.Duration
	}{
		{name: "caught up and settled", caughtUp: true, member: true,
			agent: &fakeAgent{handshakesRise: true}, waited: 2 * catchupReadInterval},
		{name: "caught up with no Alive member", caughtUp: true,
			agent: &fakeAgent{handshakesRise: true}, failed: "within 10m0s", waited: defaultSyncTimeout},
		{name: "caught up with gaps over the limit", caughtUp: true, member: true, gaps: catchupMaxGaps + 1,
			agent: &fakeAgent{handshakesRise: true}, failed: "within 10m0s: 6 versions missing", waited: defaultSyncTimeout},
		{name: "caught up with one handshake", caughtUp: true, member: true,
			agent: &fakeAgent{metrics: agentMetrics(1, 0, 0)}, failed: "within 10m0s", waited: defaultSyncTimeout},
		{name: "caught up and receiving between handshakes", caughtUp: true, member: true,
			agent: &fakeAgent{handshakesRise: true, riseBy: catchupQuietChanges}, failed: "within 10m0s", waited: defaultSyncTimeout},
		{name: "caught up and unreachable", caughtUp: true, member: true, unreachable: true,
			failed: "within 10m0s", waited: defaultSyncTimeout},
		{name: "told nothing", member: true, agent: &fakeAgent{metrics: agentMetrics(1, 0, 0)}, waited: time.Minute},
		{name: "told nothing and unreachable", member: true, unreachable: true,
			failed: "within 10m0s", waited: defaultSyncTimeout},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				catalog := syncedCopy(t, testCase.member, testCase.gaps)
				reader := agentReader{client: refusedClient(), metrics: unreachableAddress + "/metrics", catalog: catalog,
					caughtUpAtStart: testCase.caughtUp}
				if !testCase.unreachable {
					metrics := apiservertest.Start(t, testCase.agent)
					reader.client, reader.metrics = metrics.Client(), apiservertest.Host+"/metrics"
				}
				started := time.Now()

				err := awaitSyncedCopy(t.Context(), catalog, syncTarget{actor: otherAgent, version: 40}, reader, defaultSyncTimeout)

				if waited := time.Since(started); waited < testCase.waited || waited > testCase.waited+catchupReadInterval {
					t.Errorf("the wait took %s, want %s", waited, testCase.waited)
				}
				if testCase.failed == "" && err != nil {
					t.Fatalf("the wait failed: %v", err)
				}
				if testCase.failed != "" && (err == nil || !strings.Contains(err.Error(), testCase.failed)) {
					t.Fatalf("the wait ended with %v, want %q", err, testCase.failed)
				}
			})
		})
	}
}

// The wait for gaps no peer holds fits in the time left of a Job's
// timeout, so such a copy ends the wait. The ceiling does not, so a Job
// whose agent is still receiving fails at the timeout and retries.
func TestAJobsVerdictFitsTheNoPeerWaitAndNotTheCeiling(t *testing.T) {
	cases := []struct {
		name   string
		agent  *fakeAgent
		gaps   int64
		failed string
	}{
		{name: "gaps no peer holds", agent: &fakeAgent{metrics: agentMetrics(1, 0, 0)}, gaps: catchupMaxGaps + 1},
		{name: "a copy that never settles", agent: &fakeAgent{riseBy: catchupQuietChanges},
			failed: "within 10m0s: it is Receiving"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				catalog := syncedCopy(t, true, testCase.gaps)
				metrics := apiservertest.Start(t, testCase.agent)
				reader := agentReader{client: metrics.Client(), metrics: apiservertest.Host + "/metrics", catalog: catalog}

				err := awaitSyncedCopy(t.Context(), catalog, syncTarget{actor: otherAgent, version: 40}, reader, defaultSyncTimeout)

				if testCase.failed == "" && err != nil {
					t.Errorf("the wait failed: %v, want it to end inside the timeout", err)
				}
				if testCase.failed != "" && (err == nil || !strings.Contains(err.Error(), testCase.failed)) {
					t.Errorf("the wait ended with %v, want %q", err, testCase.failed)
				}
			})
		})
	}
}
