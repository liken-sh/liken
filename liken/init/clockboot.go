package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/liken-sh/liken/liken/api"
)

const followerClockWait = 90 * time.Second

// bootClock runs once, before the first k3s child starts. The runtime
// clock loop can only slew.
func bootClock(clk *clock, role api.Role, networkReady <-chan struct{}) *timeSync {
	var measured *timeSync
	if role == api.RoleFollower && len(clk.sources) > 0 {
		measured = waitForFollowerClock(clk.sources, networkReady)
	} else {
		measured = stepClockAtBoot(clk.sources)
	}
	clk.record(measured)
	clk.saveRTCIfAccurate(measured)
	return measured
}

// stepClockAtBoot keeps the leader's three attempts and the backoff of
// one, two and three seconds. Query time is additional to the backoff.
func stepClockAtBoot(sources []string) *timeSync {
	if len(sources) == 0 {
		fmt.Println("liken: time: no time sources declared, so the clock runs on the hardware clock alone")
		return nil
	}
	for attempt := range 3 {
		measured, err := queryTimeSources(context.Background(), sources)
		if err == nil {
			return correctBootClock(measured)
		}
		fmt.Fprintf(os.Stderr, "liken: time: querying time sources: %v\n", err)
		time.Sleep(time.Duration(attempt+1) * time.Second)
	}
	fmt.Fprintln(os.Stderr, "liken: time: no time source answered after 3 attempts, so boot continues on the hardware clock and the discipline loop keeps querying")
	return nil
}

func waitForFollowerClock(sources []string, networkReady <-chan struct{}) *timeSync {
	deadline := time.Now().Add(followerClockWait)
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()

	for delay := time.Second; time.Now().Before(deadline); delay = min(delay+time.Second, 5*time.Second) {
		measured, err, networkChanged := queryFollowerClock(ctx, sources, networkReady)
		if !time.Now().Before(deadline) {
			break
		}
		if networkChanged {
			continue
		}
		if err == nil {
			return correctBootClock(measured)
		}
		fmt.Fprintf(os.Stderr, "liken: time: querying time sources: %v\n", err)
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
		case <-networkReady:
		case <-timer.C:
		}
		timer.Stop()
	}

	fmt.Fprintf(os.Stderr, "liken: time: no time source answered within %s, so boot continues on the hardware clock and the discipline loop keeps querying\n", followerClockWait)
	return nil
}

// An address change can interrupt an exchange made on the old network.
// Wait for that exchange to return before starting another.
func queryFollowerClock(ctx context.Context, sources []string, networkReady <-chan struct{}) (*timeSync, error, bool) {
	type result struct {
		measured *timeSync
		err      error
	}
	queryCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	answered := make(chan result, 1)
	go func() {
		measured, err := queryTimeSources(queryCtx, sources)
		answered <- result{measured, err}
	}()
	select {
	case r := <-answered:
		return r.measured, r.err, false
	case <-networkReady:
		cancel()
		r := <-answered
		if r.err == nil {
			return r.measured, nil, false
		}
		return nil, nil, true
	}
}

// correctBootClock is the only code that steps the system clock.
func correctBootClock(measured *timeSync) *timeSync {
	if measured.offset.Abs() < stepThreshold {
		fmt.Printf("liken: time: clock is %s from %s (stratum %d), under the step threshold, so the discipline loop will slew it\n",
			measured.offset.Round(10*time.Microsecond), measured.source, measured.stratum)
		return measured
	}
	corrected := time.Now().Add(measured.offset)
	if err := setSystemClock(corrected); err != nil {
		fmt.Fprintf(os.Stderr, "liken: time: stepping the clock with clock_settime: %v\n", err)
		measured.stepFailed = true
		return measured
	}
	fmt.Printf("liken: time: stepped the clock by %s using %s (stratum %d), now %s\n",
		measured.offset.Round(time.Millisecond), measured.source, measured.stratum,
		corrected.Format(time.RFC3339))
	measured.at = time.Now()
	measured.stepped = true
	return measured
}
