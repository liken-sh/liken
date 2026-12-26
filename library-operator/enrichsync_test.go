package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// SyncingEnricher builds one fact container with the bound on its
// wait the operator gives it.
func syncingEnricher(t *testing.T, catalog *Catalog) *enricher {
	t.Helper()
	work, _ := testEnricher(t, libraryKindMovies, t.TempDir(), catalog)
	work.syncTimeout = scanTestTimeout
	return work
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

// the probe the probe fact makes, answered for the life of one test.
func answering(t *testing.T, probe mediaProbe) {
	t.Helper()
	was := probeFile
	t.Cleanup(func() { probeFile = was })
	probeFile = probe
}

func TestTheProbeContainerFillsItsGapOnceTheCopyIsSynced(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, _ := newSQLiteCatalog(t)
		work := syncingEnricher(t, catalog)
		folder := "The Long Survey (1982)"
		seedProbeGap(t, catalog, work.root, folder, "The Long Survey (1982).mkv")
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
		catalog, _ := newSQLiteCatalog(t)
		work := syncingEnricher(t, catalog)
		folder := "The Long Survey (1982)"
		writeFile(t, filepath.Join(work.root, folder, "survey.mkv"), "video")
		seedIdentityGap(t, catalog, libraryKindMovies, folder, "1982", 0)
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

func TestAFactContainerFailsWhereItsCopyNeverCatchesUp(t *testing.T) {
	dir := testDatabase(t, catalogSchemaPath)
	synctest.Test(t, func(t *testing.T) {
		catalog, agent := databaseCatalog(t, dir)
		agent.Hold()
		work := syncingEnricher(t, catalog)

		if err := work.runFacts(t.Context(), likenFacts); err == nil {
			t.Error("the container read its gap off a copy that lacks rows")
		}
	})
}
