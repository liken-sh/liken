package main

import (
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/sys/unix"

	"github.com/liken-sh/liken/liken/api"
)

func TestFollowerBootRetriesWhenTheNetworkGetsAnAddress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := installFakeClock(t, noTimeAnswer, timeAnswer(2*time.Second))
		ready := make(chan struct{}, 1)
		go func() {
			time.Sleep(250 * time.Millisecond)
			ready <- struct{}{}
		}()
		start := time.Now()
		clk := newClock([]string{"10.10.0.1"})

		measured := bootClock(clk, api.RoleFollower, ready)

		if measured == nil || !measured.stepped {
			t.Fatalf("the measurement is %+v, want a boot step", measured)
		}
		if waited := time.Since(start); waited != 250*time.Millisecond {
			t.Errorf("the boot waited %v, want 250ms", waited)
		}
		expectRTCWrites(t, f, 1)
	})
}

func TestFollowerBootWaitsForALeaderThatStartsLate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := installFakeClock(t)
		start := time.Now()
		queryTimeSources = func(ctx context.Context, sources []string) (*timeSync, error) {
			if time.Since(start) < 64*time.Second {
				return nil, errNoTimeAnswer
			}
			return &timeSync{offset: -3 * time.Second, at: time.Now(), source: sources[0], stratum: 2}, nil
		}

		measured := bootClock(newClock([]string{"10.10.0.1"}), api.RoleFollower, nil)

		if measured == nil || !measured.stepped {
			t.Fatalf("the measurement is %+v, want a boot step", measured)
		}
		expectRTCWrites(t, f, 1)
	})
}

func TestFollowerBootDeadlineIncludesAnInFlightQuery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := installFakeClock(t)
		start := time.Now()
		queryTimeSources = func(ctx context.Context, _ []string) (*timeSync, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}

		measured := bootClock(newClock([]string{"10.10.0.1"}), api.RoleFollower, nil)

		if measured != nil {
			t.Errorf("the measurement is %+v, want nil", measured)
		}
		if waited := time.Since(start); waited != 90*time.Second {
			t.Errorf("the boot waited %v, want 90s", waited)
		}
		expectRTCWrites(t, f, 0)
	})
}

func TestFollowerBootAddressChangeCancelsAnInFlightQuery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := installFakeClock(t, timeAnswer(2*time.Second))
		ready := make(chan struct{}, 1)
		started := make(chan struct{})
		query := queryTimeSources
		queryTimeSources = func(ctx context.Context, sources []string) (*timeSync, error) {
			select {
			case <-started:
				return query(ctx, sources)
			default:
				close(started)
				<-ctx.Done()
				return nil, ctx.Err()
			}
		}
		go func() {
			<-started
			time.Sleep(time.Second)
			ready <- struct{}{}
		}()
		start := time.Now()

		measured := bootClock(newClock([]string{"10.10.0.1"}), api.RoleFollower, ready)

		if measured == nil || !measured.stepped {
			t.Fatalf("the measurement is %+v, want a boot step", measured)
		}
		if waited := time.Since(start); waited != time.Second {
			t.Errorf("the boot waited %v, want 1s", waited)
		}
		expectRTCWrites(t, f, 1)
	})
}

func TestBootClockDoesNotSaveTheRTCAfterAFailedStep(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := installFakeClock(t, timeAnswer(-128*time.Millisecond))
		f.stepErr = unix.EPERM
		clk := newClock([]string{"10.10.0.1"})

		measured := bootClock(clk, api.RoleLeader, nil)

		if measured == nil || measured.stepped {
			t.Fatalf("the measurement is %+v, want a measurement without a successful step", measured)
		}
		expectRTCWrites(t, f, 0)
	})
}

// A connected peer that accepts the request and never answers must
// still release the client by its context deadline.
func TestClockQueryDeadlineInterruptsTheSNTPExchange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dial := dialTimeSource
		t.Cleanup(func() { dialTimeSource = dial })
		peerDone := make(chan struct{})
		dialTimeSource = func(context.Context, string, string) (net.Conn, error) {
			client, peer := net.Pipe()
			go func() {
				defer close(peerDone)
				defer peer.Close()
				io.Copy(io.Discard, peer)
			}()
			return client, nil
		}

		start := time.Now()
		ctx, cancel := context.WithTimeout(t.Context(), 750*time.Millisecond)
		defer cancel()
		measured, err := querySources(ctx, []string{"10.10.0.1"})
		<-peerDone

		if !errors.Is(err, context.DeadlineExceeded) || measured != nil {
			t.Errorf("the measurement is %+v with error %v, want a deadline error", measured, err)
		}
		if waited := time.Since(start); waited != 750*time.Millisecond {
			t.Errorf("the query waited %v, want 750ms", waited)
		}
	})
}

func TestFollowerBootKeepsAValidReplyWhenTheNetworkWakesIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := installFakeClock(t)
		ready := make(chan struct{}, 1)
		reply := &timeSync{offset: 2 * time.Second, at: time.Now(), stratum: 2}
		queryTimeSources = func(context.Context, []string) (*timeSync, error) {
			ready <- struct{}{}
			return reply, nil
		}

		measured := bootClock(newClock([]string{"10.10.0.1"}), api.RoleFollower, ready)

		if measured != reply || !reply.stepped {
			t.Errorf("the measurement is %+v, want the successful reply and step", measured)
		}
		expectRTCWrites(t, f, 1)
	})
}

func TestClockQueryAllowsADNSFallbackBeyondTheReplyTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dial := dialTimeSource
		t.Cleanup(func() { dialTimeSource = dial })
		dialTimeSource = func(ctx context.Context, _, _ string) (net.Conn, error) {
			if !sleepUnlessCancelled(ctx, 6*time.Second) {
				return nil, ctx.Err()
			}
			client, peer := net.Pipe()
			go func() {
				defer peer.Close()
				request := make([]byte, 48)
				if _, err := io.ReadFull(peer, request); err != nil {
					return
				}
				peer.Write(respondTo(request, syncedClock(), time.Now()))
			}()
			return client, nil
		}

		start := time.Now()
		ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
		defer cancel()
		measured, err := querySources(ctx, []string{"time.example.com"})

		if err != nil || measured == nil {
			t.Errorf("the measurement is %+v with error %v, want a valid response", measured, err)
		}
		if waited := time.Since(start); waited != 6*time.Second {
			t.Errorf("the query waited %v, want 6s", waited)
		}
	})
}
