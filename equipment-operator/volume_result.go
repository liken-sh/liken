package main

import (
	"context"
	"reflect"
	"sync"
	"time"
)

type volumeResult struct {
	request volumeRequest
	ReceiverCommandResult
}

// volumeResults holds the newest result that has not been recorded.
type volumeResults struct {
	mutex sync.Mutex
	next  *volumeResult
	wake  chan struct{}
}

func newVolumeResults() *volumeResults {
	return &volumeResults{wake: make(chan struct{}, 1)}
}

func (v *volumeResults) put(result volumeResult) {
	v.mutex.Lock()
	defer v.mutex.Unlock()
	v.next = &result
	sendWake(v.wake)
}

func (v *volumeResults) take() *volumeResult {
	v.mutex.Lock()
	defer v.mutex.Unlock()
	result := v.next
	v.next = nil
	return result
}

// volumeResultDelay is how long the results must pause before one is
// recorded. Each write to the Receiver can conflict with the client's
// next command, so a held key records only its last result.
const volumeResultDelay = 250 * time.Millisecond

// recordVolumeResults runs apart from the sender, so a slow API server
// cannot hold back the next command.
func (u *receiverUnit) recordVolumeResults(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-u.volumeResults.wake:
		}
		if !u.awaitVolumePause(ctx) {
			return
		}
		if result := u.volumeResults.take(); result != nil {
			u.recordVolumeResult(ctx, *result)
		}
	}
}

func (u *receiverUnit) awaitVolumePause(ctx context.Context) bool {
	for {
		select {
		case <-ctx.Done():
			return false
		case <-u.volumeResults.wake:
		case <-time.After(volumeResultDelay):
			return ctx.Err() == nil
		}
	}
}

// recordVolumeResult compares the Receiver with the unit's generation and
// not the request's. The spec can change after the send, as when the
// operator writes spec.power itself, and the result is still true.
func (u *receiverUnit) recordVolumeResult(ctx context.Context, result volumeResult) {
	command := result.request.ReceiverVolumeCommand
	if ctx.Err() != nil || !u.volumes.holds(command) {
		return
	}
	u.recordCommandResult(ctx, "volume", result.ReceiverCommandResult, func(r *Receiver) bool {
		return r.Metadata.UID != "" && u.drives(r) &&
			reflect.DeepEqual(volumeCommand(r), &command)
	})
}
