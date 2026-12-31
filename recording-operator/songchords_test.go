package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/recording-operator/recording"
)

const finderAddress = "music.practice-chords:8080"

// takenSong has a guitar with two takes, a bass, and a vocal in a session that is still running.
func takenSong(changes ...func(*recording.Song)) recording.Song {
	song := aNewSong()
	take := func(id, layer string, from int64, inputs ...string) recording.Take {
		return recording.Take{ID: id, Number: 1, Layer: layer, Inputs: inputs, From: from, Frames: new(int64(480000)), Recording: recording.TakeRecording{Name: "a", UID: recordingUID}}
	}
	song.Spec.Grid = &recording.Grid{BeatsPerMinute: 96}
	song.Spec.Layers = []recording.Layer{{ID: "l1", Name: "guitar", Take: "t2"}, {ID: "l2", Name: "bass", Take: "t3"}, {ID: "l3", Name: "vocal", Take: "t4"}}
	song.Spec.Takes = []recording.Take{take("t1", "l1", 96000, "guitar"), take("t2", "l1", 960000, "guitar", "talkback"), take("t3", "l2", 1920000, "bass"), take("t4", "l3", 2880000, "vocal")}
	song.Status.Recordings = []recording.SongRecording{{Name: "a", UID: recordingUID, SampleRate: 48000}}
	for _, change := range changes {
		change(&song)
	}
	return song
}

func isChordTrack(name string) bool { return name == "guitar" || name == "bass" }

func ofTake(id string, change func(*recording.Take)) func(*recording.Song) {
	return func(s *recording.Song) { change(s.Take(id)) }
}

func TestTheTakesWhoseChordsNobodyKnows(t *testing.T) {
	t.Parallel()
	found := func(takes ...string) func(*recording.Song) {
		return func(s *recording.Song) {
			for _, take := range takes {
				s.Status.Chords = append(s.Status.Chords, recording.TakeChords{Take: take, Inputs: s.Take(take).Inputs[:1]})
			}
		}
	}
	for name, test := range map[string]struct {
		change func(*recording.Song)
		want   string
	}{
		"the newest take of the first layer comes first": {func(*recording.Song) {}, "t2 t1 t3"},
		"a take that has an entry":                       {found("t2", "t3"), "t1"},
		"a take with another input since then":           {func(s *recording.Song) { found("t2", "t3")(s); s.Take("t2").Inputs = []string{"bass"} }, "t2 t1"},
		"a muted layer":                                  {func(s *recording.Song) { s.Spec.Layers[1].Muted = true }, "t2 t1 t3"},
		"a deleted layer":                                {func(s *recording.Song) { s.Spec.Layers[0].Deleted = true }, "t3"},
		"a take that somebody threw away":                {ofTake("t1", func(t *recording.Take) { t.ThrownAway = true }), "t2 t3"},
		"a take that somebody still plays":               {ofTake("t3", func(t *recording.Take) { t.Frames, t.From = nil, 9600000 }), "t2 t1"},
		"files that are in the archive": {func(s *recording.Song) {
			s.Status.Recordings[0].Archive = &recording.SongArchive{ClaimName: "a", Directory: "b"}
		}, ""},
		"a session whose rate nobody knows": {func(s *recording.Song) { s.Status.Recordings[0].SampleRate = 0 }, ""},
		"a session that is gone":            {func(s *recording.Song) { s.Status.Recordings = nil }, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var got []string
			for _, each := range takesToHear([]recording.Song{takenSong(test.change)}, isChordTrack) {
				got = append(got, each.take)
			}
			if strings.Join(got, " ") != test.want {
				t.Errorf("the takes are %q, want %q", got, test.want)
			}
		})
	}
}

// The finder gets the inputs that it is there for, and the beats in frames of the files.
func TestWhatTheFinderHearsAboutATake(t *testing.T) {
	t.Parallel()
	late := func(s *recording.Song) { s.Take("t2").At = 60000 }
	const take = "frames=480000&from=960000&rate=48000&recording=" + recordingUID + "&track=guitar"
	for name, test := range map[string]struct {
		change func(*recording.Song)
		want   string
	}{
		"beat 1 at the start of the take": {func(*recording.Song) {}, "beat=960000&beatFrames=30000&beats=4&" + take},
		"a take from the third beat on":   {late, "beat=900000&beatFrames=30000&beats=4&" + take},
		"another tempo of the click now":  {func(s *recording.Song) { s.Spec.Click.BeatsPerMinute = 120 }, "beat=960000&beatFrames=30000&beats=4&" + take},
		"no tempo":                        {func(s *recording.Song) { s.Spec.Grid = nil }, take},
		"no click":                        {func(s *recording.Song) { s.Spec.Click = nil }, take},
		"a take with a break":             {ofTake("t2", func(t *recording.Take) { t.Breaks = []recording.Break{{From: 970000, At: 70000}} }), take},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got := takesToHear([]recording.Song{takenSong(test.change)}, isChordTrack)[0].question.query().Encode()
			if got != test.want {
				t.Errorf("the question is\n%s\nwant\n%s", got, test.want)
			}
			query, _ := url.ParseQuery(got)
			if read, err := readTakeQuestion(query); err != nil || read.query().Encode() != got {
				t.Errorf("the finder reads %+v (%v)", read, err)
			}
		})
	}
}

// chordDesk has the part of control that asks for chords, a Song, and a finder that says what
// the test wants.
type chordDesk struct {
	*songDesk
	asker *chordAsker
	mu    sync.Mutex
	// answers has the status or the chords for each request, and the last one counts from there on.
	answers []string
	asked   []time.Time
}

func newChordDesk(t *testing.T, answers ...string) *chordDesk {
	t.Helper()
	d := &chordDesk{songDesk: withSong(t), answers: answers}
	d.api.edit(songsKind, writtenKey, func(s object) {
		body, _ := json.Marshal(takenSong())
		var next object
		_ = json.Unmarshal(body, &next)
		s["spec"], s["status"] = next["spec"], next["status"]
	})
	ctx, cancel := context.WithCancel(t.Context())
	var running sync.WaitGroup
	d.asker = newChordAsker(ctx, &running, apiservertest.Start(t, http.HandlerFunc(d.find)), apiclient.New(apiservertest.Host, &http.Client{Transport: d.network}, ""), namespace, func() {}, func(line string) { t.Log(line) })
	t.Cleanup(func() { cancel(); running.Wait() })
	return d
}

func (d *chordDesk) find(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	answer := d.answers[min(len(d.asked), len(d.answers)-1)]
	d.asked = append(d.asked, time.Now())
	switch answer {
	case "missing":
		http.Error(w, "no such file", http.StatusNotFound)
	case "busy":
		http.Error(w, "it doesn't have all of the audio", http.StatusServiceUnavailable)
	default:
		_, _ = io.WriteString(w, answer)
	}
}

// turns acts as the loop of control for a while.
func (d *chordDesk) turns(t *testing.T, address string, lasts time.Duration) {
	t.Helper()
	for range int(lasts / time.Second) {
		d.asker.ask(address, takesToHear([]recording.Song{d.stored(t)}, isChordTrack))
		wait(time.Second)
	}
}

func (d *chordDesk) takesWithChords(t *testing.T) string {
	t.Helper()
	var all []string
	for _, each := range d.stored(t).Status.Chords {
		names := []string{}
		for _, chord := range each.Chords {
			names = append(names, chord.Name)
		}
		all = append(all, fmt.Sprintf("%s:%s", each.Take, strings.Join(names, " ")))
	}
	slices.Sort(all)
	return strings.Join(all, ", ")
}

const oneChord = `{"chords":[{"name":"Am","from":960000,"frames":48000}]}`

func TestTheChordsOfATakeGoIntoItsSong(t *testing.T) {
	t.Parallel()
	const all = "t1:Am, t2:Am, t3:Am"
	for name, test := range map[string]struct {
		answers []string
		address string
		lasts   time.Duration
		want    string
		// asked is how often control asks.
		asked int
	}{
		"each one once":                     {[]string{oneChord}, finderAddress, time.Hour, all, 3},
		"a take without any":                {[]string{`{"chords":[]}`, oneChord}, finderAddress, time.Hour, "t1:Am, t2:, t3:Am", 3},
		"files that are gone":               {[]string{"missing", oneChord}, finderAddress, time.Hour, "t1:Am, t3:Am", 3},
		"a file that isn't whole yet":       {[]string{"busy", oneChord}, finderAddress, 10 * time.Second, all, 4},
		"a file that is never whole":        {[]string{"busy", "busy", "busy", "busy", "busy", "busy", "busy", "busy", oneChord}, finderAddress, time.Hour, "t1:Am, t3:Am", mostAsked + 2},
		"half an answer":                    {[]string{oneChord[:30], oneChord}, finderAddress, 10 * time.Second, all, 4},
		"no chord finder":                   {[]string{oneChord}, "", time.Hour, "", 0},
		"another answer than a list, a 200": {[]string{"it works", oneChord}, finderAddress, 10 * time.Second, all, 4},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				d := newChordDesk(t, test.answers...)
				before := d.stored(t)
				d.turns(t, test.address, test.lasts)
				if got := d.takesWithChords(t); got != test.want || len(d.asked) != test.asked {
					t.Errorf("the Song has %q after %d questions, want %q after %d", got, len(d.asked), test.want, test.asked)
				}
				after := d.stored(t)
				if after.Metadata.Generation != before.Metadata.Generation || len(after.Status.Recordings) != 1 {
					t.Errorf("the Song is %+v, want no other change", after)
				}
			})
		})
	}
}

// A finder that comes later, or that starts again at another address, hears what is missing.
func TestAChordFinderThatComesLater(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := newChordDesk(t, "missing", "missing", "missing", oneChord)
		d.turns(t, "", time.Minute)
		d.turns(t, finderAddress, time.Minute)
		if got := d.takesWithChords(t); got != "" || len(d.asked) != 3 {
			t.Fatalf("the Song has %q after %d questions", got, len(d.asked))
		}
		d.turns(t, "music.practice-chords-2:8080", time.Minute)
		if got := d.takesWithChords(t); got != "t1:Am, t2:Am, t3:Am" {
			t.Errorf("the Song has %q, want the chords of all takes", got)
		}
	})
}

func TestTheAPIServerRefusesTheChords(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		during func(d *chordDesk)
		after  func(d *chordDesk)
		want   string
	}{
		"it is away for a while": {func(d *chordDesk) { d.network.fail(io.ErrUnexpectedEOF) }, func(d *chordDesk) { d.network.fail(nil) }, "t1:Am, t2:Am, t3:Am"},
		"its answers get lost":   {func(d *chordDesk) { d.network.loseAnswers(true) }, func(d *chordDesk) { d.network.loseAnswers(false) }, "t1:Am, t2:Am, t3:Am"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				d := newChordDesk(t, oneChord)
				test.during(d)
				d.turns(t, finderAddress, 20*time.Second)
				test.after(d)
				d.turns(t, finderAddress, 2*time.Minute)
				if got := d.takesWithChords(t); got != test.want {
					t.Errorf("the Song has %q, want %q", got, test.want)
				}
			})
		})
	}
}

// A finder that is fast has the chords before the take is in its Song.
func TestTheChordsWaitForTheirTake(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := newChordDesk(t, oneChord)
		whole := d.stored(t)
		d.api.edit(songsKind, writtenKey, func(s object) {
			takes := s["spec"].(object)["takes"].([]any)
			s["spec"].(object)["takes"] = takes[:1]
		})
		d.asker.ask(finderAddress, takesToHear([]recording.Song{whole}, isChordTrack))
		wait(3 * time.Second)
		if got := d.takesWithChords(t); got != "" {
			t.Fatalf("the Song has %q before the take is there", got)
		}
		d.api.edit(songsKind, writtenKey, func(s object) { s["spec"] = clone(whole)["spec"] })
		wait(10 * time.Second)
		if got := d.takesWithChords(t); got != "t2:Am" {
			t.Errorf("the Song has %q, want the chords of t2", got)
		}
	})
}

// Somebody presses esc right after the last take, and the archive has the session while the finder
// still hears it.
func TestTheArchiveIsFasterThanTheChords(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := newChordDesk(t, "busy", oneChord)
		d.turns(t, finderAddress, time.Second)
		d.api.edit(songsKind, writtenKey, func(s object) {
			s["status"].(object)["recordings"].([]any)[0].(object)["archive"] = object{"claimName": "a", "directory": "b"}
		})
		d.asker.ask(finderAddress, takesToHear([]recording.Song{d.stored(t)}, isChordTrack))
		if waits := d.asker.hearing(writtenName); !waits["t2"] {
			t.Errorf("the takes %v wait for their chords, want t2", waits)
		}
		d.turns(t, finderAddress, time.Minute)
		if got := d.takesWithChords(t); got != "t2:Am" {
			t.Fatalf("the Song has %q, want the chords of t2 alone", got)
		}
		if heard := d.stored(t).Status.Chords[0].Inputs; !slices.Equal(heard, []string{"guitar"}) {
			t.Errorf("the chords are of %q, want the guitar", heard)
		}
	})
}

// A slow machine needs longer for one long take than control waits. The other takes get their
// chords all the same, and control gives the long one up at some time.
func TestATakeThatTheFinderNeverFinishes(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := newChordDesk(t, oneChord)
		long := 0
		d.asker.transport = slowFinder(func(r *http.Request) (*http.Response, error) {
			if r.URL.Query().Get("from") == "960000" { // t2, the first one that control asks about
				long++
				select {
				case <-r.Context().Done():
					return nil, r.Context().Err()
				case <-time.After(chordsAnswer + time.Minute):
				}
			}
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(strings.Replace(oneChord, "960000", r.URL.Query().Get("from"), 1)))}, nil
		})
		d.turns(t, finderAddress, time.Hour/2)
		if got := d.takesWithChords(t); got != "t1:Am, t3:Am" {
			t.Errorf("the Song has %q after half an hour, want the chords of the other takes", got)
		}
		if long != mostSlow {
			t.Errorf("control asked %d times about the long take, want %d", long, mostSlow)
		}
		waits := d.asker.hearing(writtenName)
		if len(waits) > 0 {
			t.Errorf("the takes %v still wait for their chords", waits)
		}
		song := d.stored(t)
		layer, _ := song.Chords(func([]string) bool { return true }, func(take *recording.Take) bool { return waits[take.ID] })
		if layer.Name != "bass" {
			t.Errorf("the chords come from %q, want the bass below the guitar without any", layer.Name)
		}
	})
}

type slowFinder func(*http.Request) (*http.Response, error)

// RoundTrip is the finder.
func (f slowFinder) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Somebody gives the take another input while the finder still hears the one before.
func TestATakeGetsAnotherInputInTheMiddle(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := newChordDesk(t, "busy", oneChord)
		d.turns(t, finderAddress, time.Second)
		d.api.edit(songsKind, writtenKey, func(s object) {
			for _, take := range s["spec"].(object)["takes"].([]any) {
				if take := take.(object); take["id"] == "t2" {
					take["inputs"] = []any{"bass"}
				}
			}
		})
		d.turns(t, finderAddress, time.Minute)
		song := d.stored(t)
		if found := song.ChordsOf(song.Take("t2")); found == nil || !slices.Equal(found.Inputs, []string{"bass"}) {
			t.Errorf("the chords of t2 are %+v, want those of the bass", found)
		}
	})
}

// A take that the API server refuses keeps no other one from its chords.
func TestTheAPIServerNeverTakesTheChords(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := newChordDesk(t, oneChord)
		d.network.refuse("songs")
		d.turns(t, finderAddress, 5*time.Second)
		if len(d.asked) != 3 {
			t.Errorf("control asked %d times, want once for each take", len(d.asked))
		}
	})
}

// The operator writes the other half of the status at the same moment.
func TestTheOperatorAndControlWriteTheStatusTogether(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := newChordDesk(t, oneChord)
		d.asker.ask(finderAddress, takesToHear([]recording.Song{d.stored(t)}, isChordTrack))
		d.api.edit(songsKind, writtenKey, func(s object) {
			s["status"].(object)["recordings"].([]any)[0].(object)["frames"] = 9600000
		})
		d.turns(t, finderAddress, time.Minute)
		song := d.stored(t)
		if d.takesWithChords(t) != "t1:Am, t2:Am, t3:Am" || song.Status.Recordings[0].Frames != 9600000 {
			t.Errorf("the status is %+v, want both", song.Status)
		}
	})
}
