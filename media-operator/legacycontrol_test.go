package main

import (
	"testing"
	"testing/synctest"
)

func TestAFirstPassTurningOffWritesTheSessionBeforeTheRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := clusterWithPower(playerPowerOn)
		c.players["theater"].Spec.Power = playerPowerOff
		media := testOperator(t, c, make(chan struct{}, 1))
		runPlayers(media, []Player{*c.players["theater"]}, nil)
		mustMatch(t, len(c.sessions), 2)
		session := c.receivers["den-receiver"].Status.Session
		mustMatch(t, session.Awake, false)
		mustMatch(t, session.PowerAsk != nil, true)
		mustMatch(t, powerApplied(t, c).Status, conditionTrue)
	})
}

func TestARejectedCopyKeepsTheSpecSessionUntilTheStatusIsWritten(t *testing.T) {
	c := receiverCluster()
	r := c.receivers["den-receiver"]
	r.Spec.Session = earlierSession(true)
	c.sessionsFail = true
	media := testOperator(t, c, make(chan struct{}, 1))
	runPlayers(media, []Player{*c.players["theater"]}, nil)
	mustMatch(t, r.Status.Session, nil)
	mustMatch(t, r.Spec.Session != nil, true)
	c.sessionsFail = false
	c.fails[receiversPath+"/den-receiver"] = true
	runPlayers(media, []Player{*c.players["theater"]}, nil)
	mustMatch(t, r.Status.Session != nil, true)
	mustMatch(t, r.Spec.Session != nil, true)
	delete(c.fails, receiversPath+"/den-receiver")
	runPlayers(media, []Player{*c.players["theater"]}, nil)
	mustMatch(t, r.Spec.Session, nil)
}

func TestAnUnfocusedKeyNeverLeavesThePlayer(t *testing.T) {
	media, c := powerOperator(t, playerPowerOff)
	media.focus.setMark(controllerKey("house", "sofa"), "")
	press(media, "KEY_UP", 1)
	mustMatch(t, len(c.playerApplies), 0)
	mustMatch(t, len(c.sessions), 0)
}

func TestAFailedPowerReadAndARejectedInputRequestLeaveTheReceiverAlone(t *testing.T) {
	media, c := powerOperator(t, playerPowerOff)
	c.fails[playerPath("house", "theater")] = true
	c.sessionsFail = true
	press(media, "KEY_HOMEPAGE", 1)
	mustMatch(t, len(c.playerApplies), 0)
	mustMatch(t, len(c.sessions), 1)
	mustMatch(t, lastInputAsk(c), inputShow)
	mustMatch(t, c.receivers["den-receiver"].Status.Session.InputAsk, nil)
}

func TestARejectedLevelRequestDoesNotChangeTheReportedVolume(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := volumeCluster()
		media := testOperator(t, c, make(chan struct{}, 1))
		runPlayers(media, []Player{*c.players["theater"]}, nil)
		c.sessionsFail = true
		media.commandVolume("house", "theater", []byte(`{"step":"sideways"}`))
		media.commandVolume("house", "theater", []byte(`{"step":"down"}`))
		synctest.Wait()
		mustMatch(t, len(c.sessions), 2)
		mustMatch(t, c.receivers["den-receiver"].Status.Session.VolumeAsk, nil)
		c.sessionsFail = false
		media.commandVolume("house", "theater", []byte(`{"step":"up"}`))
		synctest.Wait()
	})
}

func TestAnUnreadableSinkLeavesOtherDevicesAvailable(t *testing.T) {
	c := volumeCluster()
	c.receiversAbsent = true
	c.fails[sinksPath+"/front"] = true
	c.sinks["rear"] = frontSink()
	c.sinks["rear"].Metadata.Name = "rear"
	media := testOperator(t, c, make(chan struct{}, 1))
	devices := media.volumeDevices(c.players["theater"], []PlayerSinkStatus{{Name: "front"}, {Name: "rear"}})
	mustMatch(t, len(devices), 1)
	mustMatch(t, devices[0].name, "rear")
	mustFail(t, media.writeVolumeAsk(enginePlayer, volumeDevice{name: "gone", kind: "unknown"}, VolumeAsk{}))
}
