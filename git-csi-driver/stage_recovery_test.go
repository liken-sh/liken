package main

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	corev1 "k8s.io/api/core/v1"
)

func TestAStageFinishesAnInterruptedGitInit(t *testing.T) {
	n, _ := testNode(t, io.Discard)
	source := repositoryWithACommit(t, map[string]string{"a.txt": "one"})
	work := n.store.tree("config")
	if err := os.MkdirAll(work.tree, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, work.directory, "--git-dir="+work.gitDir, "--work-tree="+work.tree, "init", "--quiet")
	pv := csiVolume("config", driverName)
	pv.Spec.PersistentVolumeReclaimPolicy = corev1.PersistentVolumeReclaimDelete
	n.recordReclaimPolicy(t.Context(), pv)
	if got := n.store.recordedPolicy("config"); got != "" {
		t.Errorf("the unfinished checkout has reclaim policy %q, want none", got)
	}

	vol, _ := stagedVolume(t, n, "config", fileURL(source))
	if got := readTree(t, vol.tree); !sameTree(got, map[string]string{"a.txt": "one"}) {
		t.Errorf("the work tree has %v, want a.txt with one", got)
	}
}

func TestAStageRetriesAnInterruptedSparseCheckout(t *testing.T) {
	n, _ := testNode(t, io.Discard)
	source := repositoryWithACommit(t, map[string]string{"docs/a": "one", "b": "two"})
	request := stageRequest(t, "config", fileURL(source), map[string]string{"paths": "docs"})
	t.Run("reset fails", func(t *testing.T) {
		refusingGit(t, "reset")
		if got := status.Code(mustFail(t, n, request)); got != codes.Internal {
			t.Fatalf("the stage returned %v, want Internal", got)
		}
	})
	// A killed reset can leave both a partial checkout and an index lock.
	work := n.store.tree("config")
	writeFiles(t, work.gitDir, map[string]string{"index.lock": ""})
	writeFiles(t, work.directory, map[string]string{"initializing/docs/a": "partial"})

	vol := stageVolume(t, n, request)
	if got := readTree(t, vol.tree); !sameTree(got, map[string]string{"docs/a": "one"}) {
		t.Errorf("the work tree has %v, want only docs/a with one", got)
	}
	if got := work.refCommit(t.Context(), pushedRef); got == "" || got != work.refCommit(t.Context(), "HEAD") {
		t.Errorf("pushedRef is %q, want the checked out commit", got)
	}
}

func TestAStageLeavesADamagedWorkTreeAlone(t *testing.T) {
	for _, name := range []string{"HEAD", "index", "refs/heads/main"} {
		t.Run(name, func(t *testing.T) {
			n, _ := testNode(t, io.Discard)
			source := repositoryWithACommit(t, map[string]string{"a.txt": "one"})
			vol, request := stagedVolume(t, n, "config", fileURL(source))
			forgetStage(n, "config")
			writeFiles(t, vol.tree, map[string]string{"a.txt": "the pod wrote this"})
			if err := os.Remove(filepath.Join(vol.work.gitDir, name)); err != nil {
				t.Fatal(err)
			}

			if got := status.Code(mustFail(t, n, request)); got != codes.Internal {
				t.Errorf("the stage returned %v, want Internal", got)
			}
			if got := readTree(t, vol.tree)["a.txt"]; got != "the pod wrote this" {
				t.Errorf("a.txt has %q, want the pod's write", got)
			}
		})
	}
}

func TestAStageReportsAnUnusableCheckout(t *testing.T) {
	for _, c := range []struct {
		name    string
		prepare func(t *testing.T, work *workTree)
	}{
		{
			name: "missing tree",
			prepare: func(t *testing.T, work *workTree) {
				writeFiles(t, work.gitDir, map[string]string{"index": "index"})
			},
		},
		{
			name: "damaged git directory",
			prepare: func(t *testing.T, work *workTree) {
				writeFiles(t, work.gitDir, map[string]string{"HEAD": "broken"})
			},
		},
		{
			name: "both checkout directories exist",
			prepare: func(t *testing.T, work *workTree) {
				writeFiles(t, work.directory, map[string]string{"initializing/a": "unfinished", "tree/a": "pod data"})
			},
		},
		{
			name: "cannot remove git locks",
			prepare: func(t *testing.T, work *workTree) {
				writeFiles(t, work.directory, map[string]string{"initializing/a": "unfinished", "git/index.lock": ""})
				readOnlyDir(t, work.gitDir)
			},
		},
		{
			name: "cannot start the checkout",
			prepare: func(t *testing.T, work *workTree) {
				git(t, work.directory, "--git-dir="+work.gitDir, "--work-tree="+work.tree, "init", "--quiet")
				readOnlyDir(t, work.directory)
			},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			n, _ := testNode(t, io.Discard)
			work := n.store.tree("config")
			if err := os.MkdirAll(work.directory, 0o700); err != nil {
				t.Fatal(err)
			}
			c.prepare(t, work)
			source := repositoryWithACommit(t, map[string]string{"a": "one"})
			request := stageRequest(t, "config", fileURL(source), nil)
			if got := status.Code(mustFail(t, n, request)); got != codes.Internal {
				t.Errorf("the stage returned %v, want Internal", got)
			}
		})
	}
}

func TestAStageKeepsPodEditsWithoutAPushedRef(t *testing.T) {
	n, _ := testNode(t, io.Discard)
	source := repositoryWithACommit(t, map[string]string{"a": "one"})
	vol, request := stagedVolume(t, n, "config", fileURL(source))
	writeFiles(t, vol.tree, map[string]string{"a": "changed"})
	gitIn(t, vol.work, "update-ref", "-d", pushedRef)

	again := restaged(t, n, request)
	if got := readTree(t, again.tree)["a"]; got != "changed" {
		t.Errorf("a has %q, want the pod's edit", got)
	}
}
