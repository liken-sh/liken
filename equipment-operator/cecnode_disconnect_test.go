package main

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/equipment-operator/cec"
	"github.com/liken-sh/liken/equipment-operator/cec/cectest"
	"golang.org/x/sys/unix"
)

func mustStopWithAdapter(t *testing.T, api *cecAPI, done <-chan error) {
	t.Helper()
	err := waitForExit(t, done)
	mustMatch(t, cec.IsGone(err), true)
	entry, _ := api.entry("den", "node-1")
	mustMatch(t, entry.State, AdapterStopped)
	mustMatch(t, entry.Message, "the adapter failed: "+err.Error())
}

func TestTheAdapterDisappearsWhileJoining(t *testing.T) {
	for _, c := range []struct {
		name    string
		request uintptr
	}{
		{"setting the address", cec.RequestSetPhysAddr},
		{"scanning the bus", cec.RequestTransmit},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				adapter, _ := usbAdapter(fakeCECBus())
				a := &failingAdapter{Adapter: adapter, request: c.request, opcode: cec.OpGivePhysicalAddress, err: unix.ENODEV}

				api, done := a.start(t, lounge(""))

				mustStopWithAdapter(t, api, done)
			})
		})
	}
}

func TestTheAdapterDisappearsDuringDirectPower(t *testing.T) {
	for _, c := range []struct {
		name, command string
		opcode        cec.Opcode
	}{
		{"read", "Read", cec.OpGiveDevicePowerStatus},
		{"check before waking", "On", cec.OpGiveDevicePowerStatus},
		{"wake", "On", cec.OpImageViewOn},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				wire := fakeCECBus()
				adapter, _ := usbAdapter(wire)
				a := &failingAdapter{Adapter: adapter}
				api, done := a.start(t, lounge(""))
				api.scanned(t, "node-1")
				a.fail(cec.RequestTransmit, c.opcode, unix.ENODEV)

				api.putTelevision(requestingPower("one", c.command))

				mustStopWithAdapter(t, api, done)
				tv, _ := api.television("lounge")
				mustMatch(t, *tv.powerResult(), TelevisionPowerResult{ID: "one", Result: "Started"})
				mustMatch(t, sentOf(wire, cec.OpImageViewOn), 0)
			})
		})
	}
}

func TestTheAdapterDisappearsWithAReadySource(t *testing.T) {
	for _, c := range []struct {
		name    string
		opcode  cec.Opcode
		trigger func(*cecAPI, *cectest.Bus)
	}{
		{"answering the TV", cec.OpReportPowerStatus, func(_ *cecAPI, wire *cectest.Bus) {
			wire.Send(cec.GiveDevicePowerStatus(0, 4))
		}},
		{"answering a source request", cec.OpActiveSource, func(_ *cecAPI, wire *cectest.Bus) {
			askForTheSource(wire)
		}},
		{"asking a new device its name", cec.OpGiveOSDName, func(_ *cecAPI, wire *cectest.Bus) {
			wire.Add(streamer(0, 0))
			wire.Send(cec.ReportPhysicalAddress(8, 0x1500, 4))
		}},
		{"show command", cec.OpImageViewOn, func(api *cecAPI, _ *cectest.Bus) {
			tv := sourceTV(true)
			tv.Status.Commands = &TelevisionCommands{Show: showRequest(sourceName)}
			api.putTelevision(tv)
		}},
		{"screen sleep", cec.OpInactiveSource, func(api *cecAPI, wire *cectest.Bus) {
			pickTheDisplay(wire)
			synctest.Wait()
			api.putTelevision(sourceTV(false))
		}},
		{"power read", cec.OpGiveDevicePowerStatus, func(api *cecAPI, _ *cectest.Bus) {
			api.putTelevision(requestingPower("read", "Read"))
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				wire := busWithTV(televisionTV(cec.PowerOn))
				adapter, _ := usbAdapter(wire)
				a := &failingAdapter{Adapter: adapter}
				api, done := a.start(t, sourceTV(true))
				api.surface("media/screen", "full")
				synctest.Wait()
				pickTheDisplay(wire)
				synctest.Wait()
				api.scanned(t, "node-1")
				a.fail(cec.RequestTransmit, c.opcode, unix.ENODEV)

				c.trigger(api, wire)

				mustStopWithAdapter(t, api, done)
			})
		})
	}
}

func TestTheAdapterDisappearsDuringAWake(t *testing.T) {
	for _, c := range []struct {
		name   string
		opcode cec.Opcode
	}{
		{"claiming the input", cec.OpActiveSource},
		{"requesting system audio", cec.OpSystemAudioModeRequest},
		{"checking system audio", cec.OpGiveSystemAudioModeState},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				wire := busWithAudioSystem(cec.SystemAudioOff, cectest.AudioToTV)
				adapter, _ := usbAdapter(wire)
				a := &failingAdapter{Adapter: adapter}
				api, done := a.start(t, lounge(""))
				api.scanned(t, "node-1")
				a.fail(cec.RequestTransmit, c.opcode, unix.ENODEV)
				wakeThroughReceiver(api)
				time.Sleep(cecWakeGuard + cecSystemAudioWait + time.Second)
				mustStopWithAdapter(t, api, done)
			})
		})
	}
}
