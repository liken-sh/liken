package main

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/liken-sh/liken/kubernetes/progressclock"
)

// A Play, a mark and a second Play can all write the same user data.
// Keep the HTTP requests in order even while a webhook on another
// goroutine advances the version.
type jellyfinDelivery struct {
	send chan struct{}

	mutex     sync.Mutex
	latest    string
	confirmed string

	// Only the sender reads and writes these, under send.
	checkedPlay string
	posted      time.Time
}

func (o *jellyfinOutbound) delivery(user, item string) *jellyfinDelivery {
	key := jellyfinEchoKey(user, item)
	o.mutex.Lock()
	defer o.mutex.Unlock()
	d := o.deliveries[key]
	if d == nil {
		d = &jellyfinDelivery{send: make(chan struct{}, 1)}
		o.deliveries[key] = d
	}
	return d
}

// An observation from Jellyfin supersedes an older pending write without
// causing a write back. The webhook can arrive during a GET or POST.
func (o *jellyfinOutbound) outside(user, item, version string) {
	o.clock.Observe(version)
	o.delivery(user, item).confirm(version)
}

// A reconcile can read an entire library. Only an active delivery
// needs the observation in memory. The first send of any other Play
// will check the current server state itself.
func (o *jellyfinOutbound) snapshot(user, item, version string) {
	o.clock.Observe(version)
	o.mutex.Lock()
	d := o.deliveries[jellyfinEchoKey(user, item)]
	o.mutex.Unlock()
	if d != nil {
		d.confirm(version)
	}
}

func (d *jellyfinDelivery) confirm(version string) {
	d.mutex.Lock()
	defer d.mutex.Unlock()
	d.latest = max(d.latest, version)
	d.confirmed = max(d.confirmed, version)
}

func (d *jellyfinDelivery) pending(version string) bool {
	d.mutex.Lock()
	defer d.mutex.Unlock()
	d.latest = max(d.latest, version)
	return version == d.latest && (version == "" || version > d.confirmed)
}

// A replay after restart can be older than a play in Jellyfin. Check
// the server before the first send and after an ambiguous failure. A
// date we wrote in this process has a full version, so two successive
// actions in the same millisecond still take effect in order.
func (d *jellyfinDelivery) superseded(date, version string) bool {
	at, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(date))
	return err == nil && !at.Equal(d.posted) && !at.Before(progressclock.Time(version))
}

func (d *jellyfinDelivery) post(ctx context.Context, o *jellyfinOutbound, user, item, version string, position int, data jellyfinUserDataUpdate) error {
	d.checkedPlay = ""
	if err := o.api.writeUserData(ctx, item, user, data); err != nil {
		return err
	}
	d.confirm(version)
	d.posted, _ = time.Parse(time.RFC3339Nano, data.LastPlayedDate)
	o.echoes.remember(user, item, position)
	return nil
}
