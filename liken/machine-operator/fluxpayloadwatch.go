package main

import (
	"context"
	"fmt"

	"github.com/liken-sh/liken/liken/machine"
	"golang.org/x/sys/unix"
)

// Watch before the first read. If an older pod template cannot see a
// slot, the rest of the operator can still run and finish its upgrade.
// A transfer must wait for a process that can watch both slots.
func (f *fetcher) watchFluxSlots(ctx context.Context) {
	const changes = unix.IN_CLOSE_WRITE | unix.IN_CREATE | unix.IN_DELETE | unix.IN_MOVED_FROM | unix.IN_MOVED_TO
	for _, slot := range []string{"A", "B"} {
		events, err := machine.WatchDirMask(ctx, systemSlotDir(slot), changes)
		if err != nil {
			f.fluxSlotChanged(slot, false)
			continue
		}
		go func() {
			for {
				select {
				case <-ctx.Done():
					return
				case _, ok := <-events:
					f.fluxSlotChanged(slot, ok)
					if !ok {
						return
					}
				}
			}
		}()
	}
}

func (f *fetcher) trackFluxPayload(requested bool) {
	if f == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fluxPayload.requested = requested
	if !requested {
		f.fluxPayload.key = ""
	}
}

func (f *fetcher) fluxSlotChanged(slot string, watching bool) {
	f.mu.Lock()
	f.fluxPayload.key = ""
	if !watching {
		f.fluxPayload.watchProblem = fmt.Sprintf("Cannot watch slot %s. Check its mount and restart the machine operator", slot)
	}
	requested := f.fluxPayload.requested && !f.busy
	f.mu.Unlock()
	if requested && f.wake != nil {
		f.wake()
	}
}
