package main

import (
	"crypto/rand"
	"fmt"
	"os"
	"reflect"
	"sync"
	"time"

	"github.com/liken-sh/liken/kubernetes/informer"
)

// Only the pass applies PlayerControl status. Bus handlers and the
// volume engine leave requests here and wake the pass, so one apply
// always carries the facts and all the latest requests together.
type playerControls struct {
	mutex sync.Mutex
	bound map[string]*controlBinding
}

type controlBinding struct {
	name, uid  string
	generation int64
	report     PlayerReport
	provider   *ProviderReport
	lease      ProviderLeaseRef
	term       providerTerm
	seen       int64
	sequence   int64
	baseline   time.Time
	failed     bool
}

func (b *controlBinding) rotate(now time.Time) {
	b.report.Session = rand.Text()
	b.report.InputAsk = nil
	b.report.VolumeAsk = nil
	b.report.PowerAsk = nil
	b.provider = nil
	b.term = providerTerm{}
	b.lease = ProviderLeaseRef{}
	b.seen = 0
	b.baseline = now
}

func (b *controlBinding) live(now time.Time) bool {
	return b != nil && !b.failed && b.provider != nil && b.term.live(now)
}

// Until the Lease watch has delivered its first snapshot the report
// cannot authorize a request. Check the previous term even if the
// provider cleared its block between leaders.
func (o *operator) followProvider(b *controlBinding, p *ProviderReport, now time.Time) {
	b.provider = nil
	current := p != nil && p.Session == b.report.Session
	if b.term.known {
		term := o.view.leases.read(b.lease)
		if term.term != b.term.term || !now.Before(term.deadline) || current && p.LeaseRef != b.lease {
			b.rotate(now)
			return
		}
		b.term = term
	}
	if !current {
		return
	}
	term := o.view.leases.read(p.LeaseRef)
	if !term.known {
		return
	}
	if term.holder != p.LeaseRef.HolderIdentity || !now.Before(term.deadline) {
		b.rotate(now)
		return
	}
	if !b.term.known && p.ScreenAsk != nil {
		b.seen = p.ScreenAsk.ID
	}
	b.term, b.lease, b.provider = term, p.LeaseRef, p
}

func (o *operator) controlInput(key, action string) {
	o.controls.mutex.Lock()
	defer o.controls.mutex.Unlock()
	b := o.controls.bound[key]
	now := o.now()
	if !b.live(now) || action == inputEnsure && b.provider.InputSelected {
		return
	}
	b.sequence++
	b.report.InputAsk = &ControlAction{ID: b.sequence, Action: action, At: now.UTC().Format(time.RFC3339Nano)}
	signalWake(o.wake)
}

func (o *operator) controlVolume(key string, d volumeDevice, ask VolumeAsk) {
	o.controls.mutex.Lock()
	defer o.controls.mutex.Unlock()
	b := o.controls.bound[key]
	if !b.live(o.now()) || !d.sameRoute(b.device()) {
		return
	}
	b.sequence++
	b.report.VolumeAsk = &ControlVolumeAsk{ID: b.sequence, At: ask.At, Level: ask.Level, Mute: ask.Mute}
	signalWake(o.wake)
}

func (o *operator) relayProviderScreen(player *Player, b *controlBinding, now time.Time) {
	ask := b.provider.ScreenAsk
	if ask == nil || ask.ID <= b.seen {
		return
	}
	b.seen = ask.ID
	action, known := screenActions[ask.Action]
	at, err := time.Parse(time.RFC3339Nano, ask.At)
	if !known || err != nil || at.Before(b.baseline) || at.After(now) || now.Sub(at) >= 5*time.Second || b.report.Screen == nil || action == screenSleep && b.report.Active {
		return
	}
	o.publishCommand(playerPowerTopic(o.topicBase, player.Metadata.Namespace, player.Metadata.Name), powerMessage{Action: action})
}

type controlPass struct {
	matched map[string]*PlayerControl
	blocked map[string]bool
	failed  bool
}

// A restart loses the in-memory bindings. Clear every old player block
// the watch still shows, including that of a deleted or renamed player.
func (o *operator) prepareControls(players []Player) controlPass {
	controls, err := currentKind[PlayerControl](o.client, o.view.controls, controlPath)
	pass := controlPass{matched: map[string]*PlayerControl{}, blocked: map[string]bool{}, failed: err != nil}
	if err != nil {
		fmt.Fprintf(os.Stderr, "reading PlayerControls: %v\n", err)
	}
	choices := map[string]string{}
	for i := range players {
		p := &players[i]
		if c := p.controlChoice(); c.Mode == controlExternal && !p.Metadata.deleting() {
			choices[playerKey(p.Metadata.Namespace, p.Metadata.Name)] = c.Name
		}
	}
	for i := range controls {
		c := &controls[i]
		key := playerKey(c.Metadata.Namespace, c.Spec.PlayerRef.Name)
		if !c.Metadata.deleting() && choices[key] == c.Metadata.Name {
			pass.matched[key] = c
		} else if !o.applyControl(c, nil) {
			pass.blocked[key] = true
		}
	}
	o.controls.mutex.Lock()
	defer o.controls.mutex.Unlock()
	for key := range o.controls.bound {
		if pass.matched[key] == nil || pass.blocked[key] {
			delete(o.controls.bound, key)
		}
	}
	return pass
}

func (o *operator) bindControl(key string, p *Player, c *PlayerControl, report PlayerReport) (*controlBinding, bool) {
	o.controls.mutex.Lock()
	defer o.controls.mutex.Unlock()
	if o.controls.bound == nil {
		o.controls.bound = map[string]*controlBinding{}
	}
	b := o.controls.bound[key]
	now := o.now()
	if b == nil || b.uid != c.Metadata.UID || b.generation != c.Metadata.Generation || b.name != c.Metadata.Name || b.report.UID != report.UID || !sameControlScreen(b.report.Screen, report.Screen) {
		b = &controlBinding{name: c.Metadata.Name, uid: c.Metadata.UID, generation: c.Metadata.Generation}
		b.rotate(now)
		o.controls.bound[key] = b
	}
	reopened := time.Unix(0, o.view.refreshed)
	recovering := reopened.After(b.baseline)
	if recovering {
		b.baseline = reopened
		if b.report.Power != report.Power || b.report.Awake != report.Awake || b.report.Active != report.Active {
			b.rotate(now)
		}
	}
	previous := b.report
	priorDevice := b.device()
	o.followProvider(b, c.Status.Provider, now)
	if recovering && b.provider != nil && b.provider.ScreenAsk != nil {
		b.seen = max(b.seen, b.provider.ScreenAsk.ID)
	}
	if !recovering && previous.Session == b.report.Session {
		report.InputAsk = previous.InputAsk
		// An off followed by a quick wake can reach the provider as one
		// update. Discard the old standby request as soon as the player wakes.
		if report.Power == playerPowerOff {
			report.PowerAsk = previous.PowerAsk
		}
		if priorDevice.sameRoute(b.device()) {
			report.VolumeAsk = previous.VolumeAsk
		}
		if previous.Power == playerPowerOn && report.Power == playerPowerOff {
			b.sequence++
			report.PowerAsk = &ControlAction{ID: b.sequence, Action: "off", At: now.UTC().Format(time.RFC3339Nano)}
		}
	}
	report.Session = b.report.Session
	if b.failed && !report.canRetryVolume(c.Status.Player, now) {
		report.VolumeAsk = nil
	}
	b.report = report
	b.failed = !o.applyControl(c, b)
	if b.failed {
		return nil, false
	}
	if b.provider != nil {
		latest := o.providerAfterApply(p, b)
		if latest == nil {
			b.failed = true
			signalWake(o.wake)
			return nil, false
		}
		b.provider = latest
	}
	if now := o.now(); b.live(now) {
		o.relayProviderScreen(p, b, now)
	}
	return b, true
}

// A control write can take long enough for a change of provider,
// session or holder. Check the latest watch state before acting.
func (o *operator) currentControl(p *Player, b *controlBinding) *PlayerControl {
	current, err := o.view.Player(o.client, p.Metadata.Namespace, p.Metadata.Name)
	if err != nil || current.Metadata.deleting() || current.Metadata.UID != p.Metadata.UID || current.Metadata.Generation != p.Metadata.Generation || !reflect.DeepEqual(current.Spec.Control, p.Spec.Control) {
		return nil
	}
	c, err := informer.ReadSelected[PlayerControl](o.client, o.view.controls, namespacedKey(p.Metadata.Namespace, b.name), controlPath(p.Metadata.Namespace, b.name))
	if err != nil || c.Metadata.deleting() || c.Metadata.UID != b.uid || c.Metadata.Generation != b.generation || c.Spec.PlayerRef.Name != p.Metadata.Name || c.Status.Player == nil || c.Status.Player.Session != b.report.Session || !b.live(o.now()) {
		return nil
	}
	return c
}

func (o *operator) providerCurrent(p *Player, b *controlBinding) bool {
	c := o.currentControl(p, b)
	return c != nil && reflect.DeepEqual(c.Status.Provider, b.provider)
}

func (o *operator) providerAfterApply(p *Player, b *controlBinding) *ProviderReport {
	c := o.currentControl(p, b)
	if c == nil {
		return nil
	}
	if !reflect.DeepEqual(c.Status.Provider, b.provider) &&
		(!reflect.DeepEqual(c.Status.Player, &b.report) || !b.volumeUpdate(c.Status.Provider) || !o.sameVolumeScreen(p, b)) {
		return nil
	}
	return c.Status.Provider
}
