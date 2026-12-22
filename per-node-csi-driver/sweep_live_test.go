package main

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/container-storage-interface/spec/lib/go/csi"
	"github.com/prometheus/client_golang/prometheus/testutil"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

// runAPod publishes the handle to a pod and then unpublishes it, which
// leaves a copy on the node that no pod mounts.
func runAPod(t *testing.T, d *driver, handle string) {
	t.Helper()
	target := filepath.Join(t.TempDir(), "mount")
	if _, err := d.NodePublishVolume(t.Context(),
		publishing(handle, target, aPod("writer", "pod-uid-1"))); err != nil {
		t.Fatalf("NodePublishVolume: %v", err)
	}
	if _, err := d.NodeUnpublishVolume(t.Context(), &csi.NodeUnpublishVolumeRequest{
		VolumeId: handle, TargetPath: target,
	}); err != nil {
		t.Fatalf("NodeUnpublishVolume: %v", err)
	}
}

// A dropped connection leaves the informer with an old list and no
// error until client-go's health check gives up on the connection.
func TestTheSweepKeepsTheCopyOfAVolumeThatTheWatchHasNotReported(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := testDriver(t)
		client := fake.NewClientset(aVolume("example-store"))
		client.PrependWatchReactor("persistentvolumes",
			func(k8stesting.Action) (bool, watch.Interface, error) {
				return true, watch.NewFake(), nil
			})
		go newSweeper(d.node, client, time.Minute, quietLogger()).run(t.Context())
		synctest.Wait()
		if _, err := client.CoreV1().PersistentVolumes().Create(t.Context(),
			aVolume("new-store"), metav1.CreateOptions{}); err != nil {
			t.Fatalf("creating the volume: %v", err)
		}
		runAPod(t, d, "new-store")

		time.Sleep(2 * time.Minute)

		waitForCopies(t, d, "new-store")
	})
}

func TestTheSweepDeletesACopyThatTheAPIServerNamesNoVolumeFor(t *testing.T) {
	d := testDriver(t)
	runAPod(t, d, "some-cache")
	client := fake.NewClientset(aVolume("example-store"))

	newSweeper(d.node, client, time.Hour, quietLogger()).sweep(t.Context(), map[string]bool{})

	if got := copiesIn(t, d); len(got) != 0 {
		t.Errorf("the store has copies %v, want none", got)
	}
	// An API server can answer a list that sets a resourceVersion from
	// an old cache.
	actions := client.Actions()
	if len(actions) != 1 {
		t.Fatalf("the sweep sent %v, want one list", actions)
	}
	list, isList := actions[0].(k8stesting.ListActionImpl)
	if !isList || list.ListOptions.ResourceVersion != "" {
		t.Errorf("the sweep sent %+v, want a list with no resourceVersion", actions[0])
	}
}

func TestASweepWithNoCopyToDeleteAsksTheAPIServerNothing(t *testing.T) {
	d := testDriver(t)
	runAPod(t, d, "example-store")
	client := fake.NewClientset(aVolume("example-store"))

	newSweeper(d.node, client, time.Hour, quietLogger()).
		sweep(t.Context(), map[string]bool{"example-store": true})

	if actions := client.Actions(); len(actions) != 0 {
		t.Errorf("the sweep sent %v, want no request", actions)
	}
}

func TestAListThatIsNotCompleteDeletesNothingAndTheNextSweepRetries(t *testing.T) {
	for _, c := range []struct {
		name   string
		answer runtime.Object
		err    error
		logged string
	}{
		{
			name: "the list fails",
			err:  errors.New("the API server is shutting down"), logged: "the API server is shutting down",
		},
		{
			name:   "the list is partial",
			answer: &corev1.PersistentVolumeList{ListMeta: metav1.ListMeta{Continue: "next"}},
			logged: "only part of the PersistentVolumes",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := testDriver(t)
			runAPod(t, d, "some-cache")
			client := fake.NewClientset()
			answers := 0
			client.PrependReactor("list", "persistentvolumes",
				func(k8stesting.Action) (bool, runtime.Object, error) {
					answers++
					return answers == 1, c.answer, c.err
				})
			written := &bytes.Buffer{}
			sweeper := newSweeper(d.node, client, time.Hour, slog.New(slog.NewTextHandler(written, nil)))

			sweeper.sweep(t.Context(), map[string]bool{})

			if got := copiesIn(t, d); len(got) != 1 {
				t.Errorf("after the first list the store has copies %v, want some-cache", got)
			}
			if !strings.Contains(written.String(), c.logged) {
				t.Errorf("the log reads %q, want it to say %q", written, c.logged)
			}

			sweeper.sweep(t.Context(), map[string]bool{})

			if got := copiesIn(t, d); len(got) != 0 {
				t.Errorf("after the next sweep the store has copies %v, want none", got)
			}
		})
	}
}

func TestAListThatStallsEndsAndDeletesNothing(t *testing.T) {
	for _, c := range []struct{ name, sent string }{
		{"after the headers", ""},
		{"inside the answer", `{"kind":"PersistentVolumeList","apiVersion":"v1","metadata":{},"items":[`},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d := testDriver(t)
				runAPod(t, d, "some-cache")
				stalled := apiservertest.Start(t, http.HandlerFunc(
					func(w http.ResponseWriter, request *http.Request) {
						w.Header().Set("Content-Type", "application/json")
						_, _ = io.WriteString(w, c.sent)
						_ = http.NewResponseController(w).Flush()
						<-request.Context().Done()
					}))
				client, err := kubernetes.NewForConfig(stalled.Config())
				if err != nil {
					t.Fatalf("building the client: %v", err)
				}
				started := time.Now()

				newSweeper(d.node, client, time.Hour, quietLogger()).sweep(t.Context(), map[string]bool{})

				if took := time.Since(started); took == 0 || took > time.Minute {
					t.Errorf("the sweep took %s, want it to wait for at most a minute", took)
				}
				waitForCopies(t, d, "some-cache")
			})
		})
	}
}

// The reactor runs after the API server has built its answer and before
// the sweep reads it, so the answer names no volume although the pod
// already has one.
func TestAPodThatRunsWhileTheListIsInFlightKeepsItsCopy(t *testing.T) {
	d := testDriver(t)
	runAPod(t, d, "some-cache")
	runAPod(t, d, "third-copy")
	client := fake.NewClientset()
	client.PrependReactor("list", "persistentvolumes",
		func(k8stesting.Action) (bool, runtime.Object, error) {
			runAPod(t, d, "some-cache")
			return true, &corev1.PersistentVolumeList{}, nil
		})

	newSweeper(d.node, client, time.Hour, quietLogger()).sweep(t.Context(), map[string]bool{})

	if got := strings.Join(copiesIn(t, d), " "); got != "some-cache" {
		t.Errorf("the store has copies [%s], want some-cache alone", got)
	}
}

// slowMounts stops in Mount until the test closes release.
type slowMounts struct {
	recordedMounts
	inMount, release chan struct{}
}

func (s *slowMounts) Mount(string, string, string, uintptr, string) error {
	close(s.inMount)
	<-s.release
	return nil
}

// A publish writes its mount record only after the mount, so a sweep
// that marks the copies during the mount finds no record.
func TestASweepThatStartsDuringAPublishKeepsTheCopy(t *testing.T) {
	for _, c := range []struct {
		name string
		// mountEndsDuringTheList lets the publish finish before the sweep
		// reads the list. Otherwise it finishes after the sweep.
		mountEndsDuringTheList bool
	}{
		{"the publish ends during the list", true},
		{"the publish ends after the sweep", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d := testDriver(t)
				runAPod(t, d, "some-cache")
				runAPod(t, d, "third-copy")
				mounts := &slowMounts{inMount: make(chan struct{}), release: make(chan struct{})}
				d.node.mounts = mounts
				target := filepath.Join(t.TempDir(), "mount")
				published := make(chan error, 1)
				go func() {
					_, err := d.NodePublishVolume(t.Context(),
						publishing("some-cache", target, aPod("reader", "pod-uid-2")))
					published <- err
				}()
				<-mounts.inMount
				release := sync.OnceFunc(func() {
					close(mounts.release)
					synctest.Wait()
				})
				client := fake.NewClientset()
				client.PrependReactor("list", "persistentvolumes",
					func(k8stesting.Action) (bool, runtime.Object, error) {
						if c.mountEndsDuringTheList {
							release()
						}
						return true, &corev1.PersistentVolumeList{}, nil
					})

				newSweeper(d.node, client, time.Hour, quietLogger()).sweep(t.Context(), map[string]bool{})
				release()

				if err := <-published; err != nil {
					t.Fatalf("NodePublishVolume: %v", err)
				}
				waitForCopies(t, d, "some-cache")
			})
		})
	}
}

// The filesystem can have no free inode for a new directory, and
// copies/ can be a mount of its own. A store whose root takes no new
// entry stands for both.
func TestASweepDeletesACopyWithoutANewEntryOutsideCopies(t *testing.T) {
	d := testDriver(t)
	runAPod(t, d, "some-cache")
	readOnly(t, d.store.root)

	newSweeper(d.node, fake.NewClientset(), time.Hour, quietLogger()).sweep(t.Context(), map[string]bool{})

	if left, err := os.ReadDir(filepath.Join(d.store.root, copiesDirectory)); err != nil || len(left) != 0 {
		t.Errorf("copies/ has %v and the error %v, want it empty", left, err)
	}
}

func readOnly(t *testing.T, dir string) {
	t.Helper()
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatalf("closing the directory: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
}

// aCopyThatCannotGo makes a copy with files that the driver cannot
// delete until the test makes the returned path writeable.
func aCopyThatCannotGo(t *testing.T, d *driver, handle string) string {
	t.Helper()
	runAPod(t, d, handle)
	inner := filepath.Join(d.store.copyPath(handle), "inner")
	if err := os.MkdirAll(filepath.Join(inner, "deep"), 0o755); err != nil {
		t.Fatalf("making the inner directory: %v", err)
	}
	if err := os.Chmod(inner, 0o500); err != nil {
		t.Fatalf("closing the inner directory: %v", err)
	}
	moved := filepath.Join(d.store.removedPath(handle), "inner")
	t.Cleanup(func() { _ = os.Chmod(moved, 0o700) })
	return moved
}

func TestFilesThatASweepCouldNotDeleteGoWithALaterSweep(t *testing.T) {
	d := testDriver(t)
	moved := aCopyThatCannotGo(t, d, "some-cache")
	d.metrics.record("some-cache", 10)
	written := &bytes.Buffer{}
	sweeper := newSweeper(d.node, fake.NewClientset(), time.Hour,
		slog.New(slog.NewTextHandler(written, nil)))

	sweeper.sweep(t.Context(), map[string]bool{})
	sweeper.sweep(t.Context(), map[string]bool{})

	directory := filepath.Base(d.store.removedPath("some-cache"))
	for _, line := range []string{
		"Could not delete the files of the copy, and the next sweep retries\" volume=some-cache directory=" + directory,
		"Could not delete the files that an earlier sweep left, and the next sweep retries",
	} {
		if !strings.Contains(written.String(), line) {
			t.Errorf("the log reads %q, want it to say %q", written, line)
		}
	}
	if got := copiesIn(t, d); len(got) != 0 {
		t.Errorf("the store has copies %v, want none", got)
	}
	if got := testutil.CollectAndCount(d.metrics.copyBytes); got != 0 {
		t.Errorf("per_node_csi_copy_bytes has %d series, want none for the removed copy", got)
	}

	if err := os.Chmod(moved, 0o700); err != nil {
		t.Fatalf("opening the inner directory: %v", err)
	}
	sweeper.sweep(t.Context(), map[string]bool{})

	if _, err := os.Stat(d.store.removedPath("some-cache")); !os.IsNotExist(err) {
		t.Errorf("reading the removed copy returned %v, want its files gone", err)
	}
	if want := "Deleted the files that an earlier sweep left\" directory=" + directory; !strings.Contains(written.String(), want) {
		t.Errorf("the log reads %q, want it to say %q", written, want)
	}
}

// A driver can stop between the rename and the deletion.
func TestAVolumeWithTheHandleOfARemovedCopyStartsEmpty(t *testing.T) {
	d := testDriver(t)
	aCopyThatCannotGo(t, d, "some-cache")
	newSweeper(d.node, fake.NewClientset(), time.Hour, quietLogger()).sweep(t.Context(), map[string]bool{})

	later := driverIn(t, d.store.root)
	runAPod(t, later, "some-cache")

	if left, err := os.ReadDir(later.store.copyPath("some-cache")); err != nil || len(left) != 0 {
		t.Errorf("the new copy has %v and the error %v, want it empty", left, err)
	}
	if got := copiesIn(t, later); len(got) != 1 {
		t.Errorf("the store has copies %v, want some-cache alone", got)
	}
}
