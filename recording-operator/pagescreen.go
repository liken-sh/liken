package main

// The part of control's loop that is about the pages. It collects what they know
// (pagefacts.go), hands them the keys, and carries out what they decide
// (effects.go). Nothing here waits for a request.
//
// A Recorder without spec.layers has only the live view with the space bar, the
// letters of the parts, and the key S. Nothing of layerKit starts then.

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
)

// playerPatience is how long the player can say nothing before the page says so.
// A new pod takes a moment until it answers.
const playerPatience = 10 * time.Second

// layerKit is what a song in layers needs beside the session. It starts with the
// first look at a Recorder that has spec.layers. When somebody removes that, only
// the watch and the connection to the player end, because a take can still be on
// its way to its Song.
type layerKit struct {
	songs  *songWriter
	player *playerFeed
	sounds *soundFinder
	chords *chordAsker
	// watch is nil while the Recorder doesn't ask for layers.
	watch *songWatch

	// songsSeen means that the watch showed the Songs at least once.
	songsSeen bool
	// address is the player's, heard what it said last, and heardAt when it was
	// last there.
	address string
	heard   playerHearing
	heardAt time.Time
}

// lookLayers starts and stops what the songs need, and collects what changes only
// with the watches.
func (c *control) lookLayers(ctx context.Context) {
	kit := c.layers
	if c.seen.recorder == nil || c.seen.recorder.Spec.PlaysLayers() == nil {
		// The page that is open still needs the inputs, to end its take.
		c.known = facts{noSongs: true, inputs: c.known.inputs}
		if kit != nil && kit.watch != nil {
			kit.watch.stop()
			c.live.Go(kit.watch.done)
			kit.watch, kit.songsSeen, kit.address = nil, false, ""
			kit.player.connect("")
			kit.chords.ask("", nil)
		}
		return
	}
	if kit == nil {
		kit = &layerKit{
			songs:  newSongWriter(ctx, &c.live, c.presser.client, c.namespace, c.signal, c.log),
			player: newPlayerFeed(ctx, &c.live, c.transport, c.tell, c.log),
			sounds: newSoundFinder(ctx, &c.live, c.patient, c.tell, c.log),
			chords: newChordAsker(ctx, &c.live, c.patient, c.presser.client, c.namespace, c.signal, c.log),
		}
		c.layers = kit
	}
	if kit.watch == nil {
		kit.watch, kit.heardAt = startSongWatch(ctx, c.watcher, c.namespace, c.signal), time.Now()
	}
	kind := kit.watch.look(kit.songs)
	kit.songsSeen = kind == kindThere || kind == kindUnknown && kit.songsSeen
	kit.address = c.seen.recorder.Status.PlayerAddress
	kit.player.connect(kit.address)
	c.known = c.knownSongs(kit)
	c.findChords(kit)
}

// knownSongs returns the facts that only the watches change.
func (c *control) knownSongs(kit *layerKit) facts {
	r := c.seen.recorder
	f := facts{noSongs: !kit.songsSeen, mounted: r.Spec.Archive.ClaimName}
	var all []recording.Song
	for _, song := range kit.songs.all() {
		all = append(all, *song)
	}
	// A Song without a UID is one that the API server doesn't have yet. The page
	// that made it knows it already.
	f.songs = slices.DeleteFunc(slices.Clone(all), func(s recording.Song) bool {
		return s.Spec.Recorder != r.Metadata.Name || s.Metadata.UID == ""
	})
	var own []recording.Recording
	var newestAt time.Time
	for _, each := range c.held.recordings {
		// The player reads one archive.
		if each.Spec.Studio != r.Spec.Studio || each.Spec.Archive.ClaimName != f.mounted {
			continue
		}
		own = append(own, each)
		if at := bornAt(each.Metadata); each.Status.SampleRate > 0 && !at.Before(newestAt) {
			newestAt, f.sampleRate = at, each.Status.SampleRate
		}
	}
	f.sessions = openSessions(own, all)
	tracks := c.seen.tracks
	if shown := c.seen.shown; shown != nil && shown.Status.Snapshot != nil {
		tracks = shown.Status.Snapshot.Tracks
	}
	f.inputs = inputRows(tracks, c.wired(), c.rack.mixers)
	markSplit(f.inputs, c.wired(), c.playsAlong())
	f.chordTracks = c.chordTracks()
	f.layersAt = playbackAt(c.wired(), r.Spec.PlaysLayers().Playback, c.rack.mixers)
	return f
}

// facts collects what is true now.
func (c *control) facts(now time.Time) facts {
	f := c.known
	f.now, f.began, f.recorder, f.parts = now, c.began, c.seen.recorder, c.parts()
	f.keyboardLost, f.keyboard = c.keyboardLost.Load(), c.keyboards.Load()
	f.pressing = c.pressed != nil && c.pressed.waits()
	f.padsLost, f.dark = c.padsLost(now), c.isDark
	f.song, f.splits = c.song, c.splits()
	f.clock, f.played, f.chords = c.clockNow(now), c.keysNow(now), c.chordsNow(now)
	f.song.phone.tracks, f.song.playback = c.rack.wanted(c.song.phone.tracks), c.song.playback.withWishes(&c.rack)
	f.room = savedRoom{state: draw(c.seen, c.heard, c.moment(now)).State, blocked: c.seen.recorder == nil || c.seen.blocked != "", shown: c.seen.shown, saved: c.heard.current(now)}
	if c.layers == nil || c.layers.watch == nil {
		return f
	}
	if saved := f.room.saved; saved != nil && saved.SampleRate > 0 {
		f.sampleRate = saved.SampleRate
	}
	f.inputs = c.rack.wantedRows(f.inputs)
	f.layersAt = f.layersAt.withWishes(&c.rack)
	f.levels, f.levelsAt = c.levelsOf(f.inputs, now)
	f.pitches = c.pitchesNow(now)
	f.player, f.playerAt = nil, c.layers.heard.heardAt
	if c.layers.heard.connected {
		f.player = c.layers.heard.state
	}
	f.noPlayer = c.noPlayer(now)
	if song := c.pages.song; song != nil {
		f.unwritten = c.layers.songs.trouble(song.name)
		f.hearing = c.layers.chords.hearing(song.name)
		if song.session != nil {
			f.sounds, f.soundDelay, f.noSounds = c.layers.sounds.take(song.session.Metadata.UID)
		}
	}
	return f
}

// levelsOf returns the newest levels of the recorder, and those of the mixer when
// nobody records.
func (c *control) levelsOf(rows []inputRow, now time.Time) ([]heardLevel, time.Time) {
	if now.Sub(c.newLevelsAt) <= levelsContact {
		return c.newLevels, c.newLevelsAt
	}
	var levels []heardLevel
	for _, row := range rows {
		for _, name := range row.names() {
			if peak, known := c.peakOf(name, now); known {
				levels = append(levels, heardLevel{name, peak})
			}
		}
	}
	var at time.Time
	for _, held := range c.metered {
		if held.at.After(at) {
			at = held.at
		}
	}
	return levels, at
}

// noPlayer returns why nobody can hear the layers, and an empty text while the
// player answers or can still be on its way.
func (c *control) noPlayer(now time.Time) string {
	kit := c.layers
	ready, _ := conditions.Find(c.seen.recorder.Status.Conditions, conditionLayersReady)
	switch {
	case kit.heard.connected:
		return ""
	case kit.address == "" && ready.Status == conditions.False && !ordinary[ready.Reason]:
		return ready.Message
	case now.Sub(kit.heardAt) < playerPatience:
		return ""
	case kit.address == "" && ready.Message != "":
		return ready.Message
	}
	return "The player isn't responding"
}

// turnPages hands the pages what is new, and the key that somebody pressed, or
// nil.
func (c *control) turnPages(ctx context.Context, key *keyPress, room *roomAnswer) {
	now := time.Now()
	c.hearMutes(now)
	c.hearLayers(ctx, now)
	if room != nil {
		c.hearRoom(c.facts(now), *room)
	}
	if key != nil {
		// A person has to see that the key works, also on a dark screen.
		c.dark.lightUp()
		c.carryOut(ctx, c.pages.press(c.facts(now), *key))
	}
	c.startRoom(ctx, c.facts(now))
	c.carryOut(ctx, c.pages.tick(c.facts(now)))
	if c.layers == nil || c.layers.watch == nil {
		c.known.inputs = nil
	}

	c.sendSpecs(ctx, now)
	f := c.facts(now)
	c.keys.want(c.pages.id(), c.pages.keys(f))
	c.nextTick = nil
	left, moves := c.pages.due(f)
	for _, next := range []func(time.Time) (time.Duration, bool){f.clock.heard().nextBeat, c.pages.clock.due, c.pages.saving.due, c.specs.next} {
		if soon, waits := next(now); waits && (!moves || soon < left) {
			left, moves = soon, true
		}
	}
	if moves {
		c.nextTick = time.After(left)
	}
	if c.layers == nil {
		return
	}
	var session *recording.Recording
	if c.pages.song != nil {
		session = c.pages.song.session
	}
	c.layers.sounds.find(c.layers.address, session)
}

// hearMutes takes the faults of the mutes.
func (c *control) hearMutes(now time.Time) {
	if c.rack.mutes == nil {
		return
	}
	for _, fault := range c.rack.mutes.take() {
		c.pages.complain(c.facts(now), fault.message)
	}
}

// hearLayers takes the results of the requests.
func (c *control) hearLayers(ctx context.Context, now time.Time) {
	kit := c.layers
	if kit == nil {
		return
	}
	kit.heard = kit.player.take()
	if kit.heard.connected {
		kit.heardAt = now
	}
	for _, result := range kit.songs.take() {
		c.carryOut(ctx, c.pages.answer(c.facts(now), songAnswer{ID: result.id, Song: result.song, Gone: result.gone, Complaint: result.complaint}))
	}
	for _, each := range kit.heard.answers {
		if why := playerFault(each); why != "" && each.command.Do != playStop {
			c.carryOut(ctx, c.pages.refused(c.facts(now), each.command.Run, why))
		} else if why != "" {
			c.pages.stopFailed(each.command.Run)
		}
	}
}

// playerFault returns what the page says about a command that did nothing.
func playerFault(a playerAnswer) string {
	switch a.outcome {
	case playerRefused, playerNotNow:
		return "Can't play this: " + a.message
	case playerNoSink:
		return "You can't hear the layers. " + a.message
	case playerGone:
		return "The player didn't respond. Try again"
	case playerSlow:
		return "The song took too long to load. Try again"
	}
	return ""
}

// carryOut does what the pages decided, in that order. The player gets a load
// before the run that needs it.
func (c *control) carryOut(ctx context.Context, effects []effect) {
	for _, each := range effects {
		switch do := each.(type) {
		case pressRoom:
			c.press(ctx)
		case flipPart:
			c.flipPart(ctx, do.Name)
		case muteInputs:
			c.rack.mutes.press(do.Mixer, do.Inputs, do.Muted)
		case writeClock:
			c.writeClock(do, time.Now())
		case writeSequencer:
			c.writeSequencer(do, time.Now())
		case startRecording:
			c.roomWish = &roomWish{startRecording: do, why: "Take canceled: the recorder wasn't ready in time"}
		case stopRecording:
			c.stopRoom(ctx, do)
		case writeSong:
			c.writeSong(do)
		case playerLoad:
			c.layers.player.load(do)
		case playerMix:
			c.layers.player.mixes(do)
		case playerCommand:
			c.layers.player.play(do)
		case unloadPlayer:
			c.layers.player.unload()
		}
	}
}

func (c *control) writeSong(do writeSong) {
	if do.Create != nil {
		c.layers.songs.create(do.ID, *do.Create, do.Until)
		return
	}
	c.layers.songs.edit(do.ID, do.Name, do.UID, do.Until, do.Change)
}

// drawPage adds the page to a picture. A message about a key comes before the one
// of the room, and one about a muted playback after it.
func (c *control) drawPage(p *picture, now time.Time) {
	f := c.facts(now)
	page, message := c.pages.draw(f)
	p.Page = page
	if c.layers != nil {
		// The screen asks for a wave as soon as a page names it.
		c.waves.show(c.layers.address, c.pages.layersOfWaves())
	}
	if p.PlayAlong != nil && f.clock.wanted != nil {
		p.PlayAlong.Rests = c.pages.clockGoes(f)
		for index, part := range p.PlayAlong.Parts {
			if slices.Contains(clockKeys, strings.ToLower(part.Key)) {
				p.PlayAlong.Parts[index].Key = ""
			}
		}
	}
	if message != "" {
		p.Message = message
	}
	if p.Message == "" {
		p.Message = c.pages.silence(f)
	}
}
