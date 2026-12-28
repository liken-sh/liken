package main

// What a session saves of the song that it plays along to: the tracks, which
// follow from the channels that the splitter offers, and the session file of
// the song's own recorder.

import (
	"fmt"
	"slices"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
)

// addBacking puts the song into a new snapshot, and returns the condition that
// says so, or why the session starts without the song. A session never waits
// for one.
func (c *cluster) addBacking(r *recording.Recording, taken *recording.Snapshot) []conditions.Condition {
	if r.Spec.PlayAlong == nil {
		return nil
	}
	name := r.Spec.PlayAlong.Recorder
	without := func(why string) []conditions.Condition {
		return []conditions.Condition{ofBacking.failed(waiting{reasonSplitterNotReady, why + ", so the session started without the song. Its tracks aren't affected"})}
	}
	from, found := c.recorders[r.Metadata.Namespace+"/"+name]
	if !found {
		return without(fmt.Sprintf("The namespace %s has no Recorder named %s", r.Metadata.Namespace, name))
	}
	offered := from.Status.PlayAlong
	if offered == nil || offered.Node == "" || offered.ResourceClaimName == "" {
		return without(fmt.Sprintf("The splitter of the Recorder %s wasn't ready", name))
	}
	taken.PlayAlong = &recording.BackingSource{Model: offered.Model, Node: offered.Node, ResourceClaimName: offered.ResourceClaimName, Parts: []string{}}
	for _, part := range offered.Parts {
		taken.PlayAlong.Parts = append(taken.PlayAlong.Parts, part.Name)
	}
	return []conditions.Condition{backingPending("The recording of the song starts once the session has audio")}
}

func backingPending(why string) conditions.Condition {
	return conditions.Condition{Type: conditionPlayAlongCaptured, Status: conditions.Unknown, Reason: reasonSongPending, Message: why}
}

// backingTracks returns the tracks of a song: both sides of the whole song, and
// then of each part. The recorder refuses a whole file for one name that it
// can't use, so this leaves out such a part. The others keep their channels.
func backingTracks(from *recording.BackingSource) []recording.Track {
	if from == nil {
		return nil
	}
	var tracks []recording.Track
	for index, part := range append([]string{"song"}, from.Parts...) {
		if index > 0 && slices.Index(from.Parts, part) != index-1 || !dnsLabel.MatchString(part+"-right") || index > 0 && part == "song" {
			continue
		}
		tracks = append(tracks,
			recording.Track{Number: 2*index + 1, Name: part + "-left"},
			recording.Track{Number: 2*index + 2, Name: part + "-right"})
	}
	return tracks
}

// savedTracks returns how many tracks fill the outbox during a session. A song
// that stopped to leave space to the session takes none.
func savedTracks(r *recording.Recording) int {
	if held, _ := conditions.Find(r.Status.Conditions, conditionPlayAlongCaptured); held.Reason == recorderOutboxReserved {
		return len(r.Status.Snapshot.Tracks)
	}
	return len(r.Status.Snapshot.Tracks) + len(backingTracks(r.Status.Snapshot.PlayAlong))
}

// keptSpace is the space in the outbox that the song's recorder leaves to the
// session.
type keptSpace struct {
	Tracks  int `json:"tracks"`
	Seconds int `json:"seconds"`
}

// keptFor is how much audio of the session the outbox keeps room for. The song
// stops at that point, so that it never ends a session.
const keptFor = time.Hour

// backingSession returns the file for the song's recorder and its discard.
func backingSession(r *recording.Recording) sessionFile {
	from := r.Status.Snapshot.PlayAlong
	file := sessionFile{
		UID: backingUID(r), Name: r.Metadata.Name, Studio: r.Spec.Studio, Directory: recorderSession(r, nil).Directory + "/" + backingSuffix,
		Tracks: []sessionTrack{}, Groups: []recording.Group{}, Markers: []recording.Marker{},
		Wiring: sessionWiring{Source: from.Node, Channels: []recording.Channel{}},
		Node:   from.Node, AlignTo: r.Metadata.UID,
		KeepFree: &keptSpace{Tracks: len(r.Status.Snapshot.Tracks), Seconds: int(keptFor / time.Second)},
	}
	for _, track := range backingTracks(from) {
		file.Tracks = append(file.Tracks, sessionTrack{Name: track.Name, Channel: track.Number})
		file.Wiring.Channels = append(file.Wiring.Channels, recording.Channel{Number: track.Number, Name: track.Name})
	}
	return file
}

// backingArchiveSession returns the file for the Job that archives the song. It
// has what session.yaml says about the song.
func backingArchiveSession(r *recording.Recording) sessionFile {
	file := backingSession(r)
	file.Directory, file.Model = r.Status.PlayAlong.Archive.Directory, r.Status.Snapshot.PlayAlong.Model
	for _, each := range r.Status.PlayAlong.Without {
		file.Without = append(file.Without, recording.Without{Time: each.Time, Parts: list(each.Parts)})
	}
	return file
}

// passingChoice is how long a choice of parts has to last to have an entry of
// its own. The keys that choose the parts are letters, and a person can type
// something else on that keyboard. With an entry for each key, the status and
// session.yaml would have what they typed.
const passingChoice = 2 * time.Second

// mostChanges is how many choices of parts the status of a session keeps. The
// API server refuses an object that is too large, and then the operator
// couldn't write anything about the session any more.
const mostChanges = 1000

// noteWithout adds the parts that nobody hears now to the status, when they
// aren't the ones of the last entry. A choice that comes soon after another one
// takes its place. The first entry stays, because it is from the start of the
// session.
func (o *operator) noteWithout(r *recording.Recording, c *cluster) error {
	from, found := c.recorders[r.Metadata.Namespace+"/"+r.Spec.PlayAlong.Recorder]
	held := r.Status.PlayAlong.Without
	if !found || from.Spec.PlayAlong == nil {
		return nil
	}
	parts := slices.DeleteFunc(slices.Clone(r.Status.Snapshot.PlayAlong.Parts), func(part string) bool {
		return !slices.Contains(from.Spec.PlayAlong.Without, part)
	})
	if len(held) > 0 && slices.Equal(held[len(held)-1].Parts, parts) {
		return nil
	}
	next := recording.Without{Time: time.Now().UTC().Truncate(time.Millisecond), Parts: list(parts)}
	if last := len(held) - 1; last > 0 && next.Time.Sub(held[last].Time) < passingChoice {
		next.Time, held = held[last].Time, held[:last]
	}
	if len(held) >= mostChanges {
		return nil
	}
	if len(held) == 0 || !slices.Equal(held[len(held)-1].Parts, parts) {
		held = append(slices.Clone(held), next)
	}
	return o.update(r, func(s *recording.Status) { s.PlayAlong.Without = held })
}
