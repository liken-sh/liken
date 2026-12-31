package main

// A session has up to three sets of files, each from a recorder of its own: its
// tracks, the song that it plays along to, and the notes of the sequencers. Each set
// has its own directory in the outbox, its own Jobs, its own progress in the status,
// and its own condition. So the Jobs of the song can fail for good, and the
// session's don't change.

import (
	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
)

// backingSuffix is what the names and the uid of the song's objects and its
// directory add to the session's.
const backingSuffix = "play-along"

// fileSet is one of the sets of files.
type fileSet struct {
	// noun is what messages call it.
	noun string
	// prefix starts the last part of the names of its Jobs, before the
	// command.
	prefix string
	// condition says whether the archive has the files.
	condition string
	// note ends each message about a failure, and can be empty.
	note string

	progress func(*recording.Status) *recording.Archive
	// files returns the names of the files that the archive must have.
	files func(*recording.Recording) []string
	// hasAudio reports whether the recorder ever told the operator about
	// audio.
	hasAudio func(*recording.Recording) bool
	// hasDirectory reports whether the outbox must have a directory of the
	// files, so that a Job that finds none failed.
	hasDirectory func(*recording.Recording) bool
	// key is the uid of the set, which is unique like the Recording's.
	key func(*recording.Recording) string
}

var ofSession = fileSet{
	noun: "session", condition: conditionArchived, hasAudio: hasAudio,
	progress: func(s *recording.Status) *recording.Archive { return &s.Archive },
	files:    func(r *recording.Recording) []string { return archivedFiles(r.Status.Snapshot.Tracks) },
	hasDirectory: func(r *recording.Recording) bool {
		return hasAudio(r) || r.Status.Recorder == recording.RecorderStarted
	},
	key: func(r *recording.Recording) string { return r.Metadata.UID },
}

var ofBacking = fileSet{
	noun: "song", prefix: backingSuffix + "-", condition: conditionPlayAlongCaptured, hasAudio: backingHasAudio, key: ofSuffix(backingSuffix),
	progress: func(s *recording.Status) *recording.Archive { return &s.PlayAlong.Archive },
	files: func(r *recording.Recording) []string {
		return archivedFiles(backingTracks(r.Status.Snapshot.PlayAlong))
	},
	// The recorder of a song can end before it makes the directory, and then
	// there is no song to miss. Its Job must not keep the Recording for that.
	hasDirectory: backingHasAudio,
}

func backingHasAudio(r *recording.Recording) bool { return r.Status.PlayAlong.StartedAt != nil }

func ofSuffix(suffix string) func(*recording.Recording) string {
	return func(r *recording.Recording) string { return r.Metadata.UID + "-" + suffix }
}

func (f fileSet) job(r *recording.Recording, command string) string {
	return childName(r, f.prefix+command)
}

func (f fileSet) failed(why waiting) conditions.Condition {
	if f.note != "" {
		why.message += ". " + f.note
	}
	return conditions.Condition{Type: f.condition, Status: conditions.False, Reason: why.reason, Message: why.message}
}

// archivedFiles returns the files that the archive has for these tracks.
func archivedFiles(tracks []recording.Track) []string {
	var files []string
	for _, track := range tracks {
		files = append(files, track.Name+".wav")
	}
	return append(files, "session.yaml")
}
