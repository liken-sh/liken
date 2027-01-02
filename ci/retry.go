package main

import (
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	"strings"
	"syscall"
	"time"
)

// ghcr.io fails now and then for a few seconds, and the same request
// passes later. The publish tries three steps again: the push of an
// image (pushAgain), the read of what it just pushed (readAgain), and
// the move of a deploy artifact to latest. Each number is the pause
// after one failed try, so a step runs once more than its list is long.
//
// A push of a large image takes much longer than a read, so its pauses
// are longer and fewer.
var (
	pushPauses = []time.Duration{10 * time.Second, 20 * time.Second, 40 * time.Second}
	readPauses = []time.Duration{3 * time.Second, 6 * time.Second, 9 * time.Second, 12 * time.Second}
)

// again runs the step until it passes, until passing reports that its
// error will not pass, or until the pauses are used up. It logs each
// failed try that it repeats as a warning, which GitHub shows on the
// page of the run. So a registry that fails often stays visible when
// the runs pass.
func (p Publisher) again(doing string, pauses []time.Duration, passing func(error) bool, step func() error) error {
	tries := len(pauses) + 1
	for try, pause := range pauses {
		err := step()
		if err == nil || !passing(err) {
			return err
		}
		fmt.Fprintf(p.Log, "::warning::%s: try %d of %d failed, trying again in %s: %s\n",
			doing, try+1, tries, pause, annotation(err))
		time.Sleep(pause)
	}
	if err := step(); err != nil {
		return fmt.Errorf("after %d tries: %w", tries, err)
	}
	return nil
}

// annotation returns the error as the text of a GitHub annotation,
// which is one line and has % escaped. For a failed command, it adds
// the last line of the command's stderr.
func annotation(err error) string {
	text := err.Error()
	if failed, ok := errors.AsType[*commandError](err); ok {
		stderr := strings.TrimSpace(failed.stderr)
		text += ": " + stderr[strings.LastIndex(stderr, "\n")+1:]
	}
	return strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A").Replace(text)
}

// unknownBlobs matches the end of buildx's stderr when the registry
// refused a manifest because it did not know blobs that it had just
// accepted, or had said that it has. ghcr.io reports the blobs as one
// error or as a list. The pattern covers all of buildx's last error, so
// a list that also has another error, such as a denied push, does not
// match.
var unknownBlobs = regexp.MustCompile(`(?m)^ERROR: failed to solve: failed to push \S+: (?:errors:\n)?` +
	`(?:unknown: blob unknown to registry - sha256:[0-9a-f]{64}(?:, sha256:[0-9a-f]{64})*\s+)+\z`)

// noToken matches the end of buildx's stderr when the registry did not
// answer the request for the token of a push in time. buildx's last
// error says only that a deadline passed, so the pattern also needs the
// error of the step that pushed.
var noToken = regexp.MustCompile(`(?m)^#\d+ ERROR: failed to push \S+: failed to authorize: DeadlineExceeded: context deadline exceeded\n` +
	`------\n > exporting to image:\n------\n` +
	`ERROR: failed to solve: DeadlineExceeded: context deadline exceeded\s*\z`)

// pushAgain reports whether a failed push can pass later. buildx exits
// with 1 for a build error, a denied push, and a fault of the registry,
// so only its stderr tells them apart. BuildKit itself tries a push
// again after a 5xx, a timeout, and a broken connection, for some
// seconds. It does not after an unknown blob, and none of its settings
// changes that (util/resolver/retryhandler in moby/buildkit). A request
// for a token that gets no answer used up a minute and ended the push.
//
// The second bake finds every step in the builder's cache, and BuildKit
// asks the registry again for each blob and uploads the missing ones.
// The provenance records the time of the build, so the second index can
// have another digest. That is safe: nothing is signed, and nothing
// refers to the version, until the push passes. The publish then checks
// and signs the digest that the last bake wrote. An image or an
// attestation of the failed push that the registry did accept stays
// there with no tag. When an image has two names and only the first was
// pushed, the second push moves the first name to the new digest.
func pushAgain(err error) bool {
	failed, ok := errors.AsType[*commandError](err)
	return ok && (unknownBlobs.MatchString(failed.stderr) || noToken.MatchString(failed.stderr))
}

// readAgain reports whether a failed read of a pushed digest can
// succeed later: the registry did not serve the digest yet, answered
// 5xx, did not answer before the client's timeout, or broke the
// connection. ghcr.io redirects the read of a config to another host,
// which can break it too. Labels that differ, a refused token, or a
// certificate that does not verify are the same on every read.
func readAgain(err error) bool {
	for _, passing := range []error{errNoImage, errRegistryUnavailable, syscall.ECONNRESET, io.EOF, io.ErrUnexpectedEOF} {
		if errors.Is(err, passing) {
			return true
		}
	}
	timeout, ok := errors.AsType[net.Error](err)
	return ok && timeout.Timeout()
}

// commandError is the failure of a command, with the end of what it
// wrote to stderr. Its text is the exit status alone, because
// ExecRunner has already printed the stderr.
type commandError struct {
	err    error
	stderr string
}

func (e *commandError) Error() string { return e.err.Error() }
func (e *commandError) Unwrap() error { return e.err }

// stderrKept is how many bytes of stderr a commandError keeps. The
// progress of a build can be megabytes, and the error is at its end.
const stderrKept = 16 << 10

// tail keeps the last stderrKept bytes that are written to it.
type tail struct{ kept []byte }

func (t *tail) Write(p []byte) (int, error) {
	t.kept = append(t.kept, p...)
	if extra := len(t.kept) - stderrKept; extra > 0 {
		t.kept = append(t.kept[:0], t.kept[extra:]...)
	}
	return len(p), nil
}
