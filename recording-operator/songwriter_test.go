package main

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/recording-operator/recording"
)

const (
	writtenName = "practice-2026-12-28-200100"
	writtenKey  = namespace + "/" + writtenName
)

// songDesk has the writer of the Songs and the API server behind it. The watch
// shows a Song only when the test says so.
type songDesk struct {
	api     *fakeAPI
	network *fakeNetwork
	writer  *songWriter
	end     func()

	mu   sync.Mutex
	logs []string
}

func newSongDesk(t *testing.T) *songDesk {
	t.Helper()
	d := &songDesk{api: startFakeAPI(t)}
	d.network = &fakeNetwork{server: d.api.server}
	ctx, cancel := context.WithCancel(t.Context())
	var running sync.WaitGroup
	d.writer = newSongWriter(ctx, &running, apiclient.New(apiservertest.Host, &http.Client{Transport: d.network}, ""), namespace, func() {}, func(line string) {
		d.mu.Lock()
		defer d.mu.Unlock()
		d.logs = append(d.logs, line)
	})
	d.end = func() {
		cancel()
		running.Wait()
	}
	t.Cleanup(d.end)
	return d
}

// aNewSong has a guitar and a click of 96.
func aNewSong() recording.Song {
	return recording.Song{Metadata: recording.Metadata{Name: writtenName}, Spec: recording.SongSpec{
		Recorder: recorderName, SampleRate: 48000,
		Click:  &recording.Click{BeatsPerMinute: 96, Beats: 4, Unit: 4, CountInBars: 1},
		Layers: []recording.Layer{{ID: "l1", Name: "guitar"}},
	}}
}

// withSong has a Song that the watch shows.
func withSong(t *testing.T) *songDesk {
	t.Helper()
	d := newSongDesk(t)
	d.create(aNewSong())
	synctest.Wait()
	d.watch(t)
	return d
}

// editLimit is how long a key has. A take has no limit.
const editLimit = 5 * time.Second

func (d *songDesk) create(song recording.Song) {
	d.writer.create(1, song, time.Now().Add(editLimit))
}

func (d *songDesk) edit(change func(*recording.SongSpec)) {
	d.writer.edit(2, writtenName, "", time.Now().Add(editLimit), change)
}

func (d *songDesk) editTake(change func(*recording.SongSpec)) {
	d.writer.edit(3, writtenName, "", time.Time{}, change)
}

func (d *songDesk) stored(t *testing.T) recording.Song {
	t.Helper()
	return stored[recording.Song](t, d.api, songsKind, writtenKey)
}

func (d *songDesk) watch(t *testing.T) {
	t.Helper()
	d.writer.see([]recording.Song{d.stored(t)})
}

func tempo(beats float64) func(*recording.SongSpec) {
	return func(s *recording.SongSpec) { s.Click.BeatsPerMinute = beats }
}

func titled(title string) func(*recording.SongSpec) {
	return func(s *recording.SongSpec) { s.Title = title }
}

// takes adds a take, and would add it twice when it is made twice.
func takes(id string) func(*recording.SongSpec) {
	return func(s *recording.SongSpec) {
		s.Takes = append(s.Takes, recording.Take{ID: id, Number: len(s.Takes) + 1, Layer: "l1", Inputs: []string{"guitar"}, Recording: recording.TakeRecording{Name: "a", UID: "5b0e"}})
	}
}

// describe is a Song as "title 96 [t1 t2]".
func describe(song *recording.Song) string {
	if song == nil {
		return "nothing"
	}
	var ids []string
	for _, each := range song.Spec.Takes {
		ids = append(ids, each.ID)
	}
	return fmt.Sprintf("%s %v %v", song.Spec.Title, song.Spec.Click.BeatsPerMinute, ids)
}

// expect compares what control shows and what the API server has.
func (d *songDesk) expect(t *testing.T, shown, held string) {
	t.Helper()
	if got := describe(d.writer.song(writtenName)); got != shown {
		t.Errorf("control shows %q, want %q", got, shown)
	}
	got := "nothing"
	if d.api.exists(songsKind, writtenKey) {
		song := d.stored(t)
		got = describe(&song)
	}
	if got != held {
		t.Errorf("the API server has %q, want %q", got, held)
	}
}

// expectFailures compares the complaints of the edits that failed.
func (d *songDesk) expectFailures(t *testing.T, want ...string) {
	t.Helper()
	var got []string
	for _, each := range d.writer.take() {
		if each.song == nil {
			got = append(got, each.complaint)
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("the failures are %q, want %q", got, want)
	}
}

func TestANewSongAndItsFirstTake(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := newSongDesk(t)
		d.create(aNewSong())
		d.editTake(takes("t1"))
		d.expect(t, " 96 [t1]", "nothing")
		synctest.Wait()
		d.expect(t, " 96 [t1]", " 96 [t1]")
		if len(d.writer.all()) != 1 {
			t.Errorf("control shows %d songs, want 1", len(d.writer.all()))
		}
		d.watch(t)
		d.expect(t, " 96 [t1]", " 96 [t1]")
		if len(d.writer.songs) != 0 {
			t.Error("control still keeps what the watch has")
		}
		if want := []string{"create songs " + writtenKey, "patch songs " + writtenKey}; !slices.Equal(d.api.requests, want) || d.api.patchedBy[0] != partsFieldManager {
			t.Errorf("the requests are %q by %q", d.api.requests, d.api.patchedBy)
		}
	})
}

func TestEditsKeepTheirOrderAndThePageDoesNotJumpBack(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := withSong(t)
		for beats := 97; beats <= 110; beats++ {
			d.edit(tempo(float64(beats)))
		}
		d.edit(titled("Harbor Lights"))
		d.expect(t, "Harbor Lights 110 []", " 96 []")
		synctest.Wait()
		// The watch still has the first version.
		d.expect(t, "Harbor Lights 110 []", "Harbor Lights 110 []")
		d.watch(t)
		d.expect(t, "Harbor Lights 110 []", "Harbor Lights 110 []")
		d.expectFailures(t)
	})
}

func TestAnEditAfterAConflictKeepsBothChanges(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := withSong(t)
		d.api.edit(songsKind, writtenKey, func(s object) { s["spec"].(object)["title"] = "Harbor Lights" })
		d.editTake(takes("t1"))
		synctest.Wait()
		d.expect(t, "Harbor Lights 96 [t1]", "Harbor Lights 96 [t1]")
	})
}

// Both changes are in one list, which a patch replaces.
func TestAnEditAfterAConflictInTheSameList(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := withSong(t)
		song := d.stored(t)
		takes("t0")(&song.Spec)
		d.api.put(songsKind, song)
		d.editTake(takes("t1"))
		synctest.Wait()
		d.expect(t, " 96 [t0 t1]", " 96 [t0 t1]")
	})
}

func TestAnEditLeavesAloneWhatThisProgramDoesNotKnow(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := withSong(t)
		d.api.edit(songsKind, writtenKey, func(s object) {
			s["spec"].(object)["future"] = "field"
			s["spec"].(object)["title"] = "Harbor Lights"
			s["metadata"].(object)["labels"] = object{"mine": "yes"}
		})
		d.watch(t)
		d.edit(func(s *recording.SongSpec) { s.Title, s.Click = "", nil })
		synctest.Wait()
		got := d.api.objects[songsKind][writtenKey]
		spec := got["spec"].(object)
		if spec["future"] != "field" || spec["title"] != nil || spec["click"] != nil || meta(got)["labels"].(object)["mine"] != "yes" {
			t.Errorf("the Song is %v", got)
		}
	})
}

func TestEachEditHasItsResult(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := newSongDesk(t)
		d.create(aNewSong())
		d.edit(tempo(500))
		d.editTake(takes("t1"))
		synctest.Wait()
		var got []string
		for _, each := range d.writer.take() {
			got = append(got, fmt.Sprintf("%d: %s", each.id, describe(each.song)))
		}
		if want := []string{"1:  96 []", "2:  500 []", "3:  500 [t1]"}; !slices.Equal(got, want) {
			t.Errorf("the results are %q, want %q", got, want)
		}
	})
}

func TestAnEditThatChangesNothingSendsNothing(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := withSong(t)
		d.edit(tempo(96))
		synctest.Wait()
		if got := d.api.count("patch songs"); got != 0 {
			t.Errorf("the API server got %d patches", got)
		}
		d.expectFailures(t)
	})
}

// A lost answer of a write that arrived must not add the take a second time, also
// while the watch shows it already.
func TestALostAnswerDoesNotMakeAnEditTwice(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := withSong(t)
		d.network.loseAnswers(true)
		d.editTake(takes("t1"))
		synctest.Wait()
		d.watch(t)
		d.expect(t, " 96 [t1]", " 96 [t1]")
		wait(songAttempt)
		d.network.loseAnswers(false)
		wait(second)
		d.expect(t, " 96 [t1]", " 96 [t1]")
		if d.writer.trouble(writtenName) != "" {
			t.Errorf("control still says %q", d.writer.trouble(writtenName))
		}
	})
}

func TestALostAnswerDoesNotLoseANewSong(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := newSongDesk(t)
		d.network.loseAnswers(true)
		d.create(aNewSong())
		d.editTake(takes("t1"))
		wait(songAttempt)
		d.network.loseAnswers(false)
		wait(second)
		d.expect(t, " 96 [t1]", " 96 [t1]")
		d.expectFailures(t)
	})
}

func TestTheEditOfATakeSurvivesAnAPIServerThatIsAway(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := withSong(t)
		d.network.fail(syscall.ECONNREFUSED)
		d.edit(titled("Harbor Lights"))
		d.editTake(takes("t1"))
		d.edit(tempo(120))
		d.expect(t, "Harbor Lights 120 [t1]", " 96 []")
		wait(editLimit)
		d.expect(t, " 96 [t1]", " 96 []")
		d.expectFailures(t, noAnswer, noAnswer)
		wait(10 * time.Minute)
		if got := d.writer.trouble(writtenName); got != "Your take isn't in the song yet. Can't reach the cluster" {
			t.Errorf("control says %q", got)
		}
		d.network.fail(nil)
		wait(maxEditRetry)
		d.expect(t, " 96 [t1]", " 96 [t1]")
		d.expectFailures(t)
		if len(d.logs) != 2 || d.writer.trouble(writtenName) != "" {
			t.Errorf("the log is %q, want one line for the title and one for the take", d.logs)
		}
	})
}

// A new song during an outage waits for as long as its take does.
func TestASongWaitsForAnAPIServerWhenItHasATake(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name         string
		add          func(*songDesk)
		shown, after string
		failures     []string
	}{
		{"with a take", func(d *songDesk) { d.editTake(takes("t1")) }, " 96 [t1]", " 96 [t1]", nil},
		{"with a tempo", func(d *songDesk) { d.edit(tempo(120)) }, "nothing", "nothing", []string{noAnswer, noAnswer}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d := newSongDesk(t)
				d.network.fail(syscall.ECONNREFUSED)
				d.create(aNewSong())
				wait(second)
				c.add(d)
				wait(10 * second)
				d.expect(t, c.shown, "nothing")
				d.network.fail(nil)
				wait(10 * second)
				d.expect(t, c.shown, c.after)
				d.expectFailures(t, c.failures...)
			})
		})
	}
}

func TestARefusedEdit(t *testing.T) {
	t.Parallel()
	const refusal = `{"kind":"Status","message":"Song x is invalid: spec.click.beatsPerMinute: must be at most 480"}`
	synctest.Test(t, func(t *testing.T) {
		d := withSong(t)
		d.network.reach(apiservertest.Start(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { http.Error(w, refusal, http.StatusUnprocessableEntity) })))
		d.edit(tempo(500))
		d.editTake(takes("t1"))
		wait(second)
		d.expect(t, " 96 [t1]", " 96 []")
		d.expectFailures(t, "That didn't work: the API server answered 422 Unprocessable Entity")
		if got := d.writer.trouble(writtenName); got != "Your take couldn't be added to the song: the API server answered 422 Unprocessable Entity" {
			t.Errorf("control says %q", got)
		}
		d.network.reach(d.api.server)
		wait(maxEditRetry)
		d.expect(t, " 96 [t1]", " 96 [t1]")
	})
}

func TestASongThatSomebodyDeleted(t *testing.T) {
	t.Parallel()
	const gone = "This song was deleted"
	replace := func(d *songDesk) {
		d.api.remove(songsKind, writtenKey)
		next := aNewSong()
		next.Metadata.Namespace = namespace
		d.api.put(songsKind, next)
	}
	cases := []struct {
		name string
		act  func(*songDesk)
	}{
		{"for good", func(d *songDesk) { d.api.remove(songsKind, writtenKey) }},
		{"and made again", replace},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d := withSong(t)
				d.network.fail(syscall.ECONNREFUSED)
				d.editTake(takes("t1"))
				synctest.Wait()
				c.act(d)
				d.network.fail(nil)
				wait(second)
				want := songResult{id: 3, name: writtenName, gone: true, complaint: gone}
				if got := d.writer.take(); got[len(got)-1] != want {
					t.Errorf("the results are %+v, want %+v at the end", got, want)
				}
			})
		})
	}
}

// The watch can bring an edit between its answer and the look of send for the
// next one.
func TestTheWatchDoesNotEndASendThatStillRuns(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := withSong(t)
		song := d.stored(t)
		d.writer.songs[writtenName] = &writtenSong{sending: true, written: &song}
		d.watch(t)
		if d.writer.songs[writtenName] == nil {
			t.Error("the goroutine that sends finds nothing")
		}
	})
}

func TestTheWatchShowsTheEndOfASong(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := withSong(t)
		d.edit(tempo(120))
		synctest.Wait()
		d.writer.see(nil)
		d.expect(t, "nothing", " 120 []")
	})
}

func TestANameThatAnotherSongHas(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := newSongDesk(t)
		other := aNewSong()
		other.Metadata.Namespace = namespace
		d.api.put(songsKind, other)
		// The edit has to be there before the answer.
		d.writer.heldOf(writtenName).sending = true
		d.create(aNewSong())
		d.edit(tempo(120))
		d.writer.running.Go(func() { d.writer.send(writtenName) })
		synctest.Wait()
		const taken = "That didn't work: the API server refused the Song " + writtenName + ": another Song has that name"
		d.expectFailures(t, taken, taken)
		d.expect(t, "nothing", " 96 []")
	})
}

// A write that is on its way when the pod ends still arrives, and control ends
// also when the API server is away.
func TestControlEndsDuringAnEdit(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		err  error
		held string
	}{
		{"the API server answers", nil, " 96 [t1]"},
		{"the API server is away", syscall.ECONNREFUSED, " 96 []"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d := withSong(t)
				d.network.fail(c.err)
				d.editTake(takes("t1"))
				began := time.Now()
				d.end()
				if time.Since(began) > songAttempt {
					t.Errorf("control took %s to end", time.Since(began))
				}
				d.expect(t, " 96 [t1]", c.held)
			})
		})
	}
}
