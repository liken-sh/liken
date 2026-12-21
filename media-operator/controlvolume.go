package main

import (
	"reflect"
	"time"

	"github.com/liken-sh/liken/kubernetes/informer"
)

// A new level or mute is feedback for the volume engine. Treating it as
// a handoff would drop the pending target and suppress the rest of the
// held key. Any other change still needs the full binding checks.
func (b *controlBinding) volumeUpdate(next *ProviderReport) bool {
	if !b.device().reported || next == nil || next.Volume == nil {
		return false
	}
	report, volume := *b.provider, *b.provider.Volume
	volume.Level, volume.Mute = next.Volume.Level, next.Volume.Mute
	report.Volume = &volume
	return reflect.DeepEqual(&report, next)
}

// The allocation can move while the API server processes the write.
// Resolve the screen again without the pass's cached device lookup.
func (o *operator) sameVolumeScreen(p *Player, b *controlBinding) bool {
	o.screenCache = nil
	return reflect.DeepEqual(b.report.Screen, o.controlScreen(p, b.report.Play))
}

// A failed apply can leave an unsent request in memory until another
// pass. Keep a request already in the API server, but never publish a
// delayed request against a different generation or screen.
func (report *PlayerReport) canRetryVolume(old *PlayerReport, now time.Time) bool {
	ask := report.VolumeAsk
	if ask == nil || old == nil || old.Session != report.Session || old.UID != report.UID {
		return false
	}
	if old.VolumeAsk != nil && ask.ID <= old.VolumeAsk.ID {
		return *old.VolumeAsk == *ask
	}
	at, err := time.Parse(time.RFC3339Nano, ask.At)
	return err == nil && !at.After(now) && now.Sub(at) < 5*time.Second &&
		old.Generation == report.Generation && reflect.DeepEqual(old.Screen, report.Screen)
}

// Retry only the very same request, with the same ID and timestamp.
// If either writer changed anything else, the next pass must decide
// which requests still apply.
func (o *operator) volumeRetry(c *PlayerControl, b *controlBinding) *PlayerControl {
	old := c.Status.Player
	if !b.report.canRetryVolume(old, o.now()) || reflect.DeepEqual(old.VolumeAsk, b.report.VolumeAsk) {
		return nil
	}
	ns, name := c.Metadata.Namespace, c.Metadata.Name
	next, err := informer.ReadFresh[PlayerControl](o.client, o.view.controls.Versions, namespacedKey(ns, name), controlPath(ns, name))
	if err != nil || next.Metadata.deleting() || next.Metadata.UID != c.Metadata.UID || next.Metadata.Generation != c.Metadata.Generation ||
		next.Spec != c.Spec || !reflect.DeepEqual(next.Status.Player, old) || !b.volumeUpdate(next.Status.Provider) {
		return nil
	}
	p, err := o.view.FreshPlayer(o.client, ns, c.Spec.PlayerRef.Name)
	if err != nil || p.Metadata.deleting() || p.Metadata.UID != b.report.UID || p.Metadata.Generation != b.report.Generation ||
		p.controlChoice() != (ControlChoice{Mode: controlExternal, Name: name}) || !o.sameVolumeScreen(p, b) {
		return nil
	}
	now := o.now()
	if !b.report.canRetryVolume(old, now) || !b.live(now) {
		return nil
	}
	return next
}
