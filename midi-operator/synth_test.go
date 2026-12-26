package main

import (
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/midi-operator/sequencer"
)

func TestPatchOnTheReturnCable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		j := rackWorld(t, 1)
		j.w.declare("keys", keysSelector, synthSelector)
		j.start(t)
		got := j.w.reachable(t, conditions.True, reasonAnswered)
		if got.Model != "JV-2080" || got.Manufacturer != "Roland" || got.Mode != "Patch" || got.Selection == nil || got.Selection.Name != "Warm Piano" || got.Selection.Number != 22 || got.Selection.Channel != 1 || got.Parts != nil || got.Roland.Tempo != 120 {
			t.Fatalf("Patch mode reported %+v", got)
		}
		j.w.expectConnected(t, keysToSynth)
		before := j.w.api.writeCount()
		time.Sleep(61 * time.Second)
		synctest.Wait()
		if len(j.sent) != 4 || len(j.sent[3]) != 15 || j.sent[3][12] != 6 || j.w.api.writeCount() != before {
			t.Errorf("after a minute got %x and %d more writes", j.sent, j.w.api.writeCount()-before)
		}
		j.edit("system", 2, 0, 3, 0, 4)
		settle()
		got = j.w.rack(t)
		if got.Selection.Group != "PR-A" || got.Selection.Number != 5 || len(j.sent) != 5 {
			t.Errorf("after the dial got %+v, requests %x", got.Selection, j.sent)
		}
		j.w.router.unplug(t, 2)
		settle()
		got = j.w.rack(t)
		if got.Node != "" || got.Selection != nil || got.Model != "" || got.Roland != nil {
			t.Errorf("left on unplug: %+v", got)
		}
	})
}

func TestPerformanceAndSweeps(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		j := rackWorld(t, 0)
		j.start(t)
		got := j.w.reachable(t, conditions.True, reasonAnswered)
		if len(got.Parts) != 3 || got.Parts[2].RhythmSet.Name != "Room Kit" || got.Parts[0].Pan != -15 || got.Selection.Name != "Harbor Set" {
			t.Fatalf("Performance reported %+v", got)
		}
		for i := 1; i < len(j.times); i++ {
			if gap := j.times[i].Sub(j.times[i-1]); gap < 20*time.Millisecond {
				t.Errorf("gap %s before %x", gap, j.sent[i])
			}
		}
		before := j.w.api.writeCount()
		events := len(j.w.api.recorded.About(synthesizerKind, rack))
		j.edit("part1", 8, 35)
		j.edit("part1", 6, 30)
		time.Sleep(900 * time.Millisecond)
		j.edit("part1", 6, 60)
		time.Sleep(900 * time.Millisecond)
		synctest.Wait()
		if j.w.api.writeCount() != before {
			t.Error("wrote before the level settled")
		}
		settle()
		if j.w.rack(t).Parts[0].Level != 60 || j.w.api.writeCount() != before+1 {
			t.Error("expected one write with the last level")
		}
		for i := range 21 {
			j.edit("part1", 6, byte(i))
			time.Sleep(500 * time.Millisecond)
		}
		synctest.Wait()
		if j.w.api.writeCount() != before+2 || len(j.w.api.recorded.About(synthesizerKind, rack)) != events {
			t.Error("a moving level needs one write in ten seconds and no Event")
		}
	})
}

func TestAnInstrumentThatDoesNotAnswer(t *testing.T) {
	for _, tc := range []struct {
		reason    string
		breakUnit func(*jv2080)
	}{
		{reasonNoAnswer, func(j *jv2080) { j.silent.Store(true) }},
		{reasonUnsupportedModel, func(j *jv2080) { j.blocks["identity"][8] = 4 }},
		{reasonDataRefused, func(j *jv2080) { delete(j.blocks, "system") }},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				j := rackWorld(t, 1)
				tc.breakUnit(j)
				j.start(t)
				s := j.w.reachable(t, conditions.False, tc.reason)
				if s.Selection != nil || s.Parts != nil {
					t.Errorf("unknown sounds reported: %+v", s)
				}
			})
		})
	}
}

func TestLostMessagesAndPower(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		j := rackWorld(t, 1)
		j.start(t)
		j.w.router.messages <- sequencer.Message{From: sequencer.Address{Client: 20}, Data: j.blocks["part1"]}
		j.reply([]byte{0xf0, 0xf7})
		synctest.Wait()
		if len(j.sent) != 3 {
			t.Error("a different source or malformed message started a read")
		}
		j.blocks["system"][9] = 0
		j.reply(nil)
		settle()
		if got := j.w.rack(t); len(got.Parts) != 3 {
			t.Fatalf("after message loss got %+v", got)
		}
		j.silent.Store(true)
		time.Sleep(62 * time.Second)
		synctest.Wait()
		s := j.w.reachable(t, conditions.False, reasonNoAnswer)
		if s.Parts != nil || s.Selection != nil || s.Roland != nil || s.Mode != "" {
			t.Fatalf("kept %+v after power loss", s)
		}
		j.silent.Store(false)
		time.Sleep(62 * time.Second)
		synctest.Wait()
		j.w.reachable(t, conditions.True, reasonAnswered)
	})
}

func TestGMIsReportedOnlyWhenAnnounced(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		j := rackWorld(t, 0)
		j.start(t)
		j.edit("system", 0, 2)
		settle()
		if s := j.w.rack(t); s.Mode != "GM" || s.Selection != nil || len(s.Parts) != 0 || s.Roland != nil {
			t.Errorf("GM reported %+v", s)
		}
	})
}

func TestARefusedPrivateSubscription(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		j := rackWorld(t, 1)
		j.w.router.setBusy(rackAddress, true)
		j.start(t)
		j.w.reachable(t, conditions.False, reasonConnectFailed)
		if len(j.sent) != 0 {
			t.Error("queried an instrument without both subscriptions")
		}
		j.w.router.setBusy(rackAddress, false)
		time.Sleep(nodeRetry)
		synctest.Wait()
		j.w.reachable(t, conditions.True, reasonAnswered)
	})
}

func TestASelectionPostsAnEventOnceEvenAfterARetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		j := rackWorld(t, 1)
		j.start(t)
		j.w.api.mu.Lock()
		j.w.api.refuseStatus = 1
		j.w.api.mu.Unlock()
		j.edit("system", 2, 0, 3, 0, 4)
		time.Sleep(nodeRetry + time.Second)
		synctest.Wait()
		var messages []string
		for _, e := range j.w.api.recorded.About(synthesizerKind, rack) {
			if e.Reason == reasonSelected || e.Reason == reasonAnswered {
				messages = append(messages, e.Type+" "+e.Reason+" "+e.Message)
			}
		}
		slices.Sort(messages)
		expectSame(t, "the Events", messages, []string{
			"Normal Answered The Roland JV-2080 answered a data request",
			"Normal Selected Selected Patch PR-A 5 \"Warm Piano\"",
			"Normal Selected Selected Patch USER 22 \"Warm Piano\"",
		})
	})
}

func TestTwoObjectsShareTheCable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		j := rackWorld(t, 1)
		j.w.api.put(synthesizersPath, "another", synthesizerObject{Metadata: metadata{Name: "another"}, Spec: onInterface()})
		j.start(t)
		// Both readers can learn from the same reply after Identity.
		other := stored[synthesizerObject](t, j.w.api, synthesizersPath, "another").Status
		if len(j.sent) < 4 || len(j.sent) > 6 || other.Selection == nil || j.w.rack(t).Selection == nil {
			t.Fatalf("got %x for two readers", j.sent)
		}
		for i := 1; i < len(j.times); i++ {
			if gap := j.times[i].Sub(j.times[i-1]); gap < 20*time.Millisecond {
				t.Errorf("gap %s before %x", gap, j.sent[i])
			}
		}
		j.w.api.remove(synthesizersPath, "another")
		settle()
		j.edit("system", 2, 0, 3, 0, 5)
		settle()
		if got := j.w.rack(t).Selection; got == nil || got.Number != 6 {
			t.Errorf("remaining reader has %+v", got)
		}
		j.w.api.remove(synthesizersPath, rack)
		settle()
		if len(j.w.router.connections) != 0 {
			t.Error("kept a subscription after the last reader left")
		}
	})
}

func TestOneSilentInstrumentDoesNotHoldTheCable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		j := rackWorld(t, 1)
		j.silent.Store(true)
		second := onInterface()
		second.Roland.DeviceID = 18
		j.w.api.put(synthesizersPath, "another", synthesizerObject{Metadata: metadata{Name: "another"}, Spec: second})
		j.start(t)
		if len(j.sent) != 2 || j.times[1].Sub(j.times[0]) != replyTimeout+packetGap {
			t.Errorf("got %x at %v, want both Identity requests one timeout and a gap apart", j.sent, j.times)
		}
	})
}

func TestOtherEditsDoNotDelayAName(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		j := rackWorld(t, 1)
		j.start(t)
		j.edit("system", 2, 0, 3, 0, 5)
		for i := range 10 {
			time.Sleep(10 * time.Millisecond)
			j.edit("system", 6, byte(60+i))
		}
		if got := j.w.rack(t).Selection.Number; got != 6 {
			t.Errorf("still on patch %d during a sweep", got)
		}
	})
}
