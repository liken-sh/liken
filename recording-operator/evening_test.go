package main

// An evening in a studio, for the tests of the pages: a room with four inputs, a
// recorder, a player, and an API server that keep to their contracts. Everything
// is a value, and time moves only when a test says so.

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

const (
	songRate = 48000
	// startsAfter is how long the recorder needs until it saves audio.
	startsAfter = 2 * time.Second
	// roundTripFrames is the round trip of the Recorder, which is 6ms.
	roundTripFrames = 288
	eveningClock    = 3405691582
)

type evening struct {
	t *testing.T
	p *pages
	f facts

	// loud has the level of each input that somebody plays.
	loud map[string]float64
	// startedAt is when the recorder began to save.
	startedAt time.Time

	// load, mix, and command are what the player got last, and playedAt is when
	// that run began. ends is where a listening ends.
	load     *playerLoad
	mix      *playerMix
	command  playerCommand
	playedAt time.Time
	anchors  []playerAnchor
	silent   bool

	// refusing makes every write fail, and holding keeps the answers back.
	refusing, holding bool
	// clockFrom is when the bar of the clock began, and a deafConductor does
	// nothing (clockpage_test.go).
	clockFrom     time.Time
	deafConductor bool
	// struck has the notes of the MIDI keyboard (loopteach_test.go).
	struck []playedKey
	held   []writeSong
	did    []effect
	// writes has each Song before and after a write, with nil before the first.
	writes [][2]*recording.Song
}

func newEvening(t *testing.T) *evening {
	r := &recording.Recorder{Metadata: recording.Metadata{Name: "desk", Namespace: "music", UID: "desk-uid"}}
	r.Spec.TimeZone = "UTC"
	r.Spec.Screen = &recording.Screen{}
	r.Spec.Layers = &recording.Layers{Playback: "computer", RoundTrip: "6ms"}
	e := &evening{t: t, p: &pages{}, loud: map[string]float64{}}
	e.f = facts{now: time.Date(2026, 12, 21, 20, 1, 0, 0, time.UTC), began: time.Date(2026, 12, 21, 20, 0, 0, 0, time.UTC), recorder: r, sampleRate: songRate, mounted: "archive", inputs: deskInputs(), room: savedRoom{state: stateReady}}
	e.anchor()
	e.wait(time.Second)
	return e
}

func deskInputs() []inputRow {
	track := func(number int, name string) inputTrack {
		return inputTrack{name: name, number: number, mixer: "desk", input: fmt.Sprint(number), muted: new(false), tap: studio.Capture{Tap: "PRE"}}
	}
	return []inputRow{
		{name: "guitar", tracks: []inputTrack{track(9, "guitar")}},
		{name: "bass", tracks: []inputTrack{track(10, "bass")}},
		{name: "overhead", tracks: []inputTrack{track(3, "overhead-left"), track(4, "overhead-right")}},
		{name: "vocal", tracks: []inputTrack{track(11, "vocal")}},
	}
}

// inputClock is the position of the clock of the inputs. It runs all the time.
func (e *evening) inputClock() int64 {
	return framesIn(e.f.now.Sub(time.Date(2026, 12, 21, 20, 0, 0, 0, time.UTC)), songRate)
}

func (e *evening) anchor() { e.said(playerReady) }

func (e *evening) said(state string) {
	line := playerState{State: state, Now: float64(e.f.now.UnixMilli())}
	if e.command.Run != "" {
		line.Run, line.Anchors = e.command.Run, e.anchors
	}
	e.f.player, e.f.playerAt = &line, e.f.now
}

// wait lets time go on in the steps of the player's lines.
func (e *evening) wait(d time.Duration) {
	for range int(d / (50 * time.Millisecond)) {
		e.f.now = e.f.now.Add(50 * time.Millisecond)
		e.step()
	}
}

func (e *evening) step() {
	e.roomGoesOn()
	e.playerGoesOn()
	e.clockGoesOn()
	e.f.levels, e.f.levelsAt = nil, e.f.now
	for _, row := range e.f.inputs {
		for _, name := range row.names() {
			peak, plays := e.loud[name]
			if !plays {
				peak = -70
			}
			e.f.levels = append(e.f.levels, heardLevel{name, peak})
		}
	}
	e.carry(e.p.tick(e.f))
}

func (e *evening) roomGoesOn() {
	if e.f.room.shown == nil || !e.f.room.shown.Active() || e.f.now.Before(e.startedAt) {
		return
	}
	e.f.room.state = stateRecording
	frame := framesIn(e.f.now.Sub(e.startedAt), songRate)
	e.f.room.saved = &recorderState{
		Capturing: true, StartedAt: &e.startedAt, Frames: frame, SampleRate: songRate,
		Clock: &filesClock{ID: 52, Cookie: eveningClock, Position: e.inputClock(), Frame: frame},
	}
}

func (e *evening) playerGoesOn() {
	if e.silent || e.command.Run == "" || e.f.player.State == playerStopped {
		return
	}
	at := *e.command.From + framesIn(e.f.now.Sub(e.playedAt), songRate)
	state := playerListening
	switch {
	case e.command.Do == playTake && at >= *e.command.At:
		state = playerTaking
	case e.command.Do == playTake && e.mix.Click != nil:
		state = playerCountIn
	case e.command.Do == playTake:
		state = playerLeadIn
	case len(e.load.Layers) > 0 && at >= e.length():
		state = playerStopped
	}
	e.said(state)
	e.f.player.At = &at
}

func (e *evening) length() int64 {
	var end int64
	for _, layer := range e.load.Layers {
		for _, piece := range layer.Pieces {
			end = max(end, piece.At+piece.Frames)
		}
	}
	return end
}

// carry does what the effects ask for, as the rest of control will.
func (e *evening) carry(effects []effect) {
	e.did = append(e.did, effects...)
	for _, each := range effects {
		switch do := each.(type) {
		case playerLoad:
			e.load = &do
		case playerMix:
			e.mix = &do
		case playerCommand:
			e.play(do)
		case startRecording:
			born := e.f.now
			e.startedAt = born.Add(startsAfter)
			e.f.room = savedRoom{state: stateStarting, shown: &recording.Recording{Metadata: recording.Metadata{Name: do.Name, UID: "uid-of-" + do.Name, CreationTimestamp: &born}, Spec: recording.Spec{Song: do.Song}}}
		case stopRecording:
			e.f.room = savedRoom{state: stateReady}
		case muteInputs:
			e.press(do)
		case writeClock:
			e.writesClock(do)
		case writeSequencer:
			e.writesSequencer(do)
		case writeSong:
			if e.holding {
				e.held = append(e.held, do)
				continue
			}
			e.carry(e.p.answer(e.f, e.land(do)))
		}
	}
}

func (e *evening) press(do muteInputs) {
	lists := append([][]inputTrack{e.f.song.phone.tracks}, e.f.song.playback.channels...)
	for _, row := range e.f.inputs {
		lists = append(lists, row.tracks)
	}
	for _, tracks := range lists {
		for index, track := range tracks {
			if slices.Contains(do.Inputs, track.input) {
				tracks[index].muted = &do.Muted
			}
		}
	}
}

func (e *evening) play(do playerCommand) {
	switch {
	case e.f.player == nil:
	case do.Do == playStop:
		at := e.f.player.At
		e.said(playerStopped)
		e.f.player.At = at
	case do.Do == playJump:
		e.command.From, e.playedAt = do.From, e.f.now
	default:
		e.command, e.playedAt = do, e.f.now
		e.anchors = []playerAnchor{{At: *do.From, ID: 52, Cookie: eveningClock, Position: e.inputClock(), Doubt: .2}}
		e.said(playerListening)
		e.f.player.At = do.From
	}
}

// land writes a Song as the API server does.
func (e *evening) land(do writeSong) songAnswer {
	if e.refusing {
		return songAnswer{ID: do.ID, Complaint: "The song isn't written: no answer"}
	}
	if do.Create != nil {
		made, born := *copyOf(*do.Create), e.f.now
		made.Metadata.UID, made.Metadata.Generation, made.Metadata.CreationTimestamp = "uid-of-"+made.Metadata.Name, 1, &born
		e.f.songs = append(slices.Clone(e.f.songs), made)
		e.writes = append(e.writes, [2]*recording.Song{nil, copyOf(made)})
		return songAnswer{ID: do.ID, Song: copyOf(made)}
	}
	e.f.songs = slices.Clone(e.f.songs)
	at := slices.IndexFunc(e.f.songs, func(s recording.Song) bool { return s.Metadata.UID == do.UID })
	if at < 0 {
		return songAnswer{ID: do.ID, Gone: true}
	}
	next := copyOf(e.f.songs[at])
	do.Change(&next.Spec)
	next.Metadata.Generation++
	e.writes = append(e.writes, [2]*recording.Song{copyOf(e.f.songs[at]), copyOf(*next)})
	e.f.songs[at] = *next
	return songAnswer{ID: do.ID, Song: copyOf(*next)}
}

// key presses some keys, one after the other. A name can begin with shift+.
func (e *evening) key(names ...string) {
	for _, name := range names {
		k := keyNamed(name)
		k.page = e.p.id()
		e.carry(e.p.press(e.f, k))
	}
}

// types presses the keys of a US keyboard that have the characters of a text.
func (e *evening) types(text string) {
	for _, letter := range text {
		k := keyTyping(letter)
		k.page = e.p.id()
		e.carry(e.p.press(e.f, k))
	}
}

func keyTyping(letter rune) keyPress {
	for code, types := range printed {
		if at := slices.Index(types[:], letter); at >= 0 {
			return keyPress{code: code, shift: at == 1 && letter != ' '}
		}
	}
	panic("no key types " + string(letter))
}

func keyNamed(name string) keyPress {
	k := keyPress{}
	if len(name) > 6 && name[:6] == "shift+" {
		k.shift, name = true, name[6:]
	}
	if digit := slices.Index([]string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "0"}, name); digit >= 0 {
		k.code = uint16(firstDigit + digit)
		return k
	}
	for code, known := range keyNames {
		if known == name {
			k.code = code
		}
	}
	if k.code == 0 {
		// A key that only types.
		k.code = keyTyping([]rune(name)[0]).code
	}
	return k
}

// plays lets somebody play some inputs for a time, at -20 dBFS.
func (e *evening) plays(d time.Duration, tracks ...string) {
	for _, name := range tracks {
		e.loud[name] = -20
	}
	e.wait(d)
	for _, name := range tracks {
		delete(e.loud, name)
	}
}

// until waits for a place of the song, in seconds.
func (e *evening) until(place float64) {
	e.t.Helper()
	for range 20000 {
		if e.p.song.run != nil && float64(e.p.song.position(e.f)) >= place*songRate-1 {
			return
		}
		e.wait(50 * time.Millisecond)
	}
	e.t.Fatalf("nothing got to the place %v", place)
}

// song returns the Song that is open as the API server has it.
func (e *evening) song() recording.Song {
	e.t.Helper()
	at := slices.IndexFunc(e.f.songs, func(s recording.Song) bool { return e.p.song != nil && s.Metadata.Name == e.p.song.name })
	if at < 0 {
		e.t.Fatal("nobody wrote the song")
	}
	return e.f.songs[at]
}

// did returns the effects of one kind.
func effectsOf[T any](e *evening) []T {
	var out []T
	for _, each := range e.did {
		if one, is := each.(T); is {
			out = append(out, one)
		}
	}
	return out
}

// opened has a song on its page. The song is on the list, and takes are of a
// session in the archive.
func opened(t *testing.T, song recording.Song) *evening {
	e := newEvening(t)
	e.f.songs = []recording.Song{song}
	e.p.openSong(e.f, song)
	e.step()
	return e
}

// oldSong returns a song in which each layer has one take from the start.
func oldSong(title string, length float64, layers ...string) recording.Song {
	born := time.Date(2026, 12, 21, 19, 0, 0, 0, time.UTC)
	song := recording.Song{
		Metadata: recording.Metadata{Name: "harbor", Namespace: "music", UID: "harbor-uid", Generation: 3, CreationTimestamp: &born},
		Spec: recording.SongSpec{
			Recorder: "desk", SampleRate: songRate, Title: title,
			Click: &recording.Click{BeatsPerMinute: 100, Beats: 4, Unit: 4, CountInBars: 1}, Grid: &recording.Grid{BeatsPerMinute: 100},
		},
		Status: recording.SongStatus{Recordings: []recording.SongRecording{{Name: "earlier", UID: "earlier-uid", SampleRate: songRate, Frames: 400 * songRate, Archive: &recording.SongArchive{ClaimName: "archive", Directory: "desk/2026-12-21-1900"}}}},
	}
	for index, name := range layers {
		layer, take := fmt.Sprintf("l%d", index+1), fmt.Sprintf("t%d", index+1)
		song.Spec.Layers = append(song.Spec.Layers, recording.Layer{ID: layer, Name: name, Take: take})
		song.Spec.Takes = append(song.Spec.Takes, oldTake(take, layer, 1, length, inputsFor(name)...))
	}
	return song
}

func inputsFor(layer string) []string {
	for _, row := range deskInputs() {
		if namedAfter(layer, row.name) {
			return row.names()
		}
	}
	return []string{"guitar"}
}

func oldTake(id, layer string, number int, length float64, inputs ...string) recording.Take {
	return recording.Take{ID: id, Number: number, Layer: layer, Inputs: inputs, Recording: recording.TakeRecording{Name: "earlier", UID: "earlier-uid"}, Frames: new(int64(length * songRate))}
}

// log says in one line what is open: what runs, the room, the place, and each
// layer with its takes. The lit row has >, the chosen take *, and a take has its
// number, its places in the song, the take that it is over, and whether it is
// thrown away.
func (e *evening) log() string {
	s := e.p.song
	if s == nil {
		return e.p.id()
	}
	song := s.view()
	line := "stopped"
	switch {
	case s.taking():
		line = "taking"
	case s.run != nil:
		line = "listening"
	case s.pending != nil:
		line = "waiting"
	}
	line += fmt.Sprintf(" at %.1f", float64(s.place)/songRate)
	if s.lit == litClick {
		line += " >click"
	}
	for _, layer := range song.Spec.Layers {
		line += " | "
		if s.lit == layer.ID {
			line += ">"
		}
		line += layer.Name
		for _, take := range takesOf(song, layer.ID) {
			line += " "
			if take.ID == layer.Take {
				line += "*"
			}
			end := "?"
			if take.Frames != nil {
				end = fmt.Sprintf("%.1f", float64(take.At+*take.Frames)/songRate)
			}
			line += fmt.Sprintf("%d:%.1f–%s", take.Number, float64(take.At)/songRate, end)
			if take.Over != "" {
				line += "/" + fmt.Sprint(song.Take(take.Over).Number)
			}
			if take.ThrownAway {
				line += "x"
			}
		}
		if layer.Muted {
			line += " muted"
		}
		if layer.Soloed {
			line += " solo"
		}
	}
	if e.p.note != "" {
		line += " | " + e.p.note
	}
	return line
}
