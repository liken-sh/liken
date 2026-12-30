package main

// The Songs, which name stretches of Recordings. The operator writes where the
// files of these Recordings are to status.recordings, and copies the takes of a
// session into its session file at the end. It never writes the spec, and never
// deletes a file for a Song.

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/recording-operator/recording"
)

// songMark is what of a Song the operator acts on. Every key writes a Song, and
// most of them change nothing here.
func songMark(s recording.Song) string {
	mark := []string{s.Metadata.UID}
	for _, take := range s.Spec.Takes {
		if !slices.Contains(mark, take.Recording.UID) {
			mark = append(mark, take.Recording.UID)
		}
	}
	return fmt.Sprintf("%q", mark)
}

// filesOf returns where the files of a Song's takes are: an entry for each
// Recording that a take names, in the order of the takes.
//
// An entry with an archive stays when somebody deletes the Recording, and when
// the operator can't read it. Without an archive, the files were in the outbox,
// and they are gone with the Recording.
func (c *cluster) filesOf(s *recording.Song) []recording.SongRecording {
	var files []recording.SongRecording
	for _, take := range s.Spec.Takes {
		uid := take.Recording.UID
		if slices.ContainsFunc(files, func(f recording.SongRecording) bool { return f.UID == uid }) {
			continue
		}
		at := slices.IndexFunc(c.recordings, func(r recording.Recording) bool {
			return r.Metadata.UID == uid && r.Metadata.Namespace == s.Metadata.Namespace
		})
		held := s.Recording(uid)
		archived := held != nil && held.Archive != nil
		if at >= 0 {
			if next := filesIn(&c.recordings[at]); next.Archive != nil || !archived {
				files = append(files, next)
				continue
			}
		}
		if archived {
			files = append(files, *held)
		}
	}
	return files
}

func filesIn(r *recording.Recording) recording.SongRecording {
	held := recording.SongRecording{Name: r.Metadata.Name, UID: r.Metadata.UID, StartedAt: r.Status.StartedAt, SampleRate: r.Status.SampleRate, Frames: r.Status.Frames}
	if r.Status.Archive.Markers != "" && r.Status.Archive.Directory != "" {
		held.Archive = &recording.SongArchive{ClaimName: r.Spec.Archive.ClaimName, Directory: r.Status.Archive.Directory}
	}
	return held
}

// settleSongs writes the status of every Song that needs it.
func (o *operator) settleSongs(c *cluster) error {
	return o.settleSongsWith(c, func(*recording.Song) bool { return true })
}

func (o *operator) settleSongsWith(c *cluster, chosen func(*recording.Song) bool) error {
	var problems []error
	for _, each := range informer.CachedList[recording.Song](o.watched.songs.View()) {
		if each.Metadata.DeletionTimestamp != nil || !chosen(&each) {
			continue
		}
		status := 0
		_, err := informer.SettleStatus[recording.Song](o.client.WithObserver(func(outcome apiclient.Outcome) { status = outcome.Status }), o.songs, recording.SongPath(each.Metadata.Namespace, each.Metadata.Name), &each, func(held *recording.Song) bool {
			next := c.filesOf(held)
			if len(next) == len(held.Status.Recordings) && (len(next) == 0 || reflect.DeepEqual(next, held.Status.Recordings)) {
				return false
			}
			held.APIVersion, held.Kind, held.Status.Recordings = recording.APIVersion, recording.SongKind, next
			return true
		})
		if err != nil && !errors.Is(err, apiclient.ErrNotFound) {
			problems = append(problems, fmt.Errorf("the Song %s/%s: writing the status: %w", each.Metadata.Namespace, each.Metadata.Name, withoutNames(status, err)))
		}
	}
	return errors.Join(problems...)
}

// songPatience is how long a deleted Recording waits for the Songs that name it.
const songPatience = time.Minute

// tellSongs writes where the archive has the files of a Recording that is about
// to go. Nobody could find them for a take afterwards. A fault of a Song holds up
// the deletion for songPatience and no longer.
func (o *operator) tellSongs(r *recording.Recording, c *cluster) error {
	var err error
	if songs := o.watched.songs; !songs.Synced() && !songs.View().Absent && !o.watched.refusedSongs.Load() {
		err = errors.New("the operator hasn't read the Songs yet")
	}
	err = cmp.Or(err, o.settleSongsWith(c, func(s *recording.Song) bool {
		return s.Metadata.Namespace == r.Metadata.Namespace && slices.ContainsFunc(s.Spec.Takes, func(t recording.Take) bool { return t.Recording.UID == r.Metadata.UID })
	}))
	if err != nil && time.Since(*r.Metadata.DeletionTimestamp) >= songPatience {
		o.log("the Recording %s/%s is deleted, and a Song doesn't have the directory of its files: %v", r.Metadata.Namespace, r.Metadata.Name, err)
		return nil
	}
	return err
}

// maxSessionSong is the size of a song from which on the session file has none.
// The file is in a ConfigMap, which can have 1 MiB, and without it nothing would
// archive the audio.
const maxSessionSong = 512 << 10

// songAtTheEnd returns what session.yaml says about the Song of a session that is
// over, or nil. A fault here must not keep the audio from the archive. The takes
// are still in the Song then.
func (o *operator) songAtTheEnd(r *recording.Recording) *sessionSong {
	if r.Spec.Song == "" {
		return nil
	}
	song, err := o.readSong(r.Metadata.Namespace, r.Spec.Song)
	if err != nil {
		o.log("session.yaml of the Recording %s/%s has no takes: %v", r.Metadata.Namespace, r.Metadata.Name, err)
		return nil
	}
	if song == nil || song.Spec.SampleRate <= 0 {
		return nil
	}
	// The length in the status can still be the one that the operator heard last.
	// A take without an end goes on to the end of the files.
	song.Status.Recordings = nil
	held := songInSession(song, r.Metadata.UID)
	if body, err := json.Marshal(held); err != nil || len(body) > maxSessionSong {
		o.log("session.yaml of the Recording %s/%s has no takes, because the Song %s is too large: %d bytes", r.Metadata.Namespace, r.Metadata.Name, r.Spec.Song, len(body))
		return nil
	}
	return held
}

// readSong returns nil for a Song that doesn't exist. An operator that has just
// started may not have the Songs yet, and session.yaml is written only once.
func (o *operator) readSong(namespace, name string) (*recording.Song, error) {
	if o.watched.songs.Synced() {
		for _, each := range informer.CachedList[recording.Song](o.watched.songs.View()) {
			if each.Metadata.Namespace == namespace && each.Metadata.Name == name {
				return &each, nil
			}
		}
		return nil, nil
	}
	song, err := apiclient.Get[recording.Song](o.client, recording.SongPath(namespace, name))
	if errors.Is(err, apiclient.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading the Song %s: %w", name, err)
	}
	return song, nil
}
