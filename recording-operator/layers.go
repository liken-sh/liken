package main

// What the operator does for a Recorder with spec.layers. It finds the returns
// in the Studio, runs the player (player.go), lets the keys write Songs and mute
// the inputs of the mixer (layersaccess.go), and writes LayersReady.
//
// No session waits for any of it.

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

// layersKey is the key of the player in what the operator remembers about
// refused creates. The splitter of the same Recorder has another one, so that
// neither shortens the wait of the other.
func layersKey(r *recording.Recorder) string { return r.Metadata.UID + "-layers" }

// settleLayers takes the player of a Recorder one step further, and returns the
// claims that it needs.
func (o *operator) settleLayers(r *recording.Recorder, c *cluster, mutes muteAccess) ([]string, error) {
	layers := r.Spec.PlaysLayers()
	if layers == nil {
		if err := errors.Join(o.removePlayer(r), o.removeLayersAccess(r)); err != nil {
			return nil, err
		}
		return nil, o.updateRecorder(r, func(s *recording.RecorderStatus) {
			s.PlayerAddress = ""
			dropCondition(s, conditionLayersReady)
		})
	}
	// The songs can be read and changed without a player too.
	locked, err := o.whileNotRefused(r, o.ensureLayersAccess)
	if err != nil {
		return nil, err
	}
	wish, why := c.playerWish(r, layers)
	if why == nil {
		alone, err := o.volumesNotShared(r)
		if err != nil {
			return nil, err
		}
		if alone != nil {
			why = &missing{waiting: *alone}
		}
	}
	used := o.claimsUsedBy(r, playerName(r))
	if why != nil && (!why.passing || len(used) == 0) {
		if err := o.removePlayer(r); err != nil {
			return nil, err
		}
		return nil, o.reportLayers(r, c, "", &why.waiting, mutes)
	}
	needed := used
	if why == nil {
		needed = []string{newSinkClaim(r, wish.sinkWish).Name}
		refused, err := o.whileNotRefused(r, func(r *recording.Recorder) (*waiting, error) { return o.ensurePlayer(r, wish) })
		if err != nil {
			return nil, err
		}
		if refused != nil {
			needed = append(needed, used...)
		} else {
			delete(o.refusals, layersKey(r))
		}
		locked = cmp.Or(refused, locked)
	}
	address, unready, err := o.playerState(r)
	if err != nil {
		return nil, err
	}
	return needed, o.reportLayers(r, c, address, cmp.Or(locked, unready), mutes)
}

// whileNotRefused runs a step that creates objects. It returns why something is
// missing that no later pass fixes by itself. After a create that the API server
// refused, it leaves out the step for a while, and the condition says why.
func (o *operator) whileNotRefused(r *recording.Recorder, step func(*recording.Recorder) (*waiting, error)) (*waiting, error) {
	if o.refusedLately(layersKey(r), conditionLayersReady) {
		return o.refusals[layersKey(r)].why, nil
	}
	taken, err := step(r)
	if refused := refusalIn(err); refused != nil {
		o.backOff(layersKey(r), conditionLayersReady)
		held := o.refusals[layersKey(r)]
		held.why = refused
		o.refusals[layersKey(r)] = held
		return refused, nil
	}
	return taken, err
}

// playerWish finds what the player needs in the Studio.
//
// A layer keeps its place only while the return and the inputs run on one clock,
// which they do when they are two sides of one card. studio-operator looks for a
// Sink on the card of the Mixer's Source. So the two are one card when the
// sessions record from the Mixer that has the returns.
func (c *cluster) playerWish(r *recording.Recorder, layers *recording.Layers) (playerWish, *missing) {
	const effect = "nobody can hear the layers of a song"
	from, tracks, unknown := c.selectTracks(r.Metadata.Namespace, r.Spec.Studio, r.Spec.Channels)
	if unknown != nil {
		return playerWish{}, &missing{waiting: *unknown}
	}
	track, why := returnsOf(&from, layers.BackingTrack, effect)
	if why != nil {
		return playerWish{}, why
	}
	entry := tracks[0].Source
	at := slices.IndexFunc(from.Spec.BackingTracks, func(t studio.BackingTrack) bool { return t.Name == layers.BackingTrack })
	if at < 0 || from.Spec.BackingTracks[at].Returns == nil {
		// The status is about another spec.
		return playerWish{}, &missing{waiting{reasonStudioNotReady, fmt.Sprintf("The Studio %s has just changed, and studio-operator hasn't read it yet", r.Spec.Studio)}, true}
	}
	recordsFrom := slices.ContainsFunc(from.Spec.Sources, func(e studio.SourceEntry) bool {
		return e.EntryName() == entry && e.Mixer == from.Spec.BackingTracks[at].Returns.Mixer
	})
	if !recordsFrom {
		return playerWish{}, &missing{waiting: waiting{reasonClocksDiffer, fmt.Sprintf(
			"The backing track %s plays on the Mixer %s, and the Recorder records from %s. Each has a clock of its own, so the layers of a song would drift apart. Name a backing track in layers.backingTrack whose returns are on %s",
			layers.BackingTrack, from.Spec.BackingTracks[at].Returns.Mixer, entry, entry)}}
	}
	if why := returnNotReady(&from, track, effect, false); why != nil {
		return playerWish{}, why
	}
	resolved, _ := from.Status.SourceFor(entry)
	if resolved.Node != track.Returns.Node {
		return playerWish{}, &missing{waiting: waiting{reasonClocksDiffer, fmt.Sprintf(
			"The Sink %s is on the node %q and the Source %q on the node %q, so they aren't one card. Each has a clock of its own, and the layers of a song would drift apart",
			track.Returns.Sink, track.Returns.Node, resolved.Source, resolved.Node)}}
	}
	node := c.sources[resolved.Source].Status.NodeName
	if node == "" {
		return playerWish{}, &missing{waiting{reasonSourceNotReady, fmt.Sprintf("The Source of %s has no PipeWire node now, so the player can't find the place of a layer. Check that the mixer is on", entry)}, true}
	}
	return playerWish{sinkWish: sinkWish{track.Returns.Class, track.Returns.Selector}, sourceNode: node, returns: track.Returns.Channels}, nil
}

// playerState returns the address of the player while it runs, and why it can't
// play the layers of a song, or nil when it can.
func (o *operator) playerState(r *recording.Recorder) (string, *waiting, error) {
	p, why, err := o.programPod(r, componentPlayer, playerName(r), playerContainer, reasonPlayerStarting)
	if why != nil || err != nil {
		o.players.stop(r.Metadata.UID)
		return "", why, err
	}
	address := recorderAddress(p)
	said := o.players.read(r.Metadata.UID, address)
	switch {
	case said.failure != nil:
		why = &waiting{reasonPlayerUnreachable, fmt.Sprintf("The player in the pod %s doesn't answer the operator: %v", p.Name, said.failure)}
	case said.state == nil:
		why = &waiting{reasonPlayerStarting, fmt.Sprintf("The player in the pod %s hasn't answered yet", p.Name)}
	case !said.state.works():
		why = &waiting{reasonPlayerFailed, "The player can't play the layers of a song: " + said.state.Message}
	}
	return address, why, nil
}

// reportLayers writes the player's address and LayersReady. A condition that is
// True also says what a person has to know although the player works.
func (o *operator) reportLayers(r *recording.Recorder, c *cluster, address string, why *waiting, mutes muteAccess) error {
	next := conditions.Condition{Type: conditionLayersReady, Status: conditions.True, Reason: reasonLayersReady}
	notes := []string{"The player can play the layers of a song"}
	if _, measured := r.Spec.Layers.Late(); !measured {
		notes = append(notes, "Nobody has measured layers.roundTrip, so a new layer can be some milliseconds late")
	}
	if mutes.missing != nil {
		notes = append(notes, "The keys can't mute an input of the mixer: "+mutes.missing.message)
	}
	next.Message = strings.Join(append(notes, c.studioNotes(r)...), ". ")
	if why != nil {
		next.Status, next.Reason, next.Message = conditions.False, why.reason, why.message
	}
	return o.updateRecorder(r, func(s *recording.RecorderStatus) { s.PlayerAddress = address }, next)
}
