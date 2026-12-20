package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"
)

func televisionResultFixture(t *testing.T) (*cecAPI, *cecNode, *Television) {
	t.Helper()
	api := startCECAPI(t)
	tv := requestingPower("read", "Read")
	api.putTelevision(tv)
	stored, _ := api.television(tv.Metadata.Name)
	return api, &cecNode{client: api.client}, &stored
}

// Change the Television between the node's GET and its next PATCH.
func beforePowerResult(t *testing.T, api *cecAPI, edit func(*Television)) *Client {
	t.Helper()
	return testAPIClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPatch && edit != nil {
			api.mutex.Lock()
			edit(api.televisions["lounge"])
			edit = nil
			api.changed()
			api.mutex.Unlock()
		}
		api.handle(w, r)
	}))
}

func TestTelevisionResultPreservesAnUnrelatedUpdateAndClearsTheOldReading(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api, node, tv := televisionResultFixture(t)
		old := lounge("")
		old.Status.Results = &TelevisionResults{Power: &TelevisionPowerResult{
			ID: "previous", Result: "Sent", Reason: "Confirmed", Power: "On",
		}}
		api.putTelevision(old)
		node.client = beforePowerResult(t, api, func(live *Television) { live.Status.Power = "Standby" })
		start := TelevisionPowerResult{ID: "read", Result: "Started"}
		mustMatch(t, node.recordTVResult(t.Context(), tv, "power", start), true)
		stored, _ := api.television(tv.Metadata.Name)
		mustDeepEqual(t, stored.powerResult(), &start)
		mustMatch(t, node.currentCommand(t.Context(), tv, "power") != nil, true)

		failed := TelevisionPowerResult{ID: "read", Result: "Failed", Reason: "NoReply"}
		mustMatch(t, node.recordTVResult(t.Context(), tv, "power", failed), true)
		mustMatch(t, node.currentCommand(t.Context(), tv, "power") != nil, false)
		mustMatch(t, node.recordTVResult(t.Context(), tv, "power", start), false)
		stored, _ = api.television(tv.Metadata.Name)
		mustDeepEqual(t, stored.powerResult(), &failed)
		mustDeepEqual(t, stored.powerCommand(), tv.powerCommand())
		mustMatch(t, stored.Status.Power, "Standby")
	})
}

func TestTelevisionResultCannotClaimASupersededRequest(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*Television)
	}{
		{"replacement", func(tv *Television) { tv.Metadata.UID = "other" }},
		{"spec edit", func(tv *Television) { tv.Metadata.Generation++ }},
		{"command cleared", func(tv *Television) { tv.Status.Commands = nil }},
		{"newer command", func(tv *Television) { tv.Status.Commands.Power.ID = "next" }},
		{"changed power", func(tv *Television) { tv.Status.Commands.Power.Power = "On" }},
		{"changed time", func(tv *Television) {
			tv.Status.Commands.Power.At = time.Now().Add(time.Second).Format(time.RFC3339Nano)
		}},
		{"sleeping session", func(tv *Television) { tv.Status.Session = &TelevisionSession{Player: "player"} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				api, node, tv := televisionResultFixture(t)
				node.client = beforePowerResult(t, api, tc.edit)
				start := TelevisionPowerResult{ID: "read", Result: "Started"}
				mustMatch(t, node.recordTVResult(t.Context(), tv, "power", start), false)
				stored, _ := api.television(tv.Metadata.Name)
				mustMatch(t, stored.powerResult(), nil)
			})
		})
	}
}

func TestTelevisionResultCannotFinishOverANewerCommand(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api, node, tv := televisionResultFixture(t)
		start := TelevisionPowerResult{ID: "read", Result: "Started"}
		mustMatch(t, node.recordTVResult(t.Context(), tv, "power", start), true)
		node.client = beforePowerResult(t, api, func(live *Television) { live.Status.Commands.Power.ID = "next" })
		finish := TelevisionPowerResult{ID: "read", Result: "Sent", Reason: "Confirmed", Power: "On"}
		mustMatch(t, node.recordTVResult(t.Context(), tv, "power", finish), false)
		mustMatch(t, node.currentCommand(t.Context(), tv, "power") != nil, false)
		stored, _ := api.television(tv.Metadata.Name)
		mustDeepEqual(t, stored.powerResult(), &start)
	})
}

func TestTelevisionResultLostClaimReplyDoesNotAuthorizeASend(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api, node, tv := televisionResultFixture(t)
		node.client = testAPIClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPatch {
				api.handle(httptest.NewRecorder(), r)
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			api.handle(w, r)
		}))
		start := TelevisionPowerResult{ID: "read", Result: "Started"}
		mustMatch(t, node.recordTVResult(t.Context(), tv, "power", start), false)
		stored, _ := api.television(tv.Metadata.Name)
		mustDeepEqual(t, stored.powerResult(), &start)
	})
}

func TestTelevisionResultStopsRetryingWhenTheAPIFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api, node, tv := televisionResultFixture(t)
		start := TelevisionPowerResult{ID: "read", Result: "Started"}
		api.refuse(true)
		began := time.Now()
		mustMatch(t, node.recordTVResult(t.Context(), tv, "power", start), false)
		mustMatch(t, time.Since(began) > 0 && time.Since(began) < 5*time.Second, true)
		stored, _ := api.television(tv.Metadata.Name)
		mustMatch(t, stored.powerResult(), nil)
	})
}

func TestTelevisionResultKeepsTheRejectionWhenTheBlockerClears(t *testing.T) {
	for _, tc := range []struct {
		reason       string
		block, clear func(*Television)
	}{
		{"PowerPending",
			func(tv *Television) { tv.Spec.Power = TelevisionStandby },
			func(tv *Television) { tv.Status.PowerGeneration = tv.Metadata.Generation }},
		{"SessionPresent",
			func(tv *Television) { tv.Status.Session = &TelevisionSession{Player: "player"} },
			func(tv *Television) { tv.Status.Session = nil }},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				api, node, tv := televisionResultFixture(t)
				tc.block(tv)
				api.putTelevision(*tv)
				original, _ := api.television(tv.Metadata.Name)
				node.client = beforePowerResult(t, api, tc.clear)
				start := TelevisionPowerResult{ID: "read", Result: "Started"}
				mustMatch(t, node.recordTVResult(t.Context(), &original, "power", start), true)
				mustMatch(t, node.currentCommand(t.Context(), &original, "power") != nil, false)
				rejected := TelevisionPowerResult{ID: "read", Result: "Rejected", Reason: tc.reason}
				mustMatch(t, node.recordTVResult(t.Context(), &original, "power", rejected), true)
				stored, _ := api.television(tv.Metadata.Name)
				mustDeepEqual(t, stored.powerResult(), &rejected)
			})
		})
	}
}

func TestTelevisionResultRequiresLiveConfirmationBeforeSending(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api, node, tv := televisionResultFixture(t)
		start := TelevisionPowerResult{ID: "read", Result: "Started"}
		mustMatch(t, node.recordTVResult(t.Context(), tv, "power", start), true)
		api.refuseTelevisions(true)
		mustMatch(t, node.currentCommand(t.Context(), tv, "power") != nil, false)
		api.refuseTelevisions(false)
		api.removeTelevision(tv.Metadata.Name)
		api.putTelevision(*tv)
		mustMatch(t, node.currentCommand(t.Context(), tv, "power") != nil, false)
		mustMatch(t, node.recordTVResult(t.Context(), tv, "power", start), false)
	})
}

func TestTelevisionResultWaitsForAnInFlightPatchWithoutAuthorizingASend(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api, node, tv := televisionResultFixture(t)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		node.client = testAPIClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPatch {
				cancel()
				time.Sleep(100 * time.Millisecond)
			}
			api.handle(w, r)
		}))
		start := TelevisionPowerResult{ID: "read", Result: "Started"}
		mustMatch(t, node.recordTVResult(ctx, tv, "power", start), false)
		stored, _ := api.television(tv.Metadata.Name)
		mustDeepEqual(t, stored.powerResult(), &start)
	})
}
