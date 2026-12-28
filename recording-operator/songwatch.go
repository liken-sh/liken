package main

// The watches that a song in layers needs: the Songs of the namespace, and the
// Mixers, whose status has the mutes. They are apart from the watches that the
// space bar needs, so reachable in control.go doesn't depend on them. Without
// them only the pages of the songs and the mutes are missing, for example in a
// cluster whose CRDs or roles are older than this program.

import (
	"context"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"

	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

// kindSeen is what control knows about the objects of a kind.
type kindSeen string

const (
	// kindUnknown means that the watch is behind, or that control may not read
	// the kind. What it showed last stays.
	kindUnknown kindSeen = "unknown"
	// kindMissing means that the cluster has no such kind.
	kindMissing kindSeen = "missing"
	kindThere   kindSeen = "there"
)

type songWatches struct {
	songs, mixers *informer.Collection
	stop          context.CancelFunc
	// rack has the Mixers as the watch showed them last.
	rack []studio.Mixer
}

// startSongWatches calls signal after each change, as the other watches of
// control do.
func startSongWatches(ctx context.Context, watcher dynamic.Interface, namespace string, signal func()) *songWatches {
	ctx, cancel := context.WithCancel(ctx)
	follow := func(resource schema.GroupVersionResource, namespace string) *informer.Collection {
		return informer.Start(ctx, watcher, informer.Source{Resource: resource, Namespace: namespace},
			informer.Options{Handler: anyChange(signal), Synced: signal, Recovered: signal, Absent: apierrors.IsNotFound, UnreadyOnWatchError: true})
	}
	return &songWatches{songs: follow(songsResource, namespace), mixers: follow(mixersResource, ""), stop: cancel}
}

// done stops the watches and returns when both have ended.
func (w *songWatches) done() {
	w.stop()
	<-w.songs.Done()
	<-w.mixers.Done()
}

// look hands what the watches show to the writers. The loop of control calls it
// with every look, also when nothing changed, because a mute without a result
// has a time limit.
func (w *songWatches) look(songs *songWriter, muted *mutes) (songKind, mixerKind kindSeen) {
	songKind, mixerKind = seenOf(w.songs), seenOf(w.mixers)
	if songKind != kindUnknown {
		songs.see(informer.CachedList[recording.Song](w.songs.View()))
	}
	if mixerKind != kindUnknown {
		w.rack = informer.CachedList[studio.Mixer](w.mixers.View())
	}
	muted.look(w.rack)
	return songKind, mixerKind
}

func seenOf(watched *informer.Collection) kindSeen {
	switch {
	case !watched.Synced():
		return kindUnknown
	case watched.View().Absent:
		return kindMissing
	}
	return kindThere
}

// openSong returns the name of the Song that the session on the screen records
// takes for, and an empty name without one. After a restart, control finds the
// open song in this way.
func (s sight) openSong() string {
	if r := s.active(); r != nil {
		return r.Spec.Song
	}
	return ""
}
