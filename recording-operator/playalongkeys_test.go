package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

// newBackingRoom starts a room that has a phone and a splitter, whose screen never
// goes dark. The sound of the phone isn't part of a session.
func newBackingRoom(t *testing.T, changes ...func(*world)) *room {
	t.Helper()
	r := newRoom(t, append([]func(*world){func(w *world) {
		w.addPhone()
		w.api.edit(recordersKind, practiceKey, func(r object) {
			spec := r["spec"].(object)
			spec["screen"] = object{"resourceClaimTemplateName": screenTemplate, "darkAfter": "0s"}
			spec["playAlong"] = object{"backingTrack": "phone", "model": object{"image": backingModel}}
		})
	}}, changes...)...)
	r.startSplitterPod(t, splitterRuns())
	wait(second)
	return r
}

// without returns the parts that are out in the Recorder.
func (r *room) without(t *testing.T) []string {
	t.Helper()
	if play := r.world.recorder(t).Spec.PlayAlong; play != nil {
		return play.Without
	}
	return nil
}

func (r *room) expectWithout(t *testing.T, want ...string) {
	t.Helper()
	if got := r.without(t); !slices.Equal(got, want) {
		t.Errorf("the Recorder leaves out %q, want %q", got, want)
	}
}

func TestALetterTakesAPartOutAndBringsItBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newBackingRoom(t)
		r.typeLetter("v")
		wait(second)
		r.expectWithout(t, "vocals")
		if puts := r.recorders.splitter.puts(); puts[len(puts)-1] != `["vocals"]` {
			t.Errorf("the splitter got %q, want the vocals last", puts)
		}
		if got := r.api.patchedBy[len(r.api.patchedBy)-1]; got != "recording-operator-keys" {
			t.Errorf("the field manager is %q, want one that no manifest has", got)
		}
		r.typeLetter("v")
		wait(second)
		r.expectWithout(t)
		if raw := r.api.objects[recordersKind][practiceKey]["spec"].(object)["playAlong"].(object)["without"]; fmt.Sprint(raw) != "[]" {
			t.Errorf("without is %v, want an empty list", raw)
		}
		r.expectRecordings(t, 0, 0)
	})
}

// The watch shows the first press only later.
func TestPressesInARowAllCount(t *testing.T) {
	cases := []struct {
		name  string
		start []any
		typed string
		want  []string
	}{
		{"two parts", nil, "vg", []string{"vocals", "guitar"}},
		{"three parts", nil, "vgd", []string{"vocals", "guitar", "drums"}},
		{"one part twice", nil, "vv", nil},
		{"beside a part that is out", []any{"bass"}, "vb", []string{"vocals"}},
		{"a part that the model lacks stays", []any{"kazoo"}, "v", []string{"kazoo", "vocals"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newBackingRoom(t)
				r.api.edit(recordersKind, practiceKey, func(r object) { r["spec"].(object)["playAlong"].(object)["without"] = c.start })
				wait(second)
				r.api.freeze(true)
				for _, letter := range c.typed {
					r.typeLetter(string(letter))
				}
				wait(second)
				r.expectWithout(t, c.want...)
				r.api.freeze(false)
				wait(second)
				r.expectWithout(t, c.want...)
			})
		})
	}
}

// The screen shows what the cluster has, and not what somebody asked for.
func TestTheScreenShowsAPartOutOnlyWhenTheClusterDoes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newBackingRoom(t)
		r.network.fail(syscall.ECONNREFUSED)
		r.typeLetter("v")
		wait(second)
		if backing := r.picture(t).PlayAlong; backing != nil && len(backing.Parts) > 0 && backing.Parts[0].Out {
			t.Errorf("the screen shows %+v as out, and the patch failed", backing.Parts[0])
		}
		r.network.fail(nil)
		wait(10 * second)
		r.expectWithout(t)
		r.typeLetter("v")
		wait(second)
		if backing := r.picture(t).PlayAlong; backing == nil || !backing.Parts[0].Out {
			t.Errorf("the screen shows %+v, want the vocals out", backing)
		}
	})
}

// kubectl and the keys change the same field.
func TestSomebodyElseCanTakeAPartOut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newBackingRoom(t)
		r.typeLetter("v")
		wait(second)
		r.api.edit(recordersKind, practiceKey, func(r object) {
			r["spec"].(object)["playAlong"].(object)["without"] = []any{"drums"}
		})
		wait(second)
		r.typeLetter("g")
		wait(second)
		r.expectWithout(t, "drums", "guitar")
	})
}

// The kernel sends only the keys that do something, because a person can type a
// password on this keyboard.
func TestWhichKeysTheKernelSends(t *testing.T) {
	off := func(r *room) {
		r.api.edit(recordersKind, practiceKey, func(r object) { delete(r["spec"].(object), "playAlong") })
	}
	cases := []struct {
		name string
		act  func(*room)
		want string
	}{
		{"a splitter that works", nil, "bdgopv"},
		{"a splitter that is loading", func(r *room) { r.recorders.splitter.says(backingLineLoading) }, "bdgopv"},
		{"a splitter without a model", func(r *room) { r.recorders.splitter.says(backingLineNoModel) }, ""},
		{"a splitter that is gone", func(r *room) { r.recorders.splitter.change(func() { r.recorders.splitter.down = true }) }, ""},
		{"play along is off", off, ""},
		{"a keyboard that came back", func(r *room) {
			r.setAbsent(true)
			wait(reopenDelay)
			r.setAbsent(false)
			wait(reopenDelay)
		}, "bdgopv"},
		{"a model with other letters", func(r *room) {
			r.recorders.splitter.change(func() {
				r.recorders.splitter.current = `{"state":"silent","model":"m","parts":[{"name":"strings","key":"s"},{"name":"digit","key":"1"},{"name":"word","key":"xy"},{"name":"space","key":" "},{"name":"none"}]}`
			})
		}, "s"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newBackingRoom(t)
				orNothing(c.act)(r)
				wait(4 * second)
				sent, space := r.lettersSent()
				if sent != c.want || !space {
					t.Errorf("the kernel sends %q, and the space bar: %v, want %q and the space bar", sent, space, c.want)
				}
			})
		})
	}
}

func TestARoomWithoutPlayAlongReadsOnlyTheSpaceBar(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t)
		if sent, space := r.lettersSent(); sent != "" || !space {
			t.Errorf("the kernel sends %q, and the space bar: %v, want only the space bar", sent, space)
		}
	})
}

// A kernel that refuses the mask sends every key, or none of the letters.
func TestALetterThatNobodyAskedForDoesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newBackingRoom(t)
		r.fakeKeyboard.mu.Lock()
		for index := range r.fakeKeyboard.mask {
			r.fakeKeyboard.mask[index] = 0xff
		}
		r.fakeKeyboard.mu.Unlock()
		for _, letter := range []string{"a", "x", "z"} {
			r.typeLetter(letter)
		}
		wait(second)
		r.expectWithout(t)
		r.typeLetter("v")
		wait(second)
		r.expectWithout(t, "vocals")
	})
}

// Nothing that belongs to the song may be in the way of the space bar.
func TestTheSpaceBarStartsAndEndsASessionInEveryStateOfTheBackingTrack(t *testing.T) {
	cases := []struct {
		name string
		act  func(*room)
	}{
		{"the model loads", func(r *room) { r.recorders.splitter.says(backingLineLoading) }},
		{"a song plays", func(r *room) { r.recorders.splitter.says(backingLinePlaying) }},
		{"the song is late", func(r *room) { r.recorders.splitter.says(backingLineLate) }},
		{"the splitter failed", func(r *room) { r.recorders.splitter.says(backingLineFailed) }},
		{"the splitter is gone", func(r *room) { r.recorders.splitter.change(func() { r.recorders.splitter.down = true }) }},
		{"the splitter never answers a PUT", func(r *room) {
			r.recorders.splitter.change(func() { r.recorders.splitter.hangs = true })
			r.typeLetter("v")
		}},
		{"the splitter refuses each PUT", func(r *room) {
			r.recorders.splitter.change(func() { r.recorders.splitter.refuses = true })
			r.typeLetter("v")
		}},
		{"the splitter speaks nonsense", func(r *room) {
			r.recorders.splitter.change(func() { r.recorders.splitter.current = "no JSON" })
		}},
		{"the kernel refuses the letters", func(r *room) {
			r.fakeKeyboard.mu.Lock()
			r.fakeKeyboard.refuses = true
			r.fakeKeyboard.mu.Unlock()
			r.recorders.splitter.says(backingLineNoModel)
		}},
		{"many letters", func(r *room) {
			for range 3 * letterRoom {
				r.typeLetter("g")
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newBackingRoom(t)
				c.act(r)
				synctest.Wait()
				r.tap()
				r.expectRecordings(t, 1, 1)
				wait(second)
				r.saves(83.4)
				r.expectPicture(t, stateRecording)
				r.tap()
				r.expectRecordings(t, 1, 0)
			})
		})
	}
}

// The answer to a letter's patch can be minutes away.
func TestAPatchThatHangsDoesNotDelayTheSpaceBar(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newBackingRoom(t)
		r.network.loseAnswers(true)
		r.typeLetter("v")
		r.network.loseAnswers(false)
		pressed := time.Now()
		r.tap()
		r.expectRecordings(t, 1, 1)
		if took := time.Since(pressed); took != 0 {
			t.Errorf("the press took %s, want no wait for the letter", took)
		}
		wait(pressTimeout + second)
		r.typeLetter("g")
		wait(second)
		r.expectWithout(t, "vocals", "guitar")
	})
}

// The reader of the keyboard must not wait for a loop that is busy.
func TestLettersThatNobodyTakesDoNotHoldUpTheSpaceBar(t *testing.T) {
	l := newLetters()
	l.allow([]uint16{keyCodes["v"]})
	var typed []byte
	for range 10 * letterRoom {
		typed = append(typed, keyRecord(keyEvent, keyCodes["v"], keyPressed)...)
	}
	typed = append(typed, keyRecord(keyEvent, keyCodes["x"], keyPressed)...)
	typed = append(typed, keyRecord(keyEvent, spaceBar, keyPressed)...)
	presses := 0
	if err := readPresses(bytes.NewReader(typed), func() { presses++ }, l.press); !errors.Is(err, io.EOF) {
		t.Errorf("the reader ended with %v, want the end of the keys", err)
	}
	if presses != 1 || len(l.pressed) != letterRoom {
		t.Errorf("counted %d presses and %d letters, want 1 and the %d that have room", presses, len(l.pressed), letterRoom)
	}
}

func TestOnlyALetterOfThePartsReachesTheLoop(t *testing.T) {
	l := newLetters()
	l.allow([]uint16{keyCodes["v"]})
	l.press(keyCodes["x"])
	if len(l.pressed) != 0 {
		t.Error("a key that is no part's reached the loop")
	}
}

func TestALetterNeverTouchesASession(t *testing.T) {
	letters := func(r *room) {
		for _, letter := range []string{"v", "g", "d", "b", "p", "o", "v"} {
			r.typeLetter(letter)
			wait(second / 10)
		}
	}
	synctest.Test(t, func(t *testing.T) {
		r := newBackingRoom(t)
		letters(r)
		r.expectRecordings(t, 0, 0)
		r.startSession()
		letters(r)
		wait(second)
		r.expectRecordings(t, 1, 1)
		r.expectPicture(t, stateRecording)
		r.tap()
		letters(r)
		wait(second)
		r.expectRecordings(t, 1, 0)
	})
}

// A letter must not count as a press, because the space bar does nothing for a
// second after one.
func TestTheSpaceBarWorksRightAfterALetter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newBackingRoom(t)
		r.typeLetter("v")
		r.tap()
		r.expectRecordings(t, 1, 1)
	})
}

func TestTheSplitterGetsThePartsAfterItRestarts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newBackingRoom(t)
		s := r.recorders.splitter
		if got := s.puts(); len(got) != 1 || got[0] != "[]" {
			t.Errorf("the splitter got %q, want one empty list, because it waits for it", got)
		}
		r.typeLetter("v")
		r.typeLetter("p")
		wait(second)
		sent := len(s.puts())
		wait(time.Minute)
		if got := s.puts(); len(got) != sent {
			t.Errorf("the splitter got %q, want nothing new without a change", got[sent:])
		}
		s.change(func() { s.down = true })
		wait(second)
		s.change(func() { s.down = false })
		wait(3 * second)
		if got := s.puts(); len(got) != sent+1 || got[sent] != `["vocals","piano"]` {
			t.Errorf("the splitter got %q after its restart, want the parts once", got[sent:])
		}
	})
}

func TestAPutThatFailsIsSentAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newBackingRoom(t)
		s := r.recorders.splitter
		s.change(func() { s.refuses = true })
		r.typeLetter("d")
		wait(5 * second)
		if sent := len(s.puts()); sent < 3 || sent > 8 {
			t.Errorf("the splitter got %d bodies in 5 seconds, want about one each second", sent)
		}
		s.change(func() { s.refuses = false })
		wait(2 * second)
		sent := len(s.puts())
		wait(10 * second)
		if got := s.puts(); len(got) != sent || got[sent-1] != `["drums"]` {
			t.Errorf("the splitter got %q, want the drums and then nothing", got)
		}
	})
}

// The splitter refuses a list with a name that its model doesn't have, and
// would leave out nothing.
func TestTheSplitterGetsOnlyThePartsOfItsModel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newBackingRoom(t, func(w *world) {
			w.api.edit(recordersKind, practiceKey, func(r object) {
				r["spec"].(object)["playAlong"].(object)["without"] = []any{"kazoo", "bass"}
			})
		})
		if got := r.recorders.splitter.puts(); len(got) != 1 || got[0] != `["bass"]` {
			t.Errorf("the splitter got %q, want only the bass", got)
		}
	})
}

// A program that logs keys would log what somebody types into another one.
func TestNoKeyIsLogged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var lines []string
		l := presser{client: nil, log: func(line string) { lines = append(lines, line) }}
		r := newBackingRoom(t)
		l.client, l.namespace, l.recorder = apiclient.New(apiservertest.Host, r.api.server.Client(), ""), namespace, "gone"
		if l.leaveOut(t.Context(), "uid", []string{"vocals"}) != nil {
			t.Error("the patch of a Recorder that is gone worked")
		}
		if len(lines) != 1 || strings.Contains(lines[0], "vocals") {
			t.Errorf("the log has %q, want one line without the part", lines)
		}
	})
}

// The person at the keyboard sees that the key works.
func TestALetterLightsADarkScreen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newBackingRoom(t, darkAfter("1m"))
		wait(2 * time.Minute)
		r.expectDark(t)
		r.typeLetter("v")
		r.expectLit(t, stateReady)
	})
}
