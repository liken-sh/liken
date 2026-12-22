package client_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/celestial/sky/client"
	"github.com/liken-sh/liken/celestial/sky/client/clienttest"
)

var (
	site    = client.Site{LatitudeDegrees: 43.9317, LongitudeDegrees: 5.7133, HeightMeters: 650}
	evening = time.Date(2026, 12, 22, 4, 0, 0, 0, time.FixedZone("CET", 3600))
)

// ask asks one question of each kind, and returns the error of each.
func ask(ctx context.Context, sky *client.Client) map[string]error {
	return map[string]error{
		"position": askPosition(ctx, sky),
		"body":     askBody(ctx, sky),
		"night":    askNight(ctx, sky),
		"rise":     askRise(ctx, sky),
		"ready":    sky.Ready(ctx),
	}
}

func TestEachQuestionHasAnAnswer(t *testing.T) {
	for name, err := range ask(t.Context(), clienttest.Start(t).Client()) {
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestAServerThatIsNotThereGivesNoAnswer(t *testing.T) {
	down := clienttest.Start(t)
	down.SetDown(true)
	failing := clienttest.Start(t)
	failing.OnNight(func(client.NightQuestion) (client.NightAnswer, error) {
		return client.NightAnswer{}, errors.New("the calculation failed")
	})
	garbled := client.New(serve(t, "HTTP/1.1 200 OK\r\nContent-Length: 4\r\n\r\nnope"))
	cut := client.New(serve(t, "HTTP/1.1 200 OK\r\nContent-Length: 400\r\n\r\n{"))
	cases := []struct {
		name string
		sky  *client.Client
	}{
		{"no socket", client.New(client.Socket(filepath.Join(t.TempDir(), "sky.sock")))},
		{"no process on the socket", down.Client()},
		{"a server that fails", failing.Client()},
		{"an answer that is not JSON", garbled},
		{"an answer that ends early", cut},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := c.sky.Night(t.Context(), client.NightQuestion{Time: evening, Site: site})
			var refused *client.RefusedError
			if !errors.Is(err, client.ErrNoAnswer) || errors.As(err, &refused) {
				t.Errorf("Night = %v, want ErrNoAnswer and no RefusedError", err)
			}
		})
	}
}

// serve returns a Dial to a server that gives one response, whatever the
// request is.
func serve(t *testing.T, response string) client.Dial {
	return func(context.Context) (net.Conn, error) {
		near, far := net.Pipe()
		t.Cleanup(func() { _ = far.Close() })
		go func() {
			_, _ = far.Read(make([]byte, 4096))
			_, _ = far.Write([]byte(response))
			_ = far.Close()
		}()
		return near, nil
	}
}

func TestARefusalNamesTheQuestionAndTheField(t *testing.T) {
	server := clienttest.Start(t)
	server.OnNight(func(q client.NightQuestion) (client.NightAnswer, error) {
		return client.NightAnswer{}, clienttest.Refuse("site.latitudeDegrees: %g is not from -90 to 90", q.Site.LatitudeDegrees)
	})
	cases := []struct {
		name     string
		latitude float64
		want     string
	}{
		{"by the server", 91, "sky refused the question night: site.latitudeDegrees: 91 is not from -90 to 90"},
		{"of a number that JSON does not have", math.NaN(), "sky refused the question night: json: unsupported value: NaN"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := server.Client().Night(t.Context(), client.NightQuestion{Time: evening, Site: client.Site{LatitudeDegrees: c.latitude}})
			var refused *client.RefusedError
			if !errors.As(err, &refused) || errors.Is(err, client.ErrNoAnswer) || err.Error() != c.want {
				t.Errorf("Night = %v, want a RefusedError %q", err, c.want)
			}
		})
	}
}

func TestAQuestionEndsWithItsContext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server := clienttest.Start(t)
		server.SetDelay(time.Hour)
		asked := time.Now()

		deadline, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		_, late := server.Client().Night(deadline, client.NightQuestion{Time: evening, Site: site})
		waited := time.Since(asked)

		stopped, stop := context.WithCancelCause(t.Context())
		reason := errors.New("the reservation ended")
		time.AfterFunc(time.Second, func() { stop(reason) })
		_, canceled := server.Client().Night(stopped, client.NightQuestion{Time: evening, Site: site})

		if !errors.Is(late, client.ErrNoAnswer) || !errors.Is(late, context.DeadlineExceeded) || waited != time.Minute {
			t.Errorf("at the deadline, after %s, Night = %v, want ErrNoAnswer and DeadlineExceeded after 1m0s", waited, late)
		}
		if !errors.Is(canceled, reason) || errors.Is(canceled, client.ErrNoAnswer) {
			t.Errorf("after the cancel, Night = %v, want %v and no ErrNoAnswer", canceled, reason)
		}
	})
}

// A question reaches the server in UTC, whatever zone its time has.
func TestTheServerGetsTheTimeInUTC(t *testing.T) {
	var body string
	listener, err := net.Listen("unix", filepath.Join(t.TempDir(), "sky.sock"))
	if err != nil {
		t.Fatalf("listening: %v", err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		text := make([]byte, 4096)
		n, _ := r.Body.Read(text)
		body = string(text[:n])
		_ = json.NewEncoder(w).Encode(map[string]any{})
	})}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })

	sky := client.New(client.Socket(listener.Addr().String()))
	_, _ = sky.Night(t.Context(), client.NightQuestion{Time: evening, Site: site})
	if want := `"time":"2026-12-22T03:00:00Z"`; !strings.Contains(body, want) {
		t.Errorf("the server got %s, want it to have %s", body, want)
	}
}

func TestAnAnswerAboutOtherTargetsIsNoAnswer(t *testing.T) {
	server := clienttest.Start(t)
	server.OnRise(func(client.RiseQuestion) (client.RiseAnswer, error) { return client.RiseAnswer{}, nil })
	_, err := server.Client().Rise(t.Context(), client.RiseQuestion{Positions: make([]client.Position, 2)})
	if !errors.Is(err, client.ErrNoAnswer) {
		t.Errorf("Rise = %v, want ErrNoAnswer, because the answer has 0 targets for 2 positions", err)
	}
}

// A server of another version can leave a field out. The zero value of a
// field is an answer too, such as a right ascension of 0.
func TestAnAnswerWithoutAFieldIsNoAnswer(t *testing.T) {
	place := `"raOfDateDegrees": 1, "decOfDateDegrees": 2, "altitudeDegrees": 3, "azimuthDegrees": 4`
	basis := `"refractionIncluded": false, "earthOrientationExpired": false`
	cases := []struct {
		name, answer, field string
		ask                 func(context.Context, *client.Client) error
	}{
		{"an empty position", `{}`, "raOfDateDegrees", askPosition},
		{"a position with no declination", `{"raOfDateDegrees": 1, "altitudeDegrees": 3, "azimuthDegrees": 4, ` + basis + `}`, "decOfDateDegrees", askPosition},
		{"a position with a null", `{"raOfDateDegrees": null}`, "raOfDateDegrees", askPosition},
		{"a position with no basis", `{` + place + `}`, "refractionIncluded", askPosition},
		{"a body with no distance", `{` + place + `, ` + basis + `}`, "distanceAu", askBody},
		{"a night with no noon", `{` + basis + `}`, "noonBefore", askNight},
		{"a rise with no targets", `{` + basis + `}`, "targets", askRise},
		{"a target that never says when it sets", `{"targets": [{"above": true, "rises": null}], ` + basis + `}`, "targets[0].sets", askRise},
		{"an answer that is a list", `[]`, "", askPosition},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			response := fmt.Sprintf("HTTP/1.1 200 OK\r\nContent-Length: %d\r\n\r\n%s", len(c.answer), c.answer)
			err := c.ask(t.Context(), client.New(serve(t, response)))
			if !errors.Is(err, client.ErrNoAnswer) || !strings.Contains(err.Error(), c.field) {
				t.Errorf("the error is %v, want ErrNoAnswer that names %q", err, c.field)
			}
		})
	}
}

func askPosition(ctx context.Context, sky *client.Client) error {
	_, err := sky.Position(ctx, client.PositionQuestion{Time: evening, Site: site})
	return err
}

func askBody(ctx context.Context, sky *client.Client) error {
	_, err := sky.Body(ctx, client.BodyQuestion{Time: evening, Site: site, Body: "moon"})
	return err
}

func askNight(ctx context.Context, sky *client.Client) error {
	_, err := sky.Night(ctx, client.NightQuestion{Time: evening, Site: site})
	return err
}

func askRise(ctx context.Context, sky *client.Client) error {
	_, err := sky.Rise(ctx, client.RiseQuestion{Time: evening, Site: site, SpanHours: 24, Positions: make([]client.Position, 1)})
	return err
}

func TestTheRightAscensionInHours(t *testing.T) {
	if got := (client.Place{RAOfDateDegrees: 270}).RAOfDateHours(); got != 18 {
		t.Errorf("RAOfDateHours = %g, want 18", got)
	}
}
