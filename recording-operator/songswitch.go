package main

// The two ways to hear a song that people play along to: from the phone itself,
// or from the splitter, some seconds later and without some of its parts. The mute
// of the phone at the mixer is the switch, and nothing else stores the choice. So
// the key S, kubectl, and the mixer's own app do the same, and nobody hears the
// song twice.

import (
	"context"
	"fmt"
	"slices"

	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

// songSwitch is what the mixer says about the two ways.
type songSwitch struct {
	// phone has the inputs of the backing track. It is empty without a splitter
	// that could play the song.
	phone inputRow
	// playback is where the splitter plays.
	playback playbackInputs
	// direct means that people hear the phone itself. It is what the mixer said
	// last, and nil until it said something.
	direct *bool
}

// look takes what the mixer says now.
func (s *songSwitch) look(play *recording.PlayAlong, from *studio.Studio, mixers []studio.Mixer) {
	if play == nil {
		*s = songSwitch{}
		return
	}
	if from == nil {
		return
	}
	if s.phone.name != play.BackingTrack {
		*s = songSwitch{}
	}
	s.phone, s.playback = inputRow{name: play.BackingTrack}, playbackInputs{}
	at := slices.IndexFunc(from.Spec.BackingTracks, func(t studio.BackingTrack) bool { return t.Name == play.BackingTrack })
	if at < 0 || from.Spec.BackingTracks[at].Playback == "" {
		return
	}
	wired := wiredInputs(from, mixers)
	for _, name := range from.Spec.BackingTracks[at].Channels {
		s.phone.tracks = append(s.phone.tracks, wired[name])
	}
	s.playback = playbackAt(from, from.Spec.BackingTracks[at].Playback, mixers)
	if direct := s.phone.isHeard(); direct != nil {
		s.direct = direct
	}
}

// isHeard reports whether people hear at least one input of a row, and returns nil
// while the mixer hasn't said enough to know.
func (r inputRow) isHeard() *bool {
	unknown := len(r.tracks) == 0
	for _, track := range r.tracks {
		if track.muted == nil {
			unknown = true
		} else if !*track.muted {
			return new(true)
		}
	}
	if unknown {
		return nil
	}
	return new(false)
}

// lookSwitch reads the mixer for the splitter and the pages.
func (c *control) lookSwitch(ctx context.Context) {
	c.lookRack(ctx)
	c.song.look(c.playsAlong(), c.wired(), c.rack.mixers)
}

// switchSong mutes the phone, so that people hear the split song, or ends that
// mute. On the way to the split song, it also ends the mute of the inputs on which
// the song comes back, because the key asks to hear it. It never mutes those,
// because the layers of a song and the click are there too.
func (p *pages) switchSong(f facts, _ keyPress) {
	split := f.song.phone.mutedNext()
	if !split {
		p.mute(f.song.phone.tracks, false)
		return
	}
	if why := f.song.phone.deafens(); why != "" {
		p.complain(f, why)
		return
	}
	p.mute(f.song.phone.tracks, true)
	p.mute(f.song.playback.silenced(), false)
}

// deafens returns why a mute of the phone would also keep the song from the
// splitter, or an empty text.
func (r inputRow) deafens() string {
	for _, track := range r.tracks {
		switch {
		case track.tap.Tap == "":
			return fmt.Sprintf("A mute of %s could silence the splitter too, because the mixer hasn't said where its USB tap is. Check the tap at the mixer", r.name)
		case track.tap.FollowsMute():
			return fmt.Sprintf("A mute of %s would silence the splitter too, because its USB tap is after the mute. Move the tap before the mute", r.name)
		}
	}
	return ""
}

// otherWay names what the key S does.
func (s songSwitch) otherWay() string {
	if s.phone.mutedNext() {
		return "split"
	}
	return "direct"
}

// silence returns the message about a mixer that mutes what somebody is about to
// need, or an empty text.
func (p *pages) silence(f facts) string {
	switch {
	case p.song != nil && p.song.run != nil && f.layersAt.silent():
		return "The mixer mutes " + f.layersAt.name + ", so nobody can hear the layers and the click"
	case p.id() == pageMain && f.splits && f.song.playback.silent():
		return "The mixer mutes " + f.song.playback.name + ", so nobody can hear the song"
	}
	return ""
}
