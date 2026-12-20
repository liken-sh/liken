package wiim

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestOnlyTheLatestPlayerReplyCanConfirmVolumeAndMute(t *testing.T) {
	for _, test := range []struct {
		name, reply string
		level, mute bool
	}{
		{"zero and unmuted", `{"vol":"0","mute":"0"}`, true, true},
		{"level only", `{"vol":"100"}`, true, false},
		{"mute only", `{"mute":"1"}`, false, true},
		{"out of range", `{"vol":"101","mute":"2"}`, false, false},
		{"truncated", `{"vol":"20"`, false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				amp, client := quietAmp(t)
				mustMatch(t, client.MainVolumeRead(true, true), true)
				amp.answer(playerCommand, test.reply)

				client.poll(t.Context())

				mustMatch(t, client.MainVolumeRead(true, false), test.level)
				mustMatch(t, client.MainVolumeRead(false, true), test.mute)
				mustMatch(t, client.MainVolumeRead(true, true), test.level && test.mute)
			})
		})
	}
}

func TestAnUnreadableIdentityStopsThePoll(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		amp, client := quietAmp(t)
		amp.answer(statusCommand, `{"uuid":`)

		mustMatch(t, client.poll(t.Context()), false)

		mustMatch(t, amp.sent(), []string{statusCommand})
		mustMatch(t, client.MainRouteRead(true, false, false), false)
		mustMatch(t, client.MainVolumeRead(true, true), false)
	})
}

func TestMalformedSettingsKeepTheirLastValuesWhileOtherSettingsChange(t *testing.T) {
	for _, test := range []struct {
		command string
		value   func(Status) any
	}{
		{staticIPCommand, func(s Status) any { return s.Network.Static }},
		{outputModeCommand, func(s Status) any { return s.Audio.Output.Mode }},
		{outputListCommand, func(s Status) any { return s.Audio.Output.Available }},
		{activeOutputCommand, func(s Status) any { return s.Audio.Output.Name }},
		{subCommand, func(s Status) any { return s.Audio.Subwoofer }},
		{playModeCommand, func(s Status) any { return s.Audio.PlayModeVolumes }},
		{powerModeCommand, func(s Status) any { return s.Timers.PowerMode }},
		{btHistoryCommand, func(s Status) any { return s.Bluetooth.Paired }},
		{presetCommand, func(s Status) any { return s.Presets }},
	} {
		t.Run(test.command, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				amp, client := quietAmp(t)
				before := test.value(client.Status())
				amp.answer(test.command, "{")
				amp.answer(balanceCommand, "-0.5")
				time.Sleep(settingsResync)

				client.poll(t.Context())

				mustMatch(t, test.value(client.Status()), before)
				mustMatch(t, client.Status().Audio.Balance, -0.5)
			})
		})
	}
}

func TestAnAlarmWithNoEnableFlagDoesNotRenumberLaterAlarms(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		amp := startFakeAmp(t)
		amp.answer(alarmCommand+":0", `{"time":"07:00:00"}`)
		client := amp.client(nil)

		client.poll(t.Context())

		mustMatch(t, client.Status().Timers.Alarms, []Alarm{{Index: 1}, {Index: 2}})
	})
}

func TestAnInvalidTemperatureDropsOnlyThatReading(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		amp, client := quietAmp(t)
		amp.answer(statusCommand, wifiStatusEx("12:00:00", "?", "-92", "480"))

		client.poll(t.Context())

		mustMatch(t, client.Readings().TemperatureCPU, (*int)(nil))
		mustMatch(t, client.Readings().TemperatureBoard, intPtr(27))
		mustMatch(t, client.Readings().WiFiRate, intPtr(480))
	})
}
