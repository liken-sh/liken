package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/kubernetes"
	typedcorev1 "k8s.io/client-go/kubernetes/typed/core/v1"
	k8stesting "k8s.io/client-go/testing"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

// silentWatch replaces the node's watch on PersistentVolumes with one
// that reports only what the test sends. Call it before watchCluster.
func silentWatch(t *testing.T, n *node) *watch.FakeWatcher {
	t.Helper()
	reported := watch.NewFake()
	cluster(t, n).PrependWatchReactor("persistentvolumes",
		func(k8stesting.Action) (bool, watch.Interface, error) { return true, reported, nil })
	return reported
}

// answerLists answers each list of PersistentVolumes with the reactor.
func answerLists(t *testing.T, n *node, answer func() (bool, runtime.Object, error)) {
	t.Helper()
	cluster(t, n).PrependReactor("list", "persistentvolumes",
		func(k8stesting.Action) (bool, runtime.Object, error) { return answer() })
}

// A dropped connection leaves the informer's store old, with no error,
// until client-go gives up on the connection.
func TestReclaimKeepsTheTreeOfAVolumeThatTheWatchHasNotReported(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n, _ := testNode(t, t.Output())
		remote := bareRemote(t, map[string]string{"a": "one"})
		reclaimedVolume(t, n, "config", "config", corev1.PersistentVolumeReclaimDelete)
		reported := silentWatch(t, n)
		watchCluster(t, n, t.Context())
		vol, req := stagedVolume(t, n, "config", fileURL(remote))
		old, _ := n.demands.cachedVolume("config")
		deleteVolume(t, n, "config")
		reported.Delete(old)
		synctest.Wait()

		reclaimedVolume(t, n, "again", "config", corev1.PersistentVolumeReclaimRetain)
		driverCommit(t, n, vol, map[string]string{"a": "local"})
		refusingGit(t, "push")
		unstage(t, n, req)

		// The watch can miss the whole life of the new volume, so its
		// Retain must be on disk too.
		checkRetainedCommit(t, n, remote, vol)
	})
}

func TestReclaimKeepsTheTreeUntilAnAPIServerConfirmsTheDelete(t *testing.T) {
	for _, c := range []struct {
		name   string
		answer func() (bool, runtime.Object, error)
	}{
		{"the list fails", func() (bool, runtime.Object, error) {
			return true, nil, errors.New("the API server is shutting down")
		}},
		{"the list is partial", func() (bool, runtime.Object, error) {
			return true, &corev1.PersistentVolumeList{ListMeta: metav1.ListMeta{Continue: "next"}}, nil
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				n, remote, vol := unstagedWithFailedPush(t)
				var recovered atomic.Bool
				answerLists(t, n, func() (bool, runtime.Object, error) {
					if recovered.Load() {
						return false, nil, nil
					}
					return c.answer()
				})
				n.sweepEvery = time.Minute
				go n.sweepPeriodically(t.Context())

				deleteVolume(t, n, vol.id)
				synctest.Wait()
				treeKept(t, n, vol.id, fileURL(remote), true)

				recovered.Store(true)
				time.Sleep(n.sweepEvery)
				synctest.Wait()
				treeKept(t, n, vol.id, fileURL(remote), false)
			})
		})
	}
}

func TestReclaimStopsWaitingForAnAPIServerThatNeverAnswers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n, remote, vol := unstagedWithFailedPush(t)
		deleteWithReclaimPending(t, n, vol.id)
		silent := apiservertest.Start(t, http.HandlerFunc(
			func(_ http.ResponseWriter, request *http.Request) { <-request.Context().Done() }))
		client, err := kubernetes.NewForConfig(silent.Config())
		if err != nil {
			t.Fatal(err)
		}
		n.demands.client = client
		started := time.Now()

		n.releaseVolume(t.Context(), vol.id)

		if took := time.Since(started); took == 0 || took > time.Minute {
			t.Errorf("reclaim took %s, want it to wait for at most a minute", took)
		}
		treeKept(t, n, vol.id, fileURL(remote), true)
	})
}

func TestReclaimAsksForTheNewestVolumesBeforeItRemovesATree(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n, remote, vol := unstagedWithFailedPush(t)
		deleteWithReclaimPending(t, n, vol.id)
		cluster(t, n).ClearActions()

		n.releaseVolume(t.Context(), vol.id)

		treeKept(t, n, vol.id, fileURL(remote), false)
		// An API server can answer a list that sets a resourceVersion
		// from an old cache.
		actions := cluster(t, n).Actions()
		if len(actions) != 1 {
			t.Fatalf("reclaim sent %v, want one list", actions)
		}
		list, isList := actions[0].(k8stesting.ListActionImpl)
		if !isList || list.ListOptions.ResourceVersion != "" {
			t.Errorf("reclaim sent %+v, want a list with no resourceVersion", actions[0])
		}
	})
}

func TestAStageDuringTheListIsRefusedAndRetried(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n, remote, vol := unstagedWithFailedPush(t)
		deleteWithReclaimPending(t, n, vol.id)
		req := stageRequest(t, vol.id, fileURL(remote), nil)
		var during error
		answerLists(t, n, func() (bool, runtime.Object, error) {
			_, during = n.NodeStageVolume(t.Context(), req)
			return true, &corev1.PersistentVolumeList{}, nil
		})

		n.releaseVolume(t.Context(), vol.id)

		if status.Code(during) != codes.Aborted {
			t.Errorf("the stage during the list returned %v, want Aborted", during)
		}
		if got := readTree(t, stageVolume(t, n, req).tree)["a"]; got != "one" {
			t.Errorf("the next stage has %q, want a new checkout of the remote", got)
		}
	})
}

// The API server built its answer before the new volume existed, and
// the watch reports the volume before reclaim reads the answer.
func TestAVolumeReportedDuringTheListKeepsTheTree(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n, _ := testNode(t, t.Output())
		remote := bareRemote(t, map[string]string{"a": "one"})
		reclaimedVolume(t, n, "config", "config", corev1.PersistentVolumeReclaimDelete)
		reported := silentWatch(t, n)
		watchCluster(t, n, t.Context())
		vol, req := stagedVolume(t, n, "config", fileURL(remote))
		old, _ := n.demands.cachedVolume("config")
		reported.Delete(old)
		synctest.Wait()
		again := csiVolume("config", driverName)
		again.Name = "again"
		again.Spec.PersistentVolumeReclaimPolicy = corev1.PersistentVolumeReclaimDelete
		answerLists(t, n, func() (bool, runtime.Object, error) {
			reported.Add(again)
			synctest.Wait()
			return true, &corev1.PersistentVolumeList{}, nil
		})

		unstage(t, n, req)

		treeKept(t, n, vol.id, fileURL(remote), true)
	})
}

// A delete can wait for its list as long as currentListTimeout.
func TestAnotherVolumeIsReportedWhileAReclaimWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n, remote, vol := unstagedWithFailedPush(t)
		reclaimedVolume(t, n, "other", "other", corev1.PersistentVolumeReclaimDelete)
		synctest.Wait()
		waiting := make(chan struct{})
		n.demands.client = waitingLists{n.demands.client, waiting}
		deleteVolume(t, n, vol.id)
		synctest.Wait()

		demandPull(t, n, "other", demandAt(0))
		synctest.Wait()

		n.demands.mu.Lock()
		_, seen := n.demands.seen["other"]
		n.demands.mu.Unlock()
		if !seen {
			t.Error("the demand of another volume waits for the reclaim's list")
		}
		treeKept(t, n, vol.id, fileURL(remote), true)
		close(waiting)
		synctest.Wait()
		treeKept(t, n, vol.id, fileURL(remote), false)
	})
}

// waitingLists delays each list of PersistentVolumes until the channel
// closes. A reactor cannot, because the fake clientset runs its reactors
// under one lock, which every other request then waits for.
type waitingLists struct {
	kubernetes.Interface
	until <-chan struct{}
}

func (w waitingLists) CoreV1() typedcorev1.CoreV1Interface {
	return waitingCore{w.Interface.CoreV1(), w.until}
}

type waitingCore struct {
	typedcorev1.CoreV1Interface
	until <-chan struct{}
}

func (w waitingCore) PersistentVolumes() typedcorev1.PersistentVolumeInterface {
	return waitingVolumes{w.CoreV1Interface.PersistentVolumes(), w.until}
}

type waitingVolumes struct {
	typedcorev1.PersistentVolumeInterface
	until <-chan struct{}
}

func (w waitingVolumes) List(ctx context.Context, options metav1.ListOptions) (*corev1.PersistentVolumeList, error) {
	<-w.until
	return w.PersistentVolumeInterface.List(ctx, options)
}

// The policy on disk can be that of an earlier volume with the same
// handle, whose tree this stage takes over.
func TestAStageOfAVolumeThatTheWatchHasNotReportedDropsTheOldPolicy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n, remote, vol := unstagedWithFailedPush(t)
		deleteWithReclaimPending(t, n, vol.id)
		n.mu.Lock()
		delete(n.pending, vol.id)
		n.mu.Unlock()

		_, req := stagedVolume(t, n, vol.id, fileURL(remote))
		unstage(t, n, req)

		treeKept(t, n, vol.id, fileURL(remote), true)
		if got := n.store.recordedPolicy(vol.id); got != "" {
			t.Errorf("the recorded policy is %q, want none", got)
		}
	})
}

func TestAPolicyFileThatCannotBeDeletedIsLogged(t *testing.T) {
	n, _ := testNode(t, t.Output())
	logs := &logbook{}
	n.logger = slog.New(slog.NewTextHandler(logs, nil))
	// os.Remove fails on a directory that has a file in it.
	writeFiles(t, n.store.policyFile("config"), map[string]string{"file": ""})

	n.recordStagePolicy(t.Context(), "config", stagePolicy{}, true)

	if !strings.Contains(logs.String(), "The reclaim policy file of an earlier volume was not deleted") {
		t.Errorf("the log is %q, want it to report the policy file", logs)
	}
}
