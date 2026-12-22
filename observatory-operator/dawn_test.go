package main

import (
	"encoding/json"
	"fmt"
	"os"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	sky "github.com/liken-sh/liken/celestial/sky/client"
	"github.com/liken-sh/liken/celestial/sky/client/clienttest"
	"github.com/liken-sh/liken/observatory-operator/observatory"
)

// recordedNights starts a fake sky that answers with the answers of the
// real server in testdata/nights.json, which are at longitude 0. It gives
// no answer to a question that the file doesn't have, and counts every
// question.
func recordedNights(t *testing.T) (server *clienttest.Server, asked *atomic.Int32) {
	t.Helper()
	text, err := os.ReadFile("testdata/nights.json")
	if err != nil {
		t.Fatalf("reading the recorded nights: %v", err)
	}
	var recorded []struct {
		Question sky.NightQuestion
		Answer   sky.NightAnswer
	}
	if err := json.Unmarshal(text, &recorded); err != nil {
		t.Fatalf("decoding the recorded nights: %v", err)
	}
	server, asked = clienttest.Start(t), &atomic.Int32{}
	server.OnNight(func(q sky.NightQuestion) (sky.NightAnswer, error) {
		asked.Add(1)
		for _, r := range recorded {
			if r.Question.Time.Equal(q.Time) && r.Question.Site == q.Site {
				return r.Answer, nil
			}
		}
		return sky.NightAnswer{}, fmt.Errorf("testdata/nights.json has no answer to %+v", q)
	})
	return server, asked
}

// startNights runs a nights until the test ends.
func startNights(t *testing.T, server *clienttest.Server) *nights {
	n := newNights(server.Client(), func() {}, t.Logf)
	done := make(chan struct{})
	go func() {
		defer close(done)
		n.run(t.Context())
	}()
	t.Cleanup(func() { <-done })
	return n
}

func siteAt(latitude float64) *observatory.Observatory {
	site := &observatory.Observatory{}
	site.Spec.Location.Latitude = latitude
	return site
}

// A night in which the sun does not rise through -18 degrees ends at the
// next brighter twilight that the sun does rise through, and at solar noon
// when it rises through none. At longitude 0, solar midnight on 22 June is
// 00:02 UTC. The sun's altitude there is the latitude plus its declination
// of 23.44 degrees, less 90, and the wanted times follow from the hour
// angle at each altitude.
func TestANightWithNoAstronomicalDawnEnds(t *testing.T) {
	june, december := time.Date(2026, 6, 21, 21, 0, 0, 0, time.UTC), time.Date(2026, 12, 21, 1, 0, 0, 0, time.UTC)
	cases := []struct {
		name     string
		after    time.Time
		latitude float64
		want     time.Time
	}{
		{"nautical dawn", june, 51.5, time.Date(2026, 6, 22, 1, 40, 0, 0, time.UTC)},
		{"civil dawn", june, 60, time.Date(2026, 6, 22, 0, 49, 0, 0, time.UTC)},
		{"sunrise", june, 64, time.Date(2026, 6, 22, 1, 31, 0, 0, time.UTC)},
		{"noon under a midnight sun", june, 70, time.Date(2026, 6, 22, 12, 2, 0, 0, time.UTC)},
		{"noon in a polar night", december, 89, time.Date(2026, 12, 21, 11, 58, 0, 0, time.UTC)},
		{"noon at the pole", december, 90, time.Date(2026, 12, 21, 11, 58, 0, 0, time.UTC)},
		// The sun rises at 02:36, so the night of the 21st is not over for
		// an almanac.
		{"the next civil dawn, asked in the twilight after one", time.Date(2026, 6, 22, 1, 30, 0, 0, time.UTC), 60,
			time.Date(2026, 6, 23, 0, 50, 0, 0, time.UTC)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				server, _ := recordedNights(t)
				n := startNights(t, server)
				if early, known := n.dawnAfter(c.after, siteAt(c.latitude)); known {
					t.Fatalf("dawnAfter returned %s before sky answered, want unknown", early)
				}
				synctest.Wait()
				got, known := n.dawnAfter(c.after, siteAt(c.latitude))
				if off := got.Sub(c.want); !known || off.Abs() > 2*time.Minute {
					t.Errorf("dawnAfter returned %s, %v, want %s within two minutes", got.Format(time.RFC3339), known, c.want.Format(time.RFC3339))
				}
			})
		})
	}
}

// One answer gives the end of the night for each moment from the noon
// before it, and none for the moment of the end.
func TestOneAnswerCoversItsNight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server, asked := recordedNights(t)
		n, site := startNights(t, server), siteAt(60)
		evening := time.Date(2026, 6, 21, 21, 0, 0, 0, time.UTC)
		n.dawnAfter(evening, site)
		synctest.Wait()
		dawn, _ := n.dawnAfter(evening, site)
		noon := time.Date(2026, 6, 21, 12, 1, 49, 0, time.UTC)
		for _, at := range []time.Time{noon, evening.Add(-time.Hour), dawn.Add(-time.Second)} {
			if got, known := n.dawnAfter(at, site); !known || !got.Equal(dawn) {
				t.Errorf("dawnAfter(%s) = %s, %v, want %s", at, got, known, dawn)
			}
		}
		if got := asked.Load(); got != 1 {
			t.Errorf("the operator asked %d questions, want 1", got)
		}
		if got, known := n.dawnAfter(dawn, site); known {
			t.Errorf("dawnAfter(%s) = %s, want unknown, because that night is over", dawn, got)
		}
	})
}

// The night in an Observatory's status counts only for the spec that it
// was written for, because an edit can move the observatory.
func TestAStoredNightCountsUntilTheSpecChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := newNights(clienttest.Start(t).Client(), func() {}, t.Logf)
		noon := time.Date(2026, 6, 21, 12, 0, 0, 0, time.UTC)
		dawn := noon.Add(13 * time.Hour)
		site := siteAt(60)
		site.Metadata.Generation, site.Status.ObservedGeneration = 3, 3
		site.Status.Night = &observatory.Night{NoonTime: noon, EndTime: dawn}
		if got, known := n.dawnAfter(noon.Add(time.Hour), site); !known || !got.Equal(dawn) {
			t.Errorf("dawnAfter = %s, %v, want the stored %s", got, known, dawn)
		}
		site.Metadata.Generation = 4
		if got, known := n.dawnAfter(noon.Add(time.Hour), site); known {
			t.Errorf("dawnAfter after an edit = %s, want unknown", got)
		}
	})
}

// While sky gives no answer, the operator asks at most once every
// skyRetryLimit, however many nights it wants to know.
func TestAnAbsentSkyIsAskedRarely(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server, asked := recordedNights(t)
		n := startNights(t, server)
		now := time.Now()
		for hour := range 100 {
			n.dawnAfter(now.Add(time.Duration(hour)*time.Hour), siteAt(10))
		}
		time.Sleep(time.Hour)
		synctest.Wait()
		if got := asked.Load(); got < 100 || got > 130 {
			t.Errorf("the operator asked %d questions in an hour, want about 120", got)
		}
		if n.trouble() == "" {
			t.Error("trouble is empty, want why sky gives no answer")
		}
	})
}
