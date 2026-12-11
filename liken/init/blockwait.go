package main

// The boot waits for a disk or a partition in several places: a SATA
// link or a USB device can attach after its driver loads, the kernel
// detects an mmc card from a workqueue, and the partitions of a table
// that init just wrote appear after the ioctl that rereads it. The
// kernel sends a uevent of the block subsystem each time it adds or
// removes a disk or a partition, and it creates the device node in
// devtmpfs before it sends the uevent. So each wait reads sysfs again
// on a block uevent, and its timer is only the deadline after which
// the boot reports what is missing.

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/liken-sh/liken/liken/hardware"
)

// listenForBlockUevents opens a uevent listener for the block
// subsystem. It is a variable so that a test can send a wait a uevent
// without the kernel.
var listenForBlockUevents = func(ctx context.Context) (<-chan struct{}, error) {
	return hardware.ListenForUeventsMatching(ctx, blockUevent)
}

// blockUevent accepts a uevent of a disk or a partition.
func blockUevent(event hardware.Uevent) bool {
	return event.Subsystem == "block"
}

// awaitBlockDevices calls look until it returns true or the deadline
// passes, and reports whether look returned true. It opens the
// listener before the first look, so a device that attaches during the
// look still wakes the wait. It looks again after each uevent, and
// once more at the deadline, so a wait whose listener could not open
// still sees a device that attached in the meantime.
//
// The listener sends one value for a burst of uevents. It also sends
// one when the kernel dropped uevents (ENOBUFS), because a dropped
// uevent can be the one for this device. When the listener stops, the wait
// opens a new one and looks again, because a device can attach while
// no listener is open.
func awaitBlockDevices(deadline time.Duration, look func() bool) bool {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	expired := time.NewTimer(deadline)
	defer expired.Stop()
	for {
		events, err := listenForBlockUevents(ctx)
		if err != nil {
			// With no listener, only the look at the deadline can find
			// the device.
			fmt.Fprintf(os.Stderr, "liken: storage: listening for block devices: %v\n", err)
		}
		if look() {
			return true
		}
	wait:
		for {
			select {
			case <-expired.C:
				return look()
			case _, open := <-events:
				if !open {
					break wait
				}
				if look() {
					return true
				}
			}
		}
	}
}
