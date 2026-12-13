package main

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func sweepUnusedRepository(t *testing.T, n *node, repo *repository) {
	t.Helper()
	if !repo.exists() {
		t.Fatal("the repository is missing before the sweep")
	}
	n.sweepStore(t.Context())
	if _, err := os.Stat(repo.dir); !os.IsNotExist(err) {
		t.Errorf("checking the unused repository after the sweep returned %v, want it removed", err)
	}
}

func TestTheSweepKeepsTheRepositoryDuringAnInlinePublish(t *testing.T) {
	n, remote := sweepingNode(t, io.Discard)
	n.mounts = duringBind{n.mounts, func() { n.sweepStore(t.Context()) }}
	vol := publishedVolume(t, n, "data", fileURL(remote), nil)
	repo := n.store.repository(vol.attributes.url)

	if got := storeRefs(t, repo); got != refPrefix+"main" {
		t.Errorf("the published repository has %q, want %q", got, refPrefix+"main")
	}

	unpublish(t, n, vol.id, vol.target)
	sweepUnusedRepository(t, n, repo)
}

func TestTheSweepKeepsANewRefDuringAnInlinePublish(t *testing.T) {
	n, remote := sweepingNode(t, io.Discard)
	git(t, remote, "branch", "v1", "main")
	publishedVolume(t, n, "data", fileURL(remote), nil)
	n.mounts = duringBind{n.mounts, func() { n.sweepStore(t.Context()) }}

	publishedVolume(t, n, "docs", fileURL(remote), map[string]string{"ref": "v1"})

	want := refPrefix + "main " + refPrefix + "v1"
	if got := storeRefs(t, n.store.repository(fileURL(remote))); got != want {
		t.Errorf("the published repository has %q, want %q", got, want)
	}
}

// A failed record write leaves the read-only volume usable and gives
// the sweep a chance to run before the node registers it.
type sweepOnRecordFailure struct {
	slog.Handler
	node *node
	ran  bool
}

func (h *sweepOnRecordFailure) Handle(ctx context.Context, r slog.Record) error {
	if r.Message == "The record file of the volume was not written" {
		h.node.sweepStore(ctx)
		h.ran = true
	}
	return nil
}

func TestTheSweepKeepsTheRepositoryDuringAReadOnlyStage(t *testing.T) {
	n, remote := sweepingNode(t, io.Discard)
	sweep := &sweepOnRecordFailure{Handler: n.logger.Handler(), node: n}
	n.logger = slog.New(sweep)
	if err := os.MkdirAll(filepath.Join(n.store.volumeDir("data"), recordFile), 0o700); err != nil {
		t.Fatal(err)
	}

	request, vol := stagedReadOnly(t, n, "data", fileURL(remote), nil)
	if !sweep.ran {
		t.Fatal("the sweep did not run during the stage")
	}
	repo := n.store.repository(vol.attributes.url)
	if got := storeRefs(t, repo); got != refPrefix+"main" {
		t.Errorf("the staged repository has %q, want %q", got, refPrefix+"main")
	}

	unstage(t, n, request)
	sweepUnusedRepository(t, n, repo)
}

func TestTheSweepRemovesTheRepositoryAfterAFailedBind(t *testing.T) {
	n, calls := testNode(t, io.Discard)
	calls.failAt, calls.mountErr = 1, unix.EPERM
	url := fileURL(bareRemote(t, map[string]string{"a.txt": "one"}))
	request := publishRequest(t, "data", url, nil)
	if _, err := n.NodePublishVolume(t.Context(), request); err == nil {
		t.Fatal("publishing with a refused bind succeeded")
	}
	sweepUnusedRepository(t, n, n.store.repository(url))
}

func TestTheSweepRemovesTheRepositoryAfterAFailedStage(t *testing.T) {
	n, remote := sweepingNode(t, io.Discard)
	request := readOnlyStage(t, "data", fileURL(remote), map[string]string{"paths": "missing"})
	mustFail(t, n, request)
	sweepUnusedRepository(t, n, n.store.repository(fileURL(remote)))
}
