package main

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"time"

	"k8s.io/client-go/dynamic"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/kubernetes/memo"
	"github.com/liken-sh/liken/midi-operator/sequencer"
)

// One loop owns the private subscriptions and paces all the instruments
// on each cable, even when several device IDs share a MIDI THRU chain.
// The routing loop never waits for a reply or an instrument status write.
type instruments struct {
	*node
	watch    *informer.Collection
	written  *memo.Versions
	recorder *events.Recorder
	units    map[string]*instrument
	links    map[sequencer.Connection]bool
	found    inventory
	retry    time.Time
}

func (n *node) followSynthesizers(ctx context.Context, watcher dynamic.Interface) {
	wake := newWaker()
	watch := wake.follow(ctx, watcher, informer.Source{Resource: synthesizersResource, FieldSelector: "status.node=" + n.machine}, informer.Options{
		Handler: markHandler(wake.signal, instrumentMark), UnreadyOnWatchError: true,
	})
	defer func() { <-watch.Done() }()
	bus := &instruments{node: n, watch: watch, written: memo.New(),
		recorder: events.New(context.Background(), n.client, component, events.Options{Instance: n.machine}),
		units:    map[string]*instrument{}, links: map[sequencer.Connection]bool{}}
	defer bus.close()
	var timer <-chan time.Time
	for {
		sync := false
		select {
		case <-ctx.Done():
			return
		case bus.found = <-n.inventories:
			sync = true
		case <-wake:
			sync = true
		case <-timer:
			sync = !bus.retry.IsZero() && !time.Now().Before(bus.retry)
		case msg, open := <-n.router.Messages():
			if !open {
				return
			}
			for _, u := range bus.units {
				u.receive(msg)
			}
		}
		timer = nil
		if ctx.Err() != nil || !watch.Synced() || bus.found.jacks == nil {
			continue
		}
		if sync {
			bus.connect()
		}
		next := bus.advance(ctx)
		if !next.IsZero() {
			timer = time.After(time.Until(next))
		}
	}
}

func (b *instruments) close() {
	b.disconnect(nil)
	ctx, cancel := context.WithTimeout(context.Background(), events.ShutdownTimeout)
	defer cancel()
	if err := b.recorder.Shutdown(ctx); err != nil {
		b.report(err.Error())
	}
}

// A write of the readings or a result doesn't wake the loop.
func instrumentMark(s synthesizerObject) string {
	found, _ := conditions.Find(s.Status.Conditions, conditionPortsFound)
	cmd, _ := json.Marshal(s.Status.Commands)
	return fmt.Sprintf("%s %d %s %q %s %d %q", s.Metadata.UID, s.Metadata.Generation, s.Status.Node, s.Status.Ports, found.Status, found.ObservedGeneration, cmd)
}

func assigned(s *synthesizerObject, machine string) bool {
	found, _ := conditions.Find(s.Status.Conditions, conditionPortsFound)
	return s.Status.Node == machine && found.Status == conditions.True && found.ObservedGeneration == s.Metadata.Generation
}

func (b *instruments) connect() {
	b.retry = time.Time{}
	view := b.watch.View()
	items, err := informer.CurrentList[synthesizerObject](b.client, informer.Held{View: view, Versions: b.written}, synthesizerPath)
	if err != nil {
		b.report(fmt.Sprintf("reading the Synthesizers: %v", err))
		b.retry = time.Now().Add(nodeRetry)
		return
	}
	kept := map[string]*instrument{}
	wanted := map[sequencer.Connection]bool{}
	cables := map[sequencer.Address]*cableTime{}
	for _, u := range b.units {
		cables[u.in] = u.cable
	}
	own := b.router.SysExPort()
	for _, s := range items {
		in, ok := b.found.ends[destination][end(s.Status.Ports.In)]
		out, returns := b.found.ends[source][end(s.Status.Ports.Out)]
		if !assigned(&s, b.machine) || !ok || (s.Spec.MidiOut != nil && !returns) {
			continue
		}
		name := s.Metadata.Name
		u := b.units[name]
		if u == nil || !u.owns(&s) || u.in != in || u.out != out {
			u = newInstrument(s, in, out)
		} else {
			u.item = s
			u.takeCommand()
		}
		if cables[in] == nil {
			cables[in] = u.cable
		}
		u.cable = cables[in]
		kept[name] = u
		wanted[sequencer.Connection{From: own, To: in}] = true
		if returns {
			wanted[sequencer.Connection{From: out, To: own}] = true
		}
	}
	for name, u := range b.units {
		if u != kept[name] {
			u.release()
			b.written.Forget(name)
		}
	}
	b.units = kept
	b.disconnect(wanted)
	// A removed card can return at its old address with no subscriptions.
	// Connect is idempotent, so check again on each new inventory.
	failures := map[sequencer.Connection]error{}
	for link := range wanted {
		if err := b.router.Connect(link.From, link.To); err != nil {
			failures[link] = err
			b.retry = time.Now().Add(nodeRetry)
		} else {
			b.links[link] = true
		}
	}
	for _, u := range kept {
		err := failures[sequencer.Connection{From: own, To: u.in}]
		if err == nil {
			err = failures[sequencer.Connection{From: u.out, To: own}]
		}
		if err != nil {
			u.fail(reasonConnectFailed, fmt.Sprintf("The MIDI router refused a connection: %v", err))
		} else if u.reason == reasonConnectFailed {
			u.restart()
		}
	}
}

func (b *instruments) disconnect(keep map[sequencer.Connection]bool) {
	for l := range b.links {
		if keep[l] {
			continue
		}
		if err := b.router.Disconnect(l.From, l.To); err != nil {
			b.report(err.Error())
			b.retry = time.Now().Add(nodeRetry)
			continue
		}
		delete(b.links, l)
	}
}

// No request may outlive the assignment that started it.
func (u *instrument) owns(s *synthesizerObject) bool {
	return assigned(s, u.item.Status.Node) && u.item.Metadata.UID == s.Metadata.UID && u.item.Metadata.Generation == s.Metadata.Generation && u.item.Status.Ports == s.Status.Ports
}

func (b *instruments) advance(ctx context.Context) time.Time {
	next := b.retry
	for name, u := range b.units {
		if ctx.Err() != nil {
			return time.Time{}
		}
		due := u.deadline()
		if due.IsZero() || time.Now().Before(due) {
			next = earlier(next, due)
			continue
		}
		current, ok := informer.Cached[synthesizerObject](b.watch.View(), name)
		if !ok || !u.owns(current) || !reflect.DeepEqual(u.item.Status.Commands, current.Status.Commands) {
			continue
		}
		reading := u.cable.reader == u
		u.step(b)
		if reading && u.cable.reader == nil {
			// A timeout freed the cable. A second instrument may
			// already have yielded its turn to this reader.
			next = earlier(next, u.cable.after)
		}
		next = earlier(next, u.deadline())
	}
	return next
}

func earlier(a, b time.Time) time.Time {
	if a.IsZero() || !b.IsZero() && b.Before(a) {
		return b
	}
	return a
}
