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
	receiver := sessionReceiver("receiver.example")
	receiver.Status.Session.VolumeAsk = &ReceiverVolumeAsk{At: askAt(0), Level: 42}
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
	}
	unit.generation.Store(receiver.Metadata.Generation)
	return api, unit, volumeRequest{
		ReceiverVolumeCommand: command,
		generation:            receiver.Metadata.Generation,
		sessionAt:             sessionVolumeAt(&receiver),
	}
}

func TestVolumeResultSurvivesConcurrentStatusChanges(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		api, unit, request := volumeResultFixture(t)
		api.receiver.Status.Results = &ReceiverResults{
			Volume: &ReceiverCommandResult{ID: "old", Result: "Rejected", Reason: "Expired"},
		}
		api.before = func(r *Receiver) { r.Status.Session.Awake = true }
		mustMatch(t, unit.startVolumeCommand(t.Context(), request), true)
		api.before = func(r *Receiver) {
			r.Status.Session.VolumeAsk = &ReceiverVolumeAsk{At: askAt(1), Level: 40}
		}
		unit.finishVolumeCommand(t.Context(), request.ReceiverVolumeCommand, "Sent", "LevelChanged")
		mustMatch(t, api.receiver.Status.Session.Awake, true)
		mustMatch(t, api.receiver.Status.Session.VolumeAsk.At, askAt(1))
		mustDeepEqual(t, api.writes, []ReceiverCommandResult{
			{ID: request.ID, Result: "Started"},
			{ID: request.ID, Result: "Sent", Reason: "LevelChanged"},
		})
	})
}

func TestVolumeResultDoesNotStartAnObsoleteRequest(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		edit func(*Receiver)
	}{
		{"replacement", func(r *Receiver) { r.Metadata.UID = "replacement" }},
		{"different receiver", func(r *Receiver) { r.Spec.Denon.Address = "elsewhere.example" }},
		{"changed settings", func(r *Receiver) { r.Metadata.Generation++ }},
		{"command cleared", func(r *Receiver) { r.Status.Commands = nil }},
		{"newer command", func(r *Receiver) { r.Status.Commands.Volume.ID = "turn-up" }},
		{"same ID, different command", func(r *Receiver) { r.Status.Commands.Volume.Mute = new(true) }},
		{"already claimed", func(r *Receiver) {
			r.Status.Results = &ReceiverResults{Volume: &ReceiverCommandResult{ID: r.Status.Commands.Volume.ID, Result: "Started"}}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				api, unit, request := volumeResultFixture(t)
				api.before = tc.edit
				mustMatch(t, unit.startVolumeCommand(t.Context(), request), false)
				mustMatch(t, len(api.writes), 0)
			})
		})
	}
}

func TestVolumeResultDoesNotFinishOverAnotherRequest(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		api, unit, request := volumeResultFixture(t)
		mustMatch(t, unit.startVolumeCommand(t.Context(), request), true)
		api.before = func(r *Receiver) { r.Status.Commands.Volume.ID = "other" }
		unit.finishVolumeCommand(t.Context(), request.ReceiverVolumeCommand, "Failed", "DeviceRefused")
		mustMatch(t, len(api.writes), 1)
	})
}

func TestVolumeResultLostStartReplyDoesNotAuthorizeASend(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		api, unit, request := volumeResultFixture(t)
		api.loseReply = true
		mustMatch(t, unit.startVolumeCommand(t.Context(), request), false)
		mustMatch(t, unit.startVolumeCommand(t.Context(), request), false)
		mustDeepEqual(t, api.writes, []ReceiverCommandResult{{ID: request.ID, Result: "Started"}})
	})
}

func TestVolumeResultLostFinishReplyDoesNotRepeatTheWrite(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		api, unit, request := volumeResultFixture(t)
		mustMatch(t, unit.startVolumeCommand(t.Context(), request), true)
		api.loseReply = true
		unit.finishVolumeCommand(t.Context(), request.ReceiverVolumeCommand, "Rejected", "Expired")
		unit.finishVolumeCommand(t.Context(), request.ReceiverVolumeCommand, "Sent", "LevelChanged")
		mustDeepEqual(t, api.writes, []ReceiverCommandResult{
			{ID: request.ID, Result: "Started"},
			{ID: request.ID, Result: "Rejected", Reason: "Expired"},
		})
	})
}

func TestVolumeResultStopsRetrying(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		api, unit, request := volumeResultFixture(t)
		api.refuse = http.StatusServiceUnavailable
		began := time.Now()
		mustMatch(t, unit.startVolumeCommand(t.Context(), request), false)
		mustMatch(t, len(api.writes), 0)
		mustMatch(t, time.Since(began) > 0 && time.Since(began) < 5*time.Second, true)
	})
}

func TestVolumeResultNewSessionPressSupersedesDirectCommand(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		api, unit, request := volumeResultFixture(t)
		api.before = func(r *Receiver) {
			r.Status.Session.VolumeAsk = &ReceiverVolumeAsk{At: askAt(1), Level: 40}
		}
		mustMatch(t, unit.startVolumeCommand(t.Context(), request), false)
		mustMatch(t, len(api.writes), 0)
	})
}

func TestVolumeResultSettingsChangedDuringRetry(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		api, unit, request := volumeResultFixture(t)
		api.before = func(r *Receiver) {
			r.Metadata.Generation++
			unit.generation.Store(r.Metadata.Generation)
		}
		mustMatch(t, unit.startVolumeCommand(t.Context(), request), false)
		mustMatch(t, len(api.writes), 0)
	})
}
