// Package watchlog keeps the log of a watch short while the API server refuses
// it or is away.
//
// The API server can refuse a watch for a long time, for example when an upgrade
// brings an operator's pod before its ClusterRole. client-go's reflector logs
// "Failed to watch" at each attempt, about 190 times an hour for each watch, and
// the line doesn't always name the kind. It does the same while the API server
// answers with a 5xx, or while no route leads to it. A Log takes those lines out
// of the reflector's log. It writes each cause once, and again after an hour,
// and it writes one line when the API server accepts the watch and the watch
// lasts.
//
// The informer package uses it for each of its watches. A program that runs
// client-go's informer itself, such as a CSI driver, calls New and Accepted.
package watchlog

import (
	"context"
	"errors"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/klog/v2"

	"github.com/liken-sh/liken/kubernetes/failurelog"
)

const (
	// most is how many lines about failures one watch writes in an hour, for
	// causes with a text that differs at each attempt.
	most = 10

	// AtFirst is how long after New UntilAllowed asks again itself, and
	// refusedWait is its longest wait between two attempts.
	AtFirst     = time.Minute
	refusedWait = 3 * time.Second

	// failedToWatch is the message of the reflector's line. If client-go changes
	// it, the lines pass through, and the tests of the
	// informer package, which run client-go, count them.
	failedToWatch = "Failed to watch"
)

// Log is the log of one watch.
type Log struct {
	started time.Time
	// ended returns an error once the program ended the watch.
	ended func() error

	failures *failurelog.Log
}

// New returns the Log of a watch, and the context to run its informer with.
// watch names what it watches, such as "persistentvolumes". The lines go to the
// logger of ctx, which is klog's own when ctx has none.
func New(ctx context.Context, watch string) (*Log, context.Context) {
	logger := klog.FromContext(ctx)
	l := &Log{started: time.Now(), ended: ctx.Err}
	l.failures = failurelog.New(failurelog.Options{
		Failed: func(cause error, last bool) {
			if last {
				logger.Error(cause, "The watch failed, trying again until it succeeds. More causes are left out for up to an hour", "watch", watch)
				return
			}
			logger.Error(cause, "The watch failed, trying again until it succeeds", "watch", watch)
		},
		Worked: func(lasted time.Duration) {
			if l.ended() == nil {
				logger.Info("The watch works again", "watch", watch, "after", lasted)
			}
		},
		Key:  causeOf,
		Most: most,
	})
	sink := logger.GetSink()
	if sink == nil {
		return l, ctx
	}
	return l, klog.NewContext(ctx, logger.WithSink(reflectorSink{sink, l}))
}

// failed logs the cause of err. It logs nothing about a watch that the program
// ended, because no retry follows.
func (l *Log) failed(err error) {
	if l.ended() == nil {
		l.failures.Failed(err)
	}
}

// Accepted tells the Log that the API server accepted the watch. The Log writes
// a line about it when the watch lasts.
func (l *Log) Accepted() { l.failures.Worked() }

// UntilAllowed calls attempt, which lists the collection, and calls it again
// every few seconds while the API server refuses it, until a minute after New.
// A permission often comes a moment after the pod that needs it, and by then the
// reflector's backoff can be half a minute or longer. After that minute the
// backoff starts from its shortest wait.
func (l *Log) UntilAllowed(ctx context.Context, attempt func() error) error {
	for wait := time.Second; ; wait = min(wait+time.Second, refusedWait) {
		err := attempt()
		if !apierrors.IsForbidden(err) || time.Since(l.started) >= AtFirst {
			return err
		}
		l.failed(err)
		select {
		case <-ctx.Done():
			return err
		case <-time.After(wait):
		}
	}
}

// causeOf returns the text of the innermost error that has one. The errors around it can
// differ at each attempt, because they have the URL with its random timeout, or
// the client's port.
func causeOf(err error) string {
	for {
		inner := errors.Unwrap(err)
		if inner == nil || inner.Error() == "" {
			return err.Error()
		}
		err = inner
	}
}

// reflectorSink is what the reflector logs to. It gives the Log the lines about
// failed watches, and passes on every other line.
type reflectorSink struct {
	klog.LogSink
	log *Log
}

func (s reflectorSink) Error(err error, message string, keysAndValues ...any) {
	if err != nil && message == failedToWatch {
		s.log.failed(err)
		return
	}
	callerOf(s.LogSink, 1).Error(err, message, keysAndValues...)
}

func (s reflectorSink) WithName(name string) klog.LogSink {
	return reflectorSink{s.LogSink.WithName(name), s.log}
}

func (s reflectorSink) WithValues(keysAndValues ...any) klog.LogSink {
	return reflectorSink{s.LogSink.WithValues(keysAndValues...), s.log}
}

// WithCallDepth keeps the file and the line of the code that logs in the lines
// that pass through.
func (s reflectorSink) WithCallDepth(depth int) klog.LogSink {
	return reflectorSink{callerOf(s.LogSink, depth), s.log}
}

func callerOf(sink klog.LogSink, depth int) klog.LogSink {
	if deeper, ok := sink.(interface{ WithCallDepth(int) klog.LogSink }); ok {
		return deeper.WithCallDepth(depth)
	}
	return sink
}
