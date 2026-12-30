package main

// Whether the keys that a page shows do what it says. Every example of a page is
// also a test here.

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// morePages are pages that the screen has no example of.
func morePages() map[string]func(t *testing.T) *evening {
	playing := func(t *testing.T) *evening {
		e := opened(t, withChorus("guitar", "guitar 2")).saving()
		e.key("enter")
		e.until(3)
		return e
	}
	return map[string]func(t *testing.T) *evening{
		"a take that waits": func(t *testing.T) *evening {
			e := opened(t, withChorus("guitar"))
			e.key("space")
			return e
		},
		"a new take that waits": func(t *testing.T) *evening {
			e := opened(t, withChorus("guitar"))
			e.key("backspace")
			return e
		},
		"a session that waits for its sounds": func(t *testing.T) *evening {
			e := oldSessionChosen(t)
			e.key("space")
			return e
		},
		"a session whose sounds nobody knows": func(t *testing.T) *evening {
			e := oldSessionChosen(t)
			e.key("enter")
			return e
		},
		"somebody listens": playing,
		"somebody listens, with the click lit": func(t *testing.T) *evening {
			e := playing(t)
			e.key("up", "up", "up")
			return e
		},
		"a lit click, muted": func(t *testing.T) *evening {
			e := opened(t, withChorus("guitar"))
			e.key("up", "up", "c")
			return e
		},
		"a take with the click lit": func(t *testing.T) *evening {
			e := aTakeOfGuitar2(t)
			e.key("up", "up", "up")
			return e
		},
		"a take with another layer lit": func(t *testing.T) *evening {
			e := aTakeOfGuitar2(t)
			e.key("up")
			return e
		},
		"a take without its player": func(t *testing.T) *evening {
			e := aTakeOfGuitar2(t)
			e.silent, e.f.player, e.f.noPlayer = true, nil, "The player isn't responding"
			e.wait(5 * time.Second)
			return e
		},
		"a song without a tempo": func(t *testing.T) *evening {
			song := withChorus("guitar")
			song.Spec.Click, song.Spec.Grid = nil, nil
			return opened(t, song)
		},
		"a song without a section": func(t *testing.T) *evening { return opened(t, oldSong("", 47.4, "guitar")) },
		"a take thrown away": func(t *testing.T) *evening {
			e := opened(t, withChorus("guitar"))
			e.key("x")
			return e
		},
		"no session can start": func(t *testing.T) *evening {
			e := opened(t, withChorus("guitar"))
			e.f.room.blocked = true
			return e
		},
		"the songs while no session can start": func(t *testing.T) *evening {
			e := oldSessionChosen(t)
			e.f.room.blocked = true
			return e
		},
		"the live view without a mixer": func(t *testing.T) *evening {
			e := newEvening(t)
			e.f.inputs = nil
			return e
		},
		"the live view with some mutes": func(t *testing.T) *evening {
			e := newEvening(t)
			e.f.inputs[0].tracks[0].muted, e.f.inputs[2].tracks[0].muted = nil, nil
			return e
		},
	}
}

// oldSessionChosen is the list of the songs with an old session lit.
func oldSessionChosen(t *testing.T) *evening {
	e := newEvening(t)
	e.f.sessions = []recording.Recording{session("guitar", "bass", "overhead-left", "overhead-right")}
	e.key("enter", "up", "down")
	return e
}

func allPages() map[string]func(t *testing.T) *evening {
	pages := morePages()
	for name, page := range examplePages() {
		pages[name] = page
	}
	return pages
}

// keysOf returns the names of the keys that a hint shows. Only one key of a pair
// has to do something, because the other one can be at its end.
func keysOf(shown string) []string {
	if strings.Contains(shown, "–") || len(shown) == 1 && shown[0] >= '0' && shown[0] <= '9' {
		last := shown[strings.LastIndex(shown, " ")+1:]
		if strings.Contains(shown, "shift 1") {
			last = "shift+" + last
		}
		return []string{last}
	}
	pairs := map[string][]string{
		"↑ ↓": {"up", "down"}, "← →": {"left", "right"}, "shift ← →": {"shift+left", "shift+right"}, "− =": {"-", "="}, "shift f": {"shift+f"},
		"[ ]": {"[", "]"}, "shift [ ]": {"shift+[", "shift+]"}, "shift − =": {"shift+-", "shift+="},
	}
	if pair := pairs[shown]; pair != nil {
		return pair
	}
	return []string{strings.ToLower(shown)}
}

// seen is everything that a key can change: the page, and what goes out.
func (e *evening) seen() string {
	page, message := e.p.draw(e.f)
	return fmt.Sprintf("%s %s %d", indented(e.t, page), message, len(e.did))
}

func TestEveryKeyThatAPageShowsDoesSomething(t *testing.T) {
	t.Parallel()
	for name, page := range allPages() {
		t.Run(name, func(t *testing.T) {
			e := page(t)
			drawn, _ := e.p.draw(e.f)
			var shown []string
			for _, hint := range drawn.Foot {
				shown = append(shown, hint.Keys)
			}
			for _, row := range drawn.Rows {
				shown = append(shown, strings.Fields(strings.ReplaceAll(row.Cap, "⇧", "shift+"))...)
				shown = append(shown, row.Caps...)
			}
			if !e.p.help {
				e.key("/")
			}
			helped, _ := e.p.draw(e.f)
			for _, hint := range helped.Help {
				shown = append(shown, hint.Keys)
			}
			for _, keys := range slices.Compact(slices.Sorted(slices.Values(shown))) {
				if works := slices.ContainsFunc(keysOf(keys), func(key string) bool {
					e := page(t)
					// The space bar is deaf for a moment after the one before.
					e.p.deafUntil, e.p.complaint = time.Time{}, ""
					before := e.seen()
					e.key(key)
					return e.seen() != before
				}); !works {
					t.Errorf("%s does nothing. The foot is %v, and the help %v", keys, drawn.Foot, helped.Help)
				}
			}
		})
	}
}

// pagesWithHelp leaves out an open field and an open bar of the loop, in which every key types.
func pagesWithHelp() map[string]func(t *testing.T) *evening {
	pages := allPages()
	maps.DeleteFunc(pages, func(name string, _ func(t *testing.T) *evening) bool {
		return strings.Contains(name, "-name") || name == "main-clock-loop-typing" || name == "main-clock-loop-wrong"
	})
	return pages
}

// The help has each key that works, and no other one.
func TestTheHelpHasTheKeysThatWork(t *testing.T) {
	t.Parallel()
	for name, page := range pagesWithHelp() {
		t.Run(name, func(t *testing.T) {
			e := page(t)
			e.p.help = true
			drawn, _ := e.p.draw(e.f)
			helped := []string{"/", "esc"}
			for _, hint := range drawn.Help {
				for _, key := range keysOf(hint.Keys) {
					helped = append(helped, keyNames[keyNamed(key).code])
				}
			}
			var works []string
			for _, code := range e.p.keys(e.f) {
				works = append(works, keyNames[code])
			}
			if e.p.actions(e.f)["space"] != nil {
				works = append(works, "space")
			}
			slices.Sort(helped)
			slices.Sort(works)
			helped, works = slices.Compact(helped), slices.Compact(works)
			if !slices.Equal(helped, works) {
				t.Errorf("the help has\n%q\nand these work\n%q", helped, works)
			}
		})
	}
}

// What the page says about the space bar, and what the space bar then does.
func TestTheSpaceBarDoesWhatTheHeaderSays(t *testing.T) {
	t.Parallel()
	for name, page := range allPages() {
		t.Run(name, func(t *testing.T) {
			e := page(t)
			e.p.deafUntil = time.Time{}
			says := "nothing"
			if drawn, _ := e.p.draw(e.f); drawn.Header != nil && drawn.Header.Action != "" {
				says = strings.Fields(drawn.Header.Action)[0]
			}
			ran := e.runs()
			e.key("space")
			did := map[[2]bool]string{{false, false}: "nothing", {false, true}: "record", {true, false}: "stop", {true, true}: "nothing"}[[2]bool{ran, e.runs()}]
			if says == "cancel" {
				says = "stop"
			}
			if did != says && e.p.id() != pageMain {
				t.Errorf("the header says %q, and the space bar did %q", says, did)
			}
		})
	}
}

// runs reports whether something runs or waits.
func (e *evening) runs() bool { return e.p.busy() }

func TestTheSpaceBarOnAnOldSession(t *testing.T) {
	t.Parallel()
	sounds := map[string]map[string]soundSpan{"session-uid": {"guitar": spanOf(96000, 960000)}}
	cases := []struct {
		name string
		do   func(e *evening)
		// state is of the header after 3 more seconds, and message what the foot says.
		state, message string
		takes          int
	}{
		{"the sounds come", func(e *evening) { e.f.sounds = sounds }, "Lead-in", "", 1},
		{"nobody knows them yet", func(*evening) {}, "Starting", "", 0},
		{"somebody cancels", func(e *evening) {
			e.key("space")
			e.f.sounds = sounds
		}, "Ready", "", 0},
		{"nobody can read them", func(e *evening) {
			e.f.noSounds = "The archive doesn't have it"
			e.wait(time.Second)
			e.f.noSounds, e.f.sounds = "", sounds
		}, "Ready", "The archive doesn't have it", 0},
		{"it takes too long", func(e *evening) {
			e.wait(20 * time.Second)
			e.f.sounds = sounds
		}, "Ready", "Take canceled: couldn't tell which inputs have sound", 0},
		{"the player dies", func(e *evening) {
			e.silent, e.f.player, e.f.noPlayer = true, nil, "The player isn't responding"
			e.wait(time.Second)
			e.silent, e.f.noPlayer, e.f.sounds = false, "", sounds
			e.anchor()
		}, "Ready", "", 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := oldSessionChosen(t)
			e.key("space")
			e.wait(time.Second)
			page, _ := e.p.draw(e.f)
			if page.Header.State != "Starting" || page.Header.Action != "cancel" {
				t.Errorf("the header is %+v, want one that starts", page.Header)
			}
			c.do(e)
			e.wait(3 * time.Second)
			page, message := e.p.draw(e.f)
			if page.Header.State != c.state || message != c.message {
				t.Errorf("the header is %+v with the message %q, want %s with %q", page.Header, message, c.state, c.message)
			}
			takes := slices.DeleteFunc(effectsOf[playerCommand](e), func(p playerCommand) bool { return p.Do != playTake })
			if len(takes) != c.takes {
				t.Errorf("the player got %d takes, want %d", len(takes), c.takes)
			}
		})
	}
}

func TestALayerWithoutItsFilesSaysSo(t *testing.T) {
	t.Parallel()
	e := opened(t, withChorus("guitar", "bass"))
	e.f.player.Song, e.f.player.Missing = "harbor-uid", []playerMissing{{Layer: "l2", Message: "The archive has no file desk/2026-12-21-1900/bass.wav"}}
	page, _ := e.p.draw(e.f)
	if slices.Contains(page.Rows[1].Print, "files missing") || !slices.Contains(page.Rows[2].Print, "files missing") {
		t.Errorf("the rows are %+v, want the second layer without its files", page.Rows)
	}
}

func TestTheOtherInputHasItsCap(t *testing.T) {
	t.Parallel()
	e := opened(t, withChorus("guitar"))
	page, _ := e.p.draw(e.f)
	if got := page.Rows[1].Caps; !slices.Contains(got, "I") {
		t.Errorf("the lit layer has the caps %v, want one for i", got)
	}
}

// The mute of the phone is the choice of the key S, so no digit changes it.
func TestTheRowOfASongThatTheSplitterPlays(t *testing.T) {
	t.Parallel()
	e := newEvening(t)
	e.f.inputs[1].split = true
	e.f.inputs[1].tracks[0].muted = new(true)
	page, _ := e.p.draw(e.f)
	var caps []string
	for _, row := range page.Rows {
		caps = append(caps, row.Name+":"+row.Cap)
	}
	if got, want := strings.Join(caps, " "), "guitar:1 bass: overhead:2 vocal:3"; got != want || page.Rows[1].Muted {
		t.Errorf("the rows are %s, want %s, and no mute for the bass", got, want)
	}
	e.key("3")
	if got := effectsOf[muteInputs](e); len(got) != 1 || got[0].Inputs[0] != "11" {
		t.Errorf("the key 3 muted %+v, want the vocal", got)
	}
	e.key("down", "m")
	if got := effectsOf[muteInputs](e); len(got) != 2 || len(got[1].Inputs) != 2 {
		t.Errorf("the lit row is %+v, want the overheads", got)
	}
}
