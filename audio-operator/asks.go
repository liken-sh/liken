package main

// A client patches status.commands.volume with an absolute target.
// A newer command supersedes any previous one still waiting. Replaying
// a command could undo a later turn of the speaker's own knob.
//
// A command bypasses settleWindow because a volume change needs no
// ResourceSlice update and a held key sends several commands a second.

import (
	"context"
	"fmt"
	"os"
)

func (s *Sink) volumeAsk() *VolumeCommand {
	if s.Status.Commands == nil {
		return nil
	}
	return s.Status.Commands.Volume
}

func askTime(sink *Sink) string {
	if ask := sink.volumeAsk(); ask != nil {
		return ask.At
	}
	return ""
}

// The command already on the Sink at startup or when a speaker moves
// belongs to the previous operator. A speaker can move away and back,
// so the name alone cannot tell us whether we handled its last command.
func (e *endpointControl) noteAsk(sink *Sink) {
	if _, seen := e.asks[sink.Metadata.Name]; !seen || sink.Status.Node != e.machine {
		e.asks[sink.Metadata.Name] = askTime(sink)
	}
}

// Report the successful write now so clients can use it before the
// settle window closes. The next pass reads the device again.
func (e *endpointControl) reportAsk(sink *Sink, level levelWrite) error {
	return e.settleSinkStatus(sink, func(published EndpointStatus) (EndpointStatus, bool) {
		observed := EndpointObserved{}
		if published.Observed != nil {
			observed = *published.Observed
		}
		observed.Volume, observed.Mute = level.Volume, level.Mute
		status := published
		status.Observed = &observed
		// A Bluetooth speaker can move while we report the level.
		// Check the owner again on the copy read after a conflict.
		return status, published.Node == e.machine
	})
}

// Save the level we sent because an idle node can report stale gain.
// Leave the declaration alone so the next pass preserves the command.
func (e *endpointControl) applyAsks(ctx context.Context) bool {
	sinks, err := e.readSinks()
	if err != nil {
		fmt.Fprintf(os.Stderr, "reading the Sinks for their volume requests: %v\n", err)
		return false
	}
	applied := false
	for index := range sinks {
		sink := &sinks[index]
		name := sink.Metadata.Name
		last, seen := e.asks[name]
		e.asks[name] = askTime(sink)
		ask := sink.volumeAsk()
		if !seen || ask == nil || ask.At == last {
			continue
		}
		facts, present := e.latest[name]
		if !present || !facts.HasNode {
			fmt.Fprintf(os.Stderr, "%s: dropped the volume request at %s, because the Sink's endpoint has no node\n", name, ask.At)
			continue
		}
		limit := maximumVolume(sink.Spec.declaration().Max)
		level := levelWrite{Volume: new(min(ask.Level, limit)), Mute: &ask.Mute}
		if err := e.applyLevel(ctx, facts, level); err != nil {
			e.readings.controlFailed(operationVolume)
			fmt.Fprintf(os.Stderr, "%s: applying the volume request at %s: %v\n", name, ask.At, err)
			continue
		}
		fmt.Printf("%s: set %s for the volume request at %s\n", name, level, ask.At)
		if record, known := e.nodes[name]; known {
			record.written = &level
			e.nodes[name] = record
		}
		if err := e.reportAsk(sink, level); err != nil {
			fmt.Fprintf(os.Stderr, "%s: reporting the volume request at %s: %v\n", name, ask.At, err)
		}
		applied = true
	}
	return applied
}
