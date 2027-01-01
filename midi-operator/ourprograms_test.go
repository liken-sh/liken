package main

// The lists and the default forms of our drums and our bass, as the programs
// themselves have them. Each program has the rule for the default form in its
// src/forms.rs, and the operator has it in forms.go. Files in testdata/ keep
// them together, two for each program, which the programs write:
//
//	cargo run -p bass --example for-the-operator
//
// bass/tests/operator.rs fails when a pattern or a form changed after that.

import (
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// ourPrograms has the name of each program and the channel that it plays on
// here.
var ourPrograms = []struct {
	name    string
	channel int
}{{"drums", 10}, {"bass", 2}}

// ourList returns what the matcher gets from the image of a program of ours,
// after the way through the termination message of its init container.
func ourList(t *testing.T, program string) playlist {
	t.Helper()
	to := t.TempDir() + "/termination-log"
	must(t, readPatterns("testdata/"+program+".yaml", to, func(line string) { t.Errorf("the reader reports %q", line) }))
	message, err := os.ReadFile(to)
	must(t, err)
	if len(message) > longestTermination {
		t.Errorf("the message has %d bytes, and the kubelet keeps %d", len(message), longestTermination)
	}
	t.Logf("the message has %d of %d bytes", len(message), longestTermination)
	found, err := unpackPlaylist(string(message))
	must(t, err)
	return found
}

func TestTheWholeListOfEachProgramArrives(t *testing.T) {
	for _, program := range ourPrograms {
		t.Run(program.name, func(t *testing.T) {
			body, err := os.ReadFile("testdata/" + program.name + ".yaml")
			must(t, err)
			patterns, forms, _ := strings.Cut(string(body), "forms:\n")
			got := ourList(t, program.name)
			for _, c := range []struct {
				what      string
				got, want int
			}{
				{"patterns", len(got.patterns), strings.Count(patterns, "{ name: ")},
				{"forms", len(got.forms), strings.Count(forms, "{ name: ")},
			} {
				if c.got != c.want || c.want == 0 {
					t.Errorf("%d %s arrived, want %d", c.got, c.what, c.want)
				}
			}
			read, _, err := parsePlaylist(body)
			must(t, err)
			if !reflect.DeepEqual(got, read) {
				t.Errorf("the list changed on its way:\n%+v\nwant\n%+v", got, read)
			}
		})
	}
}

// Each line of drums-forms.txt and bass-forms.txt is a pattern, the value of
// the Control Change, and the form that the program then names in its log.
func TestEachProgramAndTheOperatorAgreeOnTheForm(t *testing.T) {
	for _, program := range ourPrograms {
		t.Run(program.name, func(t *testing.T) {
			found := ourList(t, program.name)
			body, err := os.ReadFile("testdata/" + program.name + "-forms.txt")
			must(t, err)
			lines := strings.Split(strings.TrimSpace(string(body)), "\n")
			if want := len(found.patterns) * (len(found.forms) + 1); len(lines) != want {
				t.Errorf("the file has %d lines, want %d", len(lines), want)
			}
			for _, line := range lines {
				var name, want string
				var number int
				_, err := fmt.Sscan(line, &name, &number, &want)
				must(t, err)
				plays := found.patterns[slices.IndexFunc(found.patterns, func(each pattern) bool { return each.Name == name })]
				sequencer := &sequencerObject{}
				sequencer.Spec.Pattern, sequencer.Spec.Plays.Channel = name, program.channel
				sequencer.Status.Patterns, sequencer.Status.Forms = found.patterns, found.forms
				if at := slices.IndexFunc(found.forms, func(each form) bool { return each.Number == number }); at >= 0 {
					sequencer.Spec.Form = found.forms[at].Name
				}
				if got, _ := sequencer.formIn(sequencer.Status, plays.meter); got != want {
					t.Errorf("%s: status.form is %q, and the program plays %q", line, got, want)
				}
				if sent := sequencer.formChange(); !slices.Equal(sent, []byte{0xaf + byte(program.channel), 3, byte(number)}) {
					t.Errorf("%s: the operator sends % X", line, sent)
				}
			}
		})
	}
}
