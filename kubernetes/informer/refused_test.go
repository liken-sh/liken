package informer

import (
	"context"
	"net"
	"net/http"
	"os"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"k8s.io/client-go/dynamic"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

// refusing serves things to a client that may not read them yet.
func refusing(t *testing.T) (*apiservertest.Refusal, dynamic.Interface) {
	t.Helper()
	server := apiservertest.Start(t, newWatchServer(thingsPath, [][]thing{{newThing("a", "7", 1)}}))
	refusal := server.Refuse("things")
	client, err := dynamic.NewForConfig(server.Config())
	if err != nil {
		t.Fatalf("creating the dynamic client: %v", err)
	}
	return refusal, client
}

func TestARefusedWatchIsLoggedOnceAndGoesOnWithThePermission(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		refusal, client := refusing(t)
		ctx, log := apiservertest.CaptureLog(t)
		c := Start(ctx, client, Source{Resource: thingResource}, Options{})
		refusal.Outlast(t, log, c.Synced)
	})
}

// An upgrade can bring the pod some seconds before its ClusterRole.
func TestAPermissionSoonAfterTheStartCountsWithinSeconds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		refusal, client := refusing(t)
		c := Start(t.Context(), client, Source{Resource: thingResource}, Options{})
		time.Sleep(40 * time.Second)
		refusal.Allow()
		time.Sleep(4 * time.Second)
		synctest.Wait()
		if !c.Synced() {
			t.Error("4 seconds after the permission, the store isn't synced")
		}
	})
}

// An operator can end a watch that it may not have, and read the object with a
// GET instead.
func TestAWatchThatEndsAtTheRefusalLogsNoRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, client := refusing(t)
		ctx, log := apiservertest.CaptureLog(t)
		ctx, stop := context.WithCancel(ctx)
		c := Start(ctx, client, Source{Resource: thingResource}, Options{ListFailed: func(error) { stop() }})
		<-c.Done()
		if lines := log.Lines(); len(lines) != 0 {
			t.Errorf("a watch that ended logged %q, want no line", lines)
		}
	})
}

// The reflector's own retries of a refused connection log nothing.
func TestAnOutageOfAnHourIsLoggedOnce(t *testing.T) {
	cases := []struct {
		name   string
		status int
		err    error
	}{
		{name: "the API server is overloaded", status: http.StatusServiceUnavailable},
		{name: "the API server fails", status: http.StatusInternalServerError},
		{name: "the token is refused", status: http.StatusUnauthorized},
		{name: "the API server doesn't serve the kind", status: http.StatusNotFound},
		{name: "no route", err: &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.EHOSTUNREACH)}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fake := newWatchServer(thingsPath, [][]thing{{newThing("a", "7", 1)}})
				client := testWatcher(t, fake)
				ctx, log := apiservertest.CaptureLog(t)
				watched := Start(ctx, client, Source{Resource: thingResource}, Options{UnreadyOnWatchError: true})
				time.Sleep(time.Minute)

				// The failure is there before the watch ends, or the watch could
				// come back in between.
				fake.failing(c.status)
				fake.network.failing(c.err)
				fake.server.SetDown(true)
				fake.server.SetDown(false)
				time.Sleep(time.Hour)
				synctest.Wait()
				if lines := log.About("things"); watched.Synced() || len(lines) != 1 {
					t.Errorf("Synced is %t, and the hour logged %d lines, want false and 1", watched.Synced(), len(lines))
				}

				fake.failing(0)
				fake.network.failing(nil)
				time.Sleep(2*time.Minute + time.Second)
				synctest.Wait()
				if lines := log.About("works again"); !watched.Synced() || len(lines) != 1 {
					t.Errorf("Synced is %t with %d lines about the end, want true and 1", watched.Synced(), len(lines))
				}
			})
		})
	}
}
