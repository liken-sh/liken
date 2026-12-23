package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"k8s.io/apimachinery/pkg/util/resourceversion"
)

const (
	volumeRetry    = 50 * time.Millisecond
	volumeRetryMax = 400 * time.Millisecond
	// Media repeats a held key every 100 ms. After this long without a
	// request, the key is up and the room can record the last command.
	volumeRest = 500 * time.Millisecond
	// A press expires after five seconds, so the volume never waits
	// longer than that for one.
	volumeYield = 5 * time.Second
)

// volumeSender sends one room's volume requests to its receiver. A pass
// makes several API calls, and the receiver's own reports make it start
// over, so a held key that waited for each pass would reach the receiver
// as a few large jumps. Instead, a pass that finds the room settled
// grants the sender authority over the receiver's volume, and the sender
// takes each request straight from the PlayerControl watch. Nothing here
// holds mu during a request.
type volumeSender struct {
	*volumeSenders
	theater string // the Theater's UID
	name    string

	mu sync.Mutex
	// A sender with no binding has no authority. A paused one keeps its
	// binding, so the next grant continues from the requests it has seen.
	open       bool
	binding    binding
	generation int64
	scale      *level

	// version is the newest copy of the PlayerControl heard, and seen the
	// highest request ID in the session of control.
	version string
	control boundRef
	session string
	seen    int64

	next    *volumeRequest
	running bool
	// yielded closes when the pass has no other command to send, and
	// yieldEnd is when the sender stops waiting for that.
	yielded  chan struct{}
	yieldEnd time.Time
	// flight closes when the request being sent has its response.
	flight chan struct{}
	asked  time.Time
	sent   receipt
}

// volumeRequest keeps one command ID for all the attempts to send it.
type volumeRequest struct {
	ask     ask
	command receipt
}

// grant opens the sender for a room that a pass has checked. The first
// grant for a binding and generation adopts the request that the pass
// read, because someone may have turned the knob since.
func (v *volumeSender) grant(r room) {
	v.mu.Lock()
	defer v.mu.Unlock()
	b, p := r.binding(), r.control.Status.Player
	if v.control != b.Control || v.session != b.Session {
		v.control, v.session, v.seen = b.Control, b.Session, 0
	}
	if v.binding != b || v.generation != r.Generation {
		v.binding, v.generation, v.next = b, r.Generation, nil
		v.version = r.control.ResourceVersion
		v.seen = max(v.seen, p.VolumeAsk.ID)
	}
	v.open, v.scale = true, r.volume
}

// pause drops an unsent request but remembers which ones it has seen.
func (v *volumeSender) pause() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.open, v.next = false, nil
	v.proceed()
}

// revoke takes the authority back. A request already on its way can
// still land; settle waits for it.
func (v *volumeSender) revoke() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.drop()
}

// drop is revoke for a caller that holds mu.
func (v *volumeSender) drop() {
	v.open, v.binding, v.generation, v.next = false, binding{}, 0, nil
	v.proceed()
}

// yield makes the sender keep its newest request while a pass has a
// route or a TV command to send. Each volume command changes the
// Receiver, and the pass checks that nothing has changed before it acts,
// so a held key would keep the other command waiting until it expired.
func (v *volumeSender) yield(busy bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	switch {
	case !busy:
		v.proceed()
	case v.yielded == nil:
		v.yielded, v.yieldEnd = make(chan struct{}), time.Now().Add(volumeYield)
	}
}

// proceed ends a yield. The caller holds mu.
func (v *volumeSender) proceed() {
	if v.yielded != nil {
		close(v.yielded)
		v.yielded = nil
	}
}

// turn waits until no pass needs the receiver to itself.
func (v *volumeSender) turn() {
	v.mu.Lock()
	yielded, end := v.yielded, time.NewTimer(time.Until(v.yieldEnd))
	v.mu.Unlock()
	defer end.Stop()
	if yielded == nil {
		return
	}
	select {
	case <-yielded:
	case <-end.C:
	case <-v.ctx.Done():
	}
}

// settle waits for a request on its way after a revoke, so that a
// release reads the receiver with our last command on it. The client's
// timeout limits the wait.
func (v *volumeSender) settle() {
	v.mu.Lock()
	flight := v.flight
	v.mu.Unlock()
	if flight != nil {
		<-flight
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	v.sent = receipt{}
}

// hear takes the request in one copy of the PlayerControl. It replaces
// an unsent request, and a copy without one withdraws it.
func (v *volumeSender) hear(c *control) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if !v.open || c.UID != v.binding.Control.UID {
		return
	}
	order, err := resourceversion.CompareResourceVersion(c.ResourceVersion, v.version)
	if err == nil && order < 0 {
		return
	}
	v.version = c.ResourceVersion
	p := c.Status.Player
	if !c.live() || p.Session != v.session {
		v.drop()
		return
	}
	if v.next != nil && v.next.ask != p.VolumeAsk {
		v.next = nil
	}
	if p.VolumeAsk.ID <= v.seen {
		return
	}
	v.seen = p.VolumeAsk.ID
	if !v.accepts(p.VolumeAsk) {
		return
	}
	v.asked = time.Now()
	v.next = &volumeRequest{p.VolumeAsk, receipt{ID: commandID(v.theater), At: p.VolumeAsk.At}}
	if !v.running {
		v.running = true
		v.work.Go(v.run)
	}
}

func (v *volumeSender) accepts(a ask) bool { return fresh(a.At) && v.scale.accepts(a.Level) }

// run sends the newest request until none is left. A held key makes each
// request obsolete in 100 ms, so only the newest is tried again.
func (v *volumeSender) run() {
	wait := volumeRetry
	for {
		v.turn()
		request, path, ok := v.begin()
		if !ok {
			return
		}
		if path == "" {
			continue
		}
		status, err := v.send(path, request)
		v.finish(request, status, err)
		if err == nil {
			slog.Info("Requested equipment command", "theater", v.name, "command", "volume", "id", request.command.ID)
			v.notify()
			wait = volumeRetry
			continue
		}
		slog.Warn("Requesting a volume change", "theater", v.name, "id", request.command.ID, "error", err)
		pause := wait
		if errors.Is(err, apiclient.ErrThrottled) {
			pause = time.Duration(max(1, apiclient.RetryAfterSeconds(err))) * time.Second
		}
		select {
		case <-v.ctx.Done():
		case <-time.After(pause):
		}
		wait = min(2*wait, volumeRetryMax)
	}
}

// begin returns the newest request if the room may still send it.
// Otherwise it ends the run. The receiver is empty if a pass took the
// turn in the meantime.
func (v *volumeSender) begin() (volumeRequest, string, bool) {
	// An informer's handler can wait for mu while it holds the lock that
	// this check needs, so make the check first.
	watching := v.watching()
	v.mu.Lock()
	defer v.mu.Unlock()
	if !watching {
		v.drop()
	}
	if v.next == nil || !v.accepts(v.next.ask) || v.ctx.Err() != nil {
		v.next, v.running = nil, false
		return volumeRequest{}, "", false
	}
	if v.yielded != nil && time.Now().Before(v.yieldEnd) {
		return volumeRequest{}, "", true
	}
	v.flight = make(chan struct{})
	return *v.next, v.binding.Receiver.Name, true
}

// refused reports whether the API server would refuse the same request
// again.
func refused(status int) bool {
	return status == http.StatusForbidden || status == http.StatusNotFound || status == http.StatusUnprocessableEntity
}

// finish drops a request that has its final answer, unless a newer one
// has already replaced it.
func (v *volumeSender) finish(request volumeRequest, status int, err error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if err == nil {
		v.sent = request.command
	}
	if (err == nil || refused(status)) && v.next != nil && v.next.ask == request.ask {
		v.next = nil
	}
	close(v.flight)
	v.flight = nil
}

// send has no resourceVersion, because the receiver's reports change it
// several times during each repeat, and the newest press replaces any
// volume command already there. The API server ignores a uid in a merge
// patch of status, so the watch revokes the sender when a Receiver goes.
func (v *volumeSender) send(receiver string, request volumeRequest) (int, error) {
	body, err := json.Marshal(fields{"status": fields{"commands": fields{"volume": fields{
		"id": request.command.ID, "at": request.command.At, "level": request.ask.Level, "mute": request.ask.Mute,
	}}}})
	if err != nil {
		return 0, err
	}
	status := 0
	client := v.client.WithObserver(func(result apiclient.Outcome) { status = result.Status })
	err = client.Request(http.MethodPatch, v.path(receiver)+"/status", "application/merge-patch+json", body, nil)
	return status, err
}

// last returns the last command stored on the receiver, and until when a
// held key may still replace it.
func (v *volumeSender) last() (receipt, time.Time) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if rest := v.asked.Add(volumeRest); time.Now().Before(rest) {
		return v.sent, rest
	}
	return v.sent, time.Time{}
}

// volumeSenders holds the sender of each room, by the Theater's UID.
type volumeSenders struct {
	ctx      context.Context
	client   *apiclient.Client
	path     func(receiver string) string
	watching func() bool
	notify   func()
	work     sync.WaitGroup

	mu    sync.Mutex
	rooms map[string]*volumeSender
}

func (o *operator) newVolumeSenders(ctx context.Context) *volumeSenders {
	// The client would wait out a 429 and then send a level that the key
	// has already passed. An ended context makes it return the 429.
	ended, end := context.WithCancel(ctx)
	end()
	return &volumeSenders{
		ctx: ctx, client: o.client.WithWaitContext(ended), notify: o.notify, watching: o.watching,
		path:  func(receiver string) string { return o.watches["receivers"].path(receiver) },
		rooms: map[string]*volumeSender{},
	}
}

func (s *volumeSenders) room(t theater) *volumeSender {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.rooms[t.UID]
	if v == nil {
		v = &volumeSender{volumeSenders: s, theater: t.UID, name: t.key()}
		s.rooms[t.UID] = v
	}
	return v
}

func (s *volumeSenders) each(do func(*volumeSender)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, v := range s.rooms {
		do(v)
	}
}

// keep forgets the rooms that no longer exist.
func (s *volumeSenders) keep(rooms map[string]*history) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for uid, v := range s.rooms {
		if rooms[uid] == nil {
			v.revoke()
			delete(s.rooms, uid)
		}
	}
}

// moving reports whether someone is changing the volume of any room.
func (s *volumeSenders) moving() bool {
	moving := false
	s.each(func(v *volumeSender) {
		_, rest := v.last()
		moving = moving || !rest.IsZero()
	})
	return moving
}
