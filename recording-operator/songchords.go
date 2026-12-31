package main

// The chords of the takes of a song. Right after a take, control asks the chord finder about its
// sound (takechords.go), and writes the answer to the status of the Song. Each take is heard
// once. The keys and the player wait for none of it, and without a chord finder nothing is
// missing but the chords.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/recording-operator/recording"
)

const (
	// chordsAnswer is how long the finder has. It needs 2 to 5 seconds for a minute of a take.
	// It is shorter than the limit of the connection, which would look like a finder that is away.
	chordsAnswer = soundsPatience - time.Minute

	// The wait after a failure. No event says when a file is whole or when the API server
	// answers again.
	firstChordsRetry = 2 * time.Second
	maxChordsRetry   = 30 * time.Second

	// mostAsked is how often control asks about a take whose sound the finder can't read yet. A
	// session that broke off never has it, and the other takes wait meanwhile.
	mostAsked = 8

	// mostSlow is how often a take can take longer than chordsAnswer. The finder begins again
	// each time, so a third try would hardly end sooner.
	mostSlow = 2
)

// takeWanted is a take whose chords nobody knows.
type takeWanted struct {
	song, uid, take string
	question        takeQuestion
}

// key has the tracks too, because somebody can give a take another input.
func (w takeWanted) key() string {
	return w.uid + " " + w.take + " " + strings.Join(w.question.tracks, " ")
}

// takesToHear returns the takes that the chord finder can still hear: those whose session isn't
// in the archive yet, because the finder has only the outbox. The ones of the first layer come
// first, and of these the newest. isChordTrack says whether a track belongs to spec.chords.inputs.
func takesToHear(songs []recording.Song, isChordTrack func(name string) bool) []takeWanted {
	var wanted []takeWanted
	for index := range songs {
		song := &songs[index]
		for _, layer := range song.Spec.KeptLayers() {
			for _, take := range slices.Backward(song.Spec.Takes) {
				if take.Layer != layer.ID || take.ThrownAway || song.ChordsOf(&take) != nil {
					continue
				}
				if question, known := questionAbout(song, &take, isChordTrack); known {
					wanted = append(wanted, takeWanted{song.Metadata.Name, song.Metadata.UID, take.ID, question})
				}
			}
		}
	}
	return wanted
}

func questionAbout(song *recording.Song, take *recording.Take, isChordTrack func(string) bool) (takeQuestion, bool) {
	files := song.Recording(take.Recording.UID)
	end, ended := song.End(take)
	tracks := slices.DeleteFunc(slices.Clone(take.Inputs), func(name string) bool { return !isChordTrack(name) })
	if files == nil || files.SampleRate <= 0 || files.Archive != nil || !ended || end <= take.From || len(tracks) == 0 {
		return takeQuestion{}, false
	}
	q := takeQuestion{uid: take.Recording.UID, trackStretch: trackStretch{tracks: tracks, sampleRate: int(files.SampleRate), from: take.From, frames: end - take.From}}
	// After a break, the beats would be at other places. Only a session that became a song has one.
	if grid, click := song.Spec.PlayedTo(), song.Spec.Click; grid != nil && click != nil && len(take.Breaks) == 0 && grid.BeatsPerMinute > 0 {
		rate := float64(files.SampleRate)
		q.grid = &beatGrid{
			first:  take.From - int64(float64(take.At)*rate/float64(song.Spec.SampleRate)),
			length: rate * 60 / grid.BeatsPerMinute, meter: click.Beats,
		}
	}
	return q, true
}

// chordTracks returns the tracks that the inputs of the chord finder have in the Studio.
func (c *control) chordTracks() map[string]bool {
	tracks := map[string]bool{}
	from := c.wired()
	if from == nil || c.seen.recorder == nil {
		return tracks
	}
	inputs, _, _ := inputsNamed(from, c.seen.recorder.Spec.ChordInputs())
	for _, input := range inputs {
		for _, channel := range input.channels {
			tracks[channel.Name] = true
		}
	}
	return tracks
}

func (f facts) hasChordTrack(tracks []string) bool {
	return slices.ContainsFunc(tracks, func(name string) bool { return f.chordTracks[name] })
}

// findChords asks about the takes of all songs, also of those that nobody opened.
func (c *control) findChords(kit *layerKit) {
	kit.chords.ask(c.seen.recorder.Status.ChordsAddress, takesToHear(c.known.songs, func(name string) bool { return c.known.chordTracks[name] }))
}

// chordAsker asks about one take at a time.
type chordAsker struct {
	ctx       context.Context
	running   *sync.WaitGroup
	transport http.RoundTripper
	client    *apiclient.Client
	namespace string
	changed   func()
	log       func(string)

	mu sync.Mutex
	// address is the finder's. done has the takes that are written or that this finder can't
	// hear, until the watch shows them or the address changes.
	address string
	done    map[string]bool
	wanted  []takeWanted
	// asked is the take that it asks about, or nil. leave ends that.
	asked *takeWanted
	leave context.CancelFunc
}

func newChordAsker(ctx context.Context, running *sync.WaitGroup, transport http.RoundTripper, client *apiclient.Client, namespace string, changed func(), log func(string)) *chordAsker {
	return &chordAsker{ctx: ctx, running: running, transport: transport, client: client, namespace: namespace, changed: changed, log: log, done: map[string]bool{}, leave: func() {}}
}

// ask goes on with the first take that isn't done, at an address that is empty without a chord
// finder. It returns at once.
func (a *chordAsker) ask(address string, wanted []takeWanted) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if address != a.address {
		a.leave()
		a.address, a.wanted, a.asked, a.leave = address, nil, nil, func() {}
		clear(a.done)
	}
	if address == "" {
		return
	}
	a.wanted = wanted
	maps.DeleteFunc(a.done, func(key string, _ bool) bool {
		return !slices.ContainsFunc(wanted, func(w takeWanted) bool { return w.key() == key })
	})
	next := slices.IndexFunc(wanted, func(w takeWanted) bool { return !a.done[w.key()] })
	if a.asked != nil || next < 0 {
		// A take whose session is in the archive by now isn't wanted any more. The finder may
		// have its sound already, so control still waits for the answer.
		return
	}
	take := wanted[next]
	ctx, cancel := context.WithCancel(a.ctx)
	a.asked, a.leave = &take, cancel
	a.running.Go(func() {
		defer cancel()
		a.hear(ctx, address, take)
	})
}

// hearing returns the takes of a Song that still get their chords.
func (a *chordAsker) hearing(song string) map[string]bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	takes := map[string]bool{}
	for _, each := range a.wanted {
		if each.song == song && !a.done[each.key()] {
			takes[each.take] = true
		}
	}
	if a.asked != nil && a.asked.song == song {
		takes[a.asked.take] = true
	}
	return takes
}

// hear gets the chords of a take and writes them.
func (a *chordAsker) hear(ctx context.Context, address string, take takeWanted) {
	chords, err := a.chordsOf(ctx, address, take)
	if err == nil {
		err = a.write(ctx, take, chords)
	}
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		a.log(fmt.Sprintf("the Song %s has no chords for the take %s: %v", take.song, take.take, err))
	}
	a.mu.Lock()
	if a.asked != nil && a.asked.key() == take.key() && a.address == address {
		a.done[take.key()], a.asked = true, nil
	}
	a.mu.Unlock()
	a.changed()
}

var (
	// errNoChords is a take that this finder can never hear.
	errNoChords = errors.New("the chord finder can't hear it")

	// errSlow is a take that takes longer than chordsAnswer.
	errSlow = errors.New("the chord finder didn't finish in time")

	// errTakeOnItsWay is a take that the songWriter hasn't written yet.
	errTakeOnItsWay = errors.New("the take isn't in the Song yet")
)

func (a *chordAsker) chordsOf(ctx context.Context, address string, take takeWanted) (chords []recording.TakeChord, err error) {
	refused, slow := 0, 0
	err = a.again(ctx, func() (bool, error) {
		var known bool
		chords, known, err = a.request(ctx, address, take)
		if known {
			refused++
		}
		if errors.Is(err, errSlow) {
			slow++
		}
		return err == nil || errors.Is(err, errNoChords) || refused >= mostAsked || slow >= mostSlow, err
	})
	return chords, err
}

// again repeats a step until it says that it is over.
func (a *chordAsker) again(ctx context.Context, step func() (over bool, err error)) error {
	for delay := firstChordsRetry; ; delay = min(2*delay, maxChordsRetry) {
		over, err := step()
		if over || ctx.Err() != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
	}
}

// request asks once. answered says that the finder gave the reason for a failure.
func (a *chordAsker) request(ctx context.Context, address string, take takeWanted) (chords []recording.TakeChord, answered bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, chordsAnswer)
	defer cancel()
	defer func() {
		if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
			answered, err = true, fmt.Errorf("%w: %w", errSlow, err)
		}
	}()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+address+takeChordsPath+"?"+take.question.query().Encode(), nil)
	if err != nil {
		return nil, true, fmt.Errorf("%w: %w", errNoChords, err)
	}
	response, err := a.transport.RoundTrip(request)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		said, _ := io.ReadAll(io.LimitReader(response.Body, 512))
		err = fmt.Errorf("the chord finder answered with %s: %s", response.Status, strings.TrimSpace(string(said)))
		if response.StatusCode != http.StatusServiceUnavailable {
			err = fmt.Errorf("%w: %w", errNoChords, err)
		}
		return nil, true, err
	}
	var answer takeAnswer
	if err := json.NewDecoder(response.Body).Decode(&answer); err != nil {
		return nil, true, fmt.Errorf("the answer of the chord finder was cut off: %w", err)
	}
	return answer.Chords, true, nil
}

// write adds the chords to the status of the Song, beside what the operator writes there. The
// entries of takes that somebody removed go.
//
// It tries for as long as the API server is away. When the server refuses the chords, or when the
// take doesn't come, the other takes have their turn.
func (a *chordAsker) write(ctx context.Context, take takeWanted, chords []recording.TakeChord) error {
	path := recording.SongPath(a.namespace, take.song)
	status, missing := 0, 0
	refused := func() bool {
		return status >= http.StatusBadRequest && status < http.StatusInternalServerError && status != http.StatusTooManyRequests
	}
	return a.again(ctx, func() (bool, error) {
		limited, cancel := context.WithTimeout(ctx, pressTimeout)
		defer cancel()
		client := a.client.WithContext(limited).WithObserver(func(outcome apiclient.Outcome) { status = outcome.Status })
		for {
			status = 0
			song, err := apiclient.Get[recording.Song](client, path)
			if errors.Is(err, apiclient.ErrNotFound) || err == nil && song.Metadata.UID != take.uid {
				return true, nil
			}
			if err != nil {
				return refused(), withoutNames(status, err)
			}
			if song.Take(take.take) == nil {
				missing++
				return missing >= mostAsked, errTakeOnItsWay
			}
			next := slices.DeleteFunc(song.Status.Chords, func(c recording.TakeChords) bool { return c.Take == take.take || song.Take(c.Take) == nil })
			body, err := json.Marshal(map[string]any{
				"metadata": map[string]any{"resourceVersion": song.Metadata.ResourceVersion},
				"status":   map[string]any{"chords": append(next, recording.TakeChords{Take: take.take, Inputs: take.question.tracks, Chords: chords})},
			})
			if err != nil {
				return true, err
			}
			var written recording.Song
			err = client.Request(http.MethodPatch, path+"/status?fieldManager="+partsFieldManager, "application/merge-patch+json", body, &written)
			if errors.Is(err, apiclient.ErrConflict) {
				continue // Somebody wrote the Song in between.
			}
			if err != nil {
				return refused(), withoutNames(status, err)
			}
			return true, nil
		}
	})
}
