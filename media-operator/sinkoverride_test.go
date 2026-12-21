package main

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/informer"
)

func reportedSinkCommand(t *testing.T, level int, mute bool, at string) volumeDevice {
	t.Helper()
	object := asUnstructured(map[string]any{
		"metadata": map[string]any{"name": "front"},
		"status": map[string]any{
			"observed": map[string]any{"volume": level, "mute": mute},
			"commands": map[string]any{"volume": map[string]any{"level": level, "mute": mute, "at": at}},
		},
	})
	sink, err := informer.Convert[Sink](object)
	mustSucceed(t, err)
	return sinkDevice(&sink, 5)
}

func TestAnotherClientsVolumeIsTheBaseForAFreshPress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first := reportedSinkCommand(t, 70, false, "2026-10-04T12:15:25.164Z")
		engine, recorder := engineFor(first)
		engine.press(enginePlayer, stepDown, "press", false)
		synctest.Wait()

		other := reportedSinkCommand(t, 10, true, "2026-10-04T12:15:25.165Z")
		engine.observe(enginePlayer, []volumeDevice{other}, true)
		engine.press(enginePlayer, stepDown, "press", false)
		time.Sleep(volumePacing)
		synctest.Wait()

		mustMatchAll(t, recorder.written(), []string{"front 65", "front 5, muted"})
	})
}

func TestAnotherClientsVolumeReplacesAPendingTarget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first := reportedSinkCommand(t, 70, false, "2026-10-04T12:15:25.164Z")
		engine, recorder := engineFor(first)
		engine.press(enginePlayer, stepDown, "press", false)
		synctest.Wait()
		engine.press(enginePlayer, stepDown, "repeat", true)
		recorder.clearPublished()

		other := reportedSinkCommand(t, 10, true, "2026-10-04T12:15:25.165Z")
		engine.observe(enginePlayer, []volumeDevice{other}, true)
		engine.press(enginePlayer, stepDown, "repeat", true)
		time.Sleep(volumePacing)
		synctest.Wait()
		mustMatchAll(t, recorder.written(), []string{"front 65"})
		mustMatchAll(t, recorder.relayed(), []string{`{"level":0.1,"muted":true}`})

		engine.press(enginePlayer, stepDown, "press", false)
		synctest.Wait()
		mustMatchAll(t, recorder.written(), []string{"front 65", "front 5, muted"})
	})
}

func TestADelayedSinkReportDoesNotInterruptAHold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first := reportedSinkCommand(t, 70, false, "2026-10-04T12:15:25.164Z")
		engine, recorder := engineFor(first)
		at := time.Now().UTC().Format(askTimeLayout)
		engine.press(enginePlayer, stepDown, "press", false)
		synctest.Wait()
		engine.press(enginePlayer, stepDown, "repeat", true)
		time.Sleep(volumePacing)
		synctest.Wait()

		late := reportedSinkCommand(t, 65, false, at)
		engine.observe(enginePlayer, []volumeDevice{late}, true)
		engine.press(enginePlayer, stepDown, "repeat", true)
		time.Sleep(volumePacing)
		synctest.Wait()

		mustMatchAll(t, recorder.written(), []string{"front 65", "front 60", "front 55"})
	})
}

func TestANewCommandAtTheCurrentSinkMaximumWakesThePass(t *testing.T) {
	sink := frontSink()
	sink.Spec.Volume.Max = 40
	muted := false
	sink.Status.Observed.Mute = &muted
	sink.Status.Commands.Volume = &VolumeAsk{Level: 40, At: "2026-10-04T12:15:25.164Z"}
	before := asUnstructured(sink)
	sink.Status.Commands.Volume = &VolumeAsk{Level: 80, At: "2026-10-04T12:15:25.165Z"}
	wake := make(chan struct{}, 1)

	sinkRule.handler(wake).OnUpdate(before, asUnstructured(sink))

	mustMatch(t, len(wake), 1)
}
