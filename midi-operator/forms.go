package main

// The forms of a program. A pattern is the groove, and a form says what the
// program does with it in larger circles, such as a fill every 8 bars. The
// image lists its forms beside its patterns, and the program plays them. The
// operator only says which one.

import (
	"fmt"
	"slices"
)

// plainForm is the form with nothing in it. It plays when no other one fits.
const plainForm = "plain"

// formController is the number of the Control Change that selects a form. MIDI
// leaves it undefined.
const formController = 3

// form is an entry of the image's /sequencer.yaml. One without a meter goes
// with patterns in every meter.
type form struct {
	Name   string `json:"name"`
	Number int    `json:"number"`
	meter
	// DefaultFor has the styles of the patterns that have this form by default.
	DefaultFor []string `json:"defaultFor,omitempty"`
}

func formNamed(forms []form, name string) (form, bool) {
	at := slices.IndexFunc(forms, func(each form) bool { return each.Name == name })
	if at < 0 {
		return form{}, false
	}
	return forms[at], true
}

// formChange returns the message that selects the form of the spec. The value 0
// is the default, which the program knows itself. A program without forms gets
// no message.
func (s *sequencerObject) formChange() []byte {
	if len(s.Status.Forms) == 0 {
		return nil
	}
	selected, _ := formNamed(s.Status.Forms, s.Spec.Form)
	return []byte{0xb0 | byte(s.Spec.Plays.Channel-1), formController, byte(selected.Number)}
}

// playing returns the pattern that plays with this list. When spec.pattern is
// empty or isn't in it, that's the one with the lowest program, or the file in
// status.pattern. programChange tells the program so.
func (s *sequencerObject) playing(list sequencerStatus) pattern {
	var lowest pattern
	for _, each := range list.Patterns {
		if each.Name == s.Spec.Pattern || s.Spec.Files != nil && each.Name == list.Pattern {
			return each
		}
		if lowest.Program == 0 || each.Program < lowest.Program {
			lowest = each
		}
	}
	return lowest
}

// formIn returns the name of the form that plays in a clock's meter, or "" for
// a program without forms. When the default is in another meter, instead says
// so.
func (s *sequencerObject) formIn(list sequencerStatus, in meter) (name, instead string) {
	if len(list.Forms) == 0 {
		return "", ""
	}
	chosen, asked := formNamed(list.Forms, s.Spec.Form)
	if !asked {
		chosen = s.defaultForm(list)
	}
	if chosen.fits(in) {
		return chosen.Name, ""
	}
	if !asked {
		instead = fmt.Sprintf("It plays the form %s, because %s is in %d/%d and the clock in %d/%d", plainForm, chosen.Name, chosen.Beats, chosen.Unit, in.Beats, in.Unit)
	}
	return plainForm, instead
}

// defaultForm is the one that the pattern names, or else the one of its style.
func (s *sequencerObject) defaultForm(list sequencerStatus) form {
	plays := s.playing(list)
	if named, has := formNamed(list.Forms, plays.Form); has {
		return named
	}
	for _, each := range list.Forms {
		if plays.Style != "" && slices.Contains(each.DefaultFor, plays.Style) {
			return each
		}
	}
	return form{Name: plainForm}
}

// formTrouble returns why the program doesn't play spec.form. Without one, it
// plays the default.
func formTrouble(item *sequencerObject, next *sequencerStatus, in meter) *problem {
	if item.Spec.Form == "" {
		return nil
	}
	owner, place := "The image", "the image "+item.Spec.Image+" has no list of forms in /sequencer.yaml"
	if item.Spec.Files != nil {
		owner, place = "The program", "the program has no forms in the list of its files"
	}
	if len(next.Forms) == 0 {
		return &problem{reasonFormNotFound, fmt.Sprintf("spec.form is %q, and %s", item.Spec.Form, place)}
	}
	var fitting []string
	for _, each := range next.Forms {
		if each.fits(in) {
			fitting = append(fitting, each.Name)
		}
	}
	others := "No form fits"
	if len(fitting) > 0 {
		others = "These fit: " + list(fitting)
	}
	selected, has := formNamed(next.Forms, item.Spec.Form)
	switch {
	case !has:
		return &problem{reasonFormNotFound, fmt.Sprintf("%s has no form %q, so it plays %s. %s", owner, item.Spec.Form, next.Form, others)}
	case !selected.fits(in):
		return &problem{reasonMeterNotPlayed, fmt.Sprintf("The form %q is in %d/%d and the clock in %d/%d, so the program plays %s. %s",
			selected.Name, selected.Beats, selected.Unit, in.Beats, in.Unit, next.Form, others)}
	}
	return nil
}
