package main

import (
	"testing"
	"testing/synctest"
	"time"
	"unsafe"

	"github.com/liken-sh/liken/equipment-operator/cec"
	"github.com/liken-sh/liken/equipment-operator/cec/cectest"
)

// A successful ioctl can still report that a frame never went out.
// The bus fake models this for absent peers, but broadcasts have no
// destination peer and a wake reads the TV's power before claiming.
type lostFrameAdapter struct {
	*cectest.Adapter
	opcode cec.Opcode
	status uint8
}

func (a *lostFrameAdapter) Ioctl(request uintptr, argument unsafe.Pointer) error {
	if request == cec.RequestTransmit {
		message := (*cec.KernelMsg)(argument)
		if message.Len > 1 && cec.Opcode(message.Msg[1]) == a.opcode {
			message.TxStatus = a.status
			return nil
		}
	}
	return a.Adapter.Ioctl(request, argument)
}

func readyDisplay(t *testing.T, device *cec.Device) (*cecAPI, *logBuffer) {
	t.Helper()
	api := startCECAPI(t)
	api.putDisplay(sourceName, "node-1", "1.3.0.0")
	api.putBus(controlBus("den", CECBusAdapter{Machine: "node-1", Display: sourceName}))
	api.putTelevision(sourceTV(true))
	log := loggedNode(t, api, device)
	api.scanned(t, "node-1")
	api.surface("media/screen", "full")
	synctest.Wait()
	return api, log
}

func TestWakeReportsLostFrames(t *testing.T) {
	for _, c := range []struct {
		frame   string
		opcode  cec.Opcode
		status  uint8
		message string
	}{
		{"Image View On", cec.OpImageViewOn, cec.TxStatusNack, "Image View On: kernel TX status NACK MAX_RETRIES"},
		{"Active Source", cec.OpActiveSource, cec.TxStatusArbLost, "Active Source for 1.3.0.0: kernel TX status ARB_LOST MAX_RETRIES"},
	} {
		t.Run(c.frame, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				wire := busWithTV(televisionTV(cec.PowerOn))
				adapter, _ := usbAdapter(wire)
				device := cec.New(&lostFrameAdapter{adapter, c.opcode, c.status | cec.TxStatusMaxRetries})
				api, log := readyDisplay(t, device)

				wakeThroughReceiver(api)

				reply := wakeResult(t, api)
				mustMatch(t, reply.Result, "Failed")
				mustMatch(t, reply.Reason, reasonRefused)
				mustMatch(t, len(linesWith(log, c.message)), 1)
				mustMatch(t, sentOf(wire, cec.OpSystemAudioModeRequest), 0)
				synctest.Wait()
				entry, _ := api.entry("den", "node-1")
				mustMatch(t, entry.ActiveSource, "")
			})
		})
	}
}

func TestFailedReclaimReportsTheTransmissionFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wire := busWithTV(televisionTV(cec.PowerOn))
		_, device := usbAdapter(wire)
		api, log := readyDisplay(t, device)
		wakeThroughReceiver(api)
		synctest.Wait()
		mustMatch(t, len(claimsOf(wire)), 1)

		wire.Send(cec.NewMessage(cec.AddressTV, cec.AddressBroadcast, cec.OpSetStreamPath, 0x15, 0x00))
		time.Sleep(cecBootGrace + time.Second)
		wire.Remove(cec.AddressTV)
		wire.Send(cec.ActiveSource(8, 0x1500))

		reply := wakeResult(t, api)
		mustMatch(t, reply.Result, "Failed")
		mustMatch(t, reply.Reason, reasonRefused)
		mustMatch(t, len(linesWith(log, "Image View On: kernel TX status NACK MAX_RETRIES")), 1)
		mustMatch(t, sentOf(wire, cec.OpImageViewOn), 2)
		mustMatch(t, len(claimsOf(wire)), 1)
		mustMatch(t, sentOf(wire, cec.OpSystemAudioModeRequest), 0)
	})
}

func TestShowReportsAMissingTV(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wire := busWithTV(televisionTV(cec.PowerOn))
		_, device := usbAdapter(wire)
		api, log := readyDisplay(t, device)
		wire.Remove(cec.AddressTV)
		tv := sourceTV(true)
		tv.Status.Commands = &TelevisionCommands{Show: showRequest(sourceName)}

		api.putTelevision(tv)

		mustMatch(t, showReply(t, api), TelevisionPowerResult{ID: "home", Result: "Failed", Reason: reasonRefused})
		mustMatch(t, len(linesWith(log, "Image View On: kernel TX status NACK MAX_RETRIES")), 1)
		mustMatch(t, sentOf(wire, cec.OpImageViewOn), 1)
		mustMatch(t, sentOf(wire, cec.OpActiveSource), 0)
	})
}

func TestLostReplyPreservesTheLastActiveSource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wire := busWithTV(televisionTV(cec.PowerOn))
		adapter, _ := usbAdapter(wire)
		device := cec.New(&lostFrameAdapter{adapter, cec.OpActiveSource, cec.TxStatusTimeout})
		api, log := readyDisplay(t, device)
		wire.Send(cec.ActiveSource(8, 0x1500))
		api.waitForEntry(t, "den", "node-1", func(entry CECAdapterStatus) bool { return entry.ActiveSource == "1.5.0.0" })

		pickTheDisplay(wire)
		synctest.Wait()

		entry, _ := api.entry("den", "node-1")
		mustMatch(t, entry.ActiveSource, "1.5.0.0")
		mustMatch(t, len(linesWith(log, "answered with Active Source")), 0)
	})
}

// The picture can disappear between the two frames. Remove the
// surface before the adapter returns from sending Image View On.
type disappearingPicture struct {
	*cectest.Adapter
	api *cecAPI
}

func (a *disappearingPicture) Ioctl(request uintptr, argument unsafe.Pointer) error {
	err := a.Adapter.Ioctl(request, argument)
	if request == cec.RequestTransmit {
		message := (*cec.KernelMsg)(argument)
		if message.Len > 1 && cec.Opcode(message.Msg[1]) == cec.OpImageViewOn {
			a.api.surface("media/screen", "")
		}
	}
	return err
}

func TestWakeStopsWhenThePictureDisappearsBetweenFrames(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wire := busWithTV(televisionTV(cec.PowerOn))
		adapter, _ := usbAdapter(wire)
		a := &disappearingPicture{Adapter: adapter}
		api, log := readyDisplay(t, cec.New(a))
		a.api = api

		wakeThroughReceiver(api)

		mustMatch(t, wakeResult(t, api).Reason, reasonSuperseded)
		mustMatch(t, len(linesWith(log, "did not send Active Source")), 0)
		mustMatch(t, sentOf(wire, cec.OpImageViewOn), 1)
		mustMatch(t, sentOf(wire, cec.OpActiveSource), 0)
	})
}
