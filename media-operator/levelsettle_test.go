package main

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestAPacedWriteStopsWhenTheDeviceAlreadyReachedTheTarget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		engine, recorder := engineFor(providerLevel(45))
		engine.press(enginePlayer, stepDown, "down", false)
		synctest.Wait()
		engine.press(enginePlayer, stepDown, "down", true)
		engine.observe(enginePlayer, []volumeDevice{providerLevel(44)}, true)
		time.Sleep(time.Second)
		synctest.Wait()
		mustMatchAll(t, recorder.written(), []string{"room 44.5"})
	})
}

func TestAStoppedPlayerDiscardsQueuedVolumeWrites(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		engine, recorder := engineFor(providerLevel(45))
		engine.press(enginePlayer, stepDown, "down", false)
		synctest.Wait()
		engine.press(enginePlayer, stepDown, "down", true)
		engine.retain(nil)
		time.Sleep(time.Second)
		synctest.Wait()
		mustMatchAll(t, recorder.written(), []string{"room 44.5"})
	})
}

func TestNoDeviceCanStandInForAMissingFirstReport(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first, second := providerLevel(45), providerLevel(40)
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
