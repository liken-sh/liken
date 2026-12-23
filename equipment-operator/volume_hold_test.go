package main

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/equipment-operator/denon"
	"github.com/liken-sh/liken/kubernetes/events/eventstest"
)

// holdAPI stores one Receiver and sends each change to the watch, as
// the API server does. Every read and write of the Receiver by the
// operator takes delay. The client's own presses arrive at once.
type holdAPI struct {
	client *Client
	delay  time.Duration

	mutex    sync.Mutex
	receiver Receiver
	changed  chan struct{}
	history  []Receiver
	results  []ReceiverCommandResult
	// reads, when not nil, blocks each read of the Receiver until closed.
	reads chan struct{}
}

func startHoldAPI(t *testing.T, receiver Receiver, delay time.Duration) *holdAPI {
	t.Helper()
	api := &holdAPI{delay: delay, changed: make(chan struct{})}
	receiver.APIVersion, receiver.Kind = equipmentAPIVersion, "Receiver"
	api.receiver = receiver
	api.history = []Receiver{receiver}
	api.client = testAPIClient(t, (&eventstest.Events{}).Around(api))
	return api
}

// serve runs the whole Deployment against the API server until the test
// ends, and returns after the first read of the receiver.
func (a *holdAPI) serve(t *testing.T) {
	t.Helper()
	config := settings{namespace: testNamespace, networkDiscoveryOff: true, dial: testNetwork.dial, listen: testNetwork.bind}
	go func() { _ = serve(t.Context(), a.client, config, testMetrics(t)) }()
	time.Sleep(5 * time.Second)
	synctest.Wait()
}

// edit stores one change and gives it the next resourceVersion.
func (a *holdAPI) edit(change func(*Receiver)) Receiver {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	change(&a.receiver)
	version, _ := strconv.Atoi(a.receiver.Metadata.ResourceVersion)
	a.receiver.Metadata.ResourceVersion = strconv.Itoa(version + 1)
	a.history = append(a.history, a.receiver)
	close(a.changed)
	a.changed = make(chan struct{})
	return a.receiver
}

func (a *holdAPI) press(id string, level float64, mute bool) {
	command := &ReceiverVolumeCommand{ID: id, At: time.Now().UTC().Format(time.RFC3339Nano), Level: &level, Mute: &mute}
	a.edit(func(r *Receiver) { r.Status.Commands = &ReceiverCommands{Volume: command} })
}

func (a *holdAPI) stored() Receiver {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	return a.receiver
}

func (a *holdAPI) recorded() []ReceiverCommandResult {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	return append([]ReceiverCommandResult(nil), a.results...)
}

func (a *holdAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	receiver := receiverPath(a.stored().Metadata.Name)
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.URL.Path == receiversPath && r.URL.Query().Get("watch") == "true":
		a.watch(w, r)
	case r.URL.Path == receiversPath && r.Method == http.MethodGet:
		stored := a.stored()
		_ = json.NewEncoder(w).Encode(ReceiverList{Metadata: ListMeta{ResourceVersion: stored.Metadata.ResourceVersion}, Items: []Receiver{stored}})
	case r.URL.Path == receiver && r.Method == http.MethodGet:
		a.mutex.Lock()
		reads := a.reads
		a.mutex.Unlock()
		if reads != nil {
			<-reads
		}
		time.Sleep(a.delay)
		_ = json.NewEncoder(w).Encode(a.stored())
	case r.URL.Path == receiver+"/status" && r.Method == http.MethodPatch:
		time.Sleep(a.delay)
		a.patch(w, r)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (a *holdAPI) patch(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	var sent Receiver
	_ = json.Unmarshal(body, &sent)
	if strings.HasPrefix(r.Header.Get("Content-Type"), applyContentType) {
		_ = json.NewEncoder(w).Encode(a.edit(func(r *Receiver) { r.Status.ReceiverStatus = sent.Status.ReceiverStatus }))
		return
	}
	if sent.Metadata.ResourceVersion != a.stored().Metadata.ResourceVersion {
		w.WriteHeader(http.StatusConflict)
		return
	}
	_ = json.NewEncoder(w).Encode(a.edit(func(r *Receiver) {
		r.Status.Results = sent.Status.Results
		a.results = append(a.results, *sent.Status.Results.Volume)
	}))
}

// watch sends the current Receiver as the initial events and then every
// later change in order.
func (a *holdAPI) watch(w http.ResponseWriter, r *http.Request) {
	a.mutex.Lock()
	next := len(a.history) - 1
	a.mutex.Unlock()
	kind, encoder := "ADDED", json.NewEncoder(w)
	for {
		a.mutex.Lock()
		pending, changed := a.history[next:], a.changed
		a.mutex.Unlock()
		for _, receiver := range pending {
			_ = encoder.Encode(map[string]any{"type": kind, "object": receiver})
			if kind == "ADDED" {
				_, _ = io.WriteString(w, initialEventsEnd(equipmentAPIVersion, "Receiver", receiver.Metadata.ResourceVersion)+"\n")
			}
			kind = "MODIFIED"
		}
		next += len(pending)
		w.(http.Flusher).Flush()
		select {
		case <-changed:
		case <-r.Context().Done():
			return
		}
	}
}

// While a key is held, every repeat reaches the receiver before the next
// one, however long the API server takes. The memo is off, because a
// goroutine that waits for its lock stops the bubble's clock.
func TestHeldVolumeStepsWithEveryRepeat(t *testing.T) {
	const presses = 24
	for _, delay := range []time.Duration{0, 50 * time.Millisecond, 150 * time.Millisecond, 400 * time.Millisecond} {
		t.Run(delay.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fake := startFakeDenon(t)
				api := startHoldAPI(t, directReceiver(fake), delay)
				api.client.versions = objectVersions{}
				api.serve(t)
				setCommands(fake)

				var got, want []string
				for i := range presses {
					halves := 99 - i
					want = append(want, denon.VolumeCommand(halves))
					api.press(strconv.Itoa(i), float64(halves)/2, false)
					time.Sleep(100 * time.Millisecond)
					got = append(got, strings.Join(setCommands(fake), ","))
				}
				mustDeepEqual(t, got, want)
				time.Sleep(5 * time.Second)
				mustDeepEqual(t, setCommands(fake), []string(nil))
			})
		})
	}
}

// Each result write can make the client's next press conflict, so a hold
// writes one result, for its last command. A slow API server hides a
// missing pause, because each result is out of date before its write.
func TestHeldVolumeRecordsOneResult(t *testing.T) {
	for _, delay := range []time.Duration{0, 150 * time.Millisecond} {
		t.Run(delay.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fake := startFakeDenon(t)
				api := startHoldAPI(t, directReceiver(fake), delay)
				api.client.versions = objectVersions{}
				api.serve(t)
				for i := range 10 {
					api.press(strconv.Itoa(i), float64(49-i), false)
					time.Sleep(100 * time.Millisecond)
				}
				mustMatch(t, len(api.recorded()), 0)
				time.Sleep(5 * time.Second)
				mustDeepEqual(t, api.recorded(), []ReceiverCommandResult{{ID: "9", Result: "Sent", Reason: "CommandSent"}})
			})
		})
	}
}

// A new leader cannot tell whether the last one sent the command it
// finds, so it sends only what arrives later.
func TestANewLeaderSendsOnlyLaterVolumeCommands(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := startFakeDenon(t)
		api := startHoldAPI(t, directReceiver(fake), 50*time.Millisecond)
		api.client.versions = objectVersions{}
		api.press("found", 42, false)
		api.serve(t)
		mustDeepEqual(t, setCommands(fake), []string(nil))
		api.press("later", 41, false)
		time.Sleep(time.Second)
		mustDeepEqual(t, setCommands(fake), []string{"MV41"})
	})
}

// The watch hands a command to the unit only when the unit controls the
// device that the Receiver now declares, and its baseline is current.
func TestWatchDeliversVolumeOnlyToItsUnit(t *testing.T) {
	for _, c := range []struct {
		name string
		edit func(*Receiver, *controller)
		want []string
	}{
		{"current", func(*Receiver, *controller) {}, []string{"MV41"}},
		{"no unit", func(r *Receiver, _ *controller) { r.Metadata.Name = "other" }, nil},
		{"replacement", func(r *Receiver, _ *controller) { r.Metadata.UID = "receiver-b" }, nil},
		{"unread spec", func(r *Receiver, _ *controller) { r.Metadata.Generation++ }, nil},
		{"different address", func(r *Receiver, _ *controller) { r.Spec.Denon = &DenonProtocol{Address: "elsewhere.example"} }, nil},
		{"reconnected watch", func(_ *Receiver, o *controller) { o.receivers.reopened.Add(1) }, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fake := startFakeDenon(t)
				receiver := directReceiver(fake)
				_, operator, _ := reachedController(t, receiver)
				press := directVolume(t, receiver, "press", `"level":41`, time.Now())
				c.edit(&press, operator)
				operator.deliverVolume(asObject(t, press))
				synctest.Wait()
				mustDeepEqual(t, setCommands(fake), c.want)
			})
		})
	}
}

// A pass that waits for its own read must not hold back a press.
func TestVolumeReachesTheReceiverWhileAPassWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := startFakeDenon(t)
		api := startHoldAPI(t, directReceiver(fake), 0)
		api.serve(t)
		setCommands(fake)
		blocked := make(chan struct{})
		api.mutex.Lock()
		api.reads = blocked
		api.mutex.Unlock()

		api.press("first", 49, false)
		synctest.Wait()
		api.press("second", 48, false)
		synctest.Wait()

		mustDeepEqual(t, setCommands(fake), []string{"MV49", "MV48"})
		close(blocked)
	})
}

// The reports of a Denon that falls behind must not let the operator
// resend a level that the key has already passed.
func TestHeldVolumeWithASilentReceiverSendsTheNewest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := startFakeDenon(t)
		api := startHoldAPI(t, directReceiver(fake), 50*time.Millisecond)
		api.client.versions = objectVersions{}
		api.serve(t)
		setCommands(fake)
		fake.holdEchoes()
		for i, level := range []float64{49, 48, 47, 46} {
			api.press(strconv.Itoa(i), level, false)
			time.Sleep(100 * time.Millisecond)
		}
		time.Sleep(pendingVolumeWait)
		synctest.Wait()
		mustDeepEqual(t, setCommands(fake), []string{"MV49", "MV46"})
	})
}

func TestStoppingTheOperatorEndsAHold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := startFakeDenon(t)
		receiver := directReceiver(fake)
		api, controller, _ := reachedController(t, receiver)
		fake.holdEchoes()
		first := directVolume(t, receiver, "first", `"level":44`, time.Now())
		passWith(t, api, controller, first)
		fake.waitForCommands(t, "MV44")
		passWith(t, api, controller, directVolume(t, first, "second", `"level":42`, time.Now()))
		controller.stopAll()
		time.Sleep(2 * pendingVolumeWait)
		synctest.Wait()
		mustDeepEqual(t, setCommands(fake), []string(nil))
		mustMatch(t, api.volumeResult(), nil)
	})
}

func TestAWithdrawnVolumeCommandIsNotSent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := startFakeDenon(t)
		receiver := directReceiver(fake)
		api, controller, _ := reachedController(t, receiver)
		fake.holdEchoes()
		first := directVolume(t, receiver, "first", `"level":44`, time.Now())
		passWith(t, api, controller, first)
		fake.waitForCommands(t, "MV44")
		passWith(t, api, controller, directVolume(t, first, "second", `"level":42`, time.Now()))
		passWith(t, api, controller, receiver)
		time.Sleep(2 * pendingVolumeWait)
		synctest.Wait()
		mustDeepEqual(t, setCommands(fake), []string(nil))
		mustMatch(t, api.volumeResult(), nil)
	})
}

// queuedVolume leaves one command sent and unconfirmed, and a louder one
// waiting behind it.
func queuedVolume(t *testing.T, fake *fakeDenon) (*fakeAPI, *controller, Receiver) {
	t.Helper()
	receiver := directReceiver(fake)
	api, operator, _ := reachedController(t, receiver)
	fake.holdEchoes()
	first := directVolume(t, receiver, "first", `"level":44`, time.Now())
	first.Metadata.ResourceVersion = "2"
	operator.deliverVolume(asObject(t, first))
	fake.waitForCommands(t, "MV44")
	queued := directVolume(t, receiver, "queued", `"level":60`, time.Now())
	queued.Metadata.ResourceVersion = "3"
	operator.deliverVolume(asObject(t, queued))
	synctest.Wait()
	return api, operator, queued
}

func lowerLimit(r *Receiver) {
	r.Metadata.Generation++
	r.Spec.Volume = &ReceiverVolume{Max: 42}
}

// The watch can deliver a spec edit while the pass that will adopt it
// still waits. A queued command must not go out under the old limit.
func TestQueuedVolumeStopsAtANewerCopyBeforeThePass(t *testing.T) {
	for _, c := range []struct {
		name string
		edit func(*Receiver, *controller)
	}{
		{"lower limit", func(r *Receiver, _ *controller) { lowerLimit(r) }},
		{"lower limit and withdrawn", func(r *Receiver, _ *controller) {
			lowerLimit(r)
			r.Status.Commands = nil
		}},
		{"replacement", func(r *Receiver, _ *controller) { r.Metadata.UID = "receiver-b" }},
		{"different address", func(r *Receiver, _ *controller) { r.Spec.Denon = &DenonProtocol{Address: "elsewhere.example"} }},
		{"withdrawn after a reconnect", func(r *Receiver, o *controller) {
			o.receivers.reopened.Add(1)
			r.Status.Commands = nil
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fake := startFakeDenon(t)
				_, operator, r := queuedVolume(t, fake)
				r.Metadata.ResourceVersion = "4"
				c.edit(&r, operator)
				operator.deliverVolume(asObject(t, r))
				time.Sleep(2 * pendingVolumeWait)
				synctest.Wait()
				mustDeepEqual(t, setCommands(fake), []string(nil))
			})
		})
	}
}

func TestQueuedVolumeIgnoresAnOlderCopy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := startFakeDenon(t)
		_, operator, r := queuedVolume(t, fake)
		r.Metadata.ResourceVersion = "1"
		r.Metadata.Generation--
		operator.deliverVolume(asObject(t, r))
		time.Sleep(2 * pendingVolumeWait)
		synctest.Wait()
		mustDeepEqual(t, setCommands(fake), []string{"MV60"})
	})
}

func TestAPairStopsAtANewerCopyBeforeThePass(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := startFakeDenon(t)
		fake.setMute(true)
		receiver := directReceiver(fake)
		_, operator, _ := reachedController(t, receiver)
		fake.holdEchoes()
		pair := directVolume(t, receiver, "pair", `"level":60,"mute":false`, time.Now())
		pair.Metadata.ResourceVersion = "2"
		operator.deliverVolume(asObject(t, pair))
		fake.waitForCommands(t, "MV60")
		pair.Metadata.ResourceVersion = "3"
		lowerLimit(&pair)
		operator.deliverVolume(asObject(t, pair))
		fake.resumeEchoes()
		fake.turnKnob(120)
		synctest.Wait()
		mustDeepEqual(t, setCommands(fake), []string(nil))
	})
}

// A pass that adopts the edit takes a command it has not seen once, and
// does not bring back the one that the edit dropped.
func TestThePassTakesTheCommandThatCameWithASpecEdit(t *testing.T) {
	for _, c := range []struct {
		name, fields string
		want         []string
		reason       string
	}{
		{"within the new limit", `"level":41`, []string{"MV41"}, "CommandSent"},
		{"above the new limit", `"level":43`, nil, "AboveMaximum"},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fake := startFakeDenon(t)
				api, operator, queued := queuedVolume(t, fake)
				edited := directVolume(t, queued, "new", c.fields, time.Now())
				edited.Metadata.ResourceVersion = "4"
				lowerLimit(&edited)
				operator.deliverVolume(asObject(t, edited))
				fake.resumeEchoes()
				passWith(t, api, operator, edited)
				mustSucceed(t, operator.pass(t.Context()))
				time.Sleep(2 * pendingVolumeWait)
				mustDeepEqual(t, setCommands(fake), c.want)
				mustMatch(t, api.lastVolumeResult(t).Reason, c.reason)
			})
		})
	}
}

func TestThePassDoesNotResendADroppedVolumeCommand(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := startFakeDenon(t)
		api, operator, r := queuedVolume(t, fake)
		r.Metadata.ResourceVersion = "4"
		r.Metadata.Generation++
		operator.deliverVolume(asObject(t, r))
		passWith(t, api, operator, r)
		time.Sleep(2 * pendingVolumeWait)
		synctest.Wait()
		mustDeepEqual(t, setCommands(fake), []string(nil))
	})
}

func TestADisconnectRejectsAQueuedVolumeCommand(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := startFakeDenon(t)
		api, _, queued := queuedVolume(t, fake)
		api.setReceivers(queued)
		fake.dropConnections()
		time.Sleep(3 * time.Second)
		synctest.Wait()
		mustDeepEqual(t, setCommands(fake), []string(nil))
		mustDeepEqual(t, api.lastVolumeResult(t), ReceiverCommandResult{ID: "queued", Result: "Rejected", Reason: "Unreachable"})
	})
}

func TestTheWatchForgetsARemovedReceiver(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api, operator, _ := reachedController(t, directReceiver(startFakeDenon(t)))
		_, held := operator.volumeUnits.Load("theater")
		mustMatch(t, held, true)
		api.setReceivers()
		mustSucceed(t, operator.pass(t.Context()))
		_, held = operator.volumeUnits.Load("theater")
		mustMatch(t, held, false)
	})
}
