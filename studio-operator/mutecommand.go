package main

// The mutes that clients ask for in status.commands.mute of a Mixer. A
// command goes from the watch straight to the driver, because a pass can wait
// for a status write, and somebody who presses a key listens for the mute.
// The result waits for the next pass, which is the only writer of the status.
//
// Nothing here writes a log line or posts an Event. The keys can come from
// somebody who types a password, and an Event is there for everyone who can
// read the namespace.

import (
	"context"
	"errors"
	"sync"
	"time"

	"k8s.io/client-go/tools/cache"

	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/studio-operator/mixer"
	"github.com/liken-sh/liken/studio-operator/studio"
)

// muteCommands has the last command of each input of each Mixer. It is empty
// when the process starts. So the commands that the watch delivers first are
// never sent, because the last process may have sent them.
type muteCommands struct {
	units *mixerUnits
	// changed starts a pass, which writes the results.
	changed func()
	// running counts the commands that wait for their mixer.
	running sync.WaitGroup

	mutex  sync.Mutex
	mixers map[string]*commandedMixer
}

type commandedMixer struct {
	// uid is the one of the Mixer, because a new one can have an old name.
	uid string
	// inputs has the same keys as studio.MixerCommands.Mute. An entry stays
	// after somebody removes its command, so that an ID is never sent twice.
	inputs map[string]*commandedInput
}

type commandedInput struct {
	id string
	// cancel ends the wait for the mixer. It is nil for a command that was
	// never sent.
	cancel context.CancelFunc
	// result is nil until the command has one. A command from before the
	// start of the process never gets one here.
	result *studio.CommandResult
}

func newMuteCommands(units *mixerUnits, changed func()) *muteCommands {
	return &muteCommands{units: units, changed: changed, mixers: map[string]*commandedMixer{}}
}

// handler takes the commands of each Mixer that the watch delivers, and then
// hands the change to next.
func (c *muteCommands) handler(ctx context.Context, next cache.ResourceEventHandler) cache.ResourceEventHandler {
	take := func(object any) {
		// next reports an object that doesn't convert, or the pass does.
		if item, err := informer.Convert[studio.Mixer](object); err == nil {
			c.take(ctx, &item)
		}
	}
	return cache.ResourceEventHandlerDetailedFuncs{
		AddFunc: func(object any, initial bool) {
			take(object)
			next.OnAdd(object, initial)
		},
		UpdateFunc: func(previous, current any) {
			take(current)
			next.OnUpdate(previous, current)
		},
		DeleteFunc: func(object any) {
			if item, err := informer.Convert[studio.Mixer](object); err == nil {
				c.forget(item.Metadata.Name)
			}
			next.OnDelete(object)
		},
	}
}

// take starts each command that it hasn't seen. The newest command of an input
// replaces the one before it, and has no effect on another input.
func (c *muteCommands) take(ctx context.Context, m *studio.Mixer) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	held, known := c.mixers[m.Metadata.Name]
	if known && held.uid != m.Metadata.UID {
		held.cancel()
		known = false
	}
	if !known {
		held = &commandedMixer{uid: m.Metadata.UID, inputs: map[string]*commandedInput{}}
		c.mixers[m.Metadata.Name] = held
	}
	if m.Status.Commands == nil {
		return
	}
	for input, command := range m.Status.Commands.Mute {
		last := held.inputs[input]
		if last != nil && last.id == command.ID {
			continue
		}
		next := &commandedInput{id: command.ID}
		held.inputs[input] = next
		if !known {
			continue
		}
		// The driver sends nothing for a wait that has ended, so the last
		// command can't reach the mixer after this one.
		if last != nil && last.cancel != nil {
			last.cancel()
		}
		if age := time.Since(command.At); age > studio.CommandLifetime || age < -studio.CommandLifetime {
			next.result = failure(command.ID, studio.ReasonExpired)
			c.changed()
			continue
		}
		driver := c.units.driver(m)
		if driver == nil {
			next.result = failure(command.ID, studio.ReasonUnreachable)
			c.changed()
			continue
		}
		waiting, cancel := context.WithCancel(ctx)
		next.cancel = cancel
		c.running.Go(func() {
			defer cancel()
			c.finish(next, driver.Mute(waiting, input, command.Muted))
		})
	}
}

// finish keeps the result of a command for the next pass. A command that a
// newer one replaced gets none, and neither does one whose wait ended with
// the process.
func (c *muteCommands) finish(input *commandedInput, err error) {
	if errors.Is(err, context.Canceled) {
		return
	}
	var result *studio.CommandResult
	switch {
	case err == nil:
		result = &studio.CommandResult{ID: input.id, Result: studio.ResultConfirmed}
	case errors.Is(err, mixer.ErrUnknownInput):
		result = failure(input.id, studio.ReasonUnknownInput)
	case errors.Is(err, mixer.ErrNotConfirmed):
		result = failure(input.id, studio.ReasonNotConfirmed)
	default:
		result = failure(input.id, studio.ReasonUnreachable)
	}
	c.mutex.Lock()
	input.result = result
	c.mutex.Unlock()
	c.changed()
}

func failure(id, reason string) *studio.CommandResult {
	return &studio.CommandResult{ID: id, Result: studio.ResultFailed, Reason: reason}
}

// results returns what a status write puts in status.results. It has the
// results that are there already, such as those of an earlier process, and the
// newer ones of this process. A result is dropped when its command is gone, so
// there are never more results than commands, which the CRD limits.
func (c *muteCommands) results(m *studio.Mixer) *studio.MixerResults {
	if m.Status.Commands == nil {
		return nil
	}
	c.mutex.Lock()
	defer c.mutex.Unlock()
	var sent map[string]*commandedInput
	if held, known := c.mixers[m.Metadata.Name]; known && held.uid == m.Metadata.UID {
		sent = held.inputs
	}
	next := map[string]studio.CommandResult{}
	for input, command := range m.Status.Commands.Mute {
		if m.Status.Results != nil {
			if result, written := m.Status.Results.Mute[input]; written {
				next[input] = result
			}
		}
		if own := sent[input]; own != nil && own.id == command.ID && own.result != nil {
			next[input] = *own.result
		}
	}
	if len(next) == 0 {
		return nil
	}
	return &studio.MixerResults{Mute: next}
}

func (c *muteCommands) forget(name string) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	if held, known := c.mixers[name]; known {
		held.cancel()
		delete(c.mixers, name)
	}
}

// cancel ends the wait of every command of a Mixer that is gone.
func (m *commandedMixer) cancel() {
	for _, input := range m.inputs {
		if input.cancel != nil {
			input.cancel()
		}
	}
}
