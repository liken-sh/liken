package main

// The list and the default forms of our drums, as the program itself has them.
// The rule for the default form is in two places, drums/src/forms.rs and
// forms.go, and two files in testdata/ keep them together. The drums write them:
//
//	cargo run -p drums --example for-the-operator
//
// drums/tests/operator.rs fails when a pattern or a form changed after that.

import (
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// ourDrums returns what the matcher gets from the image of our drums, after the
// way through the termination message of its init container.
func ourDrums(t *testing.T) playlist {
	t.Helper()
	to := t.TempDir() + "/termination-log"
	must(t, readPatterns("testdata/drums.yaml", to, func(line string) { t.Errorf("the reader reports %q", line) }))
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

func TestTheWholeListOfOurDrumsArrives(t *testing.T) {
	body, err := os.ReadFile("testdata/drums.yaml")
	must(t, err)
	patterns, forms, _ := strings.Cut(string(body), "forms:\n")
	got := ourDrums(t)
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
}

// Each line of drums-forms.txt is a pattern, the value of the Control Change,
// and the form that the drums then name in their log.
func TestTheDrumsAndTheOperatorAgreeOnTheForm(t *testing.T) {
	found := ourDrums(t)
	body, err := os.ReadFile("testdata/drums-forms.txt")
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
		drums := &sequencerObject{}
		drums.Spec.Pattern, drums.Spec.Plays.Channel = name, 10
		drums.Status.Patterns, drums.Status.Forms = found.patterns, found.forms
		if at := slices.IndexFunc(found.forms, func(each form) bool { return each.Number == number }); at >= 0 {
			drums.Spec.Form = found.forms[at].Name
		}
		if got, _ := drums.formIn(drums.Status, plays.meter); got != want {
			t.Errorf("%s: status.form is %q, and the drums play %q", line, got, want)
		}
		if sent := drums.formChange(); !slices.Equal(sent, []byte{0xb9, 3, byte(number)}) {
			t.Errorf("%s: the operator sends % X", line, sent)
		}
	}
}
