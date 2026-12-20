package main

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestControlResolvesFocusAndAsksOnlyOnceForHome(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newControlRoom(t)
		r.connect()
		r.control.Status.Provider.InputSelected = true
		r.pass()
		press(r.media, "KEY_UP", 1)
		r.media.focus.setMark(controllerKey("house", "sofa"), "elsewhere")
		press(r.media, "KEY_HOMEPAGE", 1)
		r.pass()
		mustMatch(t, r.control.Status.Player.InputAsk, nil)
		r.media.focus.setMark(controllerKey("house", "sofa"), "theater")
		press(r.media, "KEY_HOMEPAGE", 1)
		r.pass()
		first := r.control.Status.Player.InputAsk
		mustMatch(t, first.Action, inputShow)
		press(r.media, "KEY_HOMEPAGE", 2)
		topic := playerCommandsTopic(defaultTopicBase, "house", "theater")
		r.media.handleBusMessage(topic, []byte(`{"action":"home","remote":"house/sofa"}`))
		r.pass()
		mustMatch(t, *r.control.Status.Player.InputAsk, *first)
		r.media.handleBusMessage(topic, []byte(`{"action":"home"}`))
		r.pass()
		mustMatch(t, r.control.Status.Player.InputAsk.ID, first.ID+1)
	})
}

func TestControlTurningOffAPlayingRoomAndWakingByVolume(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newControlRoom(t)
		r.connect()
		r.pass(runningPlays()...)
		before := r.control.Status.Player
		mustMatch(t, before.Active, true)
		mustMatch(t, *before.Play, ControlPlay{Name: "movie", UID: "play-uid", Phase: phaseRunning})
		press(r.media, "KEY_POWER", 1)
		press(r.media, "KEY_POWER", 2)
		r.player().Metadata.Generation++
		r.pass(runningPlays()...)
		off := r.control.Status.Player
		mustMatch(t, off.Session, before.Session)
		mustMatch(t, off.Generation, int64(4))
		mustMatch(t, off.Power, "Off")
		mustMatch(t, off.Awake, false)
		mustMatch(t, off.PowerAsk.Action, "off")
		mustMatch(t, len(r.cluster.playerApplies), 1)
		mustMatch(t, len(r.messages[playCommandsTopic(defaultTopicBase, "house", "movie")]), 1)
		power := playerPowerTopic(defaultTopicBase, "house", "theater")
		mustMatch(t, string(r.messages[power][0].payload), `{"action":"sleep"}`)
		r.pass()
		mustMatch(t, *r.control.Status.Player.PowerAsk, *off.PowerAsk)
		press(r.media, "KEY_VOLUMEDOWN", 1)
		synctest.Wait()
		r.pass()
		on := r.control.Status.Player
		mustMatch(t, on.InputAsk, nil)
		mustMatch(t, on.VolumeAsk, nil)
		mustMatch(t, on.Power, "On")
		mustMatch(t, on.PowerAsk, nil)
		mustMatch(t, on.Awake, true)
		mustMatch(t, on.Active, false)
		mustMatch(t, string(r.messages[power][1].payload), `{"action":"wake"}`)
	})
}

func TestControlRelaysOnlyNewProviderRequestsForTheBoundScreen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newControlRoom(t)
		ask := func(id int64, action string) *ControlAction {
			return &ControlAction{Action: action, ID: id, At: time.Now().UTC().Format(time.RFC3339Nano)}
		}
		provider := &ProviderReport{Session: r.control.Status.Player.Session, LeaseRef: roomLeader, ScreenAsk: ask(1, "Wake")}
		r.control.Status.Provider = provider
		r.pass()
		r.pass()
		provider.ScreenAsk = ask(2, "Wake")
		time.Sleep(5 * time.Second)
		r.pass()
		provider.ScreenAsk = ask(3, "Sleep")
		r.pass(runningPlays()...)
		r.pass()
		provider.ScreenAsk = ask(4, "Wake")
		time.Sleep(time.Second)
		r.media.view.refreshed = time.Now().UnixNano()
		r.pass()
		topic := playerPowerTopic(defaultTopicBase, "house", "theater")
		mustMatch(t, len(r.messages[topic]), 0)
		provider.ScreenAsk = ask(5, "Sleep")
		r.pass()
		r.pass()
		provider.ScreenAsk = ask(4, "Wake")
		r.pass()
		mustMatch(t, len(r.messages[topic]), 1)
		mustMatch(t, string(r.messages[topic][0].payload), `{"action":"sleep"}`)
		mustMatch(t, r.messages[topic][0].retained, false)
		mustMatch(t, len(r.cluster.playerApplies), 0)
	})
}

func TestControlKeepsADarkRoomAsleepUntilThePanelReports(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newControlRoom(t)
		sendPanelDesire(r.media, panelDesireOff)
		r.pass()
		old := r.control.Status.Player
		mustMatch(t, old.Awake, false)
		restarted := testOperator(t, r.cluster, make(chan struct{}, 1))
		restarted.pass()
		mustMatch(t, r.control.Status.Player.Session != old.Session, true)
		mustMatch(t, r.control.Status.Player.Awake, false)
		sendPanelDesire(restarted, panelDesireOn)
		restarted.pass()
		mustMatch(t, r.control.Status.Player.Awake, true)
	})
}

func TestControlReportsCurrentClaimsAndBoundsTheScreenGap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newControlRoom(t)
		play := runningPlays()[0]
		claim := buildClaim(&play, r.player())
		display := allocatedIdleClaim().Status.Allocation.Devices.Results[0]
		display.Request = screenRequest
		claim.Status = &ResourceClaimStatus{Allocation: &DeviceAllocationResult{Devices: DeviceAllocationDevices{Results: []DeviceRequestAllocationResult{display, audioResult("audio0", "front")}}}}
		r.cluster.claims[claim.Metadata.Name] = claim
		slice := monitorSlice()
		slice.Spec.Driver = audioDriver
		slice.Spec.Devices[0].Name = "front"
		r.cluster.slices = append(r.cluster.slices, slice)
		r.pass(play)
		report := r.control.Status.Player
		mustMatch(t, report.Screen.PlayClaim, "house/movie-devices")
		mustMatch(t, report.Sinks[0].Monitor, testMonitor)
		delete(r.cluster.claims, idleClaimName("theater"))
		r.pass(play)
		mustMatch(t, r.control.Status.Player.Screen.IdleClaim, "")
		r.pass()
		time.Sleep(89 * time.Second)
		r.pass()
		held := r.control.Status.Player
		mustMatch(t, held.Session, report.Session)
		mustMatch(t, *held.Screen, ControlScreen{Node: testNode, Monitor: testMonitor})
		mustMatch(t, held.Sinks[0].Monitor, testMonitor)
		time.Sleep(time.Second)
		r.pass()
		mustMatch(t, r.control.Status.Player.Screen, nil)
		mustMatch(t, r.control.Status.Player.Session != report.Session, true)
	})
}

func TestControlRecoveryDiscardsAPressAndAdoptsTheCurrentPower(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newControlRoom(t)
		r.connect()
		time.Sleep(time.Second)
		press(r.media, "KEY_HOMEPAGE", 1)
		time.Sleep(time.Second)
		r.player().Spec.Power = playerPowerOff
		r.media.view.refreshed = time.Now().UnixNano()
		r.pass()
		mustMatch(t, r.control.Status.Player.PowerAsk, nil)
		mustMatch(t, r.control.Status.Player.InputAsk, nil)
		mustMatch(t, r.control.Status.Player.Awake, false)
	})
}

func TestControlConsumesTheWholePressThatWakesAPlayer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newControlRoom(t)
		r.connect()
		press(r.media, "KEY_VOLUMEUP", 1)
		synctest.Wait()
		r.pass()
		previous := *r.control.Status.Player.VolumeAsk
		r.player().Spec.Power = playerPowerOff
		r.pass()
		press(r.media, "KEY_VOLUMEDOWN", 1)
		r.pass()
		press(r.media, "KEY_VOLUMEDOWN", 2)
		time.Sleep(time.Second)
		r.pass()
		mustMatch(t, *r.control.Status.Player.VolumeAsk, previous)
	})
}

func TestControlAdoptsAnActiveRoomWithoutReplayingTheWake(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newControlRoom(t)
		r.connect()
		previous := r.control.Status.Player.Session
		time.Sleep(time.Second)
		r.media.view.refreshed = time.Now().UnixNano()
		r.pass(runningPlays()...)
		mustMatch(t, r.control.Status.Player.Session != previous, true)
		mustMatch(t, r.control.Status.Player.Active, true)
	})
}
