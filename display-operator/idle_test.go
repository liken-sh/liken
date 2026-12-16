package main

import (
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// The controller uses the bubble's clock for both the sweeps and the
// panel reads. Count the walks of the graphics card even when there
// is no display to publish.
func startDisconnectedCard(t *testing.T) (*displayFixture, *atomic.Int32) {
	t.Helper()
	f := newDisplayFixture(t, recordedPanel(t, "lg-hdr-wqhd"))
	f.present["HDMI-A-1"] = false
	f.control.now = time.Now
	f.control.controls.now = time.Now
	var walks atomic.Int32
	f.control.outputs = func() []Output {
		walks.Add(1)
		return f.outputs()
	}
	go f.control.run(t.Context())
	synctest.Wait()
	return f, &walks
}

func TestQuietCardRescansOnlyOnTheBackstop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, walks := startDisconnectedCard(t)
		var publications, placements int
		publish := func() {
			publications++
			f.control.wake()
		}
		go runOutputLoop(t.Context(), outputEvents{}, outputEvents{}, publish, func() { placements++ })
		synctest.Wait()

		// Ignore the startup passes. Give the last tick its settle window.
		before := walks.Load()
		synctest.Sleep(10*time.Minute + settleWindow)
		publications--
		placements--

		t.Logf("in ten minutes with no monitor, %d publications, %d placements, %d Display walks",
			publications, placements, walks.Load()-before)
		if publications != 10 || placements != 10 || walks.Load()-before != 10 {
			t.Error("want one publication, placement and Display walk per minute")
		}
	})
}

func TestADelayedPublicationDoesNotSkipTheNextSweep(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, _ := startDisconnectedCard(t)
		f.present["HDMI-A-1"] = true
		f.control.wake()
		synctest.Wait()
		synctest.Sleep(backstopInterval + settleLimit)
		f.present["HDMI-A-1"] = false
		f.control.wake()
		synctest.Wait()

		synctest.Sleep(backstopInterval - settleLimit + settleWindow)
		display := f.declare(DisplaySpec{})
		display.Status.Node = f.control.node
		f.control.wake()
		synctest.Wait()

		if got := condition(f.display(), ConnectedCondition); got.Reason != NoPanelReason {
			t.Errorf("the next publication reported %q, want %q", got.Reason, NoPanelReason)
		}
	})
}

func TestAFailedDisconnectionIsRetriedOnTheNextTick(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, _ := startDisconnectedCard(t)
		f.present["HDMI-A-1"] = true
		f.control.wake()
		synctest.Wait()
		f.present["HDMI-A-1"] = false
		f.refuse = 1
		f.control.wake()
		synctest.Wait()
		synctest.Sleep(pollInterval)
		if !slices.Contains(f.lines(), "status refused") {
			t.Fatal("the API server did not refuse the first disconnection")
		}
		if got := condition(f.display(), ConnectedCondition); got.Reason != NoPanelReason {
			t.Errorf("after one retry, the panel reports %q, want %q", got.Reason, NoPanelReason)
		}
	})
}

func TestDisconnectedCardStillRepairsAStaleCompositor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, walks := startDisconnectedCard(t)
		synctest.Sleep(pollInterval - time.Second)
		f.control.outputsChanged(true)
		synctest.Sleep(time.Second + pollInterval)
		before := walks.Load()
		synctest.Sleep(pollInterval)
		if f.restarts != 1 {
			t.Errorf("the compositor restarted %d times after the outputs settled, want once", f.restarts)
		}
		if got := walks.Load() - before; got != 0 {
			t.Errorf("the card was read %d more times after the restart, want none", got)
		}
	})
}

func unreadableOutputs(t *testing.T, failure string) []Output {
	t.Helper()
	switch failure {
	case "missing card":
		return nil
	case "missing status":
		root := fakeSysfs(t, "card1", map[string]string{"HDMI-A-1": ""})
		if err := os.Remove(filepath.Join(root, "class", "drm", "card1-HDMI-A-1", "status")); err != nil {
			t.Fatal(err)
		}
		return discoverOutputs(root, "card1")
	default:
		return []Output{{Connector: "HDMI-A-1", Connected: true}}
	}
}

func TestDisconnectedCardRechecksAnIncompleteScan(t *testing.T) {
	for _, c := range []string{"missing card", "missing status", "missing EDID"} {
		t.Run(c, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newDisplayFixture(t, recordedPanel(t, "lg-hdr-wqhd"))
				first := unreadableOutputs(t, c)
				f.control.outputs = func() []Output {
					f.control.outputs = f.outputs
					return first
				}
				go f.control.run(t.Context())
				synctest.Sleep(pollInterval)
				if got := condition(f.display(), ConnectedCondition); got.Status != conditionTrue {
					t.Errorf("after the retry, the panel reports %q, want connected", got.Reason)
				}
			})
		})
	}
}

// The panel becomes visible a second after the operator starts. The
// publisher must find it as soon as the hardware settles, or at the
// backstop if neither the card nor the compositor reports the change.
func TestDisconnectedCardFindsANewPanel(t *testing.T) {
	cases := []struct {
		name   string
		signal func(chan drmEvent, chan struct{})
		due    time.Duration
	}{
		{"hotplug", func(events chan drmEvent, _ chan struct{}) { events <- drmEvent{Action: "change"} }, settleWindow},
		{"reconnect", func(_ chan drmEvent, connections chan struct{}) { connections <- struct{}{} }, settleWindow},
		{"silent change", func(chan drmEvent, chan struct{}) {}, backstopInterval - time.Second + settleWindow},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newDisplayFixture(t, recordedPanel(t, "lg-hdr-wqhd"))
				plug := time.Now().Add(time.Second)
				f.control.outputs = func() []Output {
					outputs := f.outputs()
					outputs[0].Connected = !time.Now().Before(plug)
					return outputs
				}
				events, connections := make(chan drmEvent, 1), make(chan struct{}, 1)
				hardware := outputEvents{uevents: events, connections: connections}
				go f.control.run(t.Context())
				go runOutputLoop(t.Context(), hardware, outputEvents{}, f.control.wake, func() {})
				synctest.Sleep(time.Second)

				c.signal(events, connections)
				synctest.Sleep(c.due)

				if got := condition(f.display(), ConnectedCondition); got.Status != conditionTrue {
					t.Errorf("the panel reports %q, want connected", got.Reason)
				}
			})
		})
	}
}

func TestPlacementDoesNotWaitForHardwareToSettle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reports, resources := make(chan struct{}, 1), make(chan struct{}, 1)
		placement := outputEvents{reports: reports, resources: resources}
		var placements, publications int
		go runOutputLoop(t.Context(), outputEvents{}, placement, func() { publications++ }, func() { placements++ })
		synctest.Wait()

		reports <- struct{}{}
		synctest.Wait()
		resources <- struct{}{}
		synctest.Wait()

		if placements != 3 || publications != 1 {
			t.Errorf("got %d placements and %d publications, want a startup pass and two immediate placements", placements, publications)
		}
	})
}
