package main

import (
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

// withPhoneMuted is a main page with a phone on the inputs 17 and 18. The splitter
// plays on the computer's inputs 15 and 16, which are open.
func withPhoneMuted(t *testing.T, muted bool) *evening {
	input := func(number int, muted bool) inputTrack {
		return inputTrack{number: number, mixer: "desk", input: strconv.Itoa(number), muted: &muted, tap: studio.Capture{Tap: "PRE"}}
	}
	e := newEvening(t)
	e.f.song = songSwitch{
		phone:    inputRow{name: "phone", tracks: []inputTrack{input(17, muted), input(18, muted)}},
		playback: playbackInputs{"computer", [][]inputTrack{{input(15, false)}, {input(16, false)}}},
	}
	return e
}

func TestTheKeySChoosesBetweenThePhoneAndTheSplitSong(t *testing.T) {
	t.Parallel()
	phone := func(muted bool) muteInputs { return muteInputs{"desk", []string{"17", "18"}, muted} }
	cases := []struct {
		name  string
		muted bool
		do    func(e *evening)
		want  []muteInputs
		says  string
	}{
		{"direct", false, nil, []muteInputs{phone(true)}, ""},
		{"split", true, nil, []muteInputs{phone(false)}, ""},
		{"one of two channels is muted", false, func(e *evening) { e.f.song.phone.tracks[0].muted = new(true) }, []muteInputs{phone(true)}, ""},
		{"direct, with a muted playback", false, func(e *evening) {
			e.f.song.playback.channels[0][0].muted, e.f.song.playback.channels[1][0].muted = new(true), new(true)
		}, []muteInputs{phone(true), {"desk", []string{"15", "16"}, false}}, ""},
		{"direct, with half of the playback muted", false, func(e *evening) { e.f.song.playback.channels[1][0].muted = new(true) }, []muteInputs{phone(true), {"desk", []string{"16"}, false}}, ""},
		{"direct, with a playback that the mixer says nothing about", false, func(e *evening) { e.f.song.playback.channels[1][0].muted = nil }, []muteInputs{phone(true), {"desk", []string{"16"}, false}}, ""},
		{"direct, with a playback that no input takes", false, func(e *evening) { e.f.song.playback.channels = [][]inputTrack{nil, nil} }, []muteInputs{phone(true)}, ""},
		{"split, with a muted playback", true, func(e *evening) { e.f.song.playback.channels[0][0].muted = new(true) }, []muteInputs{phone(false)}, ""},
		{"a mixer that reports no mute", false, func(e *evening) { e.f.song.phone.tracks[0].muted, e.f.song.phone.tracks[1].muted = nil, nil }, nil, ""},
		{"no backing track with a playback", false, func(e *evening) { e.f.song = songSwitch{} }, nil, ""},
		{"direct, with a tap after the mute", false, func(e *evening) {
			e.f.song.phone.tracks[0].tap.Tap = "POST"
			e.f.song.playback.channels[0][0].muted = new(true)
		}, nil, "Can't mute phone from here. It would cut off the splitter too. Move its USB tap before the mute"},
		{"direct, with a tap that the mixer hasn't reported", false, func(e *evening) { e.f.song.phone.tracks[1].tap.Tap = "" }, nil, "Can't mute phone from here. It might cut off the splitter too. Check its USB tap at the mixer"},
		{"split, with a tap after the mute", true, func(e *evening) { e.f.song.phone.tracks[0].tap.Tap = "POST" }, []muteInputs{phone(false)}, ""},
		{"direct, while a press for the split song waits", false, func(e *evening) {
			e.f.song.phone.tracks[0].wanted, e.f.song.phone.tracks[1].wanted = new(true), new(true)
		}, []muteInputs{phone(false)}, ""},
		{"split, while a press for the phone waits", true, func(e *evening) {
			e.f.song.phone.tracks[0].wanted, e.f.song.phone.tracks[1].wanted = new(false), new(false)
		}, []muteInputs{phone(true)}, ""},
		{"both sides on one aux input", false, func(e *evening) {
			e.f.song.phone.tracks[0].input, e.f.song.phone.tracks[1].input = studio.AuxInputKey, studio.AuxInputKey
		}, []muteInputs{{"desk", []string{studio.AuxInputKey}, true}}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := withPhoneMuted(t, c.muted)
			orNothing(c.do)(e)
			e.key("s")
			if got := effectsOf[muteInputs](e); !slices.EqualFunc(got, c.want, func(a, b muteInputs) bool { return reflect.DeepEqual(a, b) }) {
				t.Errorf("the commands are %+v, want %+v", got, c.want)
			}
			if _, message := e.p.draw(e.f); !strings.HasPrefix(message, c.says) || (message == "") != (c.says == "") {
				t.Errorf("the message is %q, want %q", message, c.says)
			}
		})
	}
}

// The key is on the main page alone. In a song it does something else.
func TestTheKeySInASongIsNotTheSwitch(t *testing.T) {
	t.Parallel()
	e := opened(t, withChorus("guitar"))
	e.f.song = withPhoneMuted(t, false).f.song
	e.key("s")
	if got := effectsOf[muteInputs](e); len(got) != 0 {
		t.Errorf("the commands are %+v, want none", got)
	}
}

func TestWhatTheMixerSaysAboutThePhone(t *testing.T) {
	t.Parallel()
	input := func(muted ...*bool) inputRow {
		row := inputRow{}
		for _, each := range muted {
			row.tracks = append(row.tracks, inputTrack{muted: each})
		}
		return row
	}
	yes, no := new(true), new(false)
	cases := []struct {
		name string
		row  inputRow
		want string
	}{
		{"both muted", input(yes, yes), "false"},
		{"both open", input(no, no), "true"},
		{"one open", input(yes, no), "true"},
		{"one open and one unknown", input(nil, no), "true"},
		{"one muted and one unknown", input(yes, nil), "unknown"},
		{"nothing known", input(nil, nil), "unknown"},
		{"no input", input(), "unknown"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := "unknown"
			if heard := c.row.isHeard(); heard != nil {
				got = fmt.Sprint(*heard)
			}
			if got != c.want {
				t.Errorf("people hear the phone: %s, want %s", got, c.want)
			}
		})
	}
}

func TestWhoHearsAMutedPlayback(t *testing.T) {
	t.Parallel()
	const song, layers = "You can't hear the song because computer is muted at the mixer", "You can't hear the layers or click because computer is muted at the mixer"
	muted := playbackInputs{"computer", [][]inputTrack{{{muted: new(true)}}, {{muted: new(true)}}}}
	half := playbackInputs{"computer", [][]inputTrack{{{muted: new(true)}}, {{muted: new(false)}}}}
	unmuting := playbackInputs{"computer", [][]inputTrack{{{muted: new(true), wanted: new(false)}}, {{muted: new(true), wanted: new(false)}}}}
	playing := func(t *testing.T) *evening {
		e := opened(t, withChorus("guitar")).saving()
		e.key("enter")
		e.until(3)
		return e
	}
	main := func(t *testing.T) *evening {
		e := withPhoneMuted(t, true)
		e.f.splits = true
		return e
	}
	cases := []struct {
		name string
		page func(t *testing.T) *evening
		at   playbackInputs
		want string
	}{
		{"a split song", main, muted, song},
		{"a split song on one side", main, half, ""},
		{"a split song in a moment", main, unmuting, ""},
		{"no input takes the channels", main, playbackInputs{"computer", [][]inputTrack{nil, nil}}, ""},
		{"no song", func(t *testing.T) *evening { return withPhoneMuted(t, true) }, muted, ""},
		{"a song in layers that plays", playing, muted, layers},
		{"a song in layers on one side", playing, half, ""},
		{"a song in layers that rests", func(t *testing.T) *evening { return opened(t, withChorus("guitar")) }, muted, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := c.page(t)
			e.f.song.playback, e.f.layersAt = c.at, c.at
			if got := e.p.silence(e.f); got != c.want {
				t.Errorf("the message is %q, want %q", got, c.want)
			}
		})
	}
}

// phoneMixer has the phone on the inputs 17 and 18, and takes the computer's
// channels on 15 and 16.
func phoneMixer(muted map[int]bool) object {
	var inputs, usb []any
	for _, number := range []int{15, 16, 17, 18} {
		input := object{"number": number, "muted": muted[number]}
		if number < 17 {
			input["fromUSB"] = number
		} else {
			usb = append(usb, object{"channel": number, "signal": fmt.Sprintf("Ch%02d", number), "input": number, "tap": "PreEQ"})
		}
		inputs = append(inputs, input)
	}
	return object{"metadata": object{"name": rackKey}, "spec": object{}, "status": object{"inputs": inputs, "behringer": object{"usb": usb}}}
}

// newSwitchRoom is a room with a song that people play along to, and without
// spec.layers.
func newSwitchRoom(t *testing.T, muted map[int]bool, changes ...func(*world)) *room {
	return newBackingRoom(t, append([]func(*world){func(w *world) {
		w.applyMuteAccess(t)
		w.api.put(mixersKind, phoneMixer(muted))
	}}, changes...)...)
}

var phoneIsMuted = map[int]bool{17: true, 18: true}

func (r *room) expectMuted(t *testing.T, want ...int) {
	t.Helper()
	got := []int{}
	for _, input := range stored[studio.Mixer](t, r.api, mixersKind, rackKey).Status.Inputs {
		if input.Muted != nil && *input.Muted {
			got = append(got, input.Number)
		}
	}
	if !slices.Equal(got, append([]int{}, want...)) {
		t.Errorf("the mixer mutes the inputs %v, want %v", got, want)
	}
}

func (r *room) expectSwitch(t *testing.T, state, does string) {
	t.Helper()
	line := r.picture(t)
	if line.PlayAlong == nil || line.PlayAlong.State != state || line.Page == nil || !slices.Contains(line.Page.Foot, picturedHint{Keys: "s", Does: does}) {
		t.Errorf("the line is %s, want the state %s and the key s for %s", r.line(t), state, does)
	}
}

func (r *room) switchSong() {
	r.typeLetter("s")
	wait(second)
	r.muteAtTheMixer()
	wait(second)
}

func TestTheKeySMovesTheRoomFromThePhoneToTheSplitSongAndBack(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newSwitchRoom(t, map[int]bool{15: true}, leavesOut("vocals"))
		s := r.recorders.splitter
		s.says(backingLinePlaying)
		wait(second)
		r.expectSwitch(t, backingDirect, "split")
		if got := r.backing(t); got.Saved || got.Heard != nil && (got.Heard.Left != nil || got.Heard.Right != nil) || got.Delay != nil || len(got.Parts) != 6 || got.Parts[0] != (picturedBackingPart{Name: "vocals", Key: "V", Out: true}) {
			t.Errorf("the song is %+v, want the parts and no sound", got)
		}
		if sent, _ := r.lettersSent(); strings.Trim(sent, "ms") != "" || !strings.Contains(sent, "s") {
			t.Errorf("the kernel sends %q, want the key s and no part", sent)
		}

		r.switchSong()
		r.expectMuted(t, 17, 18)
		r.expectSwitch(t, "playing", "direct")

		r.switchSong()
		r.expectMuted(t)
		r.expectSwitch(t, backingDirect, "split")
		if got := s.orders(); !slices.Equal(got[len(got)-2:], []string{"/direct false", "/direct true"}) {
			t.Errorf("the splitter got %q, want the two modes last", got)
		}
	})
}

// A press flips what the one before it asked for, although the mixer hasn't
// answered.
func TestTwoPressesOfTheKeySInARow(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newSwitchRoom(t, nil)
		r.typeLetter("s")
		wait(100 * time.Millisecond)
		r.typeLetter("s")
		wait(second)
		r.muteAtTheMixer()
		wait(second)
		r.expectMuted(t)
		r.expectSwitch(t, backingDirect, "split")
	})
}

// The mixer has its own app, and kubectl can mute an input too.
func TestTheSplitterFollowsTheMixer(t *testing.T) {
	t.Parallel()
	mute := func(r *room, muted any) {
		r.api.edit(mixersKind, rackKey, func(m object) {
			for _, each := range m["status"].(object)["inputs"].([]any) {
				if input := each.(object); fmt.Sprint(input["number"]) >= "17" {
					input["muted"] = muted
					if muted == nil {
						delete(input, "muted")
					}
				}
			}
		})
		wait(second)
	}
	synctest.Test(t, func(t *testing.T) {
		r := newSwitchRoom(t, phoneIsMuted)
		s := r.recorders.splitter
		r.expectSwitch(t, "silent", "direct")
		mute(r, false)
		r.expectSwitch(t, backingDirect, "split")
		sent := len(s.orders())
		mute(r, nil)
		if got := s.orders(); len(got) != sent || r.backing(t).State != backingDirect {
			t.Errorf("the splitter got %q while nobody knew the mutes, want nothing new", got[sent:])
		}
		mute(r, true)
		r.expectSwitch(t, "silent", "direct")
	})
}

// A splitter that starts plays the song as soon as it has the parts.
func TestAFreshSplitterGetsTheModeBeforeTheParts(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		muted map[int]bool
		want  []string
	}{
		{"people hear the phone", nil, []string{"/direct true", `/without ["vocals"]`}},
		{"people hear the split song", phoneIsMuted, []string{"/direct false", `/without ["vocals"]`}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newSwitchRoom(t, c.muted, leavesOut("vocals"))
				s := r.recorders.splitter
				if got := s.orders(); !slices.Equal(got, c.want) {
					t.Errorf("the splitter got %q, want %q", got, c.want)
				}
				sent := len(s.orders())
				s.change(func() { s.down = true })
				wait(second)
				s.change(func() { s.down = false })
				wait(3 * second)
				if got := s.orders()[sent:]; !slices.Equal(got, c.want) {
					t.Errorf("the splitter got %q after its restart, want %q", got, c.want)
				}
			})
		})
	}
}

// A model takes a while to load, and the parts are known only after that.
func TestASplitterThatLoadsKnowsTheMode(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newSwitchRoom(t, nil, func(w *world) {
			w.recorders.splitter.current = `{"state":"loading","parts":[]}`
		})
		if got := r.recorders.splitter.orders(); !slices.Equal(got, []string{"/direct true"}) {
			t.Errorf("the splitter got %q, want only the mode", got)
		}
		r.expectSwitch(t, backingLoading, "split")
	})
}

func TestTheScreenSaysThatAMutedPlaybackSilencesTheSong(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newSwitchRoom(t, map[int]bool{15: true, 16: true, 17: true, 18: true})
		if got := r.picture(t).Message; got != "" {
			t.Errorf("the message is %q while no song plays", got)
		}
		r.recorders.splitter.says(backingLinePlaying)
		wait(second)
		if got, want := r.picture(t).Message, "You can't hear the song because computer is muted at the mixer"; got != want {
			t.Errorf("the message is %q, want %q", got, want)
		}
	})
}

// Without the Mixers, the letters and the space bar work as before.
func TestWithoutTheMixersThereIsNoKeyS(t *testing.T) {
	t.Parallel()
	cases := map[string]func(*fakeAPI){
		"no CRD":        func(a *fakeAPI) { a.missing[mixersKind] = true },
		"no permission": func(a *fakeAPI) { a.forbidden[mixersKind] = true },
		"no answer":     func(a *fakeAPI) { a.unanswered[mixersKind] = true },
	}
	for name, act := range cases {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newSwitchRoom(t, nil, func(w *world) { act(w.api) })
				if sent, space := r.lettersSent(); sent != "bdgopv" || !space {
					t.Errorf("the kernel sends %q, and the space bar: %v, want the parts and the space bar", sent, space)
				}
				if got := r.recorders.splitter.orders(); !slices.Equal(got, []string{"/without []"}) {
					t.Errorf("the splitter got %q, want only the parts, because nobody knows the mode", got)
				}
				r.startSession()
				r.expectRecordings(t, 1, 1)
			})
		})
	}
}

// Somebody can stop playing along while a mute waits for its result.
func TestTheWatchOfTheMixersEndsWithPlayingAlong(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newSwitchRoom(t, nil)
		r.typeLetter("s")
		r.api.edit(recordersKind, practiceKey, func(r object) { delete(r["spec"].(object), "playAlong") })
		wait(second)
		if line := r.picture(t); line.PlayAlong != nil || line.Page != nil {
			t.Errorf("the line is %s, want neither the song nor its key", r.line(t))
		}
		r.startSession()
		r.expectRecordings(t, 1, 1)
	})
}

// The splitter sends silence to the recorder of the song while it rests, and that
// isn't a fault.
func TestASessionSavesTheSilenceOfASplitterThatRests(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newSwitchRoom(t, nil)
		r.startSession()
		r.saveBacking()
		wait(time.Minute)
		r.expectPicture(t, stateRecording)
		if line := r.picture(t); line.Message != "" || line.PlayAlong == nil || line.PlayAlong.State != backingDirect || line.PlayAlong.Saved {
			t.Errorf("the line is %s, want a session without a fault and a song that isn't saved", r.line(t))
		}
	})
}

func TestTheOperatorLetsTheKeysMuteThePhoneWithoutLayers(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		act   func(*world)
		words string
	}{
		{"the access is there", func(w *world) {}, ""},
		{"no role", func(w *world) { w.api.remove(clusterRolesKind, muteRole) }, "The key S can't change between the phone and the split song"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.applyMuteAccess(t)
				w.addPhone()
				c.act(w)
				w.offerScreen(t, playingAlong)
				w.startSplitterPod(t, splitterRuns())
				ready, _ := conditions.Find(w.recorder(t).Status.Conditions, conditionPlayAlongReady)
				if ready.Status != conditions.True || !strings.Contains(ready.Message, c.words) || c.words == "" && strings.Contains(ready.Message, "key S") {
					t.Errorf("the condition is %+v, want it True with %q", ready, c.words)
				}
				if c.words != "" {
					return
				}
				if rules := stored[clusterRole](t, w.api, clusterRolesKind, muteRole).Rules; len(rules) != 2 || !slices.Equal(rules[1].ResourceNames, []string{"rack"}) {
					t.Errorf("the role has the rules %+v, want the mixer", rules)
				}
			})
		})
	}
}

func TestASwitchForgetsTheMixerOfAnotherBackingTrack(t *testing.T) {
	t.Parallel()
	s := songSwitch{phone: inputRow{name: "phone"}, direct: new(true)}
	s.look(&recording.PlayAlong{BackingTrack: "phone"}, nil, nil)
	if s.direct == nil || !*s.direct {
		t.Error("a Studio that nobody knows now changed the mode")
	}
	s.look(&recording.PlayAlong{BackingTrack: "tablet"}, &studio.Studio{}, nil)
	if s.direct != nil {
		t.Error("the mode of the phone is the one of the tablet")
	}
}

// The splitter keeps its mode, and a new control doesn't know it at first. A
// wrong one would play the split song over the phone.
func TestAControlThatRestartsLeavesTheSplitterInItsMode(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newSwitchRoom(t, nil, leavesOut("vocals"))
		s := r.recorders.splitter
		r.endControl()
		r.api.change(func(a *fakeAPI) { a.unanswered[mixersKind] = true })
		sent := len(s.orders())
		r.startControl(t)
		wait(10 * second)
		if got := s.orders()[sent:]; !slices.Equal(got, []string{`/without ["vocals"]`}) || r.backing(t).State != backingDirect {
			t.Errorf("the splitter got %q and is %s, want only the parts and direct", got, r.backing(t).State)
		}
		r.api.change(func(a *fakeAPI) { a.unanswered[mixersKind] = false })
		wait(time.Minute)
		if got := s.orders()[sent:]; !slices.Equal(got, []string{`/without ["vocals"]`, "/direct true"}) {
			t.Errorf("the splitter got %q, want the mode once the mixer said it", got)
		}
	})
}

// Somebody who watches a long video doesn't touch the keyboard.
func TestASongFromThePhoneKeepsALitScreenOn(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newSwitchRoom(t, nil, darkAfter("1m"))
		s := r.recorders.splitter
		say := func(left any) {
			s.change(func() {
				s.current = backingLine(object{"state": "playing", "song": object{"left": left, "right": left}, "heard": object{"left": left, "right": left}})
			})
		}
		say(-12)
		wait(10 * time.Minute)
		r.expectLit(t, stateReady)
		if got := r.backing(t); got.State != backingDirect || got.Heard == nil || got.Heard.Left != nil || got.Heard.Right != nil {
			t.Errorf("the line is %s, want direct and nothing that the splitter plays", r.line(t))
		}
		say(nil)
		wait(2 * time.Minute)
		r.expectDark(t)
	})
}

func TestAFaultOfAnotherEntryDoesNotStopThePlayback(t *testing.T) {
	t.Parallel()
	fault := func(name string) func(*studio.Studio) {
		return func(s *studio.Studio) {
			s.Spec.Playback = append(s.Spec.Playback, studio.Playback{Name: "laptop", Mixer: "booth", Channels: []int{1, 2}})
			s.Status.Playback = append(s.Status.Playback, studio.PlaybackStatus{Name: "laptop", Sink: "node-1-booth", Node: "node-1", Class: studio.DefaultSinkClass, Selector: "laptop", Channels: []int{1, 2}})
			for index := range s.Status.Playback {
				if s.Status.Playback[index].Name == name {
					s.Status.Playback[index].Selector = ""
				}
			}
			conditions.Set(&s.Status.Conditions, conditions.Condition{Type: studio.ConditionPlaybackReady, Status: conditions.False, ObservedGeneration: 1, Reason: "SinkNotReady", Message: name + ": A claim for the Sink would wait"})
		}
	}
	both := func(r *recording.Recorder) { playingAlong(r); layering(r) }
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.applyMuteAccess(t)
		w.addPhone(fault("laptop"))
		w.offerScreen(t, both)
		if !w.api.exists(deploymentsKind, splitterKey) || !w.api.exists(deploymentsKind, playerKey) {
			t.Error("there is no splitter or no player, although the laptop alone has a fault")
		}
	})
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.applyMuteAccess(t)
		w.addPhone(fault("computer"))
		w.offerScreen(t, both)
		expectPlayAlong(t, w.recorder(t), conditions.False, reasonPlaybackNotReady, "computer: A claim for the Sink would wait")
		expectLayers(t, w.recorder(t), conditions.False, reasonPlaybackNotReady, "computer: A claim for the Sink would wait")
	})
}
