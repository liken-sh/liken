package main

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/equipment-operator/cec"
	"github.com/liken-sh/liken/equipment-operator/cec/cectest"
)

func framesOf(wire *cectest.Bus, opcode cec.Opcode) []string {
	var frames []string
	for _, message := range wire.Sent() {
		if sent, _ := message.Opcode(); sent == opcode && !message.IsPoll() {
			frames = append(frames, message.String())
		}
	}
	return frames
}

func TestTheWakeAsksTheReceiverForSystemAudioMode(t *testing.T) {
	for _, c := range []struct {
		name  string
		reply cectest.AudioReply
		reads int
	}{
		{"broadcast", cectest.AudioBroadcast, 1},
		{"to TV alone", cectest.AudioToTV, 2},
		{"TV refuses", cectest.AudioRefusedByTV, 2},
		{"no reply", cectest.AudioSilent, 2},
		{"receiver refuses", cectest.AudioAbort, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				wire := busWithAudioSystem(cec.SystemAudioOff, c.reply)
				api := controlling(t, wire, sourceTV(false))
				api.scanned(t, "node-1")
				wakeThroughReceiver(api)
				time.Sleep(cecWakeGuard - time.Millisecond)
				mustMatch(t, len(framesOf(wire, cec.OpSystemAudioModeRequest)), 0)
				mustMatch(t, wakeResult(t, api).Result, "Sent")
				mustDeepEqual(t, framesOf(wire, cec.OpSystemAudioModeRequest), []string{"4->5 70 13 00"})
				mustMatch(t, len(framesOf(wire, cec.OpGiveSystemAudioModeState)), c.reads)
			})
		})
	}
}

func TestTheWakeLogsThePictureAndARefusalOfSystemAudio(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api := startCECAPI(t)
		_, device := usbAdapter(busWithAudioSystem(cec.SystemAudioOff, cectest.AudioAbort))
		api.putDisplay(sourceName, "node-1", "1.3.0.0")
		api.putBus(controlBus("den", CECBusAdapter{Machine: "node-1", Display: sourceName}))
		api.putTelevision(sourceTV(false))
		log := loggedNode(t, api, device)
		api.scanned(t, "node-1")
		wakeThroughReceiver(api)
		mustMatch(t, wakeResult(t, api).Reason, "Confirmed")
		lines := strings.Join(log.lines(), "\n")
		mustMatch(t, strings.Contains(lines, "the last Active Source on the bus is 1.3.0.0"), true)
		mustMatch(t, strings.Contains(lines, "the receiver answered with a Feature Abort"), true)
	})
}
