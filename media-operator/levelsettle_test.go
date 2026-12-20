package main

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestAPacedWriteStopsWhenTheDeviceAlreadyReachedTheTarget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		engine, recorder := engineFor(denon(45))
		engine.press(enginePlayer, stepDown, "down", false)
		synctest.Wait()
		engine.press(enginePlayer, stepDown, "down", true)
		engine.observe(enginePlayer, []volumeDevice{denon(44)}, true)
		time.Sleep(time.Second)
		synctest.Wait()
		mustMatchAll(t, recorder.written(), []string{"den-receiver 44.5"})
	})
}

func TestAStoppedPlayerDiscardsQueuedVolumeWrites(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		engine, recorder := engineFor(denon(45))
		engine.press(enginePlayer, stepDown, "down", false)
		synctest.Wait()
		engine.press(enginePlayer, stepDown, "down", true)
		engine.retain(nil)
		time.Sleep(time.Second)
		synctest.Wait()
		mustMatchAll(t, recorder.written(), []string{"den-receiver 44.5"})
	})
}

func TestNoDeviceCanStandInForAMissingFirstReport(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first, second := denon(45), denon(40)
		second.name = "another"
		engine, recorder := engineFor(first, second)
		engine.press(enginePlayer, stepDown, "down", false)
		synctest.Wait()
		recorder.clearPublished()
		first.reported = false
		engine.observe(enginePlayer, []volumeDevice{first, second}, true)
		time.Sleep(time.Second)
		synctest.Wait()
		mustMatchAll(t, recorder.relayed(), nil)
	})
}
