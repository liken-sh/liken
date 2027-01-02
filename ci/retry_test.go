package main

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// The end of buildx's stderr in the publishes that ghcr.io failed on
// 2026-12-31. A push of one image fails with one error, or with a list.
const (
	oneUnknownBlob = `#47 ERROR: failed to push ghcr.io/liken-sh/operator:2026.10.02-001: unknown: blob unknown to registry - sha256:fe5449bd9740349c584684e7d32899ca0b910f64b11afe689560db7858f18da7, sha256:765884466dc88a2aa38490c49b245e71749305ce14c6ebb1479fe8cd39dd2ebb
------
 > exporting to image:
------
ERROR: failed to solve: failed to push ghcr.io/liken-sh/operator:2026.10.02-001: unknown: blob unknown to registry - sha256:fe5449bd9740349c584684e7d32899ca0b910f64b11afe689560db7858f18da7, sha256:765884466dc88a2aa38490c49b245e71749305ce14c6ebb1479fe8cd39dd2ebb
`
	manyUnknownBlobs = `------
 > exporting to image:
------
ERROR: failed to solve: failed to push ghcr.io/liken-sh/operator:2026.10.02-001: errors:
unknown: blob unknown to registry - sha256:dc09e6bfe0089ebed61b93e5cbd5775fa20548ea090eeafc79ed9d4dd21ef15a
unknown: blob unknown to registry - sha256:135c8274ad62b3524e401bb1c247034b18a245c31aab697771ddea3efdf22b7f

`
)

// The end of buildx's stderr in the publish that ghcr.io failed on
// 2027-01-02. It did not answer the request for the token of a push. The
// last error does not say what timed out, and the error of the step does.
const tokenTimeout = `#35 pushing layers 60.1s done
#35 ERROR: failed to push ghcr.io/liken-sh/operator:2026.10.02-001: failed to authorize: DeadlineExceeded: context deadline exceeded
------
 > exporting to image:
------
ERROR: failed to solve: DeadlineExceeded: context deadline exceeded
`

// failingPush fails the first `failures` pushes of an image with the
// stderr, as buildx does, and counts every push.
type failingPush struct {
	*recorder
	stderr           string
	failures, pushes int
}

func (f *failingPush) run(dir, name string, args ...string) error {
	if slices.Contains(args, "--push") {
		f.pushes++
		if f.pushes <= f.failures {
			return &commandError{err: errors.New("exit status 1"), stderr: f.stderr}
		}
	}
	return f.recorder.run(dir, name, args...)
}

// The fixture publishes two images, so a publish with no fault pushes
// twice.
func TestAPushIsTriedAgainOnlyAfterAFaultOfTheRegistry(t *testing.T) {
	denied := "ERROR: failed to solve: failed to push ghcr.io/liken-sh/operator:2026.10.02-001: denied: permission_denied: write_package\n"
	cases := map[string]struct {
		stderr           string
		failures, pushes int
		waited           time.Duration
		fails            bool
	}{
		"one error":                       {stderr: oneUnknownBlob, failures: 1, pushes: 3, waited: 10 * time.Second},
		"a list of errors":                {stderr: manyUnknownBlobs, failures: 3, pushes: 5, waited: 70 * time.Second},
		"a registry that stays that way":  {stderr: oneUnknownBlob, failures: 100, pushes: 4, waited: 70 * time.Second, fails: true},
		"no token in time":                {stderr: tokenTimeout, failures: 1, pushes: 3, waited: 10 * time.Second},
		"a registry that gives no token":  {stderr: tokenTimeout, failures: 100, pushes: 4, waited: 70 * time.Second, fails: true},
		"a timeout outside the push":      {stderr: "ERROR: failed to solve: DeadlineExceeded: context deadline exceeded\n", failures: 100, pushes: 1, fails: true},
		"no token, then a denied login":   {stderr: tokenTimeout + denied, failures: 100, pushes: 1, fails: true},
		"a denied login":                  {stderr: denied, failures: 100, pushes: 1, fails: true},
		"a denied login among the errors": {stderr: manyUnknownBlobs + "denied: permission_denied: write_package\n", failures: 100, pushes: 1, fails: true},
		"a build error":                   {stderr: "ERROR: failed to solve: process \"/bin/sh -c go build\" did not complete successfully: exit code: 1\n", failures: 100, pushes: 1, fails: true},
		"a build that prints the error":   {stderr: "#9 0.1 " + oneUnknownBlob + "ERROR: failed to solve: process \"/bin/sh -c cat log\" did not complete successfully: exit code: 1\n", failures: 100, pushes: 1, fails: true},
		"no stderr":                       {failures: 100, pushes: 1, fails: true},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p, rec, component := publishFixture(t, nil)
				runner := &failingPush{recorder: rec, stderr: c.stderr, failures: c.failures}
				p.Run = runner.run
				began := time.Now()

				err := p.Publish(component, "2026.10.02-001", publishRelease)

				if (err != nil) != c.fails {
					t.Errorf("the publish returned %v, want an error: %t", err, c.fails)
				}
				if runner.pushes != c.pushes {
					t.Errorf("the publish pushed %d times, want %d", runner.pushes, c.pushes)
				}
				if waited := time.Since(began); waited != c.waited {
					t.Errorf("the publish waited %s, want %s", waited, c.waited)
				}
				if signs := signCommands(rec.commands); c.fails && len(signs) > 0 {
					t.Errorf("the publish signed:\n%s\nwant no signature", strings.Join(signs, "\n"))
				}
			})
		})
	}
}

// GitHub shows each ::warning:: line on the page of the run, so a
// registry that fails often stays visible in runs that pass.
func TestEachFailedTryIsAWarningWithItsReason(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, rec, c := publishFixture(t, nil)
		p.Run = (&failingPush{recorder: rec, stderr: manyUnknownBlobs, failures: 2}).run

		if err := p.Publish(c, "2026.10.02-001", publishRelease); err != nil {
			t.Fatalf("publishing the component: %v", err)
		}

		reason := "exit status 1: unknown: blob unknown to registry - sha256:135c8274ad62b3524e401bb1c247034b18a245c31aab697771ddea3efdf22b7f\n"
		want := "::warning::pushing ghcr.io/liken-sh/operator:2026.10.02-001: try 1 of 4 failed, trying again in 10s: " + reason +
			"::warning::pushing ghcr.io/liken-sh/operator:2026.10.02-001: try 2 of 4 failed, trying again in 20s: " + reason
		if got := rec.log.String(); got != want {
			t.Errorf("the publish logged:\n%s\nwant:\n%s", got, want)
		}
	})
}

// buildx exits with 1 for every failure, so its stderr is the only thing
// that says what failed.
func TestAFailedCommandKeepsTheEndOfItsStderr(t *testing.T) {
	err := ExecRunner(t.TempDir(), "sh", "-c", "head -c 20000 /dev/zero | tr '\\0' x >&2; echo the reason >&2; exit 3")
	var failed *commandError
	if !errors.As(err, &failed) {
		t.Fatalf("the command returned %v, want a commandError", err)
	}
	if err.Error() != "exit status 3" {
		t.Errorf("the error is %q, want the exit status alone, because the log has the stderr already", err)
	}
	if !strings.HasSuffix(failed.stderr, "xthe reason\n") || len(failed.stderr) > stderrKept {
		t.Errorf("the error keeps %d bytes of stderr, want at most %d that end with the reason", len(failed.stderr), stderrKept)
	}
}

// ghcr.io redirects the read of a blob to a URL whose query is a
// signature that lets anyone read the blob for some minutes.
func TestTheErrorOfAReadLeavesOutTheQueryOfTheURL(t *testing.T) {
	registry := Registry{Base: "https://registry.test", Owner: "liken-sh"}
	registry.Client = redirectingRegistry(t)

	_, err := registry.Labels("operator", "2026.10.02-001")

	if err == nil || !strings.Contains(err.Error(), `Get "https://blobs.test/config": `) {
		t.Errorf("the read returned %v, want an error that names the URL without its query", err)
	}
}

func redirectingRegistry(t *testing.T) *http.Client {
	t.Helper()
	return &http.Client{Transport: handlerTransport{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Host == "blobs.test":
			panic(http.ErrAbortHandler)
		case r.URL.Path == "/token":
			w.Write([]byte(`{"token": "pull"}`))
		case strings.Contains(r.URL.Path, "/manifests/"):
			w.Write([]byte(`{"config": {"digest": "sha256:1"}}`))
		default:
			http.Redirect(w, r, "https://blobs.test/config?sig=secret", http.StatusTemporaryRedirect)
		}
	})}}
}
