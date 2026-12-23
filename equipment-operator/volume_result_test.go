package main

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"testing"
	"testing/synctest"
	"time"
)

// volumeResultAPI serves one Receiver. Before a conditional write it can
// let a competing writer change the object, or lose the reply after saving it.
type volumeResultAPI struct {
	t         *testing.T
	receiver  Receiver
	before    func(*Receiver)
	loseReply bool
	refuse    int
	writes    []ReceiverCommandResult
}

func (a *volumeResultAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := receiverPath(a.receiver.Metadata.Name)
	switch {
	case r.Method == http.MethodGet && r.URL.Path == path:
	case r.Method == http.MethodPatch && r.URL.Path == path+"/status":
		mustMatch(a.t, r.Header.Get("Content-Type"), "application/merge-patch+json")
		var patch struct {
			Metadata struct {
				UID             string
				ResourceVersion string
			}
			Status struct {
				Results struct{ Volume ReceiverCommandResult }
			}
		}
		if results := a.receiver.Status.Results; results != nil && results.Volume != nil {
			// Merge patches preserve omitted fields, including a previous reason.
			patch.Status.Results.Volume = *results.Volume
		}
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&patch); err != nil {
			a.t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if a.before != nil {
			a.before(&a.receiver)
			a.before = nil
			a.advance()
		}
		if a.refuse != 0 {
			w.WriteHeader(a.refuse)
			return
		}
		if patch.Metadata.UID != a.receiver.Metadata.UID || patch.Metadata.ResourceVersion != a.receiver.Metadata.ResourceVersion {
			w.WriteHeader(http.StatusConflict)
			return
		}
		result := patch.Status.Results.Volume
		a.writes = append(a.writes, result)
		a.receiver.Status.Results = &ReceiverResults{Volume: &result}
		a.advance()
		if a.loseReply {
			a.loseReply = false
			w.WriteHeader(http.StatusBadGateway)
			return
		}
	default:
		w.WriteHeader(http.StatusNotFound)
		return
	}
	_ = json.NewEncoder(w).Encode(a.receiver)
}

func (a *volumeResultAPI) advance() {
	version, _ := strconv.Atoi(a.receiver.Metadata.ResourceVersion)
	a.receiver.Metadata.ResourceVersion = strconv.Itoa(version + 1)
}

func volumeResultFixture(t *testing.T) (*volumeResultAPI, *receiverUnit, volumeRequest) {
	t.Helper()
	receiver := testReceiver("theater", "receiver.example")
	receiver.Metadata.UID = "original"
	receiver.Metadata.ResourceVersion = "37"
	command := ReceiverVolumeCommand{ID: "turn-down", At: time.Now().UTC().Format(time.RFC3339Nano), Level: new(41.5)}
	receiver.Status.Commands = &ReceiverCommands{Volume: &command}
	api := &volumeResultAPI{t: t, receiver: receiver}
	unit := &receiverUnit{
		name:           receiver.Metadata.Name,
		address:        protocolAddress(&receiver.Spec),
		client:         testAPIClient(t, api),
		reference:      reference("Receiver", receiver.Metadata),
		resolveAddress: protocolAddress,
		log:            newReceiverLog(io.Discard, receiver.Metadata.Name),
		volumes:        newVolumeQueue(),
		volumeResults:  newVolumeResults(),
	}
	unit.generation.Store(receiver.Metadata.Generation)
	unit.volumes.read(&receiver, true)
	return api, unit, volumeRequest{
		ReceiverVolumeCommand: command,
		spec:                  receiver.Spec,
		generation:            receiver.Metadata.Generation,
	}
}

func outcome(request volumeRequest, result, reason string) volumeResult {
	return volumeResult{request, ReceiverCommandResult{ID: request.ID, Result: result, Reason: reason}}
}

func TestVolumeResultSurvivesConcurrentStatusChanges(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		api, unit, request := volumeResultFixture(t)
		api.receiver.Status.Results = &ReceiverResults{
			Volume: &ReceiverCommandResult{ID: "old", Result: "Rejected", Reason: "Expired"},
		}
		api.before = func(r *Receiver) {
			r.Status.Address = "192.0.2.1"
			r.Status.Commands.Route = &ReceiverRouteCommand{ID: "latest"}
		}
		unit.recordVolumeResult(t.Context(), outcome(request, "Sent", ""))
		mustMatch(t, api.receiver.Status.Address, "192.0.2.1")
		mustMatch(t, api.receiver.Status.Commands.Route.ID, "latest")
		mustDeepEqual(t, api.writes, []ReceiverCommandResult{{ID: request.ID, Result: "Sent"}})
	})
}

func TestVolumeResultIsOnlyForTheCurrentCommand(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		edit func(*Receiver)
	}{
		{"replacement", func(r *Receiver) { r.Metadata.UID = "replacement" }},
		{"different receiver", func(r *Receiver) { r.Spec.Denon = &DenonProtocol{Address: "elsewhere.example"} }},
		{"changed settings", func(r *Receiver) { r.Metadata.Generation++ }},
		{"command cleared", func(r *Receiver) { r.Status.Commands = nil }},
		{"newer command", func(r *Receiver) {
			r.Status.Commands = &ReceiverCommands{Volume: &ReceiverVolumeCommand{ID: "turn-up"}}
		}},
		{"same ID, different command", func(r *Receiver) {
			command := *r.Status.Commands.Volume
			command.Mute = new(true)
			r.Status.Commands = &ReceiverCommands{Volume: &command}
		}},
		{"already recorded", func(r *Receiver) {
			r.Status.Results = &ReceiverResults{Volume: &ReceiverCommandResult{ID: r.Status.Commands.Volume.ID, Result: "Rejected"}}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				api, unit, request := volumeResultFixture(t)
				api.before = tc.edit
				unit.recordVolumeResult(t.Context(), outcome(request, "Sent", "CommandSent"))
				mustMatch(t, len(api.writes), 0)
			})
		})
	}
}

// An earlier release of the operator recorded Started before it sent.
func TestVolumeResultReplacesStarted(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		api, unit, request := volumeResultFixture(t)
		api.receiver.Status.Results = &ReceiverResults{Volume: &ReceiverCommandResult{ID: request.ID, Result: "Started"}}
		unit.recordVolumeResult(t.Context(), outcome(request, "Sent", "CommandSent"))
		mustDeepEqual(t, api.writes, []ReceiverCommandResult{{ID: request.ID, Result: "Sent", Reason: "CommandSent"}})
	})
}

func TestVolumeResultLostReplyDoesNotRepeatTheWrite(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		api, unit, request := volumeResultFixture(t)
		api.loseReply = true
		unit.recordVolumeResult(t.Context(), outcome(request, "Rejected", "Expired"))
		unit.recordVolumeResult(t.Context(), outcome(request, "Sent", "CommandSent"))
		mustDeepEqual(t, api.writes, []ReceiverCommandResult{{ID: request.ID, Result: "Rejected", Reason: "Expired"}})
	})
}

func TestVolumeResultStopsRetrying(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		api, unit, request := volumeResultFixture(t)
		api.refuse = http.StatusServiceUnavailable
		began := time.Now()
		unit.recordVolumeResult(t.Context(), outcome(request, "Sent", "CommandSent"))
		mustMatch(t, len(api.writes), 0)
		mustMatch(t, time.Since(began) > 0 && time.Since(began) < 5*time.Second, true)
	})
}

// The command was sent before the spec changed, so its result still
// belongs to it once the unit adopts the new generation.
func TestVolumeResultSurvivesASpecChange(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		api, unit, request := volumeResultFixture(t)
		api.receiver.Metadata.Generation++
		unit.generation.Store(api.receiver.Metadata.Generation)
		api.before = func(r *Receiver) {
			r.Metadata.Generation++
			unit.generation.Store(r.Metadata.Generation)
		}
		unit.recordVolumeResult(t.Context(), outcome(request, "Sent", "CommandSent"))
		mustDeepEqual(t, api.writes, []ReceiverCommandResult{{ID: request.ID, Result: "Sent", Reason: "CommandSent"}})
	})
}

// Discovery can move a device to a new address while a command waits.
func TestVolumeRequestDoesNotHoldAtAnotherAddress(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		_, unit, request := volumeResultFixture(t)
		mustMatch(t, unit.volumeRequestHolds(t.Context(), request), true)
		unit.resolveAddress = func(*ReceiverSpec) string { return "moved.example" }
		mustMatch(t, unit.volumeRequestHolds(t.Context(), request), false)
	})
}

func TestVolumeResultsRecordOnlyTheLastOfARun(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		api, unit, request := volumeResultFixture(t)
		go unit.recordVolumeResults(t.Context())
		for _, reason := range []string{"first", "second", "last"} {
			unit.volumeResults.put(outcome(request, "Failed", reason))
			time.Sleep(volumeResultDelay / 2)
		}
		time.Sleep(volumeResultDelay)
		synctest.Wait()
		mustDeepEqual(t, api.writes, []ReceiverCommandResult{{ID: request.ID, Result: "Failed", Reason: "last"}})
	})
}

// The informer can deliver a copy older than one a pass has read.
func TestVolumeQueueReadsNoOlderCopy(t *testing.T) {
	t.Parallel()
	receiver := func(version, id string) *Receiver {
		return &Receiver{
			Metadata: ObjectMeta{ResourceVersion: version},
			Status:   ReceiverStoredStatus{Commands: &ReceiverCommands{Volume: &ReceiverVolumeCommand{ID: id}}},
		}
	}
	queue := newVolumeQueue()
	mustMatch(t, queue.read(receiver("100", "found"), true), nil)
	mustMatch(t, queue.read(receiver("99", "old"), false), nil)
	mustMatch(t, queue.read(receiver("101", "found"), false), nil)
	mustMatch(t, queue.read(receiver("102", "next"), false).ID, "next")
	mustMatch(t, queue.read(receiver("7", "restored"), true), nil)
	mustMatch(t, queue.read(receiver("8", "after"), false).ID, "after")
}
