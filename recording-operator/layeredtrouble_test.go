package main

// What a song in layers does when something is missing, and what a Recorder
// without spec.layers must not get.

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

func TestARecorderWithoutLayersHasNoneOfIt(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, func(w *world) { w.api.put(mixersKind, reportingMixer()) })
		for _, name := range []string{"enter", "2", "m", "up", "/"} {
			r.hit(keyNamed(name).code)
		}
		r.startSession()
		r.tap()
		wait(2 * second)
		if page := r.picture(t).Page; page != nil {
			t.Errorf("the line has the page %+v, want none", page)
		}
		if r.network.asked[songsKind] || r.network.asked[mixersKind] {
			t.Errorf("control asked for %v, want neither the Songs nor the Mixers", r.network.asked)
		}
		if got := len(r.recorders.player.puts("")); got != 0 {
			t.Errorf("the player got %d requests", got)
		}
		r.expectRecordings(t, 1, 0)
	})
}

// The space bar of the live view needs nothing that a song needs.
func TestTheSpaceBarNeedsNoSong(t *testing.T) {
	t.Parallel()
	without := func(act func(*fakeAPI)) func(*world) { return func(w *world) { act(w.api) } }
	cases := []struct {
		name string
		act  func(*world)
	}{
		{"everything is there", func(*world) {}},
		{"no CRD", without(func(a *fakeAPI) { a.missing[songsKind], a.missing[mixersKind] = true, true })},
		{"no permission", without(func(a *fakeAPI) { a.forbidden[songsKind], a.forbidden[mixersKind] = true, true })},
		{"no answer", without(func(a *fakeAPI) { a.unanswered[songsKind], a.unanswered[mixersKind] = true, true })},
		{"no player", func(w *world) { w.recorders.player.kill() }},
		{"a player that hangs", func(w *world) { w.recorders.player.hangs["/load"] = true }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRoom(t, func(w *world) {
					w.addPhone()
					w.api.put(recordersKind, practice(layering))
					c.act(w)
				})
				wait(second)
				before := time.Now()
				r.tap()
				r.expectRecordings(t, 1, 1)
				if time.Since(before) != 0 {
					t.Error("the session waited for something")
				}
				if got := stored[recording.Recording](t, r.api, recordingsKind, pressedKey[:len(pressedKey)-1]+"3").Spec; got.Song != "" {
					t.Errorf("the session is for the song %q", got.Song)
				}
				wait(2 * second)
				r.saves(1)
				r.expectPicture(t, stateRecording)
				r.tap()
				r.expectRecordings(t, 1, 0)
			})
		})
	}
}

// oldEvening is a session in the archive that no song has.
func oldEvening() recording.Recording {
	born := sessionStart.Add(-24 * time.Hour)
	return tuesdayPractice(func(r *recording.Recording) {
		r.Metadata.CreationTimestamp = &born
		r.Spec.Armed = new(false)
		r.Status = recording.Status{
			StartedAt: &born, EndedAt: new(born.Add(time.Hour)), SampleRate: 44100, Length: "5m0s",
			Snapshot: &recording.Snapshot{
				TakenAt: born, Source: sourceName,
				Tracks:   []recording.Track{{Number: 1, Name: "kick"}, {Number: 3, Name: "overhead-left"}, {Number: 4, Name: "overhead-right"}, {Number: 11, Name: "vocal"}},
				Channels: []recording.Channel{{Number: 1, Name: "kick"}, {Number: 3, Name: "overhead-left"}, {Number: 4, Name: "overhead-right"}, {Number: 11, Name: "vocal"}},
			},
			Archive: recording.Archive{Directory: sessionDirectory, Markers: markersHash(nil)},
		}
	})
}

const oldSounds = `{"sampleRate":44100,"frames":13230000,"sounds":{"kick":{"from":88200,"to":4410000},"vocal":{"from":441000,"to":8820000}}}`

func newOldRoom(t *testing.T, changes ...func(*world)) *layeredRoom {
	t.Helper()
	return newLayeredRoom(t, append([]func(*world){func(w *world) {
		w.api.put(recordingsKind, oldEvening())
		w.api.edit(recordingsKind, recordingKey, func(o object) {
			meta(o)["creationTimestamp"] = sessionStart.Add(-24 * time.Hour).Format(time.RFC3339)
			meta(o)["uid"] = recordingUID
		})
		w.recorders.player.sounds[recordingUID] = oldSounds
	}}, changes...)...)
}

// Nothing is written until somebody changes something.
func TestAnOldSessionOpensAsASong(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newOldRoom(t)
		r.key("enter", "down", "enter")
		r.goOn(second)
		page := r.picture(t).Page
		if page == nil || page.Name != pageSong || len(page.Rows) != 4 || page.Rows[1].Name != "kick" || page.Rows[2].Name != "vocal" {
			t.Fatalf("the page is %+v, want a song with the two inputs that have sound", page)
		}
		load := r.recorders.player.song
		if load == nil || load.SampleRate != 44100 || len(load.Recordings) != 1 || load.Recordings[0].Directory != sessionDirectory || load.Recordings[0].SampleRate != 44100 {
			t.Errorf("the player has %+v, want the files of the archive", load)
		}
		r.expectWrites(t)
		answer, err := r.screen.Get("http://screen/waves?from=0&step=1500&count=100&wave=" + page.Rows[1].Wave)
		if err != nil {
			t.Fatal(err)
		}
		wave, _ := io.ReadAll(answer.Body)
		_ = answer.Body.Close()
		if answer.StatusCode != http.StatusOK || len(wave) == 0 {
			t.Errorf("the wave %s is %s, %d bytes", page.Rows[1].Wave, answer.Status, len(wave))
		}
		r.key("m")
		r.goOn(second)
		r.expectWrites(t, "POST songs")
		r.expectSong(t, "| kick *1:0.0+182 | vocal muted *1:0.0+182 ")
		if got := r.recorders.player.asked; len(got) != 1 {
			t.Errorf("the player was asked %q, want one request", got)
		}
	})
}

func TestAnOldSessionThatNobodyCanRead(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		act   func(*fakePlayer)
		after func(*fakePlayer)
		words string
		rows  int
	}{
		{"not in the archive", func(p *fakePlayer) { p.sounds[recordingUID] = "" }, func(*fakePlayer) {}, "it isn't in the archive", 2},
		{"the player is busy", func(p *fakePlayer) { p.refuses["/sounds"] = http.StatusServiceUnavailable }, func(p *fakePlayer) { delete(p.refuses, "/sounds") }, "the player is busy", 4},
		{"half an answer", func(p *fakePlayer) { p.sounds[recordingUID] = oldSounds[:40] }, func(p *fakePlayer) { p.sounds[recordingUID] = oldSounds }, "the reply was cut off", 4},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newOldRoom(t, func(w *world) { c.act(w.recorders.player) })
				r.key("enter", "down", "enter")
				r.goOn(second)
				r.expectPicture(t, stateReady, c.words)
				r.recorders.player.change(func() { c.after(r.recorders.player) })
				r.goOn(3 * second)
				if rows := r.picture(t).Page.Rows; len(rows) != c.rows {
					t.Errorf("the page has %d rows, want %d: %+v", len(rows), c.rows, rows)
				}
				r.key("esc")
				r.goOn(second)
				r.expectWrites(t)
			})
		})
	}
}

// The key works, and the page says why nothing is recorded.
func TestATakeThatGetsNoRecording(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		act     func(*layeredRoom)
		words   string
		created int
	}{
		{"the API server is away", func(r *layeredRoom) { r.api.server.SetDown(true) }, noAnswer, 0},
		{"a quota", func(r *layeredRoom) { r.api.change(func(a *fakeAPI) { a.overQuota[recordingsKind] = true }) }, "exceeded quota", 0},
		{"somebody else was faster", func(r *layeredRoom) {
			r.api.freeze(true)
			r.api.put(recordingsKind, tuesdayPractice())
		}, "something else is recording", 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newLayeredRoom(t)
				r.key("enter", "enter")
				c.act(r)
				r.key("space")
				said := ""
				for range 25 {
					r.goOn(second)
					if message := r.picture(t).Message; message != "" && message != messageNoAPIServer {
						said = message
						break
					}
				}
				if !strings.Contains(said, c.words) {
					t.Errorf("the page says %q, want it to contain %q", said, c.words)
				}
				if action := r.picture(t).Page.Header.State; action == "Starting" {
					t.Error("the take still waits")
				}
				r.expectRecordings(t, c.created, c.created)
			})
		})
	}
}

// The answer of the create gets lost, and the take starts all the same.
func TestATakeWhoseRecordingHasNoAnswer(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newLayeredRoom(t)
		r.key("enter", "enter")
		r.network.loseAnswers(true)
		r.key("space")
		r.goOn(second)
		r.network.loseAnswers(false)
		r.until(t, "a take", isTaking)
		r.plays(5*second, "kick")
		r.key("space")
		r.goOn(8 * second)
		r.expectSong(t, "| kick *1:0.0+5 ")
		r.expectRecordings(t, 1, 1)
		r.expectNothingLost(t)
	})
}

// The page says that the room isn't saved any more only when that is true.
func TestAnEscThatDidNotArrive(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newLayeredRoom(t)
		r.key("enter")
		r.takeOf(t, "space", 5*second, "kick")
		r.api.server.SetDown(true)
		r.key("esc")
		r.goOn(6 * second)
		r.expectPicture(t, stateRecording, noAnswer)
		r.api.server.SetDown(false)
		r.goOn(40 * second)
		r.expectRecordings(t, 1, 1)
		if page := r.picture(t).Page; page.Header.State != "Between takes" {
			t.Errorf("the header says %q", page.Header.State)
		}
		r.key("esc")
		r.goOn(second)
		r.expectRecordings(t, 1, 0)
	})
}

func TestWhatThePlayerRefuses(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		act   func(*fakePlayer)
		words string
	}{
		{"the song", func(p *fakePlayer) { p.refuses["/load"] = http.StatusBadRequest }, "Can't play this"},
		{"the command", func(p *fakePlayer) { p.refuses["/play"] = http.StatusConflict }, "Can't play this"},
		{"no Sink", func(p *fakePlayer) { p.refuses["/play"] = http.StatusServiceUnavailable }, "You can't hear the layers"},
		{"a song that takes long", func(p *fakePlayer) { p.slow["/load"] = 4 * second }, "took too long to load"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newOldRoom(t, func(w *world) { c.act(w.recorders.player) })
				r.key("enter", "down", "enter")
				r.goOn(second)
				r.key("enter")
				r.goOn(4 * second)
				r.expectPicture(t, stateReady, c.words)
				if state := r.picture(t).Page.Header.State; state != "Ready" {
					t.Errorf("the header says %s, want Ready", state)
				}
			})
		})
	}
}

// A dark room of people who listen would be a surprise, and a page that somebody
// left open lights the room for no reason.
func TestWhenTheScreenOfASongGoesDark(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newOldRoom(t, darkAfterLayers("1m"))
		r.key("enter", "down", "enter")
		wait(second)
		r.key("enter")
		wait(2 * time.Minute)
		r.expectLit(t, stateReady)
		wait(3 * time.Minute)
		r.expectDark(t)
		r.key("up")
		r.expectLit(t, stateReady)
	})
}

func darkAfterLayers(value string) func(*world) {
	return func(w *world) {
		w.api.put(recordersKind, practice(layering, func(r *recording.Recorder) { r.Spec.Screen.DarkAfter = value }))
	}
}

// Somebody takes spec.layers away while a song is open. The take isn't lost, and
// the session goes on as any other one.
func TestLayersGoAwayInTheMiddleOfATake(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newLayeredRoom(t)
		r.key("enter", "space")
		r.until(t, "a take", isTaking)
		r.plays(4*second, "kick")
		r.setRecorder(func(spec object) { delete(spec, "layers") })
		r.goOn(2 * second)
		if page := r.picture(t).Page; page != nil {
			t.Errorf("the page is %+v, want none", page)
		}
		r.expectSong(t, "| kick *1:0.0+4 ")
		r.expectPicture(t, stateRecording)
		r.key("space")
		r.goOn(second)
		r.expectRecordings(t, 1, 0)
	})
}

// The next press wants the opposite of the last one, whatever the mixer says.
func TestAMuteThatTheMixerDidNotDoIsOnThePage(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newLayeredRoom(t)
		r.hit(keyNamed("3").code)
		wait(muteLimit + second)
		r.expectPicture(t, stateReady, "Not sure that worked")
		if row := r.picture(t).Page.Rows[2]; row.Muted {
			t.Errorf("the row is %+v, want what the mixer says", row)
		}
		commands := stored[studio.Mixer](t, r.api, mixersKind, rackKey).Status.Commands.Mute
		if len(commands) != 1 || !commands["11"].Muted {
			t.Errorf("the commands are %+v, want one for the input 11", commands)
		}
	})
}

// What people hear changes with a mute, and what the player has to read doesn't. A
// load in the middle of the music could stop it.
// The screen asks for a wave as soon as a page names it, and it takes a 404 for the
// end of that wave.
func TestAWaveIsKnownWhenAPageNamesIt(t *testing.T) {
	t.Parallel()
	cases := map[string]func(*fakePlayer){
		"the player plays":        func(*fakePlayer) {},
		"the player doesn't load": func(p *fakePlayer) { p.kill() },
	}
	for name, before := range cases {
		t.Run(name, func(t *testing.T) { synctest.Test(t, func(t *testing.T) { expectKnownWaves(t, before) }) })
	}
}

func expectKnownWaves(t *testing.T, before func(*fakePlayer)) {
	t.Helper()
	r := newLayeredRoom(t, func(w *world) { w.api.put(songsKind, harbor()) })
	before(r.recorders.player)
	answers := map[string]int{}
	request, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://screen/screen", nil)
	stream, err := r.screen.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stream.Body.Close() }()
	var reading sync.WaitGroup
	reading.Go(func() {
		for lines := bufio.NewScanner(stream.Body); lines.Scan(); {
			for _, wave := range wavesOf(lines.Bytes()) {
				if answers[wave] != 0 {
					continue
				}
				answer, err := r.screen.Get("http://screen/waves?from=0&step=1500&count=100&wave=" + wave)
				if err != nil {
					continue
				}
				_ = answer.Body.Close()
				answers[wave] = answer.StatusCode
			}
		}
	})
	r.key("enter", "down", "enter")
	r.goOn(second)
	_ = stream.Body.Close()
	reading.Wait()
	if len(answers) == 0 {
		t.Fatal("no page named a wave")
	}
	for wave, status := range answers {
		if status == http.StatusNotFound {
			t.Errorf("the wave %s is %d on the page that names it first", wave, status)
		}
	}
}

// wavesOf returns the waves that a line of GET /screen names.
func wavesOf(line []byte) []string {
	var shown picture
	if json.Unmarshal(line, &shown) != nil || shown.Page == nil {
		return nil
	}
	var waves []string
	for _, row := range shown.Page.Rows {
		if row.Wave != "" {
			waves = append(waves, row.Wave)
		}
	}
	return waves
}

func TestAMuteOfALayerIsNoNewSongForThePlayer(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newOldRoom(t)
		r.key("enter", "down", "enter")
		r.goOn(second)
		r.key("enter")
		r.goOn(second)
		loads, mixes := len(r.recorders.player.puts("/load")), len(r.recorders.player.puts("/mix"))
		r.key("m", "s", "up", "m", "f", "m")
		r.goOn(2 * second)
		if got := len(r.recorders.player.puts("/load")); got != loads {
			t.Errorf("the player got %d songs, want %d", got, loads)
		}
		if got := len(r.recorders.player.puts("/mix")); got == mixes {
			t.Error("the player got no mix")
		}
		if run := r.recorders.player.run; run == nil || r.recorders.player.ended {
			t.Error("the song doesn't play any more")
		}
	})
}

// The recorder or the session ends in the middle of a take. What was saved until
// then is a take.
func TestTheRoomIsNotSavedAnyMoreInTheMiddleOfATake(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		act  func(r *layeredRoom, key string)
		// message is on the page while somebody still plays.
		message string
		want    string
	}{
		{"the recorder starts again", func(r *layeredRoom, _ string) { r.recorders.say(lineConnecting) }, "", "| kick *1:0.0+9 "},
		{"kubectl ends the session", func(r *layeredRoom, key string) {
			r.api.edit(recordingsKind, key, func(o object) { o["spec"].(object)["armed"] = false })
		}, "The recording stopped during your take", "| kick *1:0.0+5 "},
		{"kubectl deletes the Song", func(r *layeredRoom, key string) { r.api.remove(songsKind, key) }, "", "| kick *1:0.0+9 "},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newLayeredRoom(t)
				r.key("enter", "space")
				r.until(t, "a take", isTaking)
				r.plays(5*second, "kick")
				c.act(r, namespace+"/"+r.songs(t)[0].Metadata.Name)
				r.plays(4*second, "kick")
				if message := r.picture(t).Message; message != c.message {
					t.Errorf("the message is %q, want %q", message, c.message)
				}
				r.key("space")
				r.goOn(2 * second)
				r.expectSong(t, c.want)
			})
		})
	}
}

// Somebody with kubectl and somebody at the keyboard change the same Song.
func TestKubectlChangesTheOpenSong(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newLayeredRoom(t)
		r.key("enter")
		r.takeOf(t, "space", 5*second, "kick")
		r.api.edit(songsKind, namespace+"/"+r.songs(t)[0].Metadata.Name, func(o object) { o["spec"].(object)["title"] = "Harbor Lights" })
		r.key("m")
		r.goOn(second)
		if fact := r.picture(t).Page.Header.Fact; fact != "Harbor Lights, 21 December" {
			t.Errorf("the header says %q", fact)
		}
		r.expectSong(t, "| kick muted *1:0.0+5 ")
	})
}
