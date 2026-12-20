package wiim

import (
	"context"
	"net"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/equipment-operator/equipment"
)

func TestThePollStillReadsVolumeWhenTheCallbackListenerCannotOpen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		amp := startFakeAmp(t)
		events := startFakeEvents(t)
		client := amp.client(nil)
		client.upnpBase = "http://" + events.address
		var attempts int
		client.Listen = func(string, string) (net.Listener, error) {
			attempts++
			return nil, syscall.EADDRINUSE
		}
		ctx, cancel := context.WithTimeout(t.Context(), pollInterval/2)
		defer cancel()

		client.Run(ctx)

		mustMatch(t, attempts, 1)
		mustMatch(t, client.State().Zones[equipment.MainZone].Volume, 31)
		events.mutex.Lock()
		defer events.mutex.Unlock()
		mustMatch(t, len(events.sids), 0)
	})
}

func TestTheClientOpensNoListenerWithoutARouteToTheAmp(t *testing.T) {
	for _, test := range []struct{ name, address string }{
		{"undiscovered", ""},
		{"invalid port", "127.0.0.1:99999"},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				client := testClient(test.address, nil)
				var attempts int
				client.Listen = func(string, string) (net.Listener, error) {
					attempts++
					return nil, syscall.EADDRINUSE
				}
				ctx, cancel := context.WithTimeout(t.Context(), 2*maxBackoff)
				defer cancel()

				client.Run(ctx)

				mustMatch(t, attempts, 0)
				mustMatch(t, client.State().Reachable, equipment.ConditionFalse)
			})
		})
	}
}

func TestARefusedSubscriptionWaitsForTheRetryEvenAfterAMissedPoll(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		amp, events, client := subscribedAmpWithEvents(t)
		events.refuse = true
		client.poll(t.Context())
		events.mutex.Lock()
		events.refuse = false
		events.mutex.Unlock()
		failOnePoll(amp, client)
		amp.clear()

		time.Sleep(eventRetryInterval - pollInterval)
		client.poll(t.Context())
		mustMatch(t, amp.sent(), []string{statusCommand, playerCommand})

		time.Sleep(2 * pollInterval)
		client.poll(t.Context())
		events.notify(t, renderControlPath, "0", renderControlBody("36", "0"))
		mustMatch(t, client.State().Zones[equipment.MainZone].Volume, 36)
	})
}

func TestALostRenewalDropsOldEventsUntilTheNextSubscription(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		amp, events, client := subscribedAmpWithEvents(t)
		client.poll(t.Context())
		var reports []string
		client.Reporter = func(status string) { reports = append(reports, status) }
		client.upnpBase = "http://127.0.0.1:1"
		time.Sleep(subscribeSeconds*time.Second - renewBefore + pollInterval)

		client.poll(t.Context())
		mustMatch(t, reports, []string{CommandOK, CommandFailed, CommandFailed})
		events.notify(t, renderControlPath, "1", renderControlBody("40", "0"))
		mustMatch(t, client.State().Zones[equipment.MainZone].Volume, 31)

		client.upnpBase = "http://" + events.address
		amp.clear()
		client.poll(t.Context())
		mustMatch(t, holdsEveryRead(amp.sent()), true)
		events.notify(t, renderControlPath, "0", renderControlBody("45", "0"))
		mustMatch(t, client.State().Zones[equipment.MainZone].Volume, 45)
	})
}
