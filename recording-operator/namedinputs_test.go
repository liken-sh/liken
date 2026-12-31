package main

import (
	"strconv"
	"strings"
	"testing"

	"github.com/liken-sh/liken/studio-operator/studio"
)

func TestInputsOfTwoInterfaces(t *testing.T) {
	t.Parallel()
	room := practiceRoom(func(s *studio.Studio) {
		s.Spec.Sources = append(s.Spec.Sources, studio.SourceEntry{Name: "pocket", Channels: []studio.Channel{{Number: 1, Name: "guitar"}}})
	})
	if _, _, err := inputsNamed(&room, []string{"vocal", "guitar"}); err == nil || !strings.Contains(err.Error(), "vocal is on rack and guitar is on pocket") {
		t.Errorf("the error is %v, want one that names both interfaces", err)
	}
	if found, _, err := inputsNamed(&room, []string{"guitar"}); err != nil || len(found) != 1 {
		t.Errorf("the inputs of the second interface are %v and the error %v, want guitar", found, err)
	}
}

func TestANameOfTheStudioIsAnInput(t *testing.T) {
	t.Parallel()
	room := practiceRoom(withPhone, withSynth, func(s *studio.Studio) {
		s.Spec.Instruments = append(s.Spec.Instruments, studio.Instrument{Name: "keyboard"},
			studio.Instrument{Name: "piano", Returns: []string{"cowbell", "vocal"}}, studio.Instrument{Name: "vocal", Returns: []string{"kick"}})
	})
	for name, c := range map[string]struct{ names, want, unknown string }{
		"a channel":                          {"vocal", "vocal=11", ""},
		"a group":                            {"overheads", "overheads=3,4", ""},
		"a group in a group":                 {"drums", "drums=1,2,3,4", ""},
		"an instrument":                      {"synth", "synth=3,4", ""},
		"an instrument without a return":     {"keyboard", "keyboard=", ""},
		"a return that the Studio lacks":     {"piano", "piano=11", ""},
		"a backing track":                    {"phone", "phone=17,18", ""},
		"one channel of a backing track":     {"phone-left", "phone-left=17", ""},
		"the order of the list":              {"synth phone vocal", "synth=3,4 phone=17,18 vocal=11", ""},
		"one channel under two names":        {"kick drums", "kick=1 drums=1,2,3,4", ""},
		"a name that the Studio lacks":       {"guitar", "", "guitar"},
		"one of several isn't there":         {"guitar vocal banjo", "vocal=11", "guitar banjo"},
		"the name of a port of a keyboard":   {"keys", "", "keys"},
		"the interface itself is no input":   {"rack", "", "rack"},
		"the playback of the splitter isn't": {"computer", "", "computer"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			found, unknown, err := inputsNamed(&room, strings.Fields(c.names))
			var got []string
			for _, each := range found {
				got = append(got, each.name+"="+channelNumbers(each.channels))
			}
			if err != nil || strings.Join(got, " ") != c.want || strings.Join(unknown, " ") != c.unknown {
				t.Errorf("the inputs are %q without %q and the error %v, want %q without %q", got, unknown, err, c.want, c.unknown)
			}
		})
	}
}

func channelNumbers(channels []studio.WiredChannel) string {
	var numbers []string
	for _, each := range channels {
		numbers = append(numbers, strconv.Itoa(each.Number))
	}
	return strings.Join(numbers, ",")
}
