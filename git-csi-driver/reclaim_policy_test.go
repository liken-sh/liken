package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/container-storage-interface/spec/lib/go/csi"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/cache"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

type beforeHandleLookup struct {
	cache.Indexer
	deliver func()
}

func (i beforeHandleLookup) ByIndex(index, key string) ([]any, error) {
	i.deliver()
	return i.Indexer.ByIndex(index, key)
}

func TestRetainBeforeTheDeleteHandlerKeepsTheLastEdit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n, remote, vol := unstagedWithFailedPush(t)
		deleteWithReclaimPending(t, n, vol.id)
		pv := csiVolume(vol.id, driverName)
		pv.Name = "again"
		pv.Spec.PersistentVolumeReclaimPolicy = corev1.PersistentVolumeReclaimRetain

		// The informer removes the volume from its index before calling
		// the delete handler. Let reclaim see the empty index in that gap.
		original := n.demands.store.Load()
		store := *original
		reuse := sync.OnceFunc(func() {
			if err := store.Add(pv); err != nil {
				t.Fatal(err)
			}
			n.demands.read(t.Context(), pv)
			if err := store.Delete(pv); err != nil {
				t.Fatal(err)
			}
		})
		var index cache.Indexer = beforeHandleLookup{store, reuse}
		afterFirstLookup := duringReclaimRead{t.Context(), func() { n.demands.store.Store(&index) }}

		n.releaseVolume(afterFirstLookup, vol.id)
		n.demands.store.Store(original)
		n.demands.deleted(t.Context(), pv)

		checkRetainedCommit(t, n, remote, vol)
	})
}

// unpushedCommit commits a change that the driver then cannot push, and
// unstages the volume.
func unpushedCommit(t *testing.T, n *node, vol *volume, req *csi.NodeStageVolumeRequest) {
	t.Helper()
	driverCommit(t, n, vol, map[string]string{"a": "local"})
	refusingGit(t, "push")
	unstage(t, n, req)
}

// The watch still has an earlier Delete volume when a new Retain volume
// with its handle stages, and the new volume comes and goes before the
// watch catches up.
func TestADeleteOfAnEarlierVolumeKeepsTheTreeOfTheStagedOne(t *testing.T) {
	for _, c := range []struct {
		name     string
		answered bool
	}{
		{"the API server answers the stage", true},
		{"the API server does not answer the stage", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				n, _ := testNode(t, t.Output())
				remote := bareRemote(t, map[string]string{"a": "one"})
				reclaimedVolume(t, n, "config", "config", corev1.PersistentVolumeReclaimDelete)
				reported := silentWatch(t, n)
				watchCluster(t, n, t.Context())
				old, _ := n.demands.cachedVolume("config")
				deleteVolume(t, n, "config")
				reclaimedVolume(t, n, "again", "config", corev1.PersistentVolumeReclaimRetain)
				var silent atomic.Bool
				silent.Store(!c.answered)
				answerLists(t, n, func() (bool, runtime.Object, error) {
					return silent.Load(), nil, errors.New("the API server is shutting down")
				})

				vol, req := stagedVolume(t, n, "config", fileURL(remote))
				silent.Store(false)
				unpushedCommit(t, n, vol, req)
				deleteVolume(t, n, "again")
				updated := old.DeepCopy()
				updated.Status.Phase = corev1.VolumeReleased
				reported.Modify(updated)
				reported.Delete(updated)
				synctest.Wait()

				treeKept(t, n, "config", fileURL(remote), true)
			})
		})
	}
}

// After a dropped connection, the watch reports a delete with its last
// copy of the volume, which can be older than the answer to the stage.
func TestADeleteWithAnOldCopyKeepsTheRetainOfTheStage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n, _ := testNode(t, t.Output())
		remote := bareRemote(t, map[string]string{"a": "one"})
		reclaimedVolume(t, n, "config", "config", corev1.PersistentVolumeReclaimDelete)
		reported := silentWatch(t, n)
		watchCluster(t, n, t.Context())
		old, _ := n.demands.cachedVolume("config")
		changePolicy(t, n, "config", corev1.PersistentVolumeReclaimRetain)

		vol, req := stagedVolume(t, n, "config", fileURL(remote))
		unpushedCommit(t, n, vol, req)
		deleteVolume(t, n, "config")
		reported.Delete(old)
		synctest.Wait()

		checkRetainedCommit(t, n, remote, vol)
	})
}

func TestAStageWithNoClusterClientKeepsTheTree(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n, _ := testNode(t, t.Output())
		n.demands.client = nil

		stagedVolume(t, n, "config", fileURL(bareRemote(t, map[string]string{"a": "one"})))

		if got := n.store.recordedPolicy("config"); got != "" {
			t.Errorf("the recorded policy is %q, want none", got)
		}
	})
}

// silentClient is a client of an API server that accepts each request
// and never answers it.
func silentClient(t *testing.T) kubernetes.Interface {
	t.Helper()
	silent := apiservertest.Start(t, http.HandlerFunc(
		func(_ http.ResponseWriter, request *http.Request) { <-request.Context().Done() }))
	client, err := kubernetes.NewForConfig(silent.Config())
	if err != nil {
		t.Fatal(err)
	}
	return client
}

// Each of these holds the volume's handle while it waits, so another
// stage or unstage of the handle fails.
func TestASilentAPIServerDoesNotHoldAVolumeForLong(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n, _ := testNode(t, t.Output())
		url := fileURL(bareRemote(t, map[string]string{"a": "one"}))
		reclaimedVolume(t, n, "config", "config", corev1.PersistentVolumeReclaimDelete)
		watchCluster(t, n, t.Context())
		n.demands.client = silentClient(t)
		var req *csi.NodeStageVolumeRequest
		for _, wait := range []struct {
			name string
			run  func()
		}{
			{"the stage", func() { _, req = stagedVolume(t, n, "config", url) }},
			{"the sweep", func() { n.reclaimAll(t.Context()) }},
			{"the unstage", func() { unstage(t, n, req) }},
		} {
			started := time.Now()
			wait.run()
			if took := time.Since(started); took == 0 || took > 6*time.Second {
				t.Errorf("%s took %s, want it to wait for at most 6s", wait.name, took)
			}
		}
	})
}

func TestADeleteVolumeIsRemovedWhenOnlyItsStageGotNoAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n, _ := testNode(t, t.Output())
		url := fileURL(bareRemote(t, map[string]string{"a": "one"}))
		reclaimedVolume(t, n, "config", "config", corev1.PersistentVolumeReclaimDelete)
		watchCluster(t, n, t.Context())
		answering := n.demands.client
		n.demands.client = silentClient(t)
		_, req := stagedVolume(t, n, "config", url)
		n.demands.client = answering

		unstage(t, n, req)
		deleteVolume(t, n, "config")
		synctest.Wait()

		treeKept(t, n, "config", url, false)
	})
}

// The Retain volume "config" wrote the tree, and neither its stage nor
// its unstage could record that. "again" never stages the tree, so its
// Delete does not decide about the commit.
func TestAVolumeThatNeverStagedTheTreeCannotRemoveIt(t *testing.T) {
	const (
		retain = corev1.PersistentVolumeReclaimRetain
		remove = corev1.PersistentVolumeReclaimDelete
	)
	for _, c := range []struct {
		name string
		// staged runs before the unstage, and unstaged after it.
		staged, unstaged func(t *testing.T, n *node, restart func(whileDown func()))
	}{
		{
			name: "it appears before the other is deleted",
			unstaged: func(t *testing.T, n *node, _ func(func())) {
				reclaimedVolume(t, n, "again", "config", remove)
				synctest.Wait()
				deleteVolume(t, n, "config")
			},
		},
		{
			name: "the other is deleted while the plugin is down",
			unstaged: func(t *testing.T, n *node, restart func(func())) {
				restart(func() {
					deleteVolume(t, n, "config")
					reclaimedVolume(t, n, "again", "config", remove)
				})
			},
		},
		{
			name: "a third volume comes and goes too",
			unstaged: func(t *testing.T, n *node, restart func(func())) {
				restart(func() {
					deleteVolume(t, n, "config")
					reclaimedVolume(t, n, "again", "config", remove)
					reclaimedVolume(t, n, "third", "config", remove)
				})
				deleteVolume(t, n, "third")
			},
		},
		{
			name: "it changes from Retain to Delete",
			unstaged: func(t *testing.T, n *node, _ func(func())) {
				reclaimedVolume(t, n, "again", "config", retain)
				synctest.Wait()
				deleteVolume(t, n, "config")
				synctest.Wait()
				changePolicy(t, n, "again", remove)
			},
		},
		{
			name: "it changes from Retain to Delete before the unstage",
			staged: func(t *testing.T, n *node, _ func(func())) {
				reclaimedVolume(t, n, "again", "config", retain)
				synctest.Wait()
				deleteVolume(t, n, "config")
				synctest.Wait()
				changePolicy(t, n, "again", remove)
			},
		},
		{
			name: "the other is deleted before its unstage",
			staged: func(t *testing.T, n *node, _ func(func())) {
				reclaimedVolume(t, n, "again", "config", remove)
				synctest.Wait()
				deleteVolume(t, n, "config")
			},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				n, _ := testNode(t, t.Output())
				remote := bareRemote(t, map[string]string{"a": "one"})
				reclaimedVolume(t, n, "config", "config", retain)
				first, stop := context.WithCancel(t.Context())
				watchCluster(t, n, first)
				restart := func(whileDown func()) {
					stop()
					synctest.Wait()
					whileDown()
					watchCluster(t, n, t.Context())
				}
				var unanswered atomic.Bool
				answerLists(t, n, func() (bool, runtime.Object, error) {
					return unanswered.Load(), nil, errors.New("the API server is shutting down")
				})
				step := func(run func(*testing.T, *node, func(func()))) {
					unanswered.Store(false)
					if run != nil {
						run(t, n, restart)
					}
					synctest.Wait()
					unanswered.Store(true)
				}

				unanswered.Store(true)
				vol, req := stagedVolume(t, n, "config", fileURL(remote))
				step(c.staged)
				unpushedCommit(t, n, vol, req)
				step(c.unstaged)
				unanswered.Store(false)
				deleteVolume(t, n, "again")
				synctest.Wait()

				treeKept(t, n, "config", fileURL(remote), true)
			})
		})
	}
}

// A person reads the policy that each node has recorded in the log of
// its plugin, and a new pod starts with an empty log.
func TestTheDriverLogsTheRecordedPoliciesWhenItStarts(t *testing.T) {
	logs := &logbook{}
	dir := t.TempDir()
	kept := &store{root: filepath.Join(dir, "store")}
	writeFiles(t, kept.volumeDir("config"), map[string]string{policyFileName: "Retain\nconfig/1\n"})
	writeFiles(t, kept.volumeDir("other"), map[string]string{"tree/a": "one"})

	start(t, &config{endpoint: "unix://" + filepath.Join(dir, "csi.sock"), nodeID: "node-1", store: kept.root}, logs)

	if want := `msg="Recorded the reclaim policy in an earlier run" volume=config policy=Retain`; !strings.Contains(logs.String(), want) {
		t.Errorf("the log is %q, want it to contain %q", logs, want)
	}
	if strings.Contains(logs.String(), "volume=other") {
		t.Errorf("the log is %q, want no line for a tree with no policy", logs)
	}
}

// Each case changes two volumes that share a handle, and then deletes
// both of them while the node plugin is down.
func TestTheRetainOfASharedHandleSurvivesDowntime(t *testing.T) {
	for _, c := range []struct {
		name   string
		first  corev1.PersistentVolumeReclaimPolicy
		change func(t *testing.T, n *node)
	}{
		{
			name:  "an update of the Delete volume",
			first: corev1.PersistentVolumeReclaimDelete,
			change: func(t *testing.T, n *node) {
				demandPull(t, n, "config", demandAt(0))
			},
		},
		{
			name:  "the staged volume changes to Delete",
			first: corev1.PersistentVolumeReclaimRetain,
			change: func(t *testing.T, n *node) {
				changePolicy(t, n, "config", corev1.PersistentVolumeReclaimDelete)
			},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				n, _ := testNode(t, t.Output())
				remote := bareRemote(t, map[string]string{"a": "one"})
				reclaimedVolume(t, n, "config", "config", c.first)
				first, stop := context.WithCancel(t.Context())
				watchCluster(t, n, first)
				vol, req := stagedVolume(t, n, "config", fileURL(remote))
				unpushedCommit(t, n, vol, req)
				reclaimedVolume(t, n, "again", "config", corev1.PersistentVolumeReclaimRetain)
				synctest.Wait()
				c.change(t, n)
				synctest.Wait()
				stop()
				synctest.Wait()

				deleteVolume(t, n, "config")
				deleteVolume(t, n, "again")
				watchCluster(t, n, t.Context())

				checkRetainedCommit(t, n, remote, vol)
			})
		})
	}
}

func TestTheLastOfTwoVolumesOfAStagedTreeDecides(t *testing.T) {
	for _, c := range []struct {
		policy corev1.PersistentVolumeReclaimPolicy
		kept   bool
	}{
		{corev1.PersistentVolumeReclaimDelete, false},
		{corev1.PersistentVolumeReclaimRetain, true},
	} {
		t.Run(string(c.policy), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				n, _ := testNode(t, t.Output())
				url := fileURL(bareRemote(t, map[string]string{"a": "one"}))
				reclaimedVolume(t, n, "config", "config", corev1.PersistentVolumeReclaimDelete)
				reclaimedVolume(t, n, "again", "config", c.policy)
				watchCluster(t, n, t.Context())
				_, req := stagedVolume(t, n, "config", url)

				deleteVolume(t, n, "config")
				synctest.Wait()
				if got := n.store.recordedPolicy("config"); got != c.policy {
					t.Errorf("after the first delete the recorded policy is %q, want %s", got, c.policy)
				}
				unstage(t, n, req)
				treeKept(t, n, "config", url, true)

				deleteVolume(t, n, "again")
				synctest.Wait()
				treeKept(t, n, "config", url, c.kept)
			})
		})
	}
}

func TestADeleteCannotHideARetainThatIsStillWaiting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n, remote, vol := unstagedWithFailedPush(t)
		if !n.reserveVolume(vol.id, nil) {
			t.Fatal("the unstaged volume is still busy")
		}
		reclaimedVolume(t, n, "again", vol.id, corev1.PersistentVolumeReclaimRetain)
		synctest.Wait()
		deleteVolume(t, n, "again")
		deleteVolume(t, n, vol.id)
		synctest.Wait()

		n.releaseVolume(t.Context(), vol.id)

		checkRetainedCommit(t, n, remote, vol)
	})
}

// There is no tree to record the change beside until the checkout ends.
func TestARetainDuringTheFirstCheckoutIsRecorded(t *testing.T) {
	for _, c := range []struct {
		name   string
		during func(t *testing.T, n *node)
	}{
		{"the volume changes to Retain", func(t *testing.T, n *node) {
			changePolicy(t, n, "config", corev1.PersistentVolumeReclaimRetain)
		}},
		{"the volume changes to Retain and is deleted", func(t *testing.T, n *node) {
			changePolicy(t, n, "config", corev1.PersistentVolumeReclaimRetain)
			synctest.Wait()
			deleteVolume(t, n, "config")
		}},
		{"a Retain volume with the handle comes and goes first", func(t *testing.T, n *node) {
			reclaimedVolume(t, n, "again", "config", corev1.PersistentVolumeReclaimRetain)
			synctest.Wait()
			deleteVolume(t, n, "again")
			synctest.Wait()
			deleteVolume(t, n, "config")
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				n, remote := watchedForDeletion(t)
				req := stageRequest(t, "config", fileURL(remote), nil)
				unlock := n.store.repository(fileURL(remote)).lock()
				done := make(chan error, 1)
				go func() {
					_, err := n.NodeStageVolume(t.Context(), req)
					done <- err
				}()
				synctest.Wait()
				c.during(t, n)
				synctest.Wait()
				unlock()
				if err := <-done; err != nil {
					t.Fatal(err)
				}
				synctest.Wait()

				if got := n.store.recordedPolicy("config"); got != corev1.PersistentVolumeReclaimRetain {
					t.Errorf("the recorded policy is %q, want Retain", got)
				}
				unstage(t, n, req)
				treeKept(t, n, "config", fileURL(remote), true)
			})
		})
	}
}

// Drivers before this one wrote only the policy to the file.
func TestAPolicyFileWithNoVolumeInItStillApplies(t *testing.T) {
	for _, c := range []struct {
		recorded, changed corev1.PersistentVolumeReclaimPolicy
		kept              bool
	}{
		{corev1.PersistentVolumeReclaimDelete, "", false},
		{corev1.PersistentVolumeReclaimRetain, "", true},
		{corev1.PersistentVolumeReclaimDelete, corev1.PersistentVolumeReclaimRetain, true},
		{corev1.PersistentVolumeReclaimRetain, corev1.PersistentVolumeReclaimDelete, false},
	} {
		t.Run(string(c.recorded+" "+c.changed), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				n, _ := testNode(t, t.Output())
				url := fileURL(bareRemote(t, map[string]string{"a": "one"}))
				reclaimedVolume(t, n, "config", "config", c.recorded)
				first, stop := context.WithCancel(t.Context())
				watchCluster(t, n, first)
				unstagedVolume(t, n, "config", url)
				stop()
				synctest.Wait()
				if err := os.WriteFile(n.store.policyFile("config"), []byte(c.recorded+"\n"), 0o600); err != nil {
					t.Fatal(err)
				}

				watchCluster(t, n, t.Context())
				if c.changed != "" {
					changePolicy(t, n, "config", c.changed)
					synctest.Wait()
				}
				deleteVolume(t, n, "config")
				synctest.Wait()

				treeKept(t, n, "config", url, c.kept)
			})
		})
	}
}
