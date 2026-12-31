package main

// The connection of control to the chord finder, against a fake
// of that program.

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

const chordsAddress = "practice-chords-1:8080"

func isChords(address string) bool { return strings.Contains(address, "-chords-") }

// serveChords ends the connection while there is no such program.
func (f *fakeRecorders) serveChords(w http.ResponseWriter, r *http.Request) {
	for r.Context().Err() == nil {
		f.mu.Lock()
		says, changed := f.chords, f.changed
		f.chordsAsked = r.URL.RequestURI()
		f.mu.Unlock()
		if says == nil {
			panic(http.ErrAbortHandler)
		}
		_, _ = fmt.Fprintln(w, says())
		w.(http.Flusher).Flush()
		select {
		case <-changed:
		case <-time.After(time.Second):
		case <-r.Context().Done():
		}
	}
}

// The Rust program writes these lines in its own test.
func TestTheLinesOfTheChordFinder(t *testing.T) {
	body, err := os.ReadFile("recorder/testdata/chords-state.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	const at = 1798671600000000000
	want := []string{
		"phone: Am true from -1.8, F true at 0.2, G true from -3.8 to -1.8, beat 0.5; guitar: beat 0",
		"phone: F false from 0.2, beat 0; guitar: C false at 3, beat 0",
		"phone: beat 0; guitar: beat 0",
	}
	var got []string
	for text := range strings.Lines(string(body)) {
		line, err := readChordLine([]byte(text))
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, spelled(line, at))
	}
	if !slices.Equal(got, want) {
		t.Errorf("control reads\n%q, want\n%q", got, want)
	}
}

// spelled says everything of a line, with the times in seconds after at.
func spelled(line chordLine, at int64) string {
	seconds := func(time int64) float64 { return float64(time-at) / 1e9 }
	inputs := make([]string, len(line.Inputs))
	for n, input := range line.Inputs {
		var parts []string
		if now := input.Now; now != nil {
			parts = append(parts, fmt.Sprintf("%s %t from %g", now.Name, now.Sure, seconds(now.From)))
		}
		if next := input.Next; next != nil {
			parts = append(parts, fmt.Sprintf("%s %t at %g", next.Name, next.Sure, seconds(next.At)))
		}
		for _, heard := range input.Heard {
			parts = append(parts, fmt.Sprintf("%s %t from %g to %g", heard.Name, heard.Sure, seconds(heard.From), seconds(heard.To)))
		}
		parts = append(parts, fmt.Sprintf("beat %g", float64(input.Beat)/1e9))
		inputs[n] = input.Name + ": " + strings.Join(parts, ", ")
	}
	return strings.Join(inputs, "; ")
}

// hears has the program say these lines from now on. ahead is how much its clock is ahead
// of the one of control.
func (r *room) hears(ahead time.Duration, line func(at func(seconds float64) int64) object) {
	begins := time.Now()
	at := func(seconds float64) int64 {
		return begins.Add(ahead + time.Duration(seconds*float64(time.Second))).UnixNano()
	}
	r.recorders.change(func() {
		r.recorders.chords = func() string {
			phone := line(at)
			phone["name"] = "phone"
			text, _ := json.Marshal(object{"time": time.Now().Add(ahead).UnixNano(), "inputs": []any{phone}})
			return string(text)
		}
	})
	wait(100 * time.Millisecond)
}

func newRoomWithChords(t *testing.T) *room {
	t.Helper()
	r := newClockRoom(t, func(w *world) {
		w.addSynth()
		w.api.edit(recordersKind, practiceKey, func(r object) { r["spec"].(object)["chords"] = object{"inputs": []any{"phone"}} })
	})
	r.hears(0, func(func(float64) int64) object { return object{} })
	r.api.edit(recordersKind, practiceKey, func(o object) { o["status"].(object)["chordsAddress"] = chordsAddress })
	synctest.Wait()
	return r
}

func amThenF(at func(float64) int64) object {
	return object{
		"beat":  500000000,
		"now":   object{"name": "Am", "from": at(-0.5), "sure": true},
		"next":  object{"name": "F", "at": at(1.5), "sure": true},
		"heard": []any{object{"name": "G", "from": at(-4.5), "to": at(-2.5), "sure": true}, object{"name": "C", "from": at(-2.5), "to": at(-0.5), "sure": true}},
	}
}

func (r *room) songLine(t *testing.T) string {
	t.Helper()
	drawn := r.picture(t)
	if drawn.Page == nil || drawn.Page.Loop == nil {
		return "nothing"
	}
	line := loopLine(drawn.Page.Loop)
	if from := drawn.Page.Loop.From; from != nil {
		line += fmt.Sprintf(" until %.1f s", (*drawn.Page.Loop.Until-drawn.Now)/1000)
	}
	return line
}

func TestControlHearsTheChordsOfASong(t *testing.T) {
	t.Parallel()
	for name, ahead := range map[string]time.Duration{"the same machine": 0, "a clock that is ahead": time.Hour, "a clock that is behind": -3 * time.Second} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				r := newRoomWithChords(t)
				if got := r.songLine(t); got != "nothing" {
					t.Errorf("while nothing sounds, the line is %q", got)
				}
				r.hears(ahead, func(func(float64) int64) object { return object{} })
				wait(2*clockWindow + second)
				r.hears(ahead, amThenF)
				if got, want := r.songLine(t), "G|C|>Am|+F until 1.5 s"; got != want {
					t.Errorf("the line is %q, want %q", got, want)
				}
			})
		})
	}
}

// Nothing on the page stays that nobody can know any more, and nothing else on it notices.
func TestTheChordFinderFails(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		do   func(r *room)
		want string
	}{
		"it is gone": {func(r *room) {
			r.recorders.change(func() { r.recorders.chords = nil })
			wait(songRests)
		}, "nothing"},
		"it says nonsense": {func(r *room) {
			r.recorders.change(func() { r.recorders.chords = func() string { return "{" } })
			wait(songRests)
		}, "nothing"},
		"a line has no time": {func(r *room) {
			r.recorders.change(func() { r.recorders.chords = func() string { return `{"inputs":[{"name":"phone"}]}` } })
			wait(songRests)
		}, "nothing"},
		"its address is gone": {func(r *room) {
			r.api.edit(recordersKind, practiceKey, func(o object) { delete(o["status"].(object), "chordsAddress") })
		}, "nothing"},
		"a name that is no chord": {func(r *room) {
			r.hears(0, func(at func(float64) int64) object {
				line := amThenF(at)
				line["now"].(object)["name"], line["next"].(object)["name"] = "H7", "?"
				return line
			})
		}, "G|C|>Am|?"},
		"it isn't sure": {func(r *room) {
			r.hears(0, func(at func(float64) int64) object {
				line := amThenF(at)
				line["next"].(object)["sure"] = false
				line["heard"].([]any)[1].(object)["sure"] = false
				return line
			})
		}, "?|G|>Am|?"},
		"the song is over": {func(r *room) {
			r.hears(0, func(at func(float64) int64) object {
				line := amThenF(at)
				delete(line, "now")
				delete(line, "next")
				return line
			})
			wait(songRests)
		}, "nothing"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				r := newRoomWithChords(t)
				r.hears(0, amThenF)
				before := r.picture(t)
				c.do(r)
				wait(second)
				if got := r.songLine(t); got != c.want {
					t.Errorf("the line is %q, want %q", got, c.want)
				}
				if after := r.picture(t); after.State != before.State || after.Message != before.Message {
					t.Errorf("the page says %s and %q, want %s and %q", after.State, after.Message, before.State, before.Message)
				}
			})
		})
	}
}

// The program needs the address of the splitter to know when the player hears a song. It has
// what it heard also for the next connection, so nobody sees that there is another one.
// The finder's own test reads the two questions of the example.
func TestAnotherConnectionToTheChordFinder(t *testing.T) {
	t.Parallel()
	splitter := func(address string) func(r *room) {
		return func(r *room) {
			r.api.edit(recordersKind, practiceKey, func(o object) { o["status"].(object)["splitterAddress"] = address })
		}
	}
	example, err := os.ReadFile("recorder/testdata/chords-questions.txt")
	if err != nil {
		t.Fatal(err)
	}
	questions := strings.Fields(string(example))
	for name, c := range map[string]struct {
		do   func(r *room)
		asks string
	}{
		"nothing happens":        {func(*room) {}, "/state"},
		"a splitter comes":       {splitter("10.42.0.31:8080"), questions[0]},
		"a splitter with IPv6":   {splitter("[2001:db8::7]:8080"), questions[1]},
		"a splitter has no port": {splitter("fd00::1&x"), "/state?splitter=fd00%3A%3A1%26x"},
		"the connection breaks": {func(r *room) {
			says := r.recorders.chords
			r.recorders.change(func() { r.recorders.chords = nil })
			wait(100 * time.Millisecond)
			r.recorders.change(func() { r.recorders.chords = says })
		}, "/state"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				r := newRoomWithChords(t)
				r.hears(0, amThenF)
				r.mu.Lock()
				shown := len(r.lines)
				r.mu.Unlock()
				c.do(r)
				wait(1300 * time.Millisecond)
				r.recorders.mu.Lock()
				asks := r.recorders.chordsAsked
				r.recorders.mu.Unlock()
				if asks != c.asks {
					t.Errorf("control asks for %s, want %s", asks, c.asks)
				}
				r.mu.Lock()
				defer r.mu.Unlock()
				for _, line := range r.lines[shown:] {
					var drawn picture
					if err := json.Unmarshal([]byte(line), &drawn); err != nil {
						t.Fatal(err)
					}
					if got, want := loopLine(drawn.Page.Loop), "G|C|>Am|+F"; got != want {
						t.Errorf("a line says %q, want %q", got, want)
					}
				}
			})
		})
	}
}

func TestTheFormOfASong(t *testing.T) {
	t.Parallel()
	form := func(change func(form object)) func(at func(float64) int64) object {
		return func(at func(float64) int64) object {
			line, chords := amThenF(at), []any{}
			for index, name := range []string{"Am", "F", "C", "G"} {
				chords = append(chords, object{"name": name, "beat": 4 * index})
			}
			line["form"] = object{"beats": 16, "meter": 4, "began": at(-0.5), "chords": chords}
			change(line["form"].(object))
			return line
		}
	}
	const without = "G|C|>Am|+F until 1.5 s"
	for name, c := range map[string]struct {
		change func(form object)
		want   string
	}{
		"four bars":                 {func(object) {}, ">Am|+F|C|G until 1.5 s"},
		"a chord on the third beat": {func(f object) { f["chords"].([]any)[3].(object)["beat"] = 10 }, ">Am|+F|C G|G until 1.5 s"},
		"a meter of 3":              {func(f object) { f["meter"] = 3 }, without},
		"no chords":                 {func(f object) { f["chords"] = []any{} }, without},
		"a chord after the end":     {func(f object) { f["chords"].([]any)[3].(object)["beat"] = 16 }, without},
		"a meter that no music has": {func(f object) { f["meter"], f["beats"] = math.MaxInt64, math.MaxInt64 }, without},
		"beats without an end":      {func(f object) { f["beats"] = math.MaxInt64 - 3 }, without},
		"a name that is no chord":   {func(f object) { f["chords"].([]any)[3].(object)["name"] = "?" }, without},
		"more bars than a loop":     {func(f object) { f["beats"] = 4 * (longestLoop + 1) }, without},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				r := newRoomWithChords(t)
				r.hears(0, form(c.change))
				if got := r.songLine(t); got != c.want {
					t.Errorf("the line is %q, want %q", got, c.want)
				}
			})
		})
	}
}

// The times are new with each line, and the screen counts by itself. A line that says the same
// again must not go out at once each time.
func TestTheTimesOfAChordWaitForTheNextLine(t *testing.T) {
	t.Parallel()
	p := picture{Page: &picturedPage{Loop: &picturedLoop{Bars: [][]string{{"Am"}}, From: new(1.), Until: new(2.)}}}
	if steady := p.steady().Page.Loop; steady.From != nil || steady.Until != nil || len(steady.Bars) != 1 {
		t.Errorf("the steady part of the line is %+v", steady)
	}
	if p.Page.Loop.From == nil {
		t.Error("the picture lost its times")
	}
}
