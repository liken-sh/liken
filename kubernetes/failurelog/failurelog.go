// Package failurelog keeps the log of a failure that repeats short.
//
// An operator repeats a pass that failed, because no event follows a write that
// the API server refused, and client-go repeats a watch. A missing permission
// or a full quota can last for hours, and a line for each attempt hides every
// other line. A Log writes each cause once, and again after an hour, and it
// writes a line when the work succeeds again. It changes nothing about the
// attempts.
//
// The package watchlog uses it for the watches of client-go.
package failurelog

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	// Again is how long a cause stays out of the log after a line about it.
	Again = time.Hour

	// Steady is how long the work must succeed before the failure counts as
	// over. Work that fails again sooner has the causes that the log knows.
	Steady = time.Minute
)

// Options says what a Log writes. The Log makes one call at a time.
type Options struct {
	// Failed writes a line about a cause. last is true for the last line that
	// Most allows.
	Failed func(cause error, last bool)
	// Worked writes a line that the work succeeds again, with the time from the
	// first failure to the first success.
	Worked func(lasted time.Duration)
	// Key returns the text that names a cause. Nil takes the whole text of the
	// error.
	Key func(cause error) string
	// Brief is the longest failure that ends without a call of Worked. One
	// retry often ends a conflict or a short outage.
	Brief time.Duration
	// Most is how many lines about causes the Log writes in an hour. Zero sets
	// no limit.
	Most int
}

// Log is the log of one thing that a program does again and again. Its
// functions can run in several goroutines.
type Log struct {
	options Options

	mu sync.Mutex
	// said has when each cause was logged last, and lines the times of the
	// lines of the last hour.
	said  map[string]time.Time
	lines []time.Time
	// since is when the work began to fail, and worked when it succeeded after
	// that. Both are zero while the work succeeds.
	since, worked time.Time
	// failed is true after a failure since the last call of Done.
	failed bool
	steady *time.Timer
}

// New returns a Log.
func New(options Options) *Log {
	return &Log{options: options, said: map[string]time.Time{}}
}

// Lines returns the Log of a loop that writes lines of text. Each one starts
// with name, such as "people-operator".
func Lines(name string, write func(line string)) *Log {
	return lines(name, name+":", write)
}

// LinesOf is Lines for a program with several loops. The line about the end
// says which work succeeds again, such as "writing the status of Receiver den".
// The causes have to say it themselves.
func LinesOf(name, work string, write func(line string)) *Log {
	return lines(name, name+": "+work, write)
}

func lines(name, subject string, write func(line string)) *Log {
	return New(Options{
		Failed: func(cause error, _ bool) { write(fmt.Sprintf("%s: %v", name, cause)) },
		Worked: func(lasted time.Duration) {
			write(fmt.Sprintf("%s works again, %s after the first failure", subject, lasted))
		},
		Brief: time.Minute,
	})
}

// To returns a function for Lines that writes each line to w.
func To(w io.Writer) func(line string) {
	return func(line string) { _, _ = fmt.Fprintln(w, line) }
}

// Result takes what an attempt returned.
func (l *Log) Result(err error) {
	if err == nil {
		l.Worked()
		return
	}
	l.Failed(err)
}

// Failed logs each cause of err that the log has no line about from the last
// hour. The parts of an error from errors.Join are causes of their own. An
// attempt that goes on after a failure calls Failed for each one.
func (l *Log) Failed(err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	for _, cause := range causes(err) {
		// A program that stops cancels its requests.
		if errors.Is(cause, context.Canceled) {
			continue
		}
		if l.since.IsZero() {
			l.since = now
		}
		l.worked, l.failed = time.Time{}, true
		if l.steady != nil {
			l.steady.Stop()
		}
		l.log(now, cause)
	}
}

func (l *Log) log(now time.Time, cause error) {
	for key, at := range l.said {
		if now.Sub(at) >= Again {
			delete(l.said, key)
		}
	}
	for len(l.lines) > 0 && now.Sub(l.lines[0]) >= Again {
		l.lines = l.lines[1:]
	}
	key := cause.Error()
	if l.options.Key != nil {
		key = l.options.Key(cause)
	}
	key = varying.ReplaceAllString(key, "#")
	if _, known := l.said[key]; known || l.options.Most > 0 && len(l.lines) >= l.options.Most {
		return
	}
	l.said[key] = now
	l.lines = append(l.lines, now)
	l.options.Failed(cause, len(l.lines) == l.options.Most)
}

// Failedf logs a failure of one object, such as "writing the status of the Sink
// %s: %w".
func (l *Log) Failedf(format string, args ...any) { l.Failed(fmt.Errorf(format, args...)) }

// Done ends a pass that goes on after a failure and calls Failed for each one.
// The pass succeeded if there was none since the last call.
func (l *Log) Done() {
	l.mu.Lock()
	failed := l.failed
	l.failed = false
	l.mu.Unlock()
	if !failed {
		l.Worked()
	}
}

// Worked tells the Log that a whole attempt succeeded.
func (l *Log) Worked() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.since.IsZero() || !l.worked.IsZero() {
		return
	}
	worked := time.Now()
	l.worked = worked
	l.steady = time.AfterFunc(Steady, func() { l.over(worked) })
}

// over ends the failure, unless the work failed again after worked.
func (l *Log) over(worked time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.worked.Equal(worked) {
		return
	}
	lasted, logged := worked.Sub(l.since), len(l.said) > 0
	clear(l.said)
	l.since, l.worked = time.Time{}, time.Time{}
	if logged && lasted >= l.options.Brief {
		l.options.Worked(lasted.Round(time.Second))
	}
}

// varying matches the parts of an error's text that differ at each attempt: the
// port of this end of a connection, the current time in the error about an
// expired certificate, the number of an HTTP/2 stream, and a resourceVersion.
var varying = regexp.MustCompile(`:\d+->|\d{4}-\d\d-\d\dT[\d:.]+(?:Z|[+-]\d\d:\d\d)|(?:stream ID |LastStreamID=|resource version: )\d+(?: \(\d+\))?`)

// causes returns the parts of an error from errors.Join, and any other error as
// it is, because only its whole text says what failed.
func causes(err error) []error {
	joined, ok := err.(interface{ Unwrap() []error })
	if !ok {
		return []error{err}
	}
	var parts []error
	var texts []string
	for _, part := range joined.Unwrap() {
		parts = append(parts, causes(part)...)
		texts = append(texts, part.Error())
	}
	if strings.Join(texts, "\n") != err.Error() {
		return []error{err}
	}
	return parts
}
