package main

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestReceiverDropsQueuedVolumeAfterALimitChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := startFakeDenon(t)
		r := directReceiver(fake)
		api, operator, _ := reachedController(t, r)
		fake.holdEchoes()
		first := directVolume(t, r, "first", `"level":44`, time.Now())
		passWith(t, api, operator, first)
		fake.waitForCommands(t, "MV44")
		r = directVolume(t, r, "held", `"level":45`, time.Now())
		passWith(t, api, operator, r)
		r.Spec.Volume = &ReceiverVolume{Max: 42}
		r.Metadata.Generation++
		passWith(t, api, operator, r)
		time.Sleep(2 * pendingVolumeWait)
		synctest.Wait()
		mustDeepEqual(t, setCommands(fake), []string(nil))
	})
}

func TestReceiverWatchGapTakesANewBaseline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := startFakeDenon(t)
		r := directReceiver(fake)
		api, operator, _ := reachedController(t, r)
		operator.receivers.reopened.Add(1)
		r = directRoute(t, r, "gap", `"power":"On"`, time.Now())
		r = directVolume(t, r, "gap", `"mute":true`, time.Now())
		passWith(t, api, operator, r)
		passWith(t, api, operator, r)
		synctest.Wait()
		mustDeepEqual(t, setCommands(fake), []string(nil))
		passWith(t, api, operator, directRoute(t, r, "fresh", `"power":"On"`, time.Now()))
		fake.waitForCommands(t, "PWON")
	})
}

func TestAReplacedReceiverCannotAcknowledgeControlForItsSuccessor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := directReceiver(startFakeDenon(t))
		api, operator, _ := reachedController(t, r)
		synctest.Wait()
		writes := api.writeCount()
		r.Metadata.UID = "receiver-b"
		api.setReceivers(r)
		stale := operator.units[r.Metadata.Name]
		stale.written = false
		stale.write()
		mustMatch(t, api.writeCount(), writes)
	})
}
