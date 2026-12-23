package main

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"time"

	"k8s.io/apimachinery/pkg/util/resourceversion"

	"github.com/liken-sh/liken/equipment-operator/equipment"
)

// pendingVolumeWait is the longest that the operator waits for the
// receiver to report a volume it was sent before it sends the next
// volume request. The wait needs a limit because a receiver whose own
// volume limit is below the requested level never reports that level.
const pendingVolumeWait = time.Second

// volumeQueue holds the newest volume request that has not been sent.
// Holding a volume key writes a request for each key repeat. If the
// operator sent every request, the receiver would step through each
// level and fall behind the key. So a new request replaces an unsent
// one, and the receiver goes straight to the newest level.
type volumeQueue struct {
	mutex sync.Mutex
	next  *volumeRequest
	// replaced counts the requests that next replaced, for the log
	// line.
	replaced int
	// wake receives a value when next holds a request, and reported
	// when the receiver reports a volume or a mute.
	wake     chan struct{}
	reported chan struct{}

	// The watch and the pass both read Receivers. version is the newest
	// copy that either has read, current is the command in it, and id is
	// the last command seen.
	version string
	current *ReceiverVolumeCommand
	id      string
}

func newVolumeQueue() *volumeQueue {
	return &volumeQueue{wake: make(chan struct{}, 1), reported: make(chan struct{}, 1)}
}

// read returns the command in r when it is new. The watch can deliver a
// copy older than one that a pass read from the API server. That copy is
// skipped, so an earlier level cannot follow a later one. A baseline
// starts over at its own version, because restoring a cluster from a
// backup can move the versions back.
func (a *volumeQueue) read(r *Receiver, baseline bool) *ReceiverVolumeCommand {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	if !baseline && a.order(r) < 0 {
		return nil
	}
	a.version, a.current = r.Metadata.ResourceVersion, volumeCommand(r)
	if a.current == nil {
		// The client withdrew its command.
		a.next, a.replaced = nil, 0
		return nil
	}
	if a.current.ID == a.id {
		return nil
	}
	a.id = a.current.ID
	if baseline || a.id == "" {
		return nil
	}
	return a.current
}

// order compares the version of r with the newest copy read. A version
// that does not parse counts as newer.
func (a *volumeQueue) order(r *Receiver) int {
	order, err := resourceversion.CompareResourceVersion(r.Metadata.ResourceVersion, a.version)
	if err != nil {
		return 1
	}
	return order
}

// dropUnless reports whether r must wait for a pass, because ready is
// false. A newer copy then drops the unsent request and stops the second
// half of a pair. The last seen ID stays, so the pass does not resend a
// dropped command and still takes one that it has not seen. ready runs
// under the lock, so a pass cannot queue a command from the new spec
// between the check and the drop.
func (a *volumeQueue) dropUnless(ready func() bool, r *Receiver) bool {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	if ready() {
		return false
	}
	if a.order(r) > 0 {
		a.version, a.current = r.Metadata.ResourceVersion, nil
		a.next, a.replaced = nil, 0
	}
	return true
}

// holds reports whether command is still the one in the newest copy of
// the Receiver.
func (a *volumeQueue) holds(command ReceiverVolumeCommand) bool {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	return reflect.DeepEqual(a.current, &command)
}

// put makes ask the next request to send, in place of any unsent one. It
// drops a request that a newer one overtook after read returned it.
func (a *volumeQueue) put(ask volumeRequest) {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	if !reflect.DeepEqual(a.current, &ask.ReceiverVolumeCommand) {
		return
	}
	if a.next != nil {
		a.replaced++
	}
	a.next = &ask
	sendWake(a.wake)
}

func (a *volumeQueue) take() (*volumeRequest, int) {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	ask, replaced := a.next, a.replaced
	a.next, a.replaced = nil, 0
	return ask, replaced
}

// applyVolumeCommands sends the volume requests one at a time until ctx
// ends. After each send it waits in awaitVolume, and of the requests
// that arrive during the wait it sends only the newest.
func (u *receiverUnit) applyVolumeCommands(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-u.volumes.wake:
		}
		ask, replaced := u.volumes.take()
		if ask != nil && ctx.Err() == nil {
			u.applyVolumeRequest(ctx, *ask, replaced)
		}
	}
}

func (u *receiverUnit) sendVolumeCommand(ctx context.Context, ask volumeRequest, replaced int) (string, string) {
	resolution := u.driver.VolumeResolution()
	target := 0
	if ask.Level != nil {
		target = max(stepsFromScale(*ask.Level, resolution), 0)
	}
	trigger := fmt.Sprintf("status.commands.volume %s", ask.ID)
	if replaced > 0 {
		trigger += fmt.Sprintf(", the newest of %d requests", replaced+1)
	}
	drainWakes(u.volumes.reported)
	reading := mainZone(u.driver.State())
	var sent []string
	var words []func(equipment.ZoneState, int) string
	began := time.Now()
	failed := false
	if ask.Level != nil && reading.Volume != target {
		volume := volumeWords(equipment.ZoneState{Volume: target}, resolution)
		if err := u.setVolumeStep(ask, target); err != nil {
			failed = true
			u.log.refused(trigger+"; sent "+volume, err)
		} else {
			sent = append(sent, volume)
			words = append(words, volumeWords)
		}
	}
	if ask.Mute != nil && reading.Mute != *ask.Mute && ctx.Err() == nil {
		mute := "mute " + onOff(*ask.Mute)
		if err := u.setVolumeStep(ask, equipment.Unknown); err != nil {
			failed = true
			u.log.refused(trigger+"; sent "+mute, err)
		} else {
			sent = append(sent, mute)
			words = append(words, muteWords)
		}
	}
	if len(sent) > 0 {
		what := strings.Join(sent, " and ")
		check := mainZoneCheck(u.driver, what, words...)
		u.log.confirm(trigger+"; sent "+what, began, check)
		u.awaitVolume(ctx, check)
	}
	if failed {
		return "Failed", "DriverError"
	}
	if len(sent) == 0 {
		u.log.printf("%s; sent nothing, because the receiver reports %s and %s",
			trigger, volumeWords(reading, resolution), muteWords(reading, 0))
		return "Unchanged", "AlreadySet"
	}
	return "Sent", "CommandSent"
}

// awaitVolume waits until check passes, which means that the receiver
// reports what it was sent, or until pendingVolumeWait passes.
func (u *receiverUnit) awaitVolume(ctx context.Context, check func() (string, bool)) {
	timer := time.NewTimer(pendingVolumeWait)
	defer timer.Stop()
	for {
		if _, reported := check(); reported {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			return
		case <-u.volumes.reported:
		}
	}
}
