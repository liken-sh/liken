package main

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/container-storage-interface/spec/lib/go/csi"
	"github.com/liken-sh/liken/sqlite-operator/mounts"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestDataWaitSurvivesRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startPlugin(t, http.NotFoundHandler())
		w.req.VolumeContext["waitForData"] = "3m"
		w.agent.mount = func(ctx context.Context, _ mounts.MountRequest) error {
			<-ctx.Done()
			return ctx.Err()
		}
		// An expiring CSI RPC cancels the first request to the agent.
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
		defer cancel()
		equal(t, status.Code(w.publish(ctx)), codes.DeadlineExceeded)
		w.restart(t)
		var seconds int64
		w.agent.mount = func(ctx context.Context, r mounts.MountRequest) error { seconds = r.WaitForDataSeconds; return nil }
		check(t, w.publish(t.Context()))
		equal(t, seconds, 60)
	})
}

func TestThePodStartsWithoutTheData(t *testing.T) {
	for _, tc := range []struct {
		name, wait string
		filling    bool
		want       []string
	}{
		{"the time ended", "1m", true, []string{mountFailed, stillFilling}},
		{"the data came", "1m", false, []string{mountFailed}},
		{"no wait", "", true, []string{mountFailed}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := startPlugin(t, http.NotFoundHandler())
				w.req.VolumeContext["waitForData"] = tc.wait
				if tc.wait == "" {
					delete(w.req.VolumeContext, "waitForData")
				}
				w.agent.mount = func(context.Context, mounts.MountRequest) error {
					return &mounts.Error{Reason: mounts.StillFilling, Message: "The copy waits for a peer"}
				}
				equal(t, status.Code(w.publish(t.Context())), codes.Unavailable)
				time.Sleep(time.Minute) // The kubelet tries again after the time.
				w.agent.mount = func(context.Context, mounts.MountRequest) error { return nil }
				w.agent.answer.Filling = tc.filling
				check(t, w.publish(t.Context()))
				check(t, w.publish(t.Context())) // The kubelet can ask once more.
				synctest.Wait()
				var got []string
				for _, e := range w.posted.About("Pod", "reader") {
					got = append(got, e.Reason)
				}
				equal(t, got, tc.want)
			})
		})
	}
}

func TestNoDataWait(t *testing.T) {
	w := startPlugin(t, http.NotFoundHandler())
	delete(w.req.VolumeContext, "waitForData")
	var got mounts.MountRequest
	w.agent.mount = func(ctx context.Context, r mounts.MountRequest) error { got = r; return nil }
	check(t, w.publish(t.Context()))
	equal(t, got.WaitForDataSeconds, 0)
}

func TestOnlyInlineMounts(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*csi.NodePublishVolumeRequest)
	}{
		{"block", func(r *csi.NodePublishVolumeRequest) {
			r.VolumeCapability.AccessType = &csi.VolumeCapability_Block{Block: &csi.VolumeCapability_BlockVolume{}}
		}},
		{"persistent", func(r *csi.NodePublishVolumeRequest) { delete(r.VolumeContext, ephemeral) }},
		{"no ID", func(r *csi.NodePublishVolumeRequest) { r.VolumeId = "" }},
		{"no database", func(r *csi.NodePublishVolumeRequest) { delete(r.VolumeContext, "database") }},
		{"no namespace", func(r *csi.NodePublishVolumeRequest) {
			delete(r.VolumeContext, podNamespace)
			r.VolumeContext["namespace"] = "other"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := startPlugin(t, http.NotFoundHandler())
			tc.change(w.req)
			equal(t, status.Code(w.publish(t.Context())), codes.InvalidArgument)
			equal(t, w.table.binds, 0)
		})
	}
}

func TestAgentReasonInCSIError(t *testing.T) {
	for _, tc := range []struct {
		reason string
		code   codes.Code
	}{
		{mounts.NoSuchDatabase, codes.NotFound}, {mounts.BeingDeleted, codes.FailedPrecondition}, {mounts.SchemaNotAccepted, codes.FailedPrecondition},
		{mounts.CopyDamaged, codes.DataLoss}, {mounts.StillFilling, codes.Unavailable}, {mounts.Unavailable, codes.Unavailable},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			w := startPlugin(t, http.NotFoundHandler())
			w.agent.mount = func(context.Context, mounts.MountRequest) error {
				return &mounts.Error{Reason: tc.reason, Message: "not ready"}
			}
			err := w.publish(t.Context())
			equal(t, status.Code(err), tc.code)
			equal(t, strings.Contains(err.Error(), tc.reason), true)
		})
	}
}
