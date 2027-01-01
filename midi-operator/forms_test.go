package main

// Which form plays, and what the program gets to hear of it. The forms are in
// the image, so here they have only names and numbers.

import (
	"strings"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/kubernetes/conditions"
)

var (
	fourFour = meter{4, 4}
	// grooves are the patterns and the forms of an image. rock comes first, and
	// its program isn't the lowest.
	grooves = playlist{
		patterns: []pattern{
			{Name: "rock", Style: "rock", Program: 5, meter: fourFour},
			{Name: "ballad", Style: "ballad", Program: 2, meter: fourFour},
			{Name: "break", Style: "rock", Program: 6, meter: fourFour, Form: "half"},
			{Name: "waltz", Style: "waltz", Program: 7, meter: meter{3, 4}},
		},
		forms: []form{
			{Name: "plain", Number: 1},
			{Name: "signpost", Number: 2, meter: fourFour, DefaultFor: []string{"rock", "waltz"}},
			{Name: "half", Number: 3, meter: fourFour},
			{Name: "threes", Number: 4, meter: meter{3, 4}},
		},
	}
)

// withForms returns the world of cast whose drums play from this list.
func withForms(t *testing.T, list playlist, clock meter, change func(*sequencerSpec)) *world {
	t.Helper()
	w := cast(t, func(w *world, s *sequencerObject) {
		w.edit(clocksPath, "band", func(object map[string]any) { object["status"] = clone(midiClockStatus{Node: stage, meter: clock}) })
		change(&s.Spec)
	})
	w.mustPrepare(t, w.schedule(t, "drums"))
	message, _ := list.pack(longestTermination)
	w.setPodStatus("drums", runs(0, up, message))
	return w
}

func TestTheFormThatPlays(t *testing.T) {
	without := playlist{patterns: grooves.patterns}
	cases := []struct {
		name          string
		list          playlist
		clock         meter
		pattern, form string
		want          string
		reason, words string
	}{
		{"the one of the spec", grooves, fourFour, "rock", "half", "half", reasonCablesConnected, ""},
		{"the one of the pattern", grooves, fourFour, "break", "", "half", reasonCablesConnected, ""},
		{"the one of the style", grooves, fourFour, "rock", "", "signpost", reasonCablesConnected, ""},
		{"a style without one", grooves, fourFour, "ballad", "", "plain", reasonCablesConnected, ""},
		{"no pattern, so the lowest program", grooves, fourFour, "", "", "plain", reasonCablesConnected, ""},
		{"a form without a pattern", grooves, fourFour, "", "half", "half", reasonCablesConnected, ""},
		{"a default in another meter", grooves, meter{3, 4}, "waltz", "", "plain", reasonCablesConnected, "plays the form plain, because signpost is in 4/4 and the clock in 3/4"},
		{"a clock that never ran", grooves, meter{}, "rock", "threes", "threes", reasonCablesConnected, ""},
		{"another meter", grooves, meter{3, 4}, "waltz", "half", "plain", reasonMeterNotPlayed, `form "half" is in 4/4 and the clock in 3/4, so the program plays plain. These fit: plain, threes`},
		{"another name", grooves, fourFour, "rock", "fills", "signpost", reasonFormNotFound, `no form "fills", so it plays signpost. These fit: plain, signpost, half`},
		{"another pattern and another form", grooves, fourFour, "polka", "fills", "plain", reasonPatternNotFound, `no pattern "polka"`},
		{"an image without forms", without, fourFour, "rock", "", "", reasonCablesConnected, ""},
		{"a form of an image without forms", without, fourFour, "rock", "half", "", reasonFormNotFound, "/sequencer.yaml"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := withForms(t, c.list, c.clock, func(s *sequencerSpec) { s.Pattern, s.Form = c.pattern, c.form })
				status := conditions.False
				if c.reason == reasonCablesConnected {
					status = conditions.True
				}
				w.expectReady(t, status, c.reason, c.words)
				got := w.sequencer(t).Status
				if got.Form != c.want || len(got.Forms) != len(c.list.forms) {
					t.Errorf("status.form is %q and status.forms has %d entries, want %q and %d", got.Form, len(got.Forms), c.want, len(c.list.forms))
				}
			})
		})
	}
}

// The list of an image that hosts files of a person comes from another
// container, and status.pattern names the file that plays.
func TestTheFormOfAFile(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := cast(t, func(_ *world, s *sequencerObject) { s.Spec.Files, s.Spec.Form = &songs, "fills" })
		w.mustPrepare(t, w.schedule(t, "drums"))
		w.setList("")
		w.expectReady(t, conditions.False, reasonStarting, "/list/sequencer.yaml")
		w.setList(packed(pattern{Name: "riff", Program: 1}))
		w.expectReady(t, conditions.False, reasonFormNotFound, "the program has no forms in the list of its files")
		message, _ := grooves.pack(longestTermination)
		w.setList(message)
		w.expectReady(t, conditions.False, reasonFormNotFound, `The program has no form "fills", so it plays signpost`)
		if got := w.sequencer(t).Status; got.Pattern != "rock" || got.Form != "signpost" {
			t.Errorf("status.pattern is %q and status.form %q, want rock and signpost", got.Pattern, got.Form)
		}
	})
}

// The program gets the form beside its pattern, on its own channel and in the
// cable where it hears its clock.
func TestTheMessagesThatSelect(t *testing.T) {
	cases := []struct {
		name          string
		list          playlist
		pattern, form string
		want          []string
	}{
		{"a pattern and a form", grooves, "rock", "half", []string{"send c904 44:0", "send b90303 44:0"}},
		{"the default form", grooves, "rock", "", []string{"send c904 44:0", "send b90300 44:0"}},
		{"no pattern, so the lowest program", grooves, "", "half", []string{"send c901 44:0", "send b90303 44:0"}},
		{"names that aren't there", grooves, "polka", "fills", []string{"send c901 44:0", "send b90300 44:0"}},
		{"no pattern of an image without forms", playlist{patterns: grooves.patterns}, "", "", nil},
		{"a pattern that isn't in an image without forms", playlist{patterns: grooves.patterns}, "polka", "", nil},
		{"an image without forms", playlist{patterns: grooves.patterns}, "rock", "half", []string{"send c904 44:0"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := withForms(t, c.list, fourFour, func(s *sequencerSpec) { s.Pattern, s.Form = c.pattern, c.form })
				w.expectSelections(t, c.want...)
				e := w.startEngine(t)
				w.router.take()
				e.play(1)
				w.expectSelections(t, c.want...)
			})
		})
	}
}

// The program plays its last pattern until a message names another one. So
// status.form would be wrong without the message.
func TestThePatternWithTheLowestProgramPlaysAfterAChoiceIsTakenBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := withForms(t, grooves, fourFour, func(s *sequencerSpec) { s.Pattern = "rock" })
		w.router.take()
		w.respec(t, func(s *sequencerSpec) { s.Pattern = "" })
		w.expectSelections(t, "send c901 44:0")
		if got := w.sequencer(t).Status.Form; got != "plain" {
			t.Errorf("status.form is %q, want plain, which is the default of ballad", got)
		}
	})
}

// The program plays on, so its form stays in the table. Only the clock says
// which form fits.
func TestTheFormWhileSomethingElseIsWrong(t *testing.T) {
	cases := []struct {
		name   string
		change func(*testing.T, *world)
		reason string
		want   string
	}{
		{"no instrument", func(t *testing.T, w *world) { w.router.unplug(t, 2) }, reasonNoMatch, "half"},
		{"the next pod starts", func(t *testing.T, w *world) { w.respec(t, func(s *sequencerSpec) { s.Image = "drums:2" }) }, reasonStarting, "half"},
		{"no clock", func(_ *testing.T, w *world) { w.api.remove(clocksPath, "band") }, reasonClockNotFound, "signpost"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := withForms(t, grooves, fourFour, func(s *sequencerSpec) { s.Pattern = "rock" })
				c.change(t, w)
				settle()
				w.respec(t, func(s *sequencerSpec) { s.Form = "half" })
				w.expectReady(t, conditions.False, c.reason)
				if got := w.sequencer(t).Status; got.Form != c.want || len(got.Forms) != len(grooves.forms) {
					t.Errorf("status.form is %q and status.forms has %d entries, want %q and all of them", got.Form, len(got.Forms), c.want)
				}
			})
		})
	}
}

// The node sees the list in the status, which can come after the pattern.
func TestAFormIsSelectedWhenItsListComes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, _ := drumming(t)
		w.expectSelections(t, shuffle)
		w.edit(sequencersIn, "drums", func(object map[string]any) {
			object["status"].(map[string]any)["forms"] = clone(map[string]any{"forms": grooves.forms})["forms"]
		})
		settle()
		w.expectSelections(t, "send b90300 44:0")
	})
}

func (w *world) expectSelections(t *testing.T, want ...string) {
	t.Helper()
	expectSame(t, "the messages to the program", w.selected(), want)
}

// The program can have the form. Only the operator can't read the list.
func TestAListThatNobodyCanReadComesBeforeTheForm(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := cast(t, func(_ *world, s *sequencerObject) { s.Spec.Form = "half" })
		w.mustPrepare(t, w.schedule(t, "drums"))
		w.setPodStatus("drums", runs(0, up, refusedList+"the file is over 64 KiB"))
		w.expectReady(t, conditions.False, reasonPatternsRefused, "the file is over 64 KiB")
	})
}

// selected returns the messages to a program since the last call.
func (w *world) selected() []string {
	var sent []string
	for _, each := range w.router.take() {
		if strings.HasPrefix(each, "send ") {
			sent = append(sent, each)
		}
	}
	return sent
}

// A change of the form sends the form alone, and a new container gets both.
func TestAFormIsSelectedWhenItChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := withForms(t, grooves, fourFour, func(s *sequencerSpec) { s.Pattern = "rock" })
		pod := w.pod(t, "drums").UID
		w.router.take()
		w.respec(t, func(s *sequencerSpec) { s.Form = "half" })
		w.expectSelections(t, "send b90303 44:0")
		if w.pod(t, "drums").UID != pod {
			t.Error("the change replaced the pod")
		}
		message, _ := grooves.pack(longestTermination)
		w.setPodStatus("drums", runs(1, up, message))
		w.expectSelections(t, "send c904 44:0", "send b90303 44:0")
	})
}
