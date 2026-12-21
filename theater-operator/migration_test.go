package main

import (
	"testing"
	"testing/synctest"
	"time"
)

func (w *world) editRoom(generation int, spec doc) {
	w.change(roomKey, doc{"metadata": doc{"generation": generation}, "spec": spec})
}

func TestScreenRequestIDsIncreaseAcrossRebinding(t *testing.T) {
	for _, tc := range []struct {
		name, key       string
		release, rebind doc
	}{
		{"equipment generation", receiverKey,
			doc{"metadata": doc{"generation": 2}},
			doc{"status": doc{"conditions": directAt("Connected", 2)}}},
		{"observe", roomKey,
			doc{"metadata": doc{"generation": 2}, "spec": doc{"mode": "Observe"}},
			doc{"metadata": doc{"generation": 3}, "spec": doc{"mode": "Control"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := studio(t)
				w.start()
				w.status(tvKey, doc{"requests": doc{"panel": doc{"id": "one", "action": "Sleep", "at": now()}}})
				w.check(controlKey, "status.provider.screenAsk.id", 1)
				w.change(tc.key, tc.release)
				w.check(controlKey, "status.provider", nil)
				w.change(tc.key, tc.rebind)
				w.check(controlKey, "status.provider.session", "session")
				w.check(controlKey, "status.provider.screenAsk", nil)
				w.status(tvKey, doc{"requests": doc{"panel": doc{"id": "two", "action": "Wake", "at": now()}}})
				w.check(controlKey, "status.provider.screenAsk.action", "Wake")
				w.check(controlKey, "status.provider.screenAsk.id", 2)
			})
		})
	}
}

func TestScreenRequestIDsAdvanceFromTheAdoptedProviderReport(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		w.status(tvKey, doc{"requests": doc{"panel": doc{"id": "one", "action": "Sleep", "at": now()}}})
		ask := w.get(controlKey, "status.provider.screenAsk")
		w.stop()
		w.start()
		w.check(controlKey, "status.provider.screenAsk", ask)
		w.status(tvKey, doc{"requests": doc{"panel": doc{"id": "two", "action": "Wake", "at": now()}}})
		w.check(controlKey, "status.provider.screenAsk.id", 2)
		w.check(controlKey, "status.provider.screenAsk.action", "Wake")
	})
}

func TestReleaseBeforeObservingAndQuietReturnToControl(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		w.player(doc{"active": true})
		w.status(tvKey, doc{"sources": doc{"other": doc{"ready": false}}})
		w.status(receiverKey, doc{"commands": doc{"volume": doc{"id": "someone-else"}}})
		w.editRoom(2, doc{"mode": "Observe"})
		w.condition("Observing", "True")
		w.check(roomKey, "metadata.finalizers", []string{})
		w.check(roomKey, "status.binding", nil)
		w.check(tvKey, "status.sources", doc{"other": doc{"ready": false}})
		w.check(controlKey, "status.provider", nil)
		w.check(controlKey, "status.player.session", "session")
		w.check(receiverKey, "status.commands.route", nil)
		w.check(receiverKey, "status.commands.volume.id", "someone-else")
		w.player(doc{"inputAsk": press(1, "show")})
		w.editRoom(3, doc{"mode": "Control"})
		w.condition("Ready", "True")
		w.check(controlKey, "status.provider.session", "session")
		w.check(tvKey, "status.commands.show", nil)
		w.check(receiverKey, "status.commands.route", nil)
	})
}

func TestDeletionOnlyWithdrawsTheBoundObjects(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		w.player(doc{"power": "Off", "awake": false, "powerAsk": press(1, "off")})
		w.change(roomKey, doc{"metadata": doc{"deletionTimestamp": now()}})
		w.check(controlKey, "status.provider", nil)
		w.check(tvKey, "status.sources.panel", nil)
		w.check(roomKey, "metadata.finalizers", []string{})
		time.Sleep(time.Minute)
		synctest.Wait()
		w.check(receiverKey, "status.commands", nil)
	})
}

func TestRoomCannotActOnAnIncompleteBinding(t *testing.T) {
	for _, test := range []struct {
		name, key string
		change    doc
		reason    string
	}{
		{"missing receiver", roomKey, doc{"spec": doc{"receiverRef": doc{"name": "missing"}}}, "MissingReference"},
		{"other player", controlKey, doc{"spec": doc{"playerRef": doc{"name": "other"}}}, "WiringMismatch"},
		{"other control", playerKey, doc{"spec": doc{"control": doc{"name": "other"}}}, "WaitingForPlayer"},
		{"replacement player", playerKey, doc{"metadata": doc{"uid": "replacement"}}, "WaitingForPlayer"},
		{"missing session", controlKey, doc{"status": doc{"player": nil}}, "WaitingForPlayer"},
		{"screen expired", controlKey, doc{"status": doc{"player": doc{"screen": nil}}}, "WaitingForPlayer"},
		{"wrong machine", controlKey, doc{"status": doc{"player": doc{"screen": doc{"node": "node-2"}}}}, "WiringMismatch"},
		{"missing display", tvKey, doc{"status": doc{"displays": nil}}, "WiringMismatch"},
		{"not in charge", tvKey, doc{"status": doc{"conditions": nil}}, "WiringMismatch"},
		{"receiver not ready", receiverKey, doc{"metadata": doc{"generation": 2}}, "WaitingForDevice"},
		{"television held", tvKey, doc{"spec": doc{"controlMode": "Hold"}}, "WaitingForDevice"},
		{"ceiling too high", roomKey, doc{"spec": doc{"volume": doc{"max": 110}}}, "InvalidVolume"},
		{"step too small", roomKey, doc{"spec": doc{"volume": doc{"step": 0.2}}}, "InvalidVolume"},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := studio(t)
				w.change(test.key, test.change)
				w.start()
				w.condition("Ready", "False")
				w.condition("Observing", "False")
				events := w.events.About("Theater", "studio")
				if len(events) != 2 || events[0].Type != "Warning" || events[0].Reason != test.reason || events[0].Message == "" {
					t.Fatalf("events %v, want warning %s", events, test.reason)
				}
				w.check(controlKey, "status.provider", nil)
				w.check(tvKey, "status.sources", nil)
			})
		})
	}
}

func TestEveryRoomWithAnOverlappingClaimStops(t *testing.T) {
	for _, tc := range []struct{ ref, name, ns string }{
		{"playerRef", "player", "media"}, {"controlRef", "remote", "media"}, {"receiverRef", "amp", "other"}, {"televisionRef", "tv", "other"}, {"displayRef", "panel", "other"},
	} {
		t.Run(tc.ref, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := studio(t)
				w.start()
				other := "/apis/theater.liken.sh/v1alpha1/namespaces/" + tc.ns + "/theaters/second"
				spec := doc{"mode": "Control", tc.ref: doc{"name": tc.name}}
				w.change(other, resource(other, "Theater", spec, nil))
				w.condition("Ready", "False")
				w.check(controlKey, "status.provider", nil)
				w.check(tvKey, "status.sources.panel", nil)
				w.player(doc{"active": true})
				w.change(other, doc{"spec": doc{"mode": "Observe"}})
				w.condition("Ready", "True")
				w.check(receiverKey, "status.commands", nil)
				w.check(tvKey, "status.commands", nil)
			})
		})
	}
}

func TestReadInterruptedByLeaderChangeNeverResumes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		w.player(doc{"power": "Off", "awake": false, "powerAsk": press(1, "off")})
		id := w.get(tvKey, "status.commands.power.id")
		old := w.lease.Holder()
		w.stop()
		w.start()
		if old == w.lease.Holder() {
			t.Fatal("provider retained the old lease holder")
		}
		w.check(controlKey, "status.provider.leaseRef.holderIdentity", w.lease.Holder())
		w.status(tvKey, doc{"results": doc{"power": doc{"id": id, "result": "Sent", "power": "On"}}})
		time.Sleep(time.Minute)
		synctest.Wait()
		w.check(receiverKey, "status.commands", nil)
		w.check(tvKey, "status.commands.power.id", id)
	})
}

func TestAllocationGapEndsWhenMediaWithdrawsTheScreen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		screen := w.get(controlKey, "status.player.screen")
		w.player(doc{"screen": doc{"idleClaim": nil, "playClaim": nil}})
		time.Sleep(89 * time.Second)
		synctest.Wait()
		w.condition("Ready", "True")
		w.check(tvKey, "status.sources.panel.ready", false)
		time.Sleep(time.Second)
		w.player(doc{"screen": nil})
		w.condition("Ready", "False")
		w.check(controlKey, "status.provider", nil)
		w.check(tvKey, "status.sources.panel", nil)
		w.player(doc{"screen": screen, "active": true, "session": "new"})
		w.condition("Ready", "True")
		w.check(controlKey, "status.provider.session", "new")
		w.check(receiverKey, "status.commands", nil)
	})
}

func TestGenerationWaitCancelsAPendingRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		w.player(doc{"power": "Off", "awake": false, "powerAsk": press(1, "off")})
		w.change(playerKey, doc{"metadata": doc{"generation": 2}})
		w.player(doc{"generation": 2})
		w.status(playerKey, doc{"control": doc{"observedGeneration": 2}})
		time.Sleep(time.Minute)
		synctest.Wait()
		w.check(receiverKey, "status.commands", nil)
		w.check(tvKey, "status.commands.power.power", "Read")
	})
}

func handoff(extra string) doc {
	conditions := direct(extra)
	conditions[0]["reason"] = "ControlAccepted"
	return doc{"spec": doc{"controlMode": "Direct"}, "status": doc{"controlMode": "Direct", "conditions": conditions}}
}

func TestDirectControlSurvivesTheEquipmentUpgradeWithoutReplayingPresses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.change(receiverKey, handoff("Connected"))
		w.change(tvKey, handoff("InCharge"))
		w.start()
		w.condition("Ready", "True")
		w.player(doc{"inputAsk": press(1, "show")})
		w.check(tvKey, "status.commands.show.display", "panel")
		route := w.get(receiverKey, "status.commands.route.id")
		show := w.get(tvKey, "status.commands.show.id")
		w.status(receiverKey, doc{"controlMode": nil, "conditions": direct("Connected")})
		w.condition("Ready", "True")
		w.status(tvKey, doc{"controlMode": nil, "conditions": direct("InCharge")})
		w.condition("Ready", "True")
		w.check(receiverKey, "status.commands.route.id", route)
		w.check(tvKey, "status.commands.show.id", show)
		w.change(receiverKey, doc{"metadata": doc{"generation": 2}, "spec": doc{"controlMode": nil}})
		w.change(tvKey, doc{"metadata": doc{"generation": 2}, "spec": doc{"controlMode": nil}})
		w.condition("Ready", "False")
		w.status(receiverKey, doc{"conditions": directAt("Connected", 2)})
		w.status(tvKey, doc{"conditions": directAt("InCharge", 2)})
		w.condition("Ready", "True")
		w.check(receiverKey, "status.commands.route", nil)
		w.check(tvKey, "status.commands.show", nil)
		w.check(controlKey, "status.provider.session", "session")
		w.player(doc{"active": true})
		w.check(receiverKey, "status.commands.route.power", "On")
	})
}

func TestReceiverNeedsPositiveEvidenceOfDirectControl(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change doc
	}{
		{"no acknowledgment", doc{"status": doc{"controlMode": nil}}},
		{"no selection", doc{"spec": doc{"controlMode": nil}}},
		{"no mode on either side", doc{"spec": doc{"controlMode": nil}, "status": doc{"controlMode": nil}}},
		{"no condition", doc{"status": doc{"conditions": nil}}},
		{"held", doc{"status": doc{"controlMode": "Hold", "conditions": direct("Connected")}}},
		{"legacy", doc{"spec": doc{"controlMode": "Legacy"}, "status": doc{"conditions": direct("Connected")}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := studio(t)
				w.change(receiverKey, handoff("Connected"))
				w.change(receiverKey, tc.change)
				w.start()
				w.condition("Ready", "False")
				w.player(doc{"active": true})
				w.check(controlKey, "status.provider", nil)
				w.check(receiverKey, "status.commands", nil)
				w.check(tvKey, "status.sources", nil)
			})
		})
	}
}

func TestDirectControlRestartAdoptsAnActiveOrDarkRoom(t *testing.T) {
	for _, tc := range []struct {
		name     string
		activity doc
		ready    bool
	}{
		{"playing", doc{"active": true}, true},
		{"dark", doc{"awake": false, "power": "Off"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := studio(t)
				w.change(receiverKey, handoff("Connected"))
				w.change(tvKey, handoff("InCharge"))
				w.player(merge(tc.activity, doc{"powerAsk": press(1, "off")}))
				w.start()
				w.condition("Ready", "True")
				w.change(receiverKey, doc{"metadata": doc{"generation": 2}, "spec": doc{"controlMode": nil}, "status": doc{"controlMode": nil, "conditions": directAt("Connected", 2)}})
				w.change(tvKey, doc{"metadata": doc{"generation": 2}, "spec": doc{"controlMode": nil}, "status": doc{"controlMode": nil, "conditions": directAt("InCharge", 2)}})
				w.condition("Ready", "True")
				w.check(receiverKey, "status.commands", nil)
				w.check(tvKey, "status.commands", nil)
				w.stop()
				w.player(doc{"inputAsk": press(2, "show"), "volumeAsk": doc{"id": 3, "at": now(), "level": 45}})
				w.start()
				w.condition("Ready", "True")
				w.check(controlKey, "status.provider.leaseRef.holderIdentity", w.lease.Holder())
				w.check(tvKey, "status.sources.panel.ready", tc.ready)
				w.check(receiverKey, "status.commands", nil)
				w.check(tvKey, "status.commands", nil)
			})
		})
	}
}
