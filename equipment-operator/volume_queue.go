package main

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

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
}

func newVolumeQueue() *volumeQueue {
	return &volumeQueue{wake: make(chan struct{}, 1), reported: make(chan struct{}, 1)}
}

// put makes ask the next request to send, in place of any unsent one.
func (a *volumeQueue) put(ask volumeRequest) {
	a.mutex.Lock()
	if a.next != nil {
		a.replaced++
	}
	a.next = &ask
	a.mutex.Unlock()
	sendWake(a.wake)
}

func (a *volumeQueue) pending() bool {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	return a.next != nil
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
