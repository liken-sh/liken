package main

// The Mixers of the cluster, and the keys that mute their inputs. A Recorder
// needs them for the songs in layers and for a song that people play along to.
//
// The watch is apart from the ones that the space bar needs, so reachable in
// control.go doesn't depend on it. Without it only the mutes are missing, for
// example in a cluster whose CRDs or roles are older than this program.

import (
	"context"
	"slices"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/studio-operator/studio"
)

type rack struct {
	mutes *mutes
	// watch is nil while the Recorder needs no Mixer. The mutes stay, because one
	// can still wait for its result.
	watch *informer.Collection
	stop  context.CancelFunc
	// mixers has them as the watch showed them last.
	mixers []studio.Mixer
	copies watchCopies[studio.Mixer]
}

// lookRack starts and stops the watch, and takes what it shows. The loop of
// control calls it with every look, also when nothing changed, because a mute
// without a result has a time limit.
func (c *control) lookRack(ctx context.Context) {
	wanted := c.seen.recorder != nil && c.seen.recorder.Spec.MutesInputs()
	k := &c.rack
	switch {
	case wanted && k.watch == nil:
		if k.mutes == nil {
			k.mutes = newMutes(ctx, &c.live, c.presser.client, c.signal, c.log)
		}
		ctx, cancel := context.WithCancel(ctx)
		k.stop = cancel
		k.watch = informer.Start(ctx, c.watcher, informer.Source{Resource: mixersResource},
			informer.Options{Handler: anyChange(c.signal), Synced: c.signal, Recovered: c.signal, Absent: apierrors.IsNotFound, UnreadyOnWatchError: true})
	case !wanted && k.watch != nil:
		k.stop()
		ended := k.watch
		c.live.Go(func() { <-ended.Done() })
		k.watch, k.mixers = nil, nil
	}
	if k.watch != nil && seenOf(k.watch) != kindUnknown {
		k.mixers = k.copies.list(k.watch.View())
	}
	if k.mutes != nil {
		k.mutes.look(k.mixers)
	}
}

// done stops the watch and returns when it has ended.
func (k *rack) done() {
	if k.watch != nil {
		k.stop()
		<-k.watch.Done()
	}
}

// wanted adds the mutes that a key asked for and that the mixer hasn't confirmed
// yet.
func (k *rack) wanted(tracks []inputTrack) []inputTrack {
	tracks = slices.Clone(tracks)
	for at, track := range tracks {
		if k.mutes == nil {
			break
		}
		if muted, waits := k.mutes.wanted(track.mixer, track.input); waits {
			tracks[at].wanted = &muted
		}
	}
	return tracks
}

// wantedRows does the same for the rows of the inputs.
func (k *rack) wantedRows(rows []inputRow) []inputRow {
	rows = slices.Clone(rows)
	for index := range rows {
		rows[index].tracks = k.wanted(rows[index].tracks)
	}
	return rows
}

// playbackInputs are the inputs of a mixer on which people hear what a program
// plays on an entry of the Studio's playback. The zero value has none.
type playbackInputs struct {
	// name is the one of the entry, which a person chose for a message.
	name string
	// channels has the inputs that take each channel of the entry.
	channels [][]inputTrack
}

// playbackAt finds them in what the mixers say.
func playbackAt(from *studio.Studio, name string, mixers []studio.Mixer) playbackInputs {
	if from == nil {
		return playbackInputs{}
	}
	entry := from.Spec.PlaybackNamed(name)
	if entry == nil {
		return playbackInputs{}
	}
	found := playbackInputs{name: name}
	at := slices.IndexFunc(mixers, func(m studio.Mixer) bool { return m.Metadata.Name == entry.Mixer })
	for _, channel := range entry.Channels {
		var inputs []inputTrack
		if at >= 0 {
			for _, input := range mixers[at].Status.InputsFrom(channel) {
				inputs = append(inputs, inputTrack{number: input.Number, mixer: entry.Mixer, input: inputKeyOf(input.Number), muted: input.Muted})
			}
		}
		found.channels = append(found.channels, inputs)
	}
	return found
}

// withWishes returns the inputs with the mutes that a key asked for.
func (p playbackInputs) withWishes(k *rack) playbackInputs {
	next := playbackInputs{name: p.name}
	for _, inputs := range p.channels {
		next.channels = append(next.channels, k.wanted(inputs))
	}
	return next
}

// silenced returns the inputs that aren't known to be open.
func (p playbackInputs) silenced() []inputTrack {
	return slices.DeleteFunc(slices.Concat(p.channels...), func(t inputTrack) bool {
		muted := t.mutedSoon()
		return muted != nil && !*muted
	})
}

// silent reports whether nobody hears a program there, because the mixer mutes
// every input that takes its channels. An input that takes none of them is
// another fault, and the PlaybackReady condition of the Studio has it.
func (p playbackInputs) silent() bool {
	return len(p.channels) > 0 && !slices.ContainsFunc(p.channels, func(inputs []inputTrack) bool {
		return len(inputs) == 0 || slices.ContainsFunc(inputs, func(t inputTrack) bool {
			muted := t.mutedSoon()
			return muted == nil || !*muted
		})
	})
}
