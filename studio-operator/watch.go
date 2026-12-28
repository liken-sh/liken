package main

import (
	"context"
	"fmt"
	"os"
	"time"

	resourceapi "k8s.io/api/resource/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/cache"

	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/studio-operator/studio"
)

var (
	studiosResource = schema.GroupVersionResource{Group: studio.APIGroup, Version: "v1alpha1", Resource: "studios"}
	mixersResource  = schema.GroupVersionResource{Group: studio.APIGroup, Version: "v1alpha1", Resource: "mixers"}
	sourcesResource = schema.GroupVersionResource{Group: "audio.liken.sh", Version: "v1alpha1", Resource: "sources"}
	classesResource = schema.GroupVersionResource{Group: "resource.k8s.io", Version: "v1", Resource: "deviceclasses"}
	slicesResource  = schema.GroupVersionResource{Group: "resource.k8s.io", Version: "v1", Resource: "resourceslices"}
)

// watchedKinds are the values of the kind label of
// studio_watch_restarts_total.
var watchedKinds = []string{
	studio.StudioKind, studio.MixerKind, "Source", "DeviceClass", "ResourceSlice", "MidiPort", "MidiConnection", "Synthesizer",
}

// retryDelay is the wait before the pass that follows a failed one, such
// as one whose status write the API server refused while it restarted.
// No event follows such a failure.
const retryDelay = 30 * time.Second

// watched has the watch of each kind that a pass reads. A pass needs the
// kinds of the audio. It runs without the MIDI kinds, because a recording
// of the audio doesn't need them.
type watched struct {
	studios, mixers, sources, classes, slices *informer.Collection
	ports, connections, synthesizers          *informer.Collection
}

func (w watched) audio() []*informer.Collection {
	return []*informer.Collection{w.studios, w.mixers, w.sources, w.classes, w.slices}
}

func (w watched) all() []*informer.Collection {
	return append(w.audio(), w.ports, w.connections, w.synthesizers)
}

func (w watched) midi() midiView {
	// Look for the unread stores first. A store that completes after that
	// starts another pass.
	var unread []string
	for _, kind := range []struct {
		name  string
		store *informer.Collection
	}{{"MidiPorts", w.ports}, {"MidiConnections", w.connections}, {"Synthesizers", w.synthesizers}} {
		if !kind.store.Synced() {
			unread = append(unread, kind.name)
		}
	}
	ports, held := w.ports.View(), w.synthesizers.View()
	return midiView{
		unread: unread, kindMissing: ports.Absent, ports: informer.CachedList[midiPort](ports),
		connections:  informer.CachedList[midiConnection](w.connections.View()),
		synthesizers: synthesizers{kindMissing: held.Absent, items: informer.CachedList[synthesizer](held)},
	}
}

// synced reports whether every store of the audio is complete. A pass
// before that would report that a Source is missing when the operator
// hasn't read the Sources yet.
func (w watched) synced() bool {
	for _, collection := range w.audio() {
		if !collection.Synced() {
			return false
		}
	}
	return true
}

// run watches the cluster and the mixers, and runs a pass for each
// change until ctx ends. When it returns, no pass and no command is running,
// every connection to a mixer is closed, and every watch has stopped, so the
// caller can release the Lease.
func (o *operator) run(ctx context.Context, watcher dynamic.Interface) {
	wake := make(chan struct{}, 1)
	signal := func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
	// A watch that recovers starts a pass, because passes stop while the
	// API server forbids a watch of the audio's kinds. A list that it
	// forbids starts one too, which reports a MIDI kind that the operator
	// can no longer read.
	forbidden := func(err error) {
		if apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err) {
			signal()
		}
	}
	follow := func(kind string, resource schema.GroupVersionResource, handler cache.ResourceEventHandler, absent func(error) bool) *informer.Collection {
		return informer.Start(ctx, watcher, informer.Source{Resource: resource}, informer.Options{
			Handler: handler, Synced: signal, Recovered: signal, ListFailed: forbidden, Absent: absent,
			Reopened: o.metrics.watchRestarts.WithLabelValues(kind).Inc,
		})
	}
	// The Source kind is absent until someone installs audio-operator, and
	// the MIDI kinds until someone installs midi-operator. The informer of
	// an absent kind lists again every few minutes, because the API server
	// sends no event to this watch when a CRD appears.
	o.units = newMixerUnits(o.dial, signal)
	o.commands = newMuteCommands(o.units, signal)
	o.watched = watched{
		studios: follow(studio.StudioKind, studiosResource, markHandler(signal, studioMark), nil),
		mixers:  follow(studio.MixerKind, mixersResource, o.commands.handler(ctx, markHandler(signal, mixerMark)), nil),
		sources: follow("Source", sourcesResource, markHandler(signal, sourceMark), apierrors.IsNotFound),
		classes: follow("DeviceClass", classesResource, markHandler(signal, classMark), nil),
		slices:  follow("ResourceSlice", slicesResource, markHandler(signal, sliceMark), nil),

		ports:        follow("MidiPort", portsResource, markHandler(signal, portMark), apierrors.IsNotFound),
		connections:  follow("MidiConnection", connectionsResource, markHandler(signal, connectionMark), apierrors.IsNotFound),
		synthesizers: follow("Synthesizer", synthesizersResource, markHandler(signal, synthesizerMark), apierrors.IsNotFound),
	}
	defer func() {
		o.units.stopAll()
		for _, collection := range o.watched.all() {
			<-collection.Done()
		}
		// The watch of the Mixers has ended, so no command follows.
		o.commands.running.Wait()
	}()

	var retry <-chan time.Time
	for {
		select {
		case <-ctx.Done():
		case <-wake:
		case <-retry:
		}
		// select picks at random when a wake and the end of ctx are both
		// ready, so check again before a pass starts.
		if ctx.Err() != nil {
			return
		}
		if !o.watched.synced() {
			continue
		}
		retry = nil
		if err := o.pass(ctx); err != nil {
			fmt.Fprintf(os.Stderr, "studio-operator: %v\n", err)
			retry = time.After(retryDelay)
		}
	}
}

// The marks are the parts of each kind whose change can change a status.
// The operator writes only the status of a Studio or a Mixer, so its own
// writes don't change their marks and start no pass. A mark has the UID,
// because an object that was deleted and created again while the watch
// was down arrives as an update. A mark leaves out the commands in the
// status, which muteCommands takes.
func studioMark(s studio.Studio) string { return fmt.Sprint(s.Metadata.UID, s.Metadata.Generation) }
func mixerMark(m studio.Mixer) string   { return fmt.Sprint(m.Metadata.UID, m.Metadata.Generation) }

func sourceMark(s audioSource) string {
	ready := s.ready()
	return fmt.Sprintf("%s %q %s %q", s.Metadata.UID, s.Status.Node, ready.Status, ready.Message)
}

func portMark(p midiPort) string { return fmt.Sprintf("%s %q", p.Metadata.UID, p.Status.Node) }

func connectionMark(c midiConnection) string {
	return fmt.Sprintf("%s %q %q %v", c.Metadata.UID, c.Status.From, c.Status.To, c.connected())
}

func classMark(c resourceapi.DeviceClass) string { return fmt.Sprint(c.UID, c.ResourceVersion) }

// A ResourceSlice has no status, so each new version is a new spec.
func sliceMark(s resourceapi.ResourceSlice) string { return fmt.Sprint(s.UID, s.ResourceVersion) }

// markHandler starts a pass when an object is added or deleted, and when
// an update changes its mark. An object that doesn't convert is reported
// and starts a pass, because a needless pass costs less than a missed
// change.
func markHandler[T any](signal func(), mark func(T) string) cache.ResourceEventHandler {
	return cache.ResourceEventHandlerFuncs{
		AddFunc:    func(any) { signal() },
		DeleteFunc: func(any) { signal() },
		UpdateFunc: func(previous, current any) {
			before, earlier := informer.Convert[T](previous)
			after, err := informer.Convert[T](current)
			if err != nil {
				informer.Report("a new copy", err)
			}
			if err != nil || earlier != nil || mark(before) != mark(after) {
				signal()
			}
		},
	}
}
