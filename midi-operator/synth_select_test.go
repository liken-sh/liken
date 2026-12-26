package main

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
)

func (w *world) selectSound(t *testing.T, command *selectCommand) {
	t.Helper()
	obj := stored[synthesizerObject](t, w.api, synthesizersPath, rack)
	_, err := patchSynthesizer(synthClient(w), nil, "player", &obj, func(s *synthesizerObject) bool {
		s.Status.Commands.Select = command
		return true
	})
	must(t, err)
	synctest.Wait()
}

func patchCommand(id string) *selectCommand {
	return &selectCommand{ID: id, At: time.Now().Format(time.RFC3339Nano), Patch: &soundChoice{Group: "USER", Number: 7}}
}

func (w *world) result(t *testing.T, id, result, reason string) {
	t.Helper()
	s := w.rack(t)
	got := s.Results.Select
	want := selectResult{ID: id, Result: result, Reason: reason}
	if got == nil || *got != want || s.Commands.Select.ID != id {
		t.Errorf("for %s got %+v and command %+v, want %+v", id, got, s.Commands.Select, want)
	}
}

func TestSelectConfirmsAndNeverReplays(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		j := rackWorld(t, 1)
		stop := j.start(t)
		w := j.w
		w.selectSound(t, patchCommand("first"))
		if w.rack(t).Results.Select != nil {
			t.Fatal("the write was taken for a confirmation")
		}
		settle()
		w.result(t, "first", "Confirmed", "SelectionConfirmed")
		if w.rack(t).Selection.Number != 7 {
			t.Error("patch 7 was not read back")
		}
		w.selectSound(t, patchCommand("same"))
		settle()
		w.result(t, "same", "Unchanged", "AlreadySet")
		stop()
		w.selectSound(t, patchCommand("missed"))
		j.blocks["system"][13], j.blocks["system"][14] = 1, 3
		w.startNode(t, stage, w.router)
		if w.rack(t).Selection.Number != 20 || w.rack(t).Results.Select.ID != "same" {
			t.Error("a command from before startup was replayed")
		}
	})
}

func TestBlindSelectionNeedsNoReadOrCable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		j := rackWorld(t, 1)
		j.w.declareRack(nil)
		j.start(t)
		j.w.reachable(t, conditions.Unknown, reasonNoReturnPort)
		if len(j.sent) != 0 {
			t.Fatalf("sent %x before the command", j.sent)
		}
		j.w.selectSound(t, patchCommand("blind"))
		settle()
		j.w.result(t, "blind", "Sent", "CommandSent")
		if len(j.sent) != 2 || j.sent[0][4] != 0x12 || j.sent[1][8] != 2 || j.w.rack(t).Selection != nil {
			t.Errorf("blind selection sent %x", j.sent)
		}
	})
}

func TestASelectionThatCannotBeSent(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		age          time.Duration
		silent       bool
	}{
		{"five seconds", "Expired", 5 * time.Second, false}, {"future", "Expired", -time.Second, false}, {"silent", "Unreachable", 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				j := rackWorld(t, 1)
				j.silent.Store(tc.silent)
				j.start(t)
				n := len(j.sent)
				cmd := patchCommand("late")
				cmd.At = time.Now().Add(-tc.age).Format(time.RFC3339Nano)
				j.w.selectSound(t, cmd)
				settle()
				j.w.result(t, "late", "Rejected", tc.reason)
				if n != len(j.sent) {
					t.Error("a rejected command reached the cable")
				}
			})
		})
	}
}

func TestTheInstrumentMustConfirm(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		j := rackWorld(t, 1)
		j.start(t)
		j.ignoreWrites = true
		j.w.selectSound(t, patchCommand("ignored"))
		settle()
		j.w.result(t, "ignored", "Failed", "NotConfirmed")
	})
}

func TestSelectingAPerformanceAndAPart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		j := rackWorld(t, 1)
		j.start(t)
		w := j.w
		w.selectSound(t, &selectCommand{ID: "set", At: time.Now().Format(time.RFC3339Nano), Performance: &soundChoice{Group: "PR-A", Number: 3}})
		time.Sleep(4800 * time.Millisecond)
		synctest.Wait()
		w.result(t, "set", "Confirmed", "SelectionConfirmed")
		if s := w.rack(t); s.Mode != "Performance" || s.Selection.Number != 3 || s.Selection.Group != "PR-A" {
			t.Fatalf("after selecting a Performance: %+v", s)
		}
		cmd := patchCommand("part")
		cmd.Part = 1
		w.selectSound(t, cmd)
		settle()
		w.result(t, "part", "Confirmed", "SelectionConfirmed")
		if got := w.rack(t).Parts[0].Patch.Number; got != 7 {
			t.Errorf("part 1 has patch %d", got)
		}
	})
}

func TestAChoiceWithoutConfirmationIsNeverRepeated(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		j := rackWorld(t, 1)
		j.start(t)
		j.silent.Store(true)
		j.w.selectSound(t, patchCommand("silent"))
		settle()
		j.w.result(t, "silent", "Failed", "NotConfirmed")
		j.silent.Store(false)
		time.Sleep(61 * time.Second)
		synctest.Wait()
		j.w.reachable(t, conditions.True, reasonAnswered)
		count := 0
		for _, msg := range j.sent {
			if msg[1] == 0x41 && msg[4] == 0x12 {
				count++
			}
		}
		if count != 1 {
			t.Errorf("sent %d choices, want one", count)
		}
	})
}

func TestInvalidGroupIsRejected(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		j := rackWorld(t, 1)
		j.start(t)
		cmd := patchCommand("invalid")
		cmd.Patch.Group = "PR-Z"
		j.w.selectSound(t, cmd)
		settle()
		j.w.result(t, "invalid", "Rejected", "InvalidSelection")
	})
}

func TestSelectBackBeforeConfirmation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		j := rackWorld(t, 1)
		j.start(t)
		j.w.selectSound(t, patchCommand("first"))
		back := patchCommand("back")
		back.Patch.Number = 22
		j.w.selectSound(t, back)
		settle()
		j.w.result(t, "back", "Confirmed", "SelectionConfirmed")
		if got := j.w.rack(t).Selection.Number; got != 22 {
			t.Errorf("returned to patch %d, want 22", got)
		}
	})
}

func TestDoNotAnswerAChangedCommandWithTheSameID(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		j := rackWorld(t, 1)
		j.start(t)
		cmd := patchCommand("choice")
		j.w.selectSound(t, cmd)
		cmd.Patch.Number = 4
		j.w.selectSound(t, cmd)
		settle()
		got := j.w.rack(t)
		if got.Results.Select != nil || got.Selection.Number != 7 {
			t.Errorf("a changed command got %+v for selection %+v", got.Results.Select, got.Selection)
		}
	})
}

func TestSelectAPartThatDoesNotReceive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		j := rackWorld(t, 0)
		j.start(t)
		before := len(j.w.api.recorded.About(synthesizerKind, rack))
		cmd := patchCommand("quiet")
		cmd.Part = 3
		j.w.selectSound(t, cmd)
		settle()
		j.w.result(t, "quiet", "Confirmed", "SelectionConfirmed")
		events := j.w.api.recorded.About(synthesizerKind, rack)
		if len(events) != before+1 || events[before].Reason != reasonSelected {
			t.Errorf("missing selection Event for part 3: %+v", events)
		}
	})
}
