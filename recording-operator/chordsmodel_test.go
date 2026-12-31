package main

import (
	"bufio"
	"math"
	"net/http"
	"slices"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/chordnet"
)

// A net takes more of a processor than all the rest, and helps only when people hear the song
// some seconds after the chord finder.
func TestTheNetRestsWhilePeopleHearThePhoneItself(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newChordRoom(t)
		r.plays(inC)
		r.splitter.says(backingLineDirect)
		reader := r.read(splitterAddress)
		for _, step := range []struct {
			line int
			want bool
		}{{backingLineDirect, false}, {backingLineStarting, true}, {backingLinePlaying, true}, {backingLineLate, true}, {backingLineDirect, false}} {
			r.splitter.says(step.line)
			wait(second)
			r.program.mu.Lock()
			got := r.program.inputs[0].sound.last().ear.(*plainEar).later
			r.program.mu.Unlock()
			if got != step.want {
				t.Errorf("after line %d of the splitter, the net works: %t, want %t", step.line, got, step.want)
			}
		}
		reader.leave()
	})
}

func TestAnEarHearsThatItsSongIsOver(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newChordRoom(t)
		r.splitter.says(backingLinePlaying)
		r.plays(inC, noChord)
		reader := r.read(splitterAddress)
		for _, want := range []bool{false, true} {
			wait(5 * second)
			r.program.mu.Lock()
			if got := r.program.inputs[0].sound.last().ear.(*plainEar).ended; got != want {
				t.Errorf("the ear knows that no more sound comes: %t, want %t", got, want)
			}
			r.program.mu.Unlock()
		}
		reader.leave()
	})
}

func TestWhatTheProgramSaysAboutItsModel(t *testing.T) {
	t.Parallel()
	own, err := chordnet.Own()
	if err != nil {
		t.Fatal(err)
	}
	for name, test := range map[string]struct {
		directory, want string
		logs            int
	}{
		"a good one": {"chordnet/testdata", `{"name":"made-up"}`, 1},
		"its own":    {"", `{"name":"` + own.Name + `"}`, 1},
		"no files":   {"testdata/no-model", `{"name":"` + own.Name + `","failure":"open testdata/no-model: no such file or directory"}`, 2},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				var logs []string
				p := newChordsProgram(t.Context(), tunerWish{inputs: []chordsInput{{"phone", []int{1}, true}}, model: test.directory}, audioAccess{}, nil, func(line string) { logs = append(logs, line) })
				client := &http.Client{Transport: apiservertest.Start(t, p)}
				response, err := client.Get("http://chords/model")
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = response.Body.Close() }()
				line, err := bufio.NewReader(response.Body).ReadString('\n')
				if err != nil || line != test.want+"\n" {
					t.Errorf("the program says %q (%v), want %q", line, err, test.want)
				}
				if p.stop != nil {
					t.Error("the program listens to the phone for somebody who asks about the model")
				}
				if len(logs) != test.logs {
					t.Errorf("the log has %q, want %d lines", logs, test.logs)
				}
				if ear, err := p.inputs[0].sound.newEar(48000); ear == nil || err != nil {
					t.Errorf("the program has no ear: %v", err)
				}
			})
		})
	}
}

func TestAChordFinderThatDoesNotAnswerAboutItsModel(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.cluster.tuners.blocked.Store(true)
		w.findChords(t, findingChords("phone"), usingModel(chordsModelImage))
		w.wait(2 * unreachableAfter)
		expectChords(t, w.recorder(t), conditions.True, reasonChordsReady, "has access", "can't ask it about the model of "+chordsModelImage, "refused")
		w.cluster.tuners.blocked.Store(false)
		w.wait(2 * maxReconnect)
		expectChords(t, w.recorder(t), conditions.True, reasonChordsReady, "uses the model made-up")
	})
}

func TestTheLogSaysHowLongTheModelTookForASong(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		plays []int
		ends  func(*chordReader)
		want  string
	}{
		"the song is over": {[]int{inC, inF, noChord}, func(*chordReader) { wait(12 * second) }, "the end of a song of 8s on phone. No chord sounded in 49% of it."},
		"nobody reads":     {[]int{inC}, func(r *chordReader) { wait(3 * second); r.leave(); wait(chordsPatience + second) }, "the end of a song of 33s on phone. No chord sounded in 0% of it."},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				r := newChordRoom(t)
				r.program.loadModel("chordnet/testdata")
				r.splitter.says(backingLinePlaying)
				r.plays(test.plays...)
				test.ends(r.read(splitterAddress))
				r.mu.Lock()
				defer r.mu.Unlock()
				want := test.want + " Finding its chords took 0.0% of that time, and 0s at most in one go. An answer of the model took 0s on average and 0s at most"
				if !slices.Contains(r.logs, want) {
					t.Errorf("the log has %q, want %q", r.logs, want)
				}
			})
		})
	}
}

// lowPiano plays G, D, Em, and C below middle C, two seconds each, with a bass and a kick. It's as
// quiet as a phone at a third of its volume.
func lowPiano(seconds float64) float64 {
	chords := [][]float64{{55, 59, 50}, {50, 54, 57}, {52, 55, 59}, {48, 52, 55}}
	bass := []float64{31, 38, 40, 36}
	at := int(seconds/2) % len(chords)
	since := math.Mod(seconds, 2)
	strike := math.Mod(since, 0.75)
	tone := func(note, partials, fall float64) (sum float64) {
		for partial := 1.0; partial <= partials; partial++ {
			pitch := partial * 440 * math.Pow(2, (note-69)/12)
			sum += math.Pow(0.5, partial) * math.Sin(2*math.Pi*pitch*seconds) * math.Exp(-fall*strike)
		}
		return sum
	}
	sound := 1.5 * tone(bass[at], 4, 1)
	for _, note := range chords[at] {
		sound += tone(note, 6, 2)
	}
	kick := math.Mod(seconds, 1)
	sound += 2 * math.Exp(-15*kick) * math.Sin(2*math.Pi*50*kick)
	return 0.005 * sound
}

// The program with its own net names all of a song that is low and quiet, as it hears it live.
func TestALowAndQuietSongHasAChordAllTheTime(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newChordRoom(t)
		r.program.loadModel("")
		r.audio.played[phoneLeft], r.audio.played[phoneRight] = &tone{at: lowPiano}, &tone{at: lowPiano}
		r.splitter.says(backingLinePlaying)
		reader := r.read(splitterAddress)
		names := map[string]int{}
		wait(16 * second)
		for range 160 {
			wait(second / 10)
			now := reader.last().Now
			if now == nil {
				t.Fatalf("the line is %+v, want a chord in it", reader.last())
			}
			if now.Sure {
				names[now.Name]++
			}
		}
		for _, name := range []string{"G", "D", "Em", "C"} {
			if got := names[name]; got < 34 || got > 46 {
				t.Errorf("%s sounds for %d tenths of a second of 16 s, want about 40: %v", name, got, names)
			}
		}
	})
}
