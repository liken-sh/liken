package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"testing"
	"testing/synctest"
	"time"

	"github.com/container-storage-interface/spec/lib/go/csi"
	"github.com/liken-sh/liken/sqlite-operator/mounts"
	"golang.org/x/sys/unix"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func (w *csiWorld) restart(t *testing.T) {
	t.Helper()
	w.close()
	w.csiNode = newCSINode(t.Context(), w.id, w.state, w.pods, w.agent, w.api, w.table)
	t.Cleanup(w.close)
	check(t, w.restore())
}

func TestRecoverHolds(t *testing.T) {
	w := startPlugin(t, http.NotFoundHandler())
	check(t, w.publish(t.Context()))
	w.req = requestFor(t, w.pods, "second")
	check(t, w.publish(t.Context()))
	w.restart(t)
	check(t, w.publish(t.Context()))
	equal(t, w.table.binds, 2)
	check(t, w.leave(t.Context()))
	equal(t, len(w.holds.copies), 1)
	w.req = requestFor(t, w.pods, "data")
	check(t, w.leave(t.Context()))
	equal(t, len(w.holds.copies), 0)
}

func (w *csiWorld) leave(ctx context.Context) error {
	_, err := w.NodeUnpublishVolume(ctx, &csi.NodeUnpublishVolumeRequest{
		TargetPath: w.req.TargetPath, VolumeId: w.req.VolumeId,
	})
	return err
}

func nodeAPI(cordoned bool) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/nodes/node-1", func(w http.ResponseWriter, r *http.Request) {
		if cordoned {
			io.WriteString(w, `{"spec":{"unschedulable":true}}`)
			return
		}
		io.WriteString(w, `{"spec":{}}`)
	})
	return mux
}

func TestOrdinaryExit(t *testing.T) {
	for _, tc := range []struct {
		name    string
		handler http.Handler
	}{
		{"schedulable", nodeAPI(false)}, {"missing", http.NotFoundHandler()},
		{"offline", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() })},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := startPlugin(t, tc.handler)
				check(t, w.publish(t.Context()))
				started := time.Now()
				check(t, w.leave(t.Context()))
				check(t, w.leave(t.Context()))
				equal(t, time.Since(started) <= 5*time.Second, true)
				equal(t, len(w.table.entries), 0)
			})
		})
	}
}

func TestReleaseAfterUnmountEvenWithoutPodOrDatabase(t *testing.T) {
	w := startPlugin(t, nodeAPI(true))
	check(t, w.publish(t.Context()))
	w.restart(t)
	check(t, os.Rename(w.agent.answer.Directory, w.agent.answer.Directory+".deleted"))
	var released []string
	w.agent.release = func(ctx context.Context, r mounts.ReleaseRequest) error {
		equal(t, len(w.table.entries), 0)
		released = append(released, r.DatabaseUID)
		return unix.ECONNREFUSED
	}
	w.table.detachErr = unix.EBUSY
	equal(t, status.Code(w.leave(t.Context())), codes.Internal)
	equal(t, len(released), 0)
	w.table.detachErr = nil
	check(t, w.leave(t.Context()))
	check(t, w.leave(t.Context()))
	equal(t, len(released), 1)
	equal(t, released[0], "db-1")
}

func TestDrainBudgetAcrossRetriesAndRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startPlugin(t, nodeAPI(true))
		check(t, w.publish(t.Context()))
		var waits []int64
		w.agent.release = func(ctx context.Context, r mounts.ReleaseRequest) error {
			waits = append(waits, r.WaitSeconds)
			<-ctx.Done()
			return ctx.Err()
		}
		start := time.Now()
		// The first kubelet RPC expires halfway through the release.
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
		defer cancel()
		equal(t, status.Code(w.leave(ctx)), codes.DeadlineExceeded)
		equal(t, len(w.table.entries), 0)
		w.restart(t)
		check(t, w.leave(t.Context()))
		equal(t, time.Since(start), 4*time.Minute)
		equal(t, len(waits), 2)
		equal(t, waits[0], 240)
		equal(t, waits[1], 120)
		check(t, w.leave(t.Context()))
		equal(t, time.Since(start), 4*time.Minute)
	})
}

func TestIndependentReleases(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startPlugin(t, nodeAPI(true))
		first := w.req
		check(t, w.publish(t.Context()))
		w.req = requestFor(t, w.pods, "second")
		check(t, w.publish(t.Context()))
		w.agent.release = func(ctx context.Context, r mounts.ReleaseRequest) error { <-ctx.Done(); return ctx.Err() }
		start := time.Now()
		done := make(chan error, 2)
		go func() {
			_, err := w.NodeUnpublishVolume(t.Context(), &csi.NodeUnpublishVolumeRequest{VolumeId: first.VolumeId, TargetPath: first.TargetPath})
			done <- err
		}()
		go func() { done <- w.leave(t.Context()) }()
		synctest.Wait()
		equal(t, len(w.table.entries), 0)
		check(t, w.leave(t.Context()))
		equal(t, time.Since(start), 4*time.Minute)
		synctest.Wait()
		equal(t, len(done), 2)
		check(t, <-done)
		check(t, <-done)
	})
}

func TestBadRecordCannotPreventUnmount(t *testing.T) {
	w := startPlugin(t, nodeAPI(false))
	check(t, w.publish(t.Context()))
	check(t, os.WriteFile(w.filename(w.req.TargetPath), make([]byte, 33<<10), 0600))
	check(t, w.leave(t.Context()))
	equal(t, len(w.table.entries), 0)
}

func TestEarlyConfirmation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startPlugin(t, nodeAPI(true))
		check(t, w.publish(t.Context()))
		var got mounts.ReleaseRequest
		w.agent.release = func(ctx context.Context, r mounts.ReleaseRequest) error { got = r; return nil }
		start := time.Now()
		check(t, w.leave(t.Context()))
		equal(t, time.Since(start), 0)
		equal(t, got, mounts.ReleaseRequest{DatabaseUID: "db-1", WaitSeconds: 240})
	})
}

// TestARecordOutlivesItsMount has a machine that lost power, and a pod that was
// deleted before it came back.
func TestARecordOutlivesItsMount(t *testing.T) {
	w := startPlugin(t, nodeAPI(false))
	check(t, w.publish(t.Context()))
	clear(w.table.entries)
	w.restart(t)
	_, err := os.Stat(w.filename(w.req.TargetPath))
	equal(t, errors.Is(err, os.ErrNotExist), true)
	equal(t, len(w.holds.targets), 0)
	check(t, w.publish(t.Context())) // The kubelet mounts again for a pod that is there.
	_, err = os.Stat(w.filename(w.req.TargetPath))
	check(t, err)
}

// TestALockOfAProgramOnItsVolume has a program in a pod that locks the
// directory of the volume, as "flock /data" does. The plugin starts again
// meanwhile, and another pod mounts the copy.
func TestALockOfAProgramOnItsVolume(t *testing.T) {
	w := startPlugin(t, nodeAPI(false))
	check(t, w.publish(t.Context()))
	volume, err := os.Open(w.agent.answer.Directory)
	check(t, err)
	defer volume.Close()
	check(t, unix.Flock(int(volume.Fd()), unix.LOCK_EX|unix.LOCK_NB))
	w.restart(t)
	equal(t, len(w.holds.targets), 1)
	w.req = requestFor(t, w.pods, "second")
	check(t, w.publish(t.Context()))
}

// TestALogThatDoesNotOpenAtTheStart has a file that is missing for a moment.
func TestALogThatDoesNotOpenAtTheStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startPlugin(t, nodeAPI(false))
		check(t, w.publish(t.Context()))
		shm := w.agent.answer.Directory + "/database.sqlite-shm"
		check(t, os.Rename(shm, shm+".away"))
		w.restart(t)
		held := func() (open bool) {
			w.holds.mu.Lock()
			defer w.holds.mu.Unlock()
			for _, h := range w.holds.copies {
				h.mu.Lock()
				open = open || h.db != nil
				h.mu.Unlock()
			}
			return open
		}
		equal(t, held(), false)
		check(t, os.Rename(shm+".away", shm))
		time.Sleep(5 * time.Second)
		synctest.Wait()
		equal(t, held(), true)
		check(t, w.leave(t.Context()))
		equal(t, len(w.holds.copies), 0)
	})
}

// TestAMountWithoutARecordIsLockedLater has another process that has the lock for
// a moment, while the plugin starts.
func TestAMountWithoutARecordIsLockedLater(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startPlugin(t, nodeAPI(false))
		check(t, w.publish(t.Context()))
		check(t, os.WriteFile(w.filename(w.req.TargetPath), []byte("damaged"), 0o600))
		w.close()
		taken, err := lockCopy(w.state, w.directory(t), exclusive)
		check(t, err)
		w.restart(t)
		equal(t, w.holds.locked(), 0)
		check(t, taken.Close())
		time.Sleep(5 * time.Second)
		synctest.Wait()
		equal(t, w.holds.locked(), 1)
	})
}

func (h *holds) locked() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.targets)
}

// TestAnotherDirectoryInThePlaceOfAMountedCopy must not hold the wrong files, because the
// agent could then move the right ones away from the pod.
func TestAnotherDirectoryInThePlaceOfAMountedCopy(t *testing.T) {
	w := startPlugin(t, http.NotFoundHandler())
	check(t, w.publish(t.Context()))
	r, err := w.load(w.filename(w.req.TargetPath))
	check(t, err)
	check(t, w.reopen(r))
	check(t, os.Rename(w.copyDir(r.UID), w.copyDir(r.UID)+".moved"))
	check(t, createCopy(t, w.copyDir(r.UID)).Close())
	equal(t, w.reopen(r) != nil, true)
}
