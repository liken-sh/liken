package main

// recording-operator control is the part of a Recorder's screen that reads
// the keyboard and the cluster. It runs in the container control of the
// screen's pod (screenpod.go) and serves what the other container draws.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

const (
	controlCommand       = "control"
	recorderNameVariable = "RECORDER_NAME"

	// heartbeat is how often the screen gets a picture when nothing
	// changes. It takes a silence of 5 seconds for a control that hangs.
	// The loop also has to look at the time and at the watches then: a watch
	// that fails calls no handler.
	heartbeat = time.Second

	// lineGap is the shortest time between two lines that differ only in
	// what moves all the time, such as the levels. A new state never waits.
	lineGap = 50 * time.Millisecond
)

// objects are the objects of one namespace that the screen depends on.
type objects struct {
	recorders         []recording.Recorder
	recordings        []recording.Recording
	studios           []studio.Studio
	studioKindMissing bool
}

// readObjects reads them from the API server.
func readObjects(client *apiclient.Client, namespace string) (objects, error) {
	var recorders struct {
		Items []recording.Recorder `json:"items"`
	}
	var recordings struct {
		Items []recording.Recording `json:"items"`
	}
	var studios struct {
		Items []studio.Studio `json:"items"`
	}
	if err := client.RequestJSON(http.MethodGet, recording.RecordersIn(namespace), nil, &recorders); err != nil {
		return objects{}, err
	}
	if err := client.RequestJSON(http.MethodGet, recording.RecordingsIn(namespace), nil, &recordings); err != nil {
		return objects{}, err
	}
	err := client.RequestJSON(http.MethodGet, "/apis/"+studio.APIVersion+"/namespaces/"+namespace+"/studios", nil, &studios)
	missing := errors.Is(err, apiclient.ErrNotFound)
	if err != nil && !missing {
		return objects{}, err
	}
	return objects{recorders: recorders.Items, recordings: recordings.Items, studios: studios.Items, studioKindMissing: missing}, nil
}

// control follows one Recorder. Only the loop of run reads and writes the
// fields after keys.
type control struct {
	namespace, recorder string

	presser   presser
	transport http.RoundTripper
	keyboard  func() []keyboardNode
	screen    *screenServer
	log       func(string)
	// dial connects to a mixer. It is nil outside of tests.
	dial dialer
	// patient is for the answers of the player that take minutes.
	patient http.RoundTripper

	// keys has the keys that somebody pressed, and pages says what they do.
	keys         *keyQueue
	pages        *pages
	answers      chan answer
	partAnswers  chan partAnswer
	roomAnswers  chan roomAnswer
	keyboardLost atomic.Bool
	keyboards    atomic.Int64
	requests     sync.WaitGroup
	overview     *overview
	waves        *waves

	// live has what runs for the live view. began is the zero of every time
	// in a line.
	live         sync.WaitGroup
	began        time.Time
	watcher      dynamic.Interface
	signal, tell func()
	// tellPlayed wakes the loop for a line of the Sequencers.
	tellPlayed func()

	// The rest is what the picture is made of.
	recorders, recordings, studios *informer.Collection
	copies                         struct {
		recorders  watchCopies[recording.Recorder]
		recordings watchCopies[recording.Recording]
		studios    watchCopies[studio.Studio]
	}

	seen      sight
	held      objects
	reachable bool
	feed      *recorderFeed
	heard     hearing
	loud      loudness
	// newLevels are the last ones of the recorder, and newLevelsAt is when they
	// came.
	newLevels   []heardLevel
	newLevelsAt time.Time

	// layers is nil until the Recorder asks for songs in layers. known has what
	// the pages know from the watches, roomWish is a Recording that a take waits
	// for, and nextTick wakes the loop while a song runs.
	layers   *layerKit
	known    facts
	roomWish *roomWish
	nextTick <-chan time.Time

	watches *liveWatches
	view    liveView
	meters  map[string]*meterFeed
	metered map[string]*mixerLevels
	notes   *noteFeed
	// sequenced has the notes of the Sequencers. Those of the keyboards say that a
	// person is there (sequencernotes.go).
	sequenced *noteFeed
	sounding  map[string]bool
	playedAt  time.Time
	// padsWorked is when a hit of a pad last counted, or when control began to want
	// the pads. It is zero without pads.
	padsWorked time.Time
	// padsMissed means that the page says that the pads don't work.
	padsMissed bool
	played     playedParts

	// tuner is nil while there is nothing to hear or no tuner that could.
	// tunedFrom is what a person calls the interface, noted has the last note of
	// each channel that has a pitch, and tunedAt is when somebody last held one.
	tuner *tunerFeed
	// chords follows the chord finder.
	chords *chordFeed
	// places has what each input of the chord finder shows in the tuner's place.
	places    map[string]*tunersPlace
	tunedFrom string
	noted     map[string]int
	tunedAt   time.Time
	// tunerSince is when the tuner last answered, or when control began to want
	// one. It is zero while there is nothing to hear.
	tunerSince time.Time
	// tunerStarts means that the mixer came back then, and no tuner has answered since.
	tunerStarts bool
	// unheardWhy is why there is no tuner although there is something to hear,
	// and unheardSince is when that began.
	unheardWhy   string
	unheardSince time.Time

	// backing is nil while no splitter has an address. backingSince is when it was
	// last heard of, and backingPlays whether there is a song.
	backing      *backingFeed
	backingSince time.Time
	backingPlays bool
	backingWait  backingWait
	keysOfParts  partKeys
	// rack has the Mixers, and song what they say about the two ways to hear a song.
	rack rack
	song songSwitch

	// clock has the Sequencers of the room and where its bar is, and specs what the
	// keys change of both.
	clock       clockKit
	specs       specWrites
	specAnswers chan specAnswer

	// about is the UID of the shown session and whether it is active, since
	// is when that began, and seconds and gaps are its last known length and
	// gaps.
	about   string
	uid     string
	since   time.Time
	seconds float64
	gaps    int

	pressed        *press
	lastPress      time.Time
	complaint      string
	complaintUntil time.Time
	cantStart      bool
	dark           darkness
	isDark         bool

	// published is the last line and when it went out, and steady is that
	// line without what moves all the time. due wakes the loop when a change
	// has waited for lineGap.
	published   []byte
	publishedAt time.Time
	steady      []byte
	due         <-chan time.Time
}

func newControl(client *apiclient.Client, transport http.RoundTripper, keyboard func() []keyboardNode, namespace, recorder string, log func(string)) *control {
	history := &overview{transport: transport}
	c := &control{
		namespace: namespace, recorder: recorder, transport: transport, patient: transport, keyboard: keyboard, log: log,
		presser: presser{client: client, namespace: namespace, recorder: recorder, log: log},
		screen:  newScreenServer(history), overview: history, began: time.Now(),
		meters: map[string]*meterFeed{}, metered: map[string]*mixerLevels{}, sounding: map[string]bool{}, played: playedParts{},
		keys: newKeyQueue(), pages: &pages{}, answers: make(chan answer, 1), partAnswers: make(chan partAnswer, 1), roomAnswers: make(chan roomAnswer),
		waves: newWaves(transport), known: facts{noSongs: true}, specs: specWrites{}, specAnswers: make(chan specAnswer),
	}
	c.screen.waves = c.waves
	return c
}

// serve answers the screen until ctx ends.
func (c *control) serve(ctx context.Context, listener net.Listener) error {
	server := &http.Server{Handler: c.screen, ReadHeaderTimeout: stuckReader}
	stop := context.AfterFunc(ctx, func() { _ = server.Close() })
	defer stop()
	if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// run follows the cluster and the keyboard until ctx ends.
func (c *control) run(ctx context.Context, watcher dynamic.Interface) {
	wake, signal := wakeups()
	news, tell := wakeups()
	played, tellPlayed := wakeups()
	c.watcher, c.signal, c.tell, c.tellPlayed = watcher, signal, tell, tellPlayed
	ctx, cancel := context.WithCancel(ctx)
	// A press must not act on a watch that has fallen behind, so a watch
	// that fails is not ready until it works again.
	follow := func(resource schema.GroupVersionResource, absent func(error) bool) *informer.Collection {
		return informer.Start(ctx, watcher, informer.Source{Resource: resource, Namespace: c.namespace},
			informer.Options{Handler: anyChange(signal), Synced: signal, Recovered: signal, Absent: absent, UnreadyOnWatchError: true})
	}
	c.recorders, c.recordings = follow(recordersResource, nil), follow(recordingsResource, nil)
	c.studios = follow(studiosResource, apierrors.IsNotFound)

	var reading sync.WaitGroup
	reading.Go(func() {
		keyboard{
			open: c.keyboard, log: c.log, keys: c.keys,
			found: func(found bool) {
				if found {
					c.keyboards.Add(1)
				}
				if c.keyboardLost.Swap(!found) == found || found {
					signal()
				}
			},
		}.run(ctx)
	})
	defer func() {
		cancel()
		if c.watches != nil {
			c.watches.done()
		}
		if c.layers != nil && c.layers.watch != nil {
			c.layers.watch.done()
		}
		c.rack.done()
		c.clock.done()
		c.live.Wait()
		if c.feed != nil {
			c.feed.stop()
		}
		c.requests.Wait()
		reading.Wait()
		for _, each := range []*informer.Collection{c.recorders, c.recordings, c.studios} {
			<-each.Done()
		}
	}()

	beat := time.NewTicker(heartbeat)
	defer beat.Stop()
	for {
		repeat := false
		var key *keyPress
		var room *roomAnswer
		select {
		case <-ctx.Done():
			return
		case <-wake:
			c.look(ctx, tell)
		case <-news:
			c.hear()
			c.hearLive()
			c.hearBacking()
		case <-played:
			if c.waitsForLine(time.Now()) {
				continue
			}
		case <-beat.C:
			c.look(ctx, tell)
			repeat = true
		case <-c.dark.due:
		case <-c.due:
		case <-c.nextTick:
		case <-c.keys.ready:
			if next, waits := c.keys.next(); waits {
				key = &next
			}
		case answered := <-c.roomAnswers:
			room = &answered
		case result := <-c.answers:
			c.receive(result)
		case result := <-c.partAnswers:
			c.receiveLetters(ctx, result)
		case result := <-c.specAnswers:
			c.receiveSpec(result)
		}
		c.turnPages(ctx, key, room)
		c.show(repeat)
	}
}

// look reads the watches. While one of them is behind, the last sight
// stays, so that a session doesn't vanish from the screen. A watch that
// doesn't show the result of a press in time is behind too, although it
// looks healthy.
func (c *control) look(ctx context.Context, news func()) {
	c.reachable = c.recorders.Synced() && c.recordings.Synced() && c.studios.Synced()
	if c.reachable {
		c.held = objects{
			recorders:         c.copies.recorders.list(c.recorders.View()),
			recordings:        c.copies.recordings.list(c.recordings.View()),
			studios:           c.copies.studios.list(c.studios.View()),
			studioKindMissing: c.studios.View().Absent,
		}
		c.seen = see(c.namespace, c.recorder, c.held)
		if c.cantStart && c.seen.blocked != "" {
			// The watch shows the cause now, and it also shows its end.
			c.complaint, c.cantStart = "", false
		}
	}
	c.settlePress()
	c.listen(ctx, news)
	c.lookLive(ctx)
	c.lookTuner(ctx)
	c.lookChords(ctx)
	c.lookSwitch(ctx)
	c.lookPlayAlong(ctx)
	c.lookLayers(ctx)
	c.lookClock(ctx)
}

// listen follows the recorder of the shown session.
func (c *control) listen(ctx context.Context, news func()) {
	about, uid, address, tracks := "", "", "", 0
	if r := c.seen.shown; r != nil {
		uid, address = r.Metadata.UID, r.Status.RecorderAddress
		about = uid
		if r.Active() {
			about += " active"
		}
		if held := r.Status.Snapshot; held != nil {
			tracks = len(held.Tracks)
		}
	}
	if about != c.about {
		c.about, c.since = about, time.Now()
	}
	if uid != c.uid {
		c.uid, c.seconds, c.gaps = uid, 0, 0
	}
	if r := c.seen.shown; r != nil && r.Status.Gaps != nil {
		c.gaps = max(c.gaps, *r.Status.Gaps)
	}
	if c.feed != nil && c.feed.address != address {
		c.feed.stop()
		c.feed, c.loud, c.newLevels, c.newLevelsAt = nil, loudness{}, nil, time.Time{}
	}
	if c.feed == nil && address != "" {
		c.feed = startFeed(ctx, c.transport, address, tracks, news)
	}
	c.hear()
}

// hear takes what the recorder said last.
func (c *control) hear() {
	c.heard = hearing{}
	if c.feed == nil {
		c.loud = loudness{}
	} else {
		var levels loudness
		c.heard, levels = c.feed.take()
		c.loud.add(levels)
		c.keepLevels(levels)
		for track, peak := range c.loud.peaks {
			c.heard.peaks = append(c.heard.peaks, tenth(peak))
			if rms, known := c.loud.rms(track); known {
				c.heard.rms = append(c.heard.rms, rms)
			}
		}
	}
	c.overview.show(c.seen.shown, c.heard.state, wirePads(c.seen.recorder, c.wired()))
	if state := c.heard.state; state != nil {
		c.seconds, c.gaps = lengthOf(*state), state.Gaps
	}
}

// keepLevels notes the levels that arrived since the last look, by the names of
// their tracks.
func (c *control) keepLevels(levels loudness) {
	if c.seen.shown == nil || c.seen.shown.Status.Snapshot == nil {
		return
	}
	tracks := c.seen.shown.Status.Snapshot.Tracks
	if len(levels.peaks) == 0 || len(levels.peaks) != len(tracks) {
		return
	}
	c.newLevels, c.newLevelsAt = nil, c.heard.peaksAt
	for index, peak := range levels.peaks {
		c.newLevels = append(c.newLevels, heardLevel{tracks[index].Name, peak})
	}
}

// moment returns what a picture depends on beside the objects and the recorder.
func (c *control) moment(now time.Time) moment {
	return moment{
		now: now, reachable: c.reachable, since: c.since, seconds: c.seconds, gaps: c.gaps,
		complaint: c.complaint, cantStart: c.cantStart, keyboardLost: c.keyboardLost.Load(), padsLost: c.padsLost(now),
	}
}

// show sends the picture when it is a new one, and when repeat is true. A
// change of the levels or the notes waits for lineGap after the last line,
// and on a dark screen for the next repeat. Every other change goes out at
// once.
func (c *control) show(repeat bool) {
	now := time.Now()
	if now.After(c.complaintUntil) {
		c.complaint, c.cantStart = "", false
	}
	next := draw(c.seen, c.heard, c.moment(now))
	c.drawLive(&next, now)
	c.drawTuner(&next, now)
	c.drawBeside(&next, now)
	c.drawPlayAlong(&next, now)
	c.drawPage(&next, now)
	waits := c.pressed != nil && c.pressed.waits() || c.pages.busy() || c.pages.field != nil || c.pages.chords != nil || c.pages.clockGoes(c.facts(now))
	next.Dark = c.dark.covers(next, c.seen.recorder, waits, c.activity(now), now)
	c.isDark = next.Dark

	c.due = nil
	steady, line := c.encode(next.steady()), c.encode(next.at(0))
	if line == nil {
		// The screen shows Unknown after a silence.
		return
	}
	wait := c.publishedAt.Add(lineGap).Sub(now)
	switch {
	case !bytes.Equal(steady, c.steady):
	case wait > 0:
		if !next.Dark && !bytes.Equal(line, c.published) {
			c.due = time.After(wait)
		}
		return
	case repeat:
	case next.Dark || bytes.Equal(line, c.published):
		return
	}
	c.steady, c.published, c.publishedAt = steady, line, now
	c.screen.publish(c.encode(next))
	c.sentLive(now)
}

// waitsForLine is for a line of the Sequencers, which changes nothing but the notes of the
// next picture. While that has to wait for lineGap, nobody would see a picture, so none is
// drawn. A key, a level, and the clock wake the loop in another way.
func (c *control) waitsForLine(now time.Time) bool {
	wait := c.publishedAt.Add(lineGap).Sub(now)
	if wait <= 0 || c.isDark {
		return false
	}
	if c.due == nil {
		c.due = time.After(wait)
	}
	return true
}

func (c *control) encode(p picture) []byte {
	line, err := json.Marshal(p)
	if err != nil {
		c.log("encoding the picture: " + err.Error())
		return nil
	}
	return line
}

// at returns the picture for another time.
func (p picture) at(now float64) picture {
	p.Now = now
	return p
}

// steady returns the picture without what moves all the time.
func (p picture) steady() picture {
	instruments := p.Instruments
	p.Now, p.Instruments, p.Tracks = 0, nil, slices.Clone(p.Tracks)
	for _, each := range instruments {
		// Whether the notes are saved is as important as the state.
		p.Instruments = append(p.Instruments, picturedInstrument{Name: each.Name, Saving: each.Saving})
	}
	p.Sequencers = slices.Clone(p.Sequencers)
	for index := range p.Sequencers {
		p.Sequencers[index].Plays = heardChannel{}
	}
	for index := range p.Tracks {
		p.Tracks[index].Peak, p.Tracks[index].RMS, p.Tracks[index].Pitch, p.Tracks[index].Chord = nil, nil, nil, nil
	}
	if p.Session != nil {
		p.Session = new(*p.Session)
		p.Session.Seconds, p.Session.FreeSeconds = 0, nil
	}
	if p.PlayAlong != nil {
		p.PlayAlong = new(*p.PlayAlong)
		p.PlayAlong.Delay, p.PlayAlong.Left, p.PlayAlong.Heard = nil, nil, nil
	}
	if p.Page != nil && p.Page.Loop != nil {
		p.Page = new(*p.Page)
		p.Page.Loop = new(*p.Page.Loop)
		p.Page.Loop.From, p.Page.Loop.Until = nil, nil
	}
	if p.Page != nil && p.Page.Chart != nil {
		p.Page = new(*p.Page)
		p.Page.Chart = new(*p.Page.Chart)
		p.Page.Chart.Position = 0
	}
	return p
}

// press starts the requests of a press, unless it comes right after another
// one or the result of the last one isn't there yet.
func (c *control) press(ctx context.Context) {
	now := time.Now()
	if c.pressed != nil && c.pressed.waits() || !c.lastPress.IsZero() && now.Sub(c.lastPress) < bounce {
		return
	}
	var last answer
	if c.pressed != nil {
		last = *c.pressed.answer
	}
	var seen *sight
	if c.reachable && c.pressed == nil {
		// The loop replaces c.seen while act reads.
		now := c.seen
		seen = &now
	}
	c.pressed, c.lastPress = &press{at: now}, now
	c.requests.Go(func() { c.answers <- c.presser.act(ctx, now, seen, last) })
}

func (c *control) receive(result answer) {
	c.pressed.answer = &result
	c.complaint, c.cantStart, c.complaintUntil = result.complaint, result.cantStart, time.Now().Add(complaintTime)
	c.settlePress()
}

// settlePress forgets a press once the watch shows its result. A watch that
// doesn't show it is behind, although it looks healthy.
func (c *control) settlePress() {
	if c.pressed == nil || c.pressed.answer == nil {
		return
	}
	result := *c.pressed.answer
	if result.asked() && !(c.reachable && result.visible(c.held.recordings)) {
		if c.pressed.lost() {
			c.reachable = false
		}
		return
	}
	if result.asked() {
		// The press worked although its answer got lost.
		c.complaint = ""
	}
	c.pressed = nil
}
