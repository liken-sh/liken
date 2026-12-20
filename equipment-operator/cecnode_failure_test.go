package main

import (
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
	"unsafe"

	"github.com/liken-sh/liken/equipment-operator/cec"
	"github.com/liken-sh/liken/equipment-operator/cec/cectest"
	"golang.org/x/sys/unix"
)

// A failingAdapter can report an error on one ioctl before the read
// loop notices a disconnect. Unplug alone wakes the reader immediately.
type failingAdapter struct {
	*cectest.Adapter
	mutex   sync.Mutex
	request uintptr
	opcode  cec.Opcode
	err     error
}

func (a *failingAdapter) fail(request uintptr, opcode cec.Opcode, err error) {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	a.request, a.opcode, a.err = request, opcode, err
}

func (a *failingAdapter) Ioctl(request uintptr, argument unsafe.Pointer) error {
	a.mutex.Lock()
	match, opcode, err := request == a.request, a.opcode, a.err
	a.mutex.Unlock()
	if match && request == cec.RequestTransmit {
		message := (*cec.KernelMsg)(argument)
		match = message.Len > 1 && cec.Opcode(message.Msg[1]) == opcode
	}
	if match && err != nil {
		return err
	}
	return a.Adapter.Ioctl(request, argument)
}

func (a *failingAdapter) start(t *testing.T, tv Television) (*cecAPI, <-chan error) {
	t.Helper()
	api := startCECAPI(t)
	api.putDisplay("acm-0001-receiver", "node-1", "1.3.0.0")
	api.putBus(controlBus("den", CECBusAdapter{Machine: "node-1", Display: "acm-0001-receiver"}))
	api.putTelevision(tv)
	return api, startNode(t, api, "node-1", cec.New(a))
}

func TestARefusedAdapterRetriesTheJoin(t *testing.T) {
	for _, c := range []struct {
		request uintptr
		name    string
	}{
		{cec.RequestSetMode, "CEC_S_MODE"},
		{cec.RequestGetLogAddrs, "CEC_ADAP_G_LOG_ADDRS"},
		{cec.RequestSetLogAddrs, "CEC_ADAP_S_LOG_ADDRS"},
		{cec.RequestSetPhysAddr, "CEC_ADAP_S_PHYS_ADDR"},
		{cec.RequestGetPhysAddr, "CEC_ADAP_G_PHYS_ADDR"},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				wire := fakeCECBus()
				adapter, _ := usbAdapter(wire)
				a := &failingAdapter{Adapter: adapter, request: c.request, err: unix.EIO}
				api, _ := a.start(t, lounge(""))
				entry := api.waitForEntry(t, "den", "node-1", func(entry CECAdapterStatus) bool { return entry.State == AdapterRefused })
				mustMatch(t, entry.Message, c.name+": input/output error")
				mustMatch(t, len(wire.Sent()), 0)

				a.fail(0, 0, nil)
				time.Sleep(cecRetryFirst)

				joined := api.scanned(t, "node-1")
				mustMatch(t, joined.Message, "")
				mustMatch(t, joined.PhysicalAddress, "1.3.0.0")
				mustMatch(t, len(joined.Devices), 2)
			})
		})
	}
}

func TestAFailedScanRetriesWithoutRejoining(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		adapter, _ := usbAdapter(fakeCECBus())
		a := &failingAdapter{Adapter: adapter, request: cec.RequestTransmit, opcode: cec.OpGiveOSDName, err: unix.EIO}
		api, _ := a.start(t, lounge(""))
		entry := api.waitForEntry(t, "den", "node-1", func(entry CECAdapterStatus) bool { return strings.Contains(entry.Message, "CEC_TRANSMIT") })
		mustMatch(t, entry.State, AdapterJoined)
		mustMatch(t, entry.Message, "scanning the bus: CEC_TRANSMIT: input/output error")

		a.fail(0, 0, nil)
		time.Sleep(cecRetryFirst)

		scanned := api.scanned(t, "node-1")
		mustMatch(t, scanned.Message, "")
		mustMatch(t, scanned.Devices[0].OSDName, "TV")
		mustMatch(t, adapter.Claims(), 1)
	})
}

func TestDirectTVPowerReportsAnAdapterError(t *testing.T) {
	for _, c := range []struct {
		command string
		opcode  cec.Opcode
		reason  string
	}{
		{"On", cec.OpImageViewOn, reasonRefused},
		{"Read", cec.OpGiveDevicePowerStatus, "NoReply"},
	} {
		t.Run(c.command, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				wire := fakeCECBus()
				adapter, _ := usbAdapter(wire)
				a := &failingAdapter{Adapter: adapter}
				api, _ := a.start(t, lounge(""))
				api.scanned(t, "node-1")
				a.fail(cec.RequestTransmit, c.opcode, unix.EIO)

				api.putTelevision(requestingPower("one", c.command))

				mustMatch(t, powerReply(t, api, "one"), TelevisionPowerResult{ID: "one", Result: "Failed", Reason: c.reason})
				a.fail(0, 0, nil)
				api.putTelevision(requestingPower("two", "Read"))
				mustMatch(t, powerReply(t, api, "two").Power, "Standby")
				mustMatch(t, sentOf(wire, cec.OpImageViewOn), 0)
			})
		})
	}
}

func TestAWakeReportsWhichFrameTheAdapterRefused(t *testing.T) {
	for _, c := range []struct {
		name              string
		opcode            cec.Opcode
		condition, reason string
		source            string
	}{
		{"Image View On", cec.OpImageViewOn, conditionWakeApplied, reasonRefused, ""},
		{"Active Source", cec.OpActiveSource, conditionWakeApplied, reasonRefused, ""},
		{"System Audio Mode Request", cec.OpSystemAudioModeRequest, conditionSystemAudioApplied, reasonRefused, "1.3.0.0"},
		{"Give System Audio Mode Status", cec.OpGiveSystemAudioModeState, conditionSystemAudioApplied, reasonUnconfirmed, "1.3.0.0"},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				wire := busWithAudioSystem(cec.SystemAudioOff, cectest.AudioToTV)
				adapter, _ := usbAdapter(wire)
				a := &failingAdapter{Adapter: adapter}
				api, _ := a.start(t, lounge(""))
				api.scanned(t, "node-1")
				a.fail(cec.RequestTransmit, c.opcode, unix.EIO)
				session := wokeNow()

				api.putTelevision(wakingThrough(session, throughReceiver))

				tv := wokeWith(t, api, session)
				applied := conditionOf(tv.Status.Conditions, c.condition)
				mustMatch(t, applied.Status, ConditionFalse)
				mustMatch(t, applied.Reason, c.reason)
				mustMatch(t, strings.Contains(applied.Message, "did not send "+c.name), true)
				synctest.Wait()
				entry, _ := api.entry("den", "node-1")
				mustMatch(t, entry.ActiveSource, c.source)
			})
		})
	}
}
