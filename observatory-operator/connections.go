package main

// While a session has a device, the operator keeps the device connected,
// in every phase of the reservation, Failed included. A device that is
// disconnected can't park, and rain doesn't wait for a phase.
//
// The session's steps connect each device the first time and record it
// (recordConnected). From then on the loop in this file connects the
// device again whenever it is disconnected: after its pod or the INDI
// server restarted, after its hardware dropped out, and after another
// INDI client disconnected it. It stops when the reservation's Disconnect
// step starts, or StopSite for the observatory's devices.
//
// To connect means the whole connection (setUp): CONNECTION, the
// device's settings, the dome's policies, and the park locks. A driver
// that restarts can come back without its policies, and a dome with no
// MOUNT_POLICY closes on a mount that is not parked. So no procedure
// moves a device before its whole connection is made (awaitSetUp).
//
// Each device connects on its own goroutine with its own backoff, so a
// focuser that does not answer can't hold up the dome.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/liken-sh/liken/observatory-operator/indi"
	"github.com/liken-sh/liken/observatory-operator/observatory"
)

const (
	// connectWait limits one CONNECT. A driver can lose a CONNECT that
	// arrives while it starts and then never reports a result, so the
	// loop must ask again.
	connectWait = 30 * time.Second
	// setUpLimit limits one try at the whole connection.
	setUpLimit = 2 * time.Minute
	// The wait before the next try. A driver sends nothing when its
	// hardware comes back, so only a timer can ask again.
	reconnectFirst = 10 * time.Second
	reconnectLimit = 2 * time.Minute
)

// link is what the operator knows about its connection to one INDI
// device. It lives as long as the operator's client of the server.
type link struct {
	// lock serializes connecting and disconnecting the device.
	lock lock
	// driver and connection identify the driver process that the whole
	// connection was made to: when the driver defined CONNECTION, and on
	// which connection of the client. ready is false once the device
	// disconnects.
	driver     uint64
	connection uint64
	ready      bool
	// released is true once a step or a Switch's release disconnected
	// the device on purpose. The loop can still read a reservation from
	// before that step began, and without the mark it would connect the
	// device again behind the step.
	released bool
}

// link returns the record of the handle's INDI device.
func (h handle) link() *link {
	h.server.linksMu.Lock()
	defer h.server.linksMu.Unlock()
	l, ok := h.server.links[h.name]
	if !ok {
		l = &link{lock: newLock()}
		h.server.links[h.name] = l
	}
	return l
}

// readLink and changeLink guard the fields of a link.
func (h handle) readLink() link {
	l := h.link()
	h.server.linksMu.Lock()
	defer h.server.linksMu.Unlock()
	return *l
}

func (h handle) changeLink(change func(*link)) {
	l := h.link()
	h.server.linksMu.Lock()
	defer h.server.linksMu.Unlock()
	change(l)
}

// markReady records that the whole connection is made to the driver
// process that runs now.
func (h handle) markReady() {
	driver, connection := h.client().DefinedAt(h.name, "CONNECTION")
	h.changeLink(func(l *link) { l.driver, l.connection, l.ready = driver, connection, true })
}

// ready reports whether the device is connected and its whole connection
// is made.
func (h handle) ready() bool {
	l := h.readLink()
	driver, _ := h.client().DefinedAt(h.name, "CONNECTION")
	return h.connected() && l.ready && l.driver == driver && h.locksMounts()
}

// locksMounts reports whether a dome's driver has the policy that keeps
// it from closing on a mount, and true for every other device. ready asks
// each time, because a driver can define MOUNT_POLICY after its other
// properties, and another INDI client can change it. A driver that has no
// MOUNT_POLICY at all has no lock, and `after` alone orders its moves.
func (h handle) locksMounts() bool {
	if h.d.kind != observatory.DomeKind {
		return true
	}
	p, ok := h.client().Property(h.name, "MOUNT_POLICY")
	return !ok || isOn(p, "MOUNT_LOCKS")
}

// restarted reports whether the driver process started after the last
// whole connection, seen on one connection of the client. A new
// connection of the client can't tell, because it reads every definition
// again although the drivers kept running.
func (h handle) restarted() bool {
	l := h.readLink()
	driver, connection := h.client().DefinedAt(h.name, "CONNECTION")
	return l.driver != 0 && l.connection == connection && l.driver != driver
}

// keepsConnected reports whether a session wants the device connected
// now: a reservation has it in its record, connected it, and has not
// started the step that disconnects it. A mount counts again when that
// step failed, because a person may have to park it (mountsParked), and
// its driver can restart before that. PowerOff disconnects the
// Switches of a telescope, because it still switches their outputs.
// StopSite keeps the observatory's devices connected until it has read
// the dome (stopsSite).
func (o *operator) keepsConnected(t *tree, d *device) bool { return len(t.keepers(d)) > 0 }

// keepers returns the reservations that want the device connected now.
func (t *tree) keepers(d *device) []*observatory.Reservation {
	if !d.sessionConnected() {
		return nil
	}
	var out []*observatory.Reservation
	for _, name := range sortedNames(t.reservations) {
		res := t.reservations[name]
		if !holds(res) || res.Status.Session == nil {
			continue
		}
		devices, step := res.Status.Session.Devices, observatory.StepDisconnect
		if t.powers(d) {
			step = observatory.StepPowerOff
		}
		site := d.recordedOn.kind == observatory.ObservatoryKind
		if site {
			devices, step = res.Status.Session.Site, observatory.StepStopSite
		}
		if r, ok := devices[d.key()]; !ok || r.UID != d.record.UID {
			continue
		}
		s := findStep(res.Status.Steps, step)
		stays := s == nil || s.StartTime == nil || (d.kind == observatory.MountKind && s.State == observatory.StepFailed)
		if site {
			stays = !stopsSite(s, d.recordedOn.name)
		}
		if stays {
			out = append(out, res)
		}
	}
	return out
}

// attempt is the state of the tries to connect one device.
type attempt struct {
	// driver is the driver process that the tries were made to. A new
	// process gets a try at once.
	driver uint64
	cancel context.CancelFunc
	// wait is the last wait, and next is when the next try may start.
	wait time.Duration
	next time.Time
}

type connectionKeeper struct {
	o     *operator
	group sync.WaitGroup
	mu    sync.Mutex
	// attempts is keyed by "<server>/<INDI device>".
	attempts map[string]*attempt
}

// keepConnections runs the loop until ctx ends.
func (o *operator) keepConnections(ctx context.Context) {
	k := &connectionKeeper{o: o, attempts: map[string]*attempt{}}
	defer k.group.Wait()
	for {
		wake := o.structure.wait()
		var due time.Time
		if o.loaded.Load() {
			due = k.pass(ctx, o.snapshot())
		}
		awaitChangeOr(ctx, wake, due)
		if ctx.Err() != nil {
			return
		}
	}
}

// pass starts a try for each device that needs one, stops the tries of
// devices that no session wants connected any more, and returns when the
// next try is due, or the zero time.
func (k *connectionKeeper) pass(ctx context.Context, t *tree) time.Time {
	k.mu.Lock()
	defer k.mu.Unlock()
	wanted := map[string]bool{}
	var due time.Time
	for ref := range t.records {
		var kept []*device
		for _, d := range t.releasedOn(ref) {
			if k.o.keepsConnected(t, d) {
				kept = append(kept, d)
			}
		}
		switches, others := t.partition(kept)
		order := connectOrder
		if ref.kind == observatory.ObservatoryKind {
			order = siteOrder
		}
		all := k.o.handlesOf(t, ref, append(switches, inOrder(others, order)...))
		powering := false
		for _, group := range byDevice(all) {
			h := group[0]
			id := h.server.name + "/" + h.name
			wanted[id] = true
			// A Switch that restarted powers the devices after it, so
			// they wait for its first try to end.
			if !t.powers(h.d) && powering {
				continue
			}
			next := k.consider(ctx, t, ref, id, group, all)
			powering = powering || (t.powers(h.d) && k.attempts[id] != nil && k.attempts[id].cancel != nil)
			if !next.IsZero() && (due.IsZero() || next.Before(due)) {
				due = next
			}
		}
	}
	for id, a := range k.attempts {
		if !wanted[id] {
			if a.cancel != nil {
				a.cancel()
			}
			delete(k.attempts, id)
		}
	}
	return due
}

// consider starts a try for one INDI device when it is due, and
// otherwise returns when it is. The caller holds k.mu.
func (k *connectionKeeper) consider(ctx context.Context, t *tree, ref serverRef, id string, group, all []handle) time.Time {
	h := group[0]
	a := k.attempts[id]
	if a != nil && a.cancel != nil {
		return time.Time{}
	}
	if !slices.ContainsFunc(group, func(h handle) bool { return !h.ready() }) {
		delete(k.attempts, id)
		return time.Time{}
	}
	driver, _ := h.client().DefinedAt(h.name, "CONNECTION")
	if driver == 0 {
		return time.Time{}
	}
	if a == nil || a.driver != driver {
		a = &attempt{driver: driver}
		k.attempts[id] = a
		// When the driver kept running, a client disconnected the device
		// or its hardware dropped out. The first wait leaves the client
		// the time to connect it again, such as on another port.
		if l := h.readLink(); l.driver == driver && !h.connected() {
			a.wait, a.next = reconnectFirst, time.Now().Add(reconnectFirst)
		}
	}
	if time.Now().Before(a.next) {
		return a.next
	}
	try, cancel := context.WithCancel(ctx)
	a.cancel = cancel
	k.group.Go(func() {
		defer cancel()
		err := k.o.setUp(try, t, ref, group, all)
		if err == nil && slices.ContainsFunc(group, func(h handle) bool { return !h.ready() }) {
			// Another client changed the device behind the try. Without
			// the wait, two clients that disagree would write in turn
			// without a pause.
			err = errors.New("the device changed while it was set up")
		}
		k.mu.Lock()
		defer k.mu.Unlock()
		a.cancel = nil
		if err != nil && try.Err() == nil {
			a.wait = min(max(2*a.wait, reconnectFirst), reconnectLimit)
			a.next = time.Now().Add(a.wait)
		}
		k.o.structure.notify()
	})
	return time.Time{}
}

// errReleased ends a try for a device that a step disconnected.
var errReleased = errors.New("the session disconnected the device")

// setUp makes the whole connection to one INDI device. group is the
// resources that the device serves, with the one that runs its driver
// first, and all is every handle on the server, for the settings that
// name another device.
//
// A device that is connected already, such as after an operator restart,
// keeps its settings, because the holder may have changed them since.
// Only the dome's policies are written again: no holder needs them
// changed, and the roof depends on them.
//
// It records a failure as a fault on the resource that runs the driver.
// It returns an error when the connection must be tried again. A setting
// that the driver refused is a fault, but it returns nil for it: the
// driver would refuse the setting again, and a mount must be able to
// park without it.
func (o *operator) setUp(ctx context.Context, t *tree, ref serverRef, group, all []handle) error {
	h := group[0]
	ctx, cancel := context.WithTimeout(ctx, setUpLimit)
	defer cancel()
	l := h.link()
	if err := l.lock.acquire(ctx); err != nil {
		return err
	}
	defer l.lock.release()
	if h.readLink().released {
		return errReleased
	}
	if h.connected() && !h.restarted() {
		if err := o.lockDomes(ctx, group); err != nil {
			return o.setUpFailed(ctx, h, err)
		}
		h.markReady()
		o.relayLocks(o.snapshot())
		return nil
	}
	h.changeLink(func(l *link) { l.ready = false })
	wait, stop := context.WithTimeout(ctx, connectWait)
	err := h.client().ConnectDevice(wait, h.name)
	stop()
	if err != nil {
		return o.setUpFailed(ctx, h, fmt.Errorf("%s: connecting %s: %w", h, h.name, err))
	}
	for _, member := range group {
		o.detect(ctx, member)
	}
	// The policies come before the settings, so a setting that the
	// driver refuses can't leave a dome without them.
	if err := o.lockDomes(ctx, group); err != nil {
		return o.setUpFailed(ctx, h, err)
	}
	refused := o.restore(ctx, t, ref, group, all)
	var alert *indi.AlertError
	if refused != nil && !errors.As(refused, &alert) {
		return o.setUpFailed(ctx, h, refused)
	}
	h.markReady()
	o.relayLocks(o.snapshot())
	if refused != nil {
		_ = o.setUpFailed(ctx, h, refused)
		return nil
	}
	for _, member := range group {
		o.fault(member.d, nil)
	}
	o.logf("connected %s again and set it up", h)
	return nil
}

func (o *operator) setUpFailed(ctx context.Context, h handle, err error) error {
	if errors.Is(context.Cause(ctx), context.Canceled) {
		// The operator stops, or a step disconnects the device. Neither
		// is a fault of the device.
		return err
	}
	o.fault(h.d, err)
	o.logf("setting up %s again: %v", h, err)
	return err
}

// lockDomes writes the policies of each dome of the group, also of one
// that does not define its interface yet, because its driver can define
// it a moment later and then move the dome. When the dome had its
// interface earlier in the session, the connection is tried again until
// it is back, so the dome's actions wait for it.
func (o *operator) lockDomes(ctx context.Context, group []handle) error {
	for _, h := range group {
		if h.d.kind != observatory.DomeKind {
			continue
		}
		if _, err := domePolicy(ctx, h); err != nil {
			return err
		}
		if h.d.sessionServed() && !o.detect(ctx, h) {
			return errors.New(firstNonEmpty(o.lackingOf(h.d), missingInterface(h).Error()))
		}
	}
	return nil
}

// restore writes what a driver lost when it restarted: a Switch's
// outputs, the settings of each resource, and the setpoint of a camera
// that its activation cooled.
func (o *operator) restore(ctx context.Context, t *tree, ref serverRef, group, all []handle) error {
	if t.powers(group[0].d) {
		now := o.snapshot()
		devices := poweredThrough(t, group)
		if on, stopping := now.switchedOffBy(ref); stopping {
			devices = poweredBy(on, devices)
		}
		_, err := o.setOutputs(ctx, now, devices, true)
		return err
	}
	site, ok := t.observatories[t.siteOfServer(ref)]
	if !ok {
		return nil
	}
	var notes []string
	for _, h := range group {
		if _, err := o.configureDevice(ctx, t, site, h, all, &notes); err != nil {
			return err
		}
		// Once the deactivation starts, the camera warms, and the
		// setpoint would cool it again.
		setpoint := coolSetpoint(h.d)
		if setpoint == nil || !interfaces[h.d.kind].cooler || !h.serving() || !o.activity.get(telescopeKey(ref.name)).active {
			continue
		}
		if _, err := optional(ctx, h, "CCD_TEMPERATURE", map[string]float64{"CCD_TEMPERATURE_VALUE": *setpoint}, &notes); err != nil {
			return err
		}
	}
	return nil
}

// siteOfServer returns the name of the observatory that a server
// belongs to.
func (t *tree) siteOfServer(ref serverRef) string {
	if ref.kind == observatory.ObservatoryKind {
		return ref.name
	}
	return observatoryOf(t.telescopes[ref.name])
}

// poweredThrough returns the devices whose output one of the group's
// Switches powers and that still need the power (draws). They can be on
// other servers than the Switch.
func poweredThrough(t *tree, group []handle) []*device {
	var out []*device
	for _, h := range group {
		for _, d := range t.devices {
			if p := d.object.Spec.Power; p != nil && h.d.kind == observatory.SwitchKind && p.Switch == h.d.name() && t.draws(d, serverRef{}) {
				out = append(out, d)
			}
		}
	}
	return out
}

// awaitSetUp waits until the whole connection to a device is made, when
// a session keeps the device connected, and returns the handle that the
// server gives the device then. The server can restart during the wait,
// so an older handle can name a client that is closed. For a device that
// no session keeps, which is as ready as it will be, it returns h. h can
// be the zero handle while the device is not connected.
func (o *operator) awaitSetUp(ctx context.Context, report func(string), ref serverRef, d *device, h handle) (handle, error) {
	err := o.waitFor(ctx, report, func(t *tree) (bool, string, error) {
		d, ok := t.device(d.kind, d.name())
		if !ok || !o.keepsConnected(t, d) {
			return true, "", nil
		}
		waiting := "waiting for " + d.kind.Name + " " + d.name() + " to be connected and set up"
		if fault := o.faultOf(d); fault != "" {
			waiting += ": " + fault
		}
		for _, now := range o.handlesOf(t, ref, []*device{d}) {
			if now.ready() {
				h = now
				return true, "", nil
			}
		}
		return false, waiting, nil
	})
	return h, err
}

// byDevice groups handles by their INDI device. The groups follow the
// order of the first handle of each, and in each group the handle of
// the resource that runs the driver comes first. A handle of a served
// resource whose owner is not among the handles is left out, because
// the owner's group is the one that connects the device.
func byDevice(handles []handle) [][]handle {
	var out [][]handle
	at := map[string]int{}
	for _, h := range owners(handles) {
		at[h.name] = len(out)
		out = append(out, []handle{h})
	}
	for _, h := range handles {
		if i, ok := at[h.name]; ok && !h.d.runsDriver() {
			out[i] = append(out[i], h)
		}
	}
	return out
}
