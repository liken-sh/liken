package main

// The watch of the Songs of the namespace. It is apart from the watches that the
// space bar needs, so reachable in control.go doesn't depend on it. Without it
// only the pages of the songs are missing, for example in a cluster whose CRDs or
// roles are older than this program.

import (
	"context"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/client-go/dynamic"

	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/recording-operator/recording"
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

type songWatch struct {
	songs  *informer.Collection
	copies watchCopies[recording.Song]
	stop   context.CancelFunc
}

// startSongWatch calls signal after each change, as the other watches of control
// do.
func startSongWatch(ctx context.Context, watcher dynamic.Interface, namespace string, signal func()) *songWatch {
	ctx, cancel := context.WithCancel(ctx)
	return &songWatch{stop: cancel, songs: informer.Start(ctx, watcher, informer.Source{Resource: songsResource, Namespace: namespace},
		informer.Options{Handler: anyChange(signal), Synced: signal, Recovered: signal, Absent: apierrors.IsNotFound, UnreadyOnWatchError: true})}
}

// done stops the watch and returns when it has ended.
func (w *songWatch) done() {
	w.stop()
	<-w.songs.Done()
}

// look hands what the watch shows to the writer.
func (w *songWatch) look(songs *songWriter) kindSeen {
	kind := seenOf(w.songs)
	if kind != kindUnknown {
		songs.see(w.copies.list(w.songs.View()))
	}
	return kind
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
