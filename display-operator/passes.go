package main

import (
	"os"
	"time"

	"github.com/liken-sh/liken/kubernetes/failurelog"
)

// newFailures returns the log of the failures that one loop repeats. Each one
// is logged once and then once an hour. The output loop and the Display
// controller each have a log, because a pass of one that succeeds says nothing
// about the other.
func newFailures() *failurelog.Log {
	return failurelog.Lines(DriverName, failurelog.To(os.Stderr))
}

// outputPasses takes the results of the output loop's passes. The loop
// publishes the slice and then places the surfaces.
type outputPasses struct {
	failures    *failurelog.Log
	requestPass func()
}

// published requests another pass soon after a slice that was not written.
func (p *outputPasses) published(err error) {
	if err != nil {
		p.failures.Failedf("publishing the ResourceSlice: %w, trying again in %s", err, writeRetryDelay)
		time.AfterFunc(writeRetryDelay, p.requestPass)
	}
}

// placed ends a pass.
func (p *outputPasses) placed(err error) {
	if err != nil {
		p.failures.Failed(err)
	}
	p.failures.Done()
}
