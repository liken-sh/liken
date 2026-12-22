package clienttest_test

import (
	"errors"
	"net/http"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/celestial/sky/client"
	"github.com/liken-sh/liken/celestial/sky/client/clienttest"
)

func TestWithoutAScriptTheAnswersComeFromTheFiles(t *testing.T) {
	asked := time.Date(2026, 12, 22, 3, 0, 0, 0, time.UTC)
	sky, want := clienttest.Start(t).Client(), clienttest.Answers(asked)
	night, err := sky.Night(t.Context(), client.NightQuestion{Time: asked})
	if err != nil || !reflect.DeepEqual(night, want.Night) {
		t.Errorf("Night = %v, %v, want %v", night, err, want.Night)
	}
	rise, err := sky.Rise(t.Context(), client.RiseQuestion{Time: asked, Positions: make([]client.Position, 5)})
	targets := want.Rise.Targets
	repeated := []client.Target{targets[0], targets[1], targets[2], targets[0], targets[1]}
	if err != nil || !reflect.DeepEqual(rise.Targets, repeated) {
		t.Errorf("Rise = %v, %v, want %v", rise.Targets, err, repeated)
	}
}

// The files have one night. Its times move by whole days, so a client under
// a clock of its own gets the night that the server would give: the one that
// ends after its question.
func TestTheDefaultTimesFollowTheQuestion(t *testing.T) {
	sky := clienttest.Start(t).Client()
	for _, asked := range []time.Time{
		time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC),
		time.Date(2026, 12, 22, 13, 0, 0, 0, time.UTC),
		time.Date(2031, 7, 4, 3, 0, 0, 0, time.FixedZone("EST", -5*3600)),
	} {
		night, err := sky.Night(t.Context(), client.NightQuestion{Time: asked})
		if err != nil {
			t.Fatal(err)
		}
		if left := night.End.Sub(asked); left <= 0 || left > 24*time.Hour {
			t.Errorf("asked at %s, the night ends at %s, want it in the 24 hours after", asked, night.End)
		}
		if length := night.NoonAfter.Sub(night.NoonBefore).Round(time.Hour); length != 24*time.Hour || !night.Moon.Rises.IsZero() {
			t.Errorf("the night is %s from noon to noon and its moon rises at %s, want 24h0m0s and no rise", length, night.Moon.Rises)
		}
		rise, err := sky.Rise(t.Context(), client.RiseQuestion{Time: asked, Positions: make([]client.Position, 1)})
		if err != nil || !rise.Targets[0].Sets.After(asked) || !rise.Targets[0].Rises.After(asked) {
			t.Errorf("asked at %s, the target is %v, %v, want it to set and rise after", asked, rise.Targets, err)
		}
	}
}

func TestAScriptGetsTheQuestionAndGivesTheAnswer(t *testing.T) {
	server := clienttest.Start(t)
	var asked client.BodyQuestion
	server.OnBody(func(q client.BodyQuestion) (client.BodyAnswer, error) {
		asked = q
		answer := clienttest.Answers(q.Time).Body
		answer.AltitudeDegrees = -3
		return answer, nil
	})
	question := client.BodyQuestion{Time: time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC), Body: "jupiter"}
	answer, err := server.Client().Body(t.Context(), question)
	if err != nil || answer.AltitudeDegrees != -3 || asked != question {
		t.Errorf("Body = %v, %v after the question %v, want an altitude of -3 after %v", answer, err, asked, question)
	}
}

// A delay takes no real time in a bubble, and no goroutine of the fake or
// of the client is left when the bubble ends.
func TestADelayRunsOnTheClockOfABubble(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server := clienttest.Start(t)
		server.SetDelay(time.Hour)
		asked := time.Now()
		err := server.Client().Ready(t.Context())
		if waited := time.Since(asked); err != nil || waited != time.Hour {
			t.Errorf("Ready = %v after %s, want nil after 1h0m0s", err, waited)
		}
	})
}

func TestTheFakeComesBackUp(t *testing.T) {
	server := clienttest.Start(t)
	sky := server.Client()
	server.SetDown(true)
	down := sky.Ready(t.Context())
	server.SetDown(false)
	up := sky.Ready(t.Context())
	if !errors.Is(down, client.ErrNoAnswer) || up != nil {
		t.Errorf("Ready = %v while down and %v after, want ErrNoAnswer and nil", down, up)
	}
}

func TestTheFakeRefusesWhatIsNotAQuestion(t *testing.T) {
	server := clienttest.Start(t)
	cases := []struct {
		name, path string
		want       int
	}{
		{"no such question", "/tide", http.StatusNotFound},
		{"no JSON", "/night", http.StatusBadRequest},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			response, err := transport(server).Post("http://sky"+c.path, "application/json", http.NoBody)
			if err != nil {
				t.Fatal(err)
			}
			_ = response.Body.Close()
			if response.StatusCode != c.want {
				t.Errorf("the status is %d, want %d", response.StatusCode, c.want)
			}
		})
	}
}
