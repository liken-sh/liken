package apiservertest

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"

	"k8s.io/klog/v2"
	"k8s.io/klog/v2/textlogger"
)

// Log has the lines that client-go and the informer package logged.
type Log struct {
	mu    sync.Mutex
	lines []string
}

// CaptureLog returns the test's context with a logger that writes to the Log and
// not to standard error. client-go's reflector takes its logger from the context
// that the informer runs with, so tests in parallel each have a Log of their
// own. The Log goes into the output of a test that fails.
func CaptureLog(t testing.TB) (context.Context, *Log) {
	log := &Log{}
	t.Cleanup(func() {
		if t.Failed() {
			lines := log.Lines()
			t.Logf("client-go logged %d lines, and these are the first:\n%s", len(lines), strings.Join(lines[:min(len(lines), 10)], "\n"))
		}
	})
	return klog.NewContext(t.Context(), textlogger.NewLogger(textlogger.NewConfig(textlogger.Output(log)))), log
}

// Write takes one line from klog's text logger.
func (l *Log) Write(line []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, strings.TrimSpace(string(line)))
	return len(line), nil
}

// Lines returns the lines so far.
func (l *Log) Lines() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.lines)
}

// About returns the lines that have text, such as the name of a resource.
func (l *Log) About(text string) []string {
	return slices.DeleteFunc(l.Lines(), func(line string) bool { return !strings.Contains(line, text) })
}
