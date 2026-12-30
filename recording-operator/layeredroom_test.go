package main

// A room in which people record songs in layers: the real control and the real
// operator, with an API server, a player, a recorder, and a keyboard that act as
// the real ones. The recorder saves whatever happens, and the test knows which
// frames of its files somebody played.

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

// beginsAfter is how long the recorder needs until it saves audio.
const beginsAfter = 3 * second

type layeredRoom struct {
	*room

	// loud has the level of each input that somebody plays, and played what they
	// played while a take ran.
	loud   map[string]float64
	played []playedStretch

	// uid is the session that the recorder saves, and savesFrom when it began.
	uid       string
	savesFrom time.Time
	steps     int
}

// playedStretch is what somebody played, in frames of a session's files.
type playedStretch struct {
	session, track string
	from, to       int64
}

var roomTracks = []string{"kick", "overhead-left", "overhead-right", "vocal"}

// reportingMixer is a Mixer that sends every input over USB before its mute.
func reportingMixer() object {
	var inputs, usb []any
	for _, number := range []int{1, 2, 3, 4, 11} {
		inputs = append(inputs, object{"number": number, "muted": false})
		usb = append(usb, object{"channel": number, "signal": fmt.Sprintf("Ch%02d", number), "input": number, "tap": "PreEQ"})
	}
	return object{"metadata": object{"name": rackKey}, "spec": object{}, "status": object{"inputs": inputs, "behringer": object{"usb": usb}}}
}

func newLayeredRoom(t *testing.T, changes ...func(*world)) *layeredRoom {
	t.Helper()
	r := &layeredRoom{loud: map[string]float64{}}
	r.room = newRoom(t, append([]func(*world){func(w *world) {
		w.applyMuteAccess(t)
		w.addPhone()
		w.api.put(mixersKind, reportingMixer())
		w.api.put(recordersKind, practice(layering))
	}}, changes...)...)
	r.startPod(t, playerKey, playerContainer)
	r.goOn(2 * second)
	return r
}

// goOn lets time pass in the steps of the levels.
func (r *layeredRoom) goOn(d time.Duration) {
	for range int(d / (50 * time.Millisecond)) {
		r.record()
		r.muteAtTheMixer()
		wait(50 * time.Millisecond)
	}
}

// record is the recorder. It saves the session that is active.
func (r *layeredRoom) record() {
	uid := ""
	r.api.change(func(a *fakeAPI) {
		for _, each := range a.objects[recordingsKind] {
			if armed, _ := each["spec"].(object)["armed"].(bool); armed {
				uid = meta(each)["uid"].(string)
			}
		}
	})
	if uid != r.uid {
		r.uid, r.savesFrom, r.steps = uid, time.Now().Add(beginsAfter), 0
		r.recorders.say(lineConnecting)
	}
	if uid == "" || time.Now().Before(r.savesFrom) {
		return
	}
	peaks := []float64{}
	for _, name := range roomTracks {
		peak, plays := r.loud[name]
		if !plays {
			peak = -70
		}
		peaks = append(peaks, peak)
	}
	levels, _ := json.Marshal(map[string]any{"peaks": peaks})
	r.recorders.change(func() {
		r.recorders.levels = string(levels)
		if r.steps%20 == 0 {
			r.recorders.current = stateLine(map[string]any{
				"capturing": true, "startedAt": r.savesFrom, "frames": r.frame(), "clock": r.recorders.player.clockOf(r.frame(), time.Now()),
			})
		}
	})
	r.steps++
}

// frame is what the recorder has saved.
func (r *layeredRoom) frame() int64 {
	return int64(math.Round(time.Since(r.savesFrom).Seconds() * 48000))
}

// muteAtTheMixer is studio-operator with its mixer.
func (r *room) muteAtTheMixer() {
	var held studio.Mixer
	r.api.change(func(a *fakeAPI) {
		body, _ := json.Marshal(a.objects[mixersKind][rackKey])
		_ = json.Unmarshal(body, &held)
	})
	if held.Status.Commands == nil {
		return
	}
	results, done := object{}, true
	for input, command := range held.Status.Commands.Mute {
		results[input] = object{"id": command.ID, "result": studio.ResultConfirmed}
		done = done && held.Status.Results != nil && held.Status.Results.Mute[input].ID == command.ID
	}
	if done {
		return
	}
	r.api.edit(mixersKind, rackKey, func(m object) {
		status := m["status"].(object)
		status["results"] = object{"mute": results}
		for _, each := range status["inputs"].([]any) {
			input := each.(object)
			if command, asked := held.Status.Commands.Mute[fmt.Sprint(input["number"])]; asked {
				input["muted"] = command.Muted
			}
		}
	})
}

// key presses some keys, one after the other. The kernel sends only the ones that
// the page asked for.
func (r *layeredRoom) key(names ...string) {
	for _, name := range names {
		r.presses(keyNamed(name))
	}
}

// types presses the keys that have the characters of a text.
func (r *layeredRoom) types(text string) {
	for _, letter := range text {
		r.presses(keyTyping(letter))
	}
}

func (r *layeredRoom) presses(k keyPress) {
	if k.shift {
		_, _ = r.fakeKeyboard.keys.Write(keyRecord(keyEvent, leftShift, keyPressed))
	}
	r.hit(k.code)
	if k.shift {
		_, _ = r.fakeKeyboard.keys.Write(keyRecord(keyEvent, leftShift, keyReleased))
	}
	r.goOn(50 * time.Millisecond)
}

// plays lets somebody play some inputs for a time.
func (r *layeredRoom) plays(d time.Duration, tracks ...string) {
	from := r.frame()
	for _, name := range tracks {
		r.loud[name] = -20
	}
	r.goOn(d)
	for _, name := range tracks {
		delete(r.loud, name)
		r.played = append(r.played, playedStretch{r.uid, name, from, r.frame()})
	}
}

// until waits for the first line of the screen that fits.
func (r *layeredRoom) until(t *testing.T, what string, fits func(picture) bool) {
	t.Helper()
	for range 40 * 20 {
		if fits(r.picture(t)) {
			return
		}
		r.goOn(50 * time.Millisecond)
	}
	t.Fatalf("the screen didn't show %s in 40 seconds. The last line is %s", what, r.line(t))
}

func isTaking(p picture) bool { return p.Page != nil && p.Page.Taking }

// takeOf records a new layer, or whatever the key begins: somebody plays the
// tracks for a time, and presses the space bar a second later.
func (r *layeredRoom) takeOf(t *testing.T, key string, d time.Duration, tracks ...string) {
	t.Helper()
	r.goOn(second)
	r.key(key)
	r.until(t, "a take", isTaking)
	r.plays(d, tracks...)
	r.goOn(second)
	r.key("space")
	r.goOn(second)
}

// songs returns every Song, by its name.
func (r *layeredRoom) songs(t *testing.T) []recording.Song {
	t.Helper()
	var list []recording.Song
	r.api.change(func(a *fakeAPI) {
		for _, each := range a.objects[songsKind] {
			list = append(list, convert[recording.Song](t, each))
		}
	})
	slices.SortFunc(list, func(a, b recording.Song) int { return bornAt(a.Metadata).Compare(bornAt(b.Metadata)) })
	return list
}

// layersIn says in one line what a Song has: each layer with its takes, the chosen
// one with *, and the length of a take in seconds.
func layersIn(song recording.Song) string {
	line := ""
	for _, layer := range song.Spec.Layers {
		line += "| " + layer.Name
		if layer.Muted {
			line += " muted"
		}
		if layer.Soloed {
			line += " solo"
		}
		for _, take := range takesOf(&song, layer.ID) {
			line += " "
			if take.ID == layer.Take {
				line += "*"
			}
			length := "open"
			if take.Frames != nil {
				length = fmt.Sprintf("%.0f", float64(*take.Frames)/48000)
			}
			line += fmt.Sprintf("%d:%.1f+%s", take.Number, float64(take.At)/48000, length)
		}
		line += " "
	}
	return line
}

func (r *layeredRoom) expectSong(t *testing.T, want string) {
	t.Helper()
	songs := r.songs(t)
	if len(songs) != 1 {
		t.Fatalf("there are %d Songs, want 1", len(songs))
	}
	if got := layersIn(songs[0]); got != want {
		t.Errorf("the Song has\n%s\nwant\n%s", got, want)
	}
}

// expectNothingLost checks that a take has each thing that somebody played, in the
// frames in which the recorder saved it.
func (r *layeredRoom) expectNothingLost(t *testing.T) {
	t.Helper()
	const near = 48000 / 10
	for _, stretch := range r.played {
		found := false
		for _, song := range r.songs(t) {
			for _, take := range song.Spec.Takes {
				found = found || take.Recording.UID == stretch.session && slices.Contains(take.Inputs, stretch.track) &&
					take.From <= stretch.from+near && (take.Frames == nil || take.From+*take.Frames >= stretch.to-near)
			}
		}
		if !found {
			t.Errorf("no take has %+v. The Songs are %s", stretch, marshaled(t, r.songs(t)))
		}
	}
}

// expectWrites checks what control wrote since the last call, without what comes
// twice in a row.
func (r *layeredRoom) expectWrites(t *testing.T, want ...string) {
	t.Helper()
	r.network.mu.Lock()
	got := slices.Compact(r.network.writes)
	r.network.writes = nil
	r.network.mu.Unlock()
	if !slices.Equal(got, want) {
		t.Errorf("control wrote %q, want %q", got, want)
	}
}

// linesAfter returns the lines of the screen from one on.
func (r *layeredRoom) linesAfter(t *testing.T, first int) []picture {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	var pictures []picture
	for _, line := range r.lines[first:] {
		var p picture
		if err := json.Unmarshal([]byte(line), &p); err != nil {
			t.Fatal(err)
		}
		pictures = append(pictures, p)
	}
	return pictures
}
