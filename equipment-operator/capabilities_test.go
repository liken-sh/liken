package main

import (
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/equipment-operator/equipment"
)

func reportedCapabilities(t *testing.T, receiver Receiver) equipment.Capabilities {
	t.Helper()
	api := startFakeAPI(t)
	api.setReceivers(receiver)
	operator := startController(t, api)
	mustSucceed(t, operator.pass(t.Context()))
	return api.waitForStatus(t, connected).Capabilities
}

func TestTheDenonReportsItsScaleIndependentlyOfTheVolumeCeiling(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		got := reportedCapabilities(t, directReceiver(startFakeDenon(t)))
		mustDeepEqual(t, got, equipment.Capabilities{
			Standby: true,
			Volume:  equipment.VolumeRange{Min: 0, Max: 98, Step: 0.5},
		})
	})
}

func TestTheWiiMReportsItsInputNamesAndNoSoundModes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		got := reportedCapabilities(t, directAmp(startFakeWiim(t)))
		mustDeepEqual(t, got, equipment.Capabilities{
			Standby:    false,
			Inputs:     []string{"line-in", "bluetooth", "optical", "hdmi", "usb", "udisk", "wifi"},
			SoundModes: []string{},
			Volume:     equipment.VolumeRange{Min: 0, Max: 100, Step: 1},
		})
	})
}

func TestTheOperatorReportsTheDifferenceBetweenUnknownAndNoSoundModes(t *testing.T) {
	t.Parallel()
	first := ReceiverStatus{}
	next := first
	next.Capabilities.SoundModes = []string{}
	mustMatch(t, sameStatus(first, next), false)
}
