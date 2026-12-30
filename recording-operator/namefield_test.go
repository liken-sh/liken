package main

import (
	"slices"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

func TestWhatAFieldSavesForALayer(t *testing.T) {
	t.Parallel()
	const long = "the low rhythm guitar with the old amplifier, second microphone"
	cases := []struct {
		name string
		do   func(e *evening)
		want string
	}{
		{"a name", func(e *evening) { e.types("Rhythm 2/3 (dry)"); e.key("enter") }, "Rhythm 2/3 (dry)"},
		{"the letters of the page", func(e *evening) { e.types("xmsf tbn?"); e.key("enter") }, "xmsf tbn?"},
		{"every character of the keyboard", func(e *evening) { e.types("`1-=[]\\;',./~!@#$%^&*()_+{}|:\"<>?"); e.key("enter") }, "`1-=[]\\;',./~!@#$%^&*()_+{}|:\"<>?"},
		{"spaces at both ends", func(e *evening) { e.types("  lead  "); e.key("enter") }, "lead"},
		{"shift and the space bar", func(e *evening) { e.types("a"); e.key("shift+space"); e.types("B"); e.key("enter") }, "a B"},
		{"an erased letter", func(e *evening) { e.types("leaf"); e.key("backspace"); e.types("d"); e.key("enter") }, "lead"},
		{"more erased than typed", func(e *evening) { e.types("a"); e.key("backspace", "backspace"); e.types("b"); e.key("enter") }, "b"},
		{"as long as a name can be", func(e *evening) { e.types(long + " and more"); e.key("enter") }, long},
		{"canceled", func(e *evening) { e.types("lead"); e.key("esc") }, "guitar 2"},
		{"empty", func(e *evening) { e.key("enter") }, "guitar 2"},
		{"empty after a name from a person", func(e *evening) {
			e.types("lead")
			e.key("enter", "n", "backspace", "backspace", "backspace", "backspace", "enter")
		}, "guitar 2"},
		{"a corrected name", func(e *evening) {
			e.types("leed")
			e.key("enter", "n", "backspace", "backspace")
			e.types("ad")
			e.key("enter")
		}, "lead"},
		{"another input after a name", func(e *evening) { e.types("lead"); e.key("enter", "i") }, "lead"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := opened(t, withChorus("guitar", "guitar 2"))
			e.key("n")
			c.do(e)
			if got := e.song().Spec.Layers[1].Name; got != c.want || e.p.field != nil {
				t.Errorf("the layer is %q, want %q, and no open field", got, c.want)
			}
		})
	}
}

func TestWhatAFieldSavesForASongInTheList(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, erased string
		typed        string
		want         string
	}{
		{"a corrected name", "Lights", "Lamps", "Harbor Lamps"},
		{"no name", "Harbor Lights", "", ""},
		{"no change", "", "", "Harbor Lights"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := songsOfTheWeek(t)
			e.key("n")
			for range c.erased {
				e.key("backspace")
			}
			e.types(c.typed)
			e.key("enter")
			if got := e.f.songs[0].Spec.Title; got != c.want || e.p.song != nil || e.p.open != pageSongs {
				t.Errorf("the title is %q, want %q on the list", got, c.want)
			}
		})
	}
}

// A name that is on its way is in the list, and one that nobody could write isn't.
func TestTheListHasANewNameAtOnce(t *testing.T) {
	t.Parallel()
	e := songsOfTheWeek(t)
	e.holding = true
	e.key("down", "n")
	e.types("Lantern")
	e.key("enter")
	row := func() picturedRow {
		page, _ := e.p.draw(e.f)
		return page.Rows[2]
	}
	if got := row(); got.Name != "Lantern" || strings.Join(got.Print, ", ") != "3:12, 20 December" {
		t.Errorf("the row is %+v, want the new name and the date", got)
	}
	e.refusing = true
	e.carry(e.p.answer(e.f, e.land(e.held[0])))
	e.wait(time.Second)
	if got := row(); got.Name != "20 December" || e.p.complaint == "" {
		t.Errorf("the row is %+v with the message %q, want the date again and why", got, e.p.complaint)
	}
}

func TestAFieldClosesByItself(t *testing.T) {
	t.Parallel()
	const unplugged = "Name not saved: the keyboard was disconnected"
	layer := func(t *testing.T) *evening {
		e := opened(t, withChorus("guitar", "guitar 2")).saving()
		e.key("n")
		return e
	}
	list := func(t *testing.T) *evening {
		e := songsOfTheWeek(t)
		e.key("n")
		return e
	}
	cases := []struct {
		name string
		page func(t *testing.T) *evening
		do   func(e *evening)
		want string
	}{
		{"nobody types", layer, func(e *evening) { e.wait(30 * time.Second) }, "Name not saved: nothing was typed for 30 seconds"},
		{"nobody types in the list", list, func(e *evening) { e.wait(30 * time.Second) }, "Name not saved: nothing was typed for 30 seconds"},
		// The room says that the keyboard is gone.
		{"no keyboard", layer, func(e *evening) { e.f.keyboardLost = true }, ""},
		{"another keyboard", layer, func(e *evening) { e.f.keyboard++ }, unplugged},
		{"somebody deletes the layer", layer, func(e *evening) {
			e.f.songs = []recording.Song{*copyOf(e.f.songs[0])}
			e.f.songs[0].Spec.Layers[1].Deleted = true
			e.f.songs[0].Metadata.Generation++
		}, "Name not saved: the page changed"},
		{"somebody deletes the song in the list", list, func(e *evening) { e.f.songs = e.f.songs[1:] }, "Name not saved: the page changed"},
		{"the Recorder has no layers any more", layer, func(e *evening) {
			e.f.recorder = new(*e.f.recorder)
			e.f.recorder.Spec.Layers = nil
		}, "Name not saved: the page changed"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := c.page(t)
			e.types("lead x")
			writes := len(e.writes)
			c.do(e)
			e.step()
			if e.p.field != nil || e.p.complaint != c.want {
				t.Fatalf("the field is %v, and the page says %q, want no field and %q", e.p.field != nil, e.p.complaint, c.want)
			}
			// Somebody still types.
			for range 3 {
				e.key("x", "space")
				e.wait(500 * time.Millisecond)
			}
			if len(e.writes) != writes || len(effectsOf[startRecording](e)) > 1 || len(effectsOf[pressRoom](e)) > 0 {
				t.Errorf("the keys after the field did something: %+v", e.did)
			}
			e.wait(time.Second)
			if keys := e.p.keys(e.f); slices.Contains(keys, keyTyping('q').code) || slices.Contains(keys, keyTyping('w').code) {
				t.Errorf("the kernel still sends letters that only type: %v", keys)
			}
		})
	}
}

// Each key starts the time again.
func TestAFieldWaitsForTheNextKey(t *testing.T) {
	t.Parallel()
	e := namingGuitar2(t)
	for range 4 {
		e.wait(29 * time.Second)
		e.types("a")
	}
	if left, ticks := e.p.due(e.f); e.p.field == nil || !ticks || left != 30*time.Second {
		t.Errorf("the next look at the field is in %v, want 30s", left)
	}
}

func TestWhereNoFieldOpens(t *testing.T) {
	t.Parallel()
	cases := map[string]func(t *testing.T) *evening{
		"a take": aTakeOfGuitar2,
		"a take that waits": func(t *testing.T) *evening {
			e := opened(t, withChorus("guitar"))
			e.key("space")
			return e
		},
		"somebody listens": func(t *testing.T) *evening {
			e := opened(t, withChorus("guitar"))
			e.key("enter")
			return e
		},
		"the click": func(t *testing.T) *evening {
			e := opened(t, withChorus("guitar"))
			e.key("up")
			return e
		},
		"a layer that is deleted": func(t *testing.T) *evening {
			e := opened(t, withChorus("guitar"))
			e.key("delete")
			return e
		},
		"a new song in the list": func(t *testing.T) *evening {
			e := newEvening(t)
			e.key("enter")
			return e
		},
		"the main page": newEvening,
	}
	for name, page := range cases {
		t.Run(name, func(t *testing.T) {
			e := page(t)
			e.key("n")
			if e.p.field != nil || slices.Contains(e.p.keys(e.f), keyCodes["n"]) {
				t.Error("n opens a field")
			}
		})
	}
}

// A held key counts more than once only for backspace in a field.
func TestAHeldBackspace(t *testing.T) {
	t.Parallel()
	hold := func(e *evening) {
		k := keyNamed("backspace")
		k.page = e.p.id()
		e.carry(e.p.press(e.f, k))
		for range 90 {
			e.f.now = e.f.now.Add(33 * time.Millisecond)
			k.repeat, k.page = true, e.p.id()
			e.carry(e.p.press(e.f, k))
		}
	}
	t.Run("in a field", func(t *testing.T) {
		e := namingGuitar2(t)
		e.types("the wrong name")
		hold(e)
		if e.p.field == nil || e.p.field.text != "" {
			t.Errorf("the field is %+v, want an empty one", e.p.field)
		}
	})
	t.Run("in a take", func(t *testing.T) {
		e := aTakeOfGuitar2(t)
		before := len(effectsOf[playerCommand](e))
		hold(e)
		plays := slices.DeleteFunc(effectsOf[playerCommand](e)[before:], func(c playerCommand) bool { return c.Do == playStop })
		if len(plays) != 1 {
			t.Errorf("%d takes began, want 1", len(plays))
		}
	})
}

// Every repeat counts, as in any other program: the kernel sends the first after a
// quarter of a second, and then 30 in a second.
func TestAHeldBackspaceErasesAsFastAsTheKernelRepeats(t *testing.T) {
	t.Parallel()
	e := namingGuitar2(t)
	e.types(strings.Repeat("x", 60))
	k := keyNamed("backspace")
	k.page = e.p.id()
	e.carry(e.p.press(e.f, k))
	e.f.now = e.f.now.Add(250 * time.Millisecond)
	k.repeat = true
	for range 38 {
		e.carry(e.p.press(e.f, k))
		e.f.now = e.f.now.Add(33 * time.Millisecond)
	}
	if left := len(e.p.field.text); left != 60-39 {
		t.Errorf("after a press and 38 repeats, %d of 60 characters are left, want 21", left)
	}
}

func TestAHeldLetterTypesOnce(t *testing.T) {
	t.Parallel()
	e := namingGuitar2(t)
	k := keyTyping('-')
	k.page = e.p.id()
	e.carry(e.p.press(e.f, k))
	e.f.now = e.f.now.Add(time.Second)
	k.repeat = true
	e.carry(e.p.press(e.f, k))
	if e.p.field.text != "-" {
		t.Errorf("the field has %q, want one character", e.p.field.text)
	}
}

// The mask that control asks the kernel for is the one of the page again after each
// end of a field, also without an API server, and no space bar in it records.
func TestTheKernelSendsThePageKeysAfterAField(t *testing.T) {
	t.Parallel()
	const secret = "Hunter two"
	cases := []struct {
		name string
		end  func(r *layeredRoom)
	}{
		{"saved", func(r *layeredRoom) { r.key("enter") }},
		{"canceled", func(r *layeredRoom) { r.key("esc") }},
		{"left alone", func(r *layeredRoom) { r.goOn(31 * second) }},
		{"left alone without an API server", func(r *layeredRoom) {
			r.network.fail(syscall.ECONNREFUSED)
			r.goOn(31 * second)
		}},
		{"saved without an API server", func(r *layeredRoom) {
			r.network.fail(syscall.ECONNREFUSED)
			r.key("enter")
			r.goOn(6 * second)
		}},
		{"unplugged", func(r *layeredRoom) {
			r.setAbsent(true)
			r.goOn(3 * second)
			r.setAbsent(false)
			r.goOn(6 * second)
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newOldRoom(t)
				r.key("enter", "down", "enter")
				r.goOn(second)
				before, _ := r.lettersSent()
				r.key("n")
				if during, _ := r.lettersSent(); during != "abcdefghijklmnopqrstuvwxyz" {
					t.Fatalf("the kernel sends %q in a field, want every letter", during)
				}
				r.types(secret)
				c.end(r)
				if after, space := r.lettersSent(); after != before || !space {
					t.Errorf("the kernel sends %q, want %q and the space bar", after, before)
				}
				if page := r.picture(t).Page; page == nil || page.Header.State != "Ready" {
					t.Errorf("the page is %+v, want the song without a field", page)
				}
				r.expectRecordings(t, 1, 0)
				r.expectNotLogged(t, secret)
			})
		})
	}
}

func (r *layeredRoom) expectNotLogged(t *testing.T, name string) {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if text := strings.Join(r.logs, "\n"); strings.Contains(strings.ToLower(text), strings.ToLower(name)) {
		t.Errorf("the log has a name that somebody typed:\n%s", text)
	}
}

// The room is still being saved, and an open field changes nothing about that.
func TestAFieldLeavesTheRecordingOfTheRoomAlone(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newLayeredRoom(t)
		r.key("enter")
		r.takeOf(t, "space", 5*second, "kick")
		r.key("n")
		r.types("my big drum")
		r.goOn(10 * second)
		r.expectRecordings(t, 1, 1)
		r.key("enter")
		r.goOn(second)
		if got := r.songs(t)[0].Spec.Layers[0].Name; got != "my big drum" {
			t.Errorf("the layer is %q", got)
		}
		r.takeOf(t, "space", 5*second, "vocal")
		r.expectNothingLost(t)
		r.expectRecordings(t, 1, 1)
	})
}

// The name of a layer is the old one again, and the page says why.
func TestANameThatTheAPIServerNeverGot(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newLayeredRoom(t)
		r.key("enter")
		r.takeOf(t, "space", 5*second, "kick")
		r.key("n")
		r.types("low")
		r.network.fail(syscall.ECONNREFUSED)
		r.key("enter")
		if row := r.picture(t).Page.Rows[1]; row.Name != "low" {
			t.Errorf("the row is %+v, want the new name at once", row)
		}
		r.goOn(6 * second)
		r.network.fail(nil)
		r.goOn(second)
		p := r.picture(t)
		if row := p.Page.Rows[1]; row.Name != "kick" || p.Message != noAnswer {
			t.Errorf("the row is %+v with the message %q, want the old name and %q", row, p.Message, noAnswer)
		}
		r.expectNotLogged(t, "low")
	})
}

func TestAnOldSessionGetsAName(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newOldRoom(t)
		r.key("enter", "down", "n")
		r.types("Lantern Walk")
		r.expectWrites(t)
		r.key("enter")
		r.goOn(2 * second)
		songs := r.songs(t)
		if len(songs) != 1 || songs[0].Spec.Title != "Lantern Walk" || len(songs[0].Spec.Layers) != 2 {
			t.Fatalf("the Songs are %s, want one with its name and its layers", marshaled(t, songs))
		}
		if fact := r.picture(t).Page.Header.Fact; fact != "Lantern Walk, 20 December" {
			t.Errorf("the header says %q, want the date of the session", fact)
		}
		r.expectWrites(t, "POST songs")
	})
}

func TestTheScreenStaysLitWhileAFieldIsOpen(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newOldRoom(t, darkAfterLayers("10s"))
		r.key("enter", "down", "n")
		wait(25 * time.Second)
		r.expectLit(t, stateReady)
		if page := r.picture(t).Page; page == nil || page.Header.State != "Naming" {
			t.Errorf("the page is %+v, want the field", page)
		}
	})
}

// Every edit of these keys says what is there afterwards, so it can run twice, and
// also on a Song that somebody changed in the meantime.
func TestTheEditsOfNamesCanRunTwice(t *testing.T) {
	t.Parallel()
	newer := func(spec *recording.SongSpec) {
		spec.Layers = append([]recording.Layer{{ID: "l9", Name: "organ"}}, spec.Layers...)
	}
	for name, edit := range map[string]songEdit{
		"a layer": nameLayer("l1", "lead"), "a deleted layer": deleteLayer("l1", true), "one that is back": deleteLayer("l1", false), "a song": nameSong("Lantern"),
	} {
		t.Run(name, func(t *testing.T) {
			once, twice := withChorus("guitar"), withChorus("guitar")
			change([]songEdit{newer, edit})(&once.Spec)
			change([]songEdit{newer, edit, edit})(&twice.Spec)
			if a, b := marshaled(t, once.Spec), marshaled(t, twice.Spec); a != b || len(once.Spec.Layers) != 2 || once.Spec.Layers[0].Name != "organ" {
				t.Errorf("once is\n%s\ntwice is\n%s", a, b)
			}
		})
	}
}
