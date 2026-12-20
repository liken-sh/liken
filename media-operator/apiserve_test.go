package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

func TestASettingFallsBackToItsDefault(t *testing.T) {
	t.Setenv(apiDisplayURLVariable, "")
	mustMatch(t, environmentOr(apiDisplayURLVariable, defaultDisplayURL), defaultDisplayURL)

	t.Setenv(apiDisplayURLVariable, "https://display.example")
	mustMatch(t, environmentOr(apiDisplayURLVariable, defaultDisplayURL), "https://display.example")
}

func TestTheCompositionLimitReadsTheEnvironment(t *testing.T) {
	rows := []struct {
		value string
		want  int
	}{
		{"", defaultMaxCompositions},
		{"8", 8},
		{"0", defaultMaxCompositions},
		{"many", defaultMaxCompositions},
	}
	for _, row := range rows {
		t.Run(row.value, func(t *testing.T) {
			t.Setenv(apiMaxCompositionsVariable, row.value)

			mustMatch(t, compositionLimit(), row.want)
		})
	}
}

func TestACompositionSlotIsFreeOnlyAfterItIsReleased(t *testing.T) {
	server := &apiServer{compositions: make(chan struct{}, 1)}

	release, taken := server.takeComposition()
	_, second := server.takeComposition()
	release()
	_, third := server.takeComposition()

	mustMatch(t, taken, true)
	mustMatch(t, second, false)
	mustMatch(t, third, true)
}

func TestTheOriginIsTheConfiguredBaseOrTheRequestsOwn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fixture := newAPIFixture(t)

		recorder := fixture.get(apiBasePath + "/openapi.json")
		mustMatch(t, serverListed(t, recorder.Body.Bytes()), "https://example.com")

		fixture.server.publicBase = "https://media.example"
		recorder = fixture.get(apiBasePath + "/openapi.json")
		mustMatch(t, serverListed(t, recorder.Body.Bytes()), "https://media.example")
	})
}

func serverListed(t *testing.T, body []byte) string {
	t.Helper()
	var document struct {
		Servers []openAPIServer `json:"servers"`
	}
	mustSucceed(t, json.Unmarshal(body, &document))
	return document.Servers[0].URL
}

// downServer refuses every connection, like a port with nothing
// listening.
func downServer(t *testing.T) *apiservertest.Server {
	t.Helper()
	server := apiservertest.Start(t, http.NotFoundHandler())
	server.SetDown(true)
	return server
}

// When the API server does not respond to a TokenReview, the response
// is 503 with Retry-After, because the fault is outside this API and a
// retry can succeed.
func TestAnApiServerThatDoesNotRespondIsAServiceUnavailable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fixture := newAPIFixture(t)
		fixture.server.client = apiclient.New(apiservertest.Host, downServer(t).Client(), "")

		recorder := fixture.get(playerPathFor("screen.png"))

		mustMatch(t, recorder.Code, http.StatusServiceUnavailable)
		mustMatch(t, recorder.Header().Get("Retry-After"), retryAfterSeconds)
	})
}

// A log collector can read the line without a parser of its own.
func TestTheLogLineIsOneJSONObject(t *testing.T) {
	read, written, err := os.Pipe()
	mustSucceed(t, err)
	saved := os.Stdout
	os.Stdout = written
	defer func() { os.Stdout = saved }()

	writeLogLine(apiLogLine{ID: "7f3c2a19", Route: apiPlayerTemplate, Status: 200})
	mustSucceed(t, written.Close())

	body := make([]byte, 512)
	count, _ := read.Read(body)
	var line apiLogLine
	mustSucceed(t, json.Unmarshal(body[:count], &line))
	mustMatch(t, line.ID, "7f3c2a19")
	mustMatch(t, line.Route, apiPlayerTemplate)
}

// A missing token file is an error, not an empty token.
func TestTheServiceAccountTokenIsReadFromDisk(t *testing.T) {
	directory := t.TempDir()
	saved := serviceAccountDir
	serviceAccountDir = directory
	defer func() { serviceAccountDir = saved }()

	_, err := serviceAccountToken()
	mustFail(t, err)

	mustSucceed(t, os.WriteFile(filepath.Join(directory, "token"), []byte("own-token"), 0o600))
	token, err := serviceAccountToken()

	mustSucceed(t, err)
	mustMatch(t, token, "own-token")
}

// The API is ready once the API server responds to a TokenReview,
// whether or not the review accepts this API's own token.
func TestReadyOnceTheApiServerResponds(t *testing.T) {
	directory := t.TempDir()
	saved := serviceAccountDir
	serviceAccountDir = directory
	defer func() { serviceAccountDir = saved }()
	mustSucceed(t, os.WriteFile(filepath.Join(directory, "token"), []byte("own-token"), 0o600))

	plane := newControlPlane()
	plane.authenticated = false
	plane.message = "the audience media-api is not one of this token's"
	responding := apiservertest.Start(t, plane.handler()).Client()

	mustMatch(t, apiServerResponds(newAuthorizer(apiclient.New(apiservertest.Host, responding, ""))), true)
	mustMatch(t, apiServerResponds(newAuthorizer(apiclient.New(apiservertest.Host, downServer(t).Client(), ""))), false)
}

// A read from ffmpeg's OS pipe stops the synctest clock. Advance the
// server's clock once the client has seen the display's first frame.
type stalledCapture struct {
	*httptest.ResponseRecorder
	clock *testClock
	ticks chan time.Time
}

func (c *stalledCapture) Write(p []byte) (int, error) {
	n, err := c.ResponseRecorder.Write(p)
	if c.Body.String() == "frame" {
		c.clock.advance(upstreamIdleTimeout + time.Second)
		c.ticks <- c.clock.read()
	}
	return n, err
}

func TestABodyThatStopsSendingEndsTheComposition(t *testing.T) {
	recorder := &stalledCapture{httptest.NewRecorder(), &testClock{now: testAPIClock}, make(chan time.Time, 1)}
	fixture := newAPIFixture(t)
	fixture.server.now = recorder.clock.read
	fixture.server.idleTicks = recorder.ticks
	fixture.display.body = []byte("frame")
	fixture.display.hungUp = make(chan struct{})
	fixture.server.ffmpeg = copyingFFmpeg(t)

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req := httptest.NewRequestWithContext(ctx, http.MethodGet, playerPathFor("media.mp4"), nil)
	req.Header.Set("Authorization", "Bearer "+testAPIToken)
	fixture.server.handler().ServeHTTP(recorder, req)

	mustSucceed(t, ctx.Err())
	mustMatch(t, recorder.Code, http.StatusOK)
	mustMatch(t, recorder.Body.String(), "frame")
	mustMatch(t, len(fixture.lines), 1)
	select {
	case <-fixture.display.hungUp:
	case <-ctx.Done():
		t.Fatal("the display request remained open after the idle limit")
	}
}

// media-api authenticates to a sibling with its leaf alone, so a
// sibling never receives a credential that it could replay.
func TestNoSiblingIsSentAToken(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fixture := newAPIFixture(t)
		fixture.server.now = time.Now
		fixture.server.ffmpeg = recordingFFmpeg(t, filepath.Join(t.TempDir(), "arguments"))

		fixture.get(playerPathFor("media.mp4"))

		mustMatchAll(t, fixture.display.sent(), []string{""})
		mustMatchAll(t, fixture.audio.sent(), []string{""})
	})
}

// A cluster can run this API before it runs the display and audio
// APIs. Every route that this API serves by itself still works. Only a
// composition that needs the missing sibling fails, with a problem
// detail.
func TestTheApiServesWhileASiblingCAIsAbsent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fixture := newAPIFixture(t)
		fixture.server.display = testDisplayBase
		fixture.server.audio = testAudioBase

		mustMatch(t, fixture.get(apiBasePath).Code, http.StatusOK)
		mustMatch(t, fixture.get(playerPathFor("")).Code, http.StatusOK)
		redirect := fixture.get(playerPathFor("screen.png"))
		mustMatch(t, redirect.Code, http.StatusTemporaryRedirect)
		mustMatch(t, redirect.Header().Get("Location"),
			testDisplayBase+"/v1/display/displays/boe-1080/screen.png")

		refused := fixture.get(playerPathFor("media.mp4"))

		mustMatch(t, refused.Code, http.StatusServiceUnavailable)
		mustMatch(t, refused.Header().Get("Retry-After"), retryAfterSeconds)
		mustMatch(t, problemOf(t, refused).Detail != "", true)
	})
}

func TestAnUnansweredReviewStopsCaptureBeforeReadingThePlayer(t *testing.T) {
	for _, target := range []string{tokenReviewsPath, subjectAccessReviewsPath} {
		t.Run(target, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newAPIFixture(t)
				mux := http.NewServeMux()
				mux.HandleFunc(target, func(w http.ResponseWriter, r *http.Request) { http.Error(w, "busy", http.StatusServiceUnavailable) })
				mux.Handle("/", f.plane.handler())
				f.server.auth = newAuthorizer(testAPIClient(t, mux))
				reply := f.get(playerPathFor("media.mp4"))
				mustMatch(t, reply.Code, http.StatusServiceUnavailable)
				mustMatch(t, reply.Header().Get("Retry-After"), retryAfterSeconds)
				mustMatch(t, len(f.display.made()), 0)
				mustMatch(t, len(f.audio.made()), 0)
			})
		})
	}
}

func TestMissingTokenLeavesTheAPIUnready(t *testing.T) {
	old := serviceAccountDir
	serviceAccountDir = t.TempDir()
	t.Cleanup(func() { serviceAccountDir = old })
	plane := newControlPlane()
	auth := newAuthorizer(testAPIClient(t, plane.handler()))
	mustMatch(t, apiServerResponds(auth), false)
	mustMatch(t, plane.tokenReviews, 0)
}
