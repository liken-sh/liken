package watchlog

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/klog/v2"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

func forbidden(verb string) error {
	return apierrors.NewForbidden(schema.GroupResource{Resource: "pods"}, "", errors.New("cannot "+verb))
}

// noRoute is what a client gets without a route, with a port of its own at each
// attempt.
func noRoute(attempt int) error {
	return fmt.Errorf("failed to list, attempt %d: %w", attempt,
		&net.OpError{Op: "dial", Net: "tcp", Source: &net.TCPAddr{Port: 40000 + attempt}, Err: os.NewSyscallError("connect", syscall.EHOSTUNREACH)})
}

// expired is what a client gets from a server with an expired certificate, or
// with a clock that is wrong. The text has the current time.
func expired(int) error {
	return &tls.CertificateVerificationError{Err: x509.CertificateInvalidError{Cert: &x509.Certificate{}, Reason: x509.Expired,
		Detail: "current time " + time.Now().Format(time.RFC3339) + " is after 1999-12-01T00:00:00Z"}}
}

// reflect logs an error as client-go's reflector does, every half minute.
func reflect(ctx context.Context, attempts int, failure func(attempt int) error) {
	for attempt := range attempts {
		// The message is a copy of the text in client-go. The refused watches of
		// the informer package run client-go itself.
		klog.LoggerWithName(klog.FromContext(ctx), "UnhandledError").WithValues("reflector", "r").Error(failure(attempt), "Failed to watch", "type", "t")
		time.Sleep(30 * time.Second)
	}
}

func TestACauseIsLoggedOnceAnHour(t *testing.T) {
	cases := []struct {
		name     string
		attempts int
		failure  func(int) error
		want     int
	}{
		{"for an hour", 120, func(int) error { return forbidden("list") }, 1},
		{"for a day", 24 * 120, func(int) error { return forbidden("list") }, 24},
		{"with a new cause", 60, func(n int) error { return forbidden([]string{"list", "watch"}[n/30]) }, 2},
		{"with two causes in turn", 120, func(n int) error { return forbidden([]string{"list", "watch"}[n%2]) }, 2},
		{"with another port at each attempt", 120, noRoute, 1},
		{"with an expired certificate", 120, expired, 1},
		{"with an answer that has no text", 60, func(n int) error { return fmt.Errorf("status %d: %w", []int{500, 503}[n/30], errors.New("")) }, 2},
		{"with a text of its own at each attempt", 120, func(n int) error { return fmt.Errorf("request %d failed", n) }, 10},
		{"when the program ends", 1, func(int) error { return fmt.Errorf("get: %w", context.Canceled) }, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, lines := apiservertest.CaptureLog(t)
				_, ctx = New(ctx, "liken-system/pods")
				reflect(ctx, c.attempts, c.failure)
				if got := len(lines.About(`watch="liken-system/pods"`)); got != c.want || got != len(lines.Lines()) {
					t.Errorf("%d attempts logged %d lines, want %d:\n%s", c.attempts, got, c.want, strings.Join(lines.Lines(), "\n"))
				}
			})
		})
	}
}

func TestAnAcceptedWatchEndsTheTrouble(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, lines := apiservertest.CaptureLog(t)
		log, ctx := New(ctx, "pods")
		log.Accepted()
		for range 2 {
			reflect(ctx, 4, func(int) error { return forbidden("list") })
			log.Accepted()
			log.Accepted()
			time.Sleep(5 * time.Minute)
		}
		synctest.Wait()
		var said []string
		for _, line := range lines.Lines() {
			_, message, _ := strings.Cut(line, "] ")
			said = append(said, message)
		}
		failed := `"The watch failed, trying again until it succeeds" err="pods is forbidden: cannot list" watch="pods"`
		works := `"The watch works again" watch="pods" after="2m0s"`
		if want := []string{failed, works, failed, works}; !slices.Equal(said, want) {
			t.Errorf("the log has\n%s\nwant\n%s", strings.Join(said, "\n"), strings.Join(want, "\n"))
		}
	})
}

// The API server can accept a watch and end it at once, again and again.
func TestAWatchThatNeverLastsDoesNotWorkAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, lines := apiservertest.CaptureLog(t)
		log, ctx := New(ctx, "pods")
		for range 100 {
			reflect(ctx, 1, func(int) error { return forbidden("list") })
			log.Accepted()
			time.Sleep(5 * time.Second)
		}
		if got := lines.Lines(); len(got) != 1 {
			t.Errorf("the log has %d lines, want 1:\n%s", len(got), strings.Join(got, "\n"))
		}
	})
}

func TestTheLastLineOfAnHourSaysThatMoreAreLeftOut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, lines := apiservertest.CaptureLog(t)
		_, ctx = New(ctx, "pods")
		reflect(ctx, 15, func(n int) error { return fmt.Errorf("request %d failed", n) })
		for i, line := range lines.Lines() {
			if says := strings.Contains(line, "left out"); says != (i == 9) {
				t.Errorf("line %d is %q", i+1, line)
			}
		}
	})
}

// A logger that discards its lines has no sink.
func TestALoggerWithoutASink(t *testing.T) {
	log, ctx := New(klog.NewContext(t.Context(), klog.Logger{}), "pods")
	klog.FromContext(ctx).Info("Warning: watch ended with error")
	log.Accepted()
}

func TestTheOtherLinesOfTheReflectorPass(t *testing.T) {
	ctx, lines := apiservertest.CaptureLog(t)
	_, ctx = New(ctx, "pods")
	for range 2 {
		klog.FromContext(ctx).Error(nil, "Unexpected watch event object type")
		klog.FromContext(ctx).Info("Warning: watch ended with error")
	}
	if got := len(lines.Lines()); got != 4 {
		t.Errorf("4 other lines left %d in the log", got)
	}
	// Each line starts with the file that logged it.
	if got := len(lines.About(" watchlog_test.go:")); got != 4 {
		t.Errorf("%d of the 4 lines name this file, want all", got)
	}
}

func TestAPermissionThatComesLateIsNoticedSoon(t *testing.T) {
	cases := []struct {
		name        string
		allowed     time.Duration
		failure     error
		wantAfter   time.Duration
		wantAllowed bool
	}{
		{"at once", 0, forbidden("list"), 0, true},
		{"a moment after the pod", 20 * time.Second, forbidden("list"), refusedWait, true},
		{"after the first minute", time.Hour, forbidden("list"), AtFirst + refusedWait, false},
		{"another failure", time.Hour, noRoute(1), 0, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, _ := apiservertest.CaptureLog(t)
				log, ctx := New(ctx, "pods")
				start := time.Now()
				err := log.UntilAllowed(ctx, func() error {
					if time.Since(start) >= c.allowed {
						return nil
					}
					return c.failure
				})
				if (err == nil) != c.wantAllowed {
					t.Errorf("UntilAllowed returned %v", err)
				}
				latest := c.wantAfter
				if c.wantAllowed {
					latest += c.allowed
				}
				if took := time.Since(start); took > latest {
					t.Errorf("UntilAllowed returned after %s, want at most %s", took, latest)
				}
			})
		})
	}
}

func TestAProgramThatEndsDoesNotWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, _ := apiservertest.CaptureLog(t)
		log, ctx := New(ctx, "pods")
		ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		defer cancel()
		start := time.Now()
		_ = log.UntilAllowed(ctx, func() error { return forbidden("list") })
		if took := time.Since(start); took != 1500*time.Millisecond {
			t.Errorf("UntilAllowed returned after %s, want when the context ended", took)
		}
	})
}
