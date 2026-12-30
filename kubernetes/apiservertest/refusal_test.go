package apiservertest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"k8s.io/klog/v2"
)

// status asks the server for url as client-go does for a list or a watch.
func status(t *testing.T, s *Server, url string) (int, string) {
	t.Helper()
	answer, err := s.Client().Get(Host + url)
	if err != nil {
		t.Fatal(err)
	}
	defer answer.Body.Close()
	body, _ := io.ReadAll(answer.Body)
	return answer.StatusCode, string(body)
}

func served(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "served") }

func TestARefusalIsForOneResourceUntilThePermission(t *testing.T) {
	server := Start(t, http.HandlerFunc(served))
	refusal := server.Refuse("jobs")

	for _, c := range []struct {
		url, says string
		code      int
	}{
		{"/apis/batch/v1/jobs", `jobs.batch is forbidden: User \"system:serviceaccount:liken-system:operator\" cannot list resource \"jobs\" in API group \"batch\"`, 403},
		{"/apis/batch/v1/namespaces/studio/jobs?watch=true", `cannot watch resource \"jobs\"`, 403},
		{"/apis/batch/v1/namespaces/studio/jobs/nightly", "served", 200},
		{"/api/v1/pods", "served", 200},
	} {
		if code, body := status(t, server, c.url); code != c.code || !strings.Contains(body, c.says) {
			t.Errorf("%s returned %d %q, want %d and %q", c.url, code, body, c.code, c.says)
		}
	}

	refusal.Allow()
	if code, _ := status(t, server, "/apis/batch/v1/jobs"); code != http.StatusOK {
		t.Errorf("after the permission the list returned %d, want 200", code)
	}
}

// verdict is a test that only records what Outlast reports.
type verdict struct {
	testing.TB
	errors []string
}

func (v *verdict) Errorf(format string, args ...any) {
	v.errors = append(v.errors, fmt.Sprintf(format, args...))
}

func TestOutlastFindsAProgramWithTheFault(t *testing.T) {
	for _, c := range []struct {
		name string
		// lines is what the program logs in the hour, and every is its wait between
		// two attempts. works is true for one that needs no permission.
		lines int
		every time.Duration
		works bool
		want  string
	}{
		{name: "a program without the fault", lines: 1, every: time.Minute},
		{name: "a log with a line at each attempt", lines: 190, every: time.Minute, want: "logged 190 lines"},
		{name: "a log that says nothing", lines: 0, every: time.Minute, want: "logged 0 lines"},
		{name: "a program that asks too seldom", lines: 1, every: 7 * time.Minute, want: "doesn't work with the pods"},
		{name: "a program that doesn't need the kind", lines: 1, every: time.Minute, works: true, want: "this test shows nothing"},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				server := Start(t, http.HandlerFunc(served))
				refusal := server.Refuse("pods")
				ctx, log := CaptureLog(t)
				for range c.lines {
					klog.FromContext(ctx).Error(errors.New("pods is forbidden"), "The watch failed")
				}
				var works atomic.Bool
				works.Store(c.works)
				go func() {
					for ctx.Err() == nil && !works.Load() {
						code, _ := status(t, server, "/api/v1/pods")
						works.Store(code == http.StatusOK)
						wait(ctx, c.every)
					}
				}()

				got := &verdict{TB: t}
				refusal.Outlast(got, log, works.Load)

				if said := strings.Join(got.errors, "\n"); (c.want == "") != (said == "") || !strings.Contains(said, c.want) {
					t.Errorf("Outlast reported %q, want %q", said, c.want)
				}
			})
		})
	}
}

func wait(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// failed is a test that has failed.
type failed struct {
	testing.TB
	cleanup func()
	logged  string
}

func (*failed) Failed() bool        { return true }
func (f *failed) Cleanup(do func()) { f.cleanup = do }
func (f *failed) Logf(format string, args ...any) {
	f.logged += fmt.Sprintf(format, args...)
}
func (f *failed) Log(args ...any) { f.logged += fmt.Sprintln(args...) }

func TestAFailedTestShowsTheLog(t *testing.T) {
	test := &failed{TB: t}
	ctx, log := CaptureLog(test)
	klog.FromContext(ctx).Info("The watch works again", "watch", "pods")

	test.cleanup()

	if len(log.Lines()) != 1 || !strings.Contains(test.logged, "The watch works again") {
		t.Errorf("the failed test shows %q for the lines %q, want the line in it", test.logged, log.Lines())
	}
}
