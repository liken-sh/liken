package main

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/equipment-operator/equipment"
	"github.com/liken-sh/liken/equipment-operator/wiim"
	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

// Each loop tries its status write again for as long as the API server refuses
// it.
func TestAPassThatFailsForAnHourIsLoggedOnce(t *testing.T) {
	cases := []struct {
		name string
		work string
		run  func(t *testing.T, api *cecAPI, log *apiservertest.Log)
	}{
		{"the Deployment", "the pass over the CECBuses and Televisions", func(t *testing.T, api *cecAPI, log *apiservertest.Log) {
			controller := newCECBusController(api.client, testNamespace)
			controller.log = log
			done := make(chan struct{})
			go func() {
				defer close(done)
				controller.run(t.Context(), testMetrics(t))
			}()
			t.Cleanup(func() { <-done })
		}},
		{"the node workload", "the pass of the CEC adapter on node-1", func(t *testing.T, api *cecAPI, log *apiservertest.Log) {
			_, device := usbAdapter(fakeCECBus())
			node, err := newCECNode(api.client, testNamespace, "node-1", device)
			mustSucceed(t, err)
			node.log = log
			runCECNode(t, node)
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				api, log := startCECAPI(t), &apiservertest.Log{}
				api.putPod("node-1", true)
				api.putBus(*busWith(CECListen, []string{"node-1"}, writtenNow(scannedEntry("node-1", 4))))
				c.run(t, api, log)
				time.Sleep(time.Minute)
				api.refuse(true)
				// A write is due after this.
				api.putPod("node-1", false)
				api.putBus(*busWith(CECListen, []string{"node-1"}))
				time.Sleep(55 * time.Minute)
				api.refuse(false)
				time.Sleep(4 * time.Minute)
				if lines := log.About("equipment-operator: "); len(lines) != 2 || !strings.HasPrefix(lines[1], "equipment-operator: "+c.work+" works again, ") {
					t.Errorf("the log has %q, want a line for the first failure and one that says that %s works again", lines, c.work)
				}
			})
		})
	}
}

func forbidWrites(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "the write is forbidden", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// Discovery searches every 30 seconds, and tries to create the Receiver after
// each search. The test replaces the package variable discover, so it cannot
// run in parallel.
func TestAReceiverThatDiscoveryCannotCreateIsLoggedOnce(t *testing.T) {
	restore := discover
	t.Cleanup(func() { discover = restore })
	discover = func(context.Context, time.Duration) []wiim.Device {
		return []wiim.Device{{UUID: firstUUID, Address: "192.0.2.1"}}
	}
	synctest.Test(t, func(t *testing.T) {
		api := &discoveryAPI{}
		finder := newDiscovery(testAPIClient(t, forbidWrites(http.HandlerFunc(api.handle))), func() {})
		log := &apiservertest.Log{}
		finder.log = log
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() {
			defer close(done)
			finder.run(ctx)
		}()
		time.Sleep(55 * time.Minute)
		cancel()
		<-done
		if lines := log.About("creating Receiver"); len(lines) != 1 {
			t.Errorf("the log has %q, want one line for the refused Receiver", lines)
		}
	})
}

// The controller writes spec.power again on every pass until it succeeds.
func TestAPowerThatTheOperatorCannotRecordIsLoggedOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := switchedOn(t)
		api := startFakeAPI(t)
		receiver := receiverDeclaring(fake, equipment.PowerOn, equipment.PowerStandby)
		api.setReceivers(receiver)
		operator, _ := loggedController(t, api)
		operator.client = testAPIClient(t, forbidWrites(http.HandlerFunc(api.handle)))
		log := &apiservertest.Log{}
		operator.log = log
		operator.networkDiscoveryOff = true
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() {
			defer close(done)
			operator.run(ctx)
		}()
		time.Sleep(55 * time.Minute)
		cancel()
		<-done
		for _, text := range []string{"writing the power of receiver theater", "generation 4 requests power On"} {
			if lines := log.About(text); len(lines) != 1 {
				t.Errorf("the log has %d lines with %q, want one", len(lines), text)
			}
		}
	})
}

// A person has to correct spec.zones, so an entry for the main zone is no
// failure of a pass. Otherwise the end of a real failure would never be logged.
func TestAZoneNamedMainDoesNotHideTheEndOfAFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake, api := switchedOn(t), startFakeAPI(t)
		receiver := receiverDeclaring(fake, equipment.PowerOn, equipment.PowerStandby)
		receiver.Spec.Zones = map[string]ZoneSpec{equipment.MainZone: {Power: equipment.PowerOn}}
		api.setReceivers(receiver)
		operator, log := loggedController(t, api)
		allowed, refused := http.HandlerFunc(api.handle), forbidWrites(http.HandlerFunc(api.handle))
		restored := time.Now().Add(10 * time.Minute)
		operator.client = testAPIClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if time.Now().Before(restored) {
				refused.ServeHTTP(w, r)
				return
			}
			allowed.ServeHTTP(w, r)
		}))
		operator.networkDiscoveryOff = true
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() {
			defer close(done)
			operator.run(ctx)
		}()
		time.Sleep(20 * time.Minute)
		cancel()
		<-done
		for _, text := range []string{"use spec.power and status.commands", "the pass over the Receivers works again"} {
			if lines := linesWith(log, text); len(lines) != 1 {
				t.Errorf("the log has %d lines with %q, want one:\n%s", len(lines), text, strings.Join(log.lines(), "\n"))
			}
		}
	})
}

func TestAZoneNamedMainThatComesBackIsLoggedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		with := receiverDeclaring(switchedOn(t), equipment.PowerOn, equipment.PowerStandby)
		with.Spec.Zones = map[string]ZoneSpec{equipment.MainZone: {Power: equipment.PowerOn}}
		without := with
		without.Spec.Zones = nil
		api, operator, log := reachedController(t, with)
		for _, receiver := range []Receiver{with, with, without, with} {
			passWith(t, api, operator, receiver)
		}
		if lines := linesWith(log, "use spec.power and status.commands"); len(lines) != 2 {
			t.Errorf("an entry that a person wrote twice logged %q, want two lines", lines)
		}
	})
}
