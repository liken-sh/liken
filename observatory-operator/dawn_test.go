package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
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
		noon := time.Now()
		dawn := noon.Add(13 * time.Hour)
		site := siteAt(60)
		site.Metadata.Generation, site.Status.ObservedGeneration = 3, 3
		site.Status.Night = &observatory.Night{NoonTime: noon, EndTime: dawn}
		if got, known := n.dawnAfter(noon.Add(time.Hour), site); !known || !got.Equal(dawn) {
			t.Errorf("dawnAfter = %s, %v, want the stored %s", got, known, dawn)
		}
		ahead := noon.AddDate(5, 0, 0)
		site.Status.Night = &observatory.Night{NoonTime: ahead, EndTime: ahead.Add(13 * time.Hour)}
		if got, known := n.dawnAfter(ahead.Add(time.Hour), site); known {
			t.Errorf("dawnAfter = %s from a night five years ahead, want unknown, because it is from a wrong clock", got)
		}
		site.Status.Night = &observatory.Night{NoonTime: noon, EndTime: dawn}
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

// want asks for the end of a night every second for some time, as the
// operator's goroutines do when each pass finds that it isn't known. It
// returns the last answer.
func (n *nights) want(after time.Time, site *observatory.Observatory, during time.Duration) (dawn time.Time, known bool) {
	for end := time.Now().Add(during); time.Now().Before(end); time.Sleep(time.Second) {
		dawn, known = n.dawnAfter(after, site)
	}
	return dawn, known
}

// An answer about another night would let a SetUp last for days, or be
// asked for again at once.
func TestAnAnswerAboutAnotherNightIsNoAnswer(t *testing.T) {
	cases := []struct {
		name string
		days int
	}{
		{"a night that is over", -3},
		{"a night of next week", 7},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				server, asked := clienttest.Start(t), &atomic.Int32{}
				server.OnNight(func(q sky.NightQuestion) (sky.NightAnswer, error) {
					asked.Add(1)
					return clienttest.Answers(q.Time.AddDate(0, 0, c.days)).Night, nil
				})
				n := startNights(t, server)
				if dawn, known := n.want(time.Now(), siteAt(10), 10*time.Minute); known {
					t.Errorf("dawnAfter(%s) = %s, want unknown", time.Now().Add(-10*time.Minute), dawn)
				}
				if got := asked.Load(); got > 60 {
					t.Errorf("the operator asked %d questions in ten minutes, want at most 60", got)
				}
				if got := n.trouble(); !strings.Contains(got, "is not the night of") {
					t.Errorf("trouble = %q, want it to say which night the answer has", got)
				}
			})
		})
	}
}

// While sky gives no answer, a question that is new every second waits for
// the next try as well.
func TestANewQuestionWaitsWhileSkyIsAbsent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server, asked := recordedNights(t)
		n, began := startNights(t, server), time.Now()
		for second := range 600 {
			n.dawnAfter(began.Add(time.Duration(second)*time.Second), siteAt(10))
			time.Sleep(time.Second)
		}
		if got := asked.Load(); got > 30 {
			t.Errorf("the operator asked %d questions in ten minutes, want at most 30", got)
		}
	})
}

// refusing starts a fake sky that refuses each question about latitude 80,
// and counts those.
func refusing(t *testing.T) (server *clienttest.Server, refused *atomic.Int32) {
	server, refused = clienttest.Start(t), &atomic.Int32{}
	server.OnNight(func(q sky.NightQuestion) (sky.NightAnswer, error) {
		if q.Site.LatitudeDegrees == 80 {
			refused.Add(1)
			return sky.NightAnswer{}, clienttest.Refuse("site.latitudeDegrees: 80 is not allowed here")
		}
		return clienttest.Answers(q.Time).Night, nil
	})
	return server, refused
}

// sky refuses the same question each time, so a refusal holds up no other
// question, and the operator doesn't ask again on each pass.
func TestARefusedQuestionHoldsUpNoOther(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server, refused := refusing(t)
		n, began := startNights(t, server), time.Now()
		if dawn, known := n.want(began, siteAt(80), 10*time.Minute); known {
			t.Errorf("dawnAfter = %s, want unknown, because sky refused", dawn)
		}
		if got := refused.Load(); got < 2 || got > 30 {
			t.Errorf("the operator asked the refused question %d times in ten minutes, want from 2 to 30", got)
		}
		n.dawnAfter(began, siteAt(10))
		synctest.Wait()
		if _, known := n.dawnAfter(began, siteAt(10)); !known {
			t.Error("a question that sky answers has no answer yet, want one at once")
		}
		if got := n.trouble(); got != "" {
			t.Errorf("trouble = %q, want none, because sky answers", got)
		}
	})
}

// Each offset has its own time.Location, so the same moment is a
// different map key each time that the operator reads it from the API.
func TestAnOffsetDoesNotMakeANewQuestion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server, refused := refusing(t)
		n, began := startNights(t, server), time.Now()
		for range 20 {
			n.dawnAfter(began.In(time.FixedZone("", 3600)), siteAt(80))
			time.Sleep(time.Second)
		}
		if got := refused.Load(); got != 1 {
			t.Errorf("the operator asked %d times in 20 seconds, want once", got)
		}
	})
}

// status.night is the next night to end, also when the operator knows a
// later one, and a clock that was ahead for a moment leaves no night of
// another year behind.
func TestTonightIsTheNightThatEndsNext(t *testing.T) {
	ahead := func(d time.Duration) func(*nights, *observatory.Observatory) {
		return func(n *nights, site *observatory.Observatory) { n.want(time.Now().Add(d), site, 2*time.Second) }
	}
	cases := []struct {
		name   string
		before func(*nights, *observatory.Observatory)
	}{
		{"nothing is known", func(*nights, *observatory.Observatory) {}},
		{"a SetUp is dated 40 hours ahead", ahead(40 * time.Hour)},
		{"a SetUp is dated 25 hours ahead", ahead(25 * time.Hour)},
		{"the operator asked while its clock was five years ahead", ahead(5 * 365 * 24 * time.Hour)},
		{"the status is from a clock that was five years ahead", func(_ *nights, site *observatory.Observatory) {
			end := time.Now().AddDate(5, 0, 0)
			site.Status.Night = &observatory.Night{NoonTime: end.Add(-20 * time.Hour), EndTime: end}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				n, site := startNights(t, clienttest.Start(t)), siteAt(10)
				c.before(n, site)
				for range 3 {
					n.tonight(site)
					synctest.Wait()
					want := labDawn(time.Now())
					site.Status.Night = n.tonight(site)
					if got := site.Status.Night; got == nil || !got.EndTime.Equal(want) {
						t.Fatalf("tonight at %s = %+v, want the end %s", time.Now(), got, want)
					}
					time.Sleep(time.Until(want))
				}
			})
		})
	}
}

// The operator runs for months, so it forgets the oldest nights.
func TestTheOperatorForgetsOldNights(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n, site, began := startNights(t, clienttest.Start(t)), siteAt(10), time.Now()
		for day := range keptNights + 1 {
			n.want(began.AddDate(0, 0, day), site, 2*time.Second)
		}
		if _, known := n.dawnAfter(began.AddDate(0, 0, 1), site); !known {
			t.Errorf("the second night is unknown, want the last %d nights known", keptNights)
		}
		if dawn, known := n.dawnAfter(began, site); known {
			t.Errorf("the first night ends at %s, want it unknown after %d more", dawn, keptNights)
		}
	})
}

// While sky is away, a night that the operator knows from a wrong clock is
// not tonight. The operator would otherwise report that it knows the night,
// and ask no more until that clock's year.
func TestANightOfAWrongClockIsNotTonight(t *testing.T) {
	fiveYears := 5 * 365 * 24 * time.Hour
	cases := []struct {
		name   string
		before func(*nights, *observatory.Observatory)
	}{
		{"in the status", func(_ *nights, site *observatory.Observatory) {
			end := time.Now().Add(fiveYears)
			site.Status.Night = &observatory.Night{NoonTime: end.Add(-20 * time.Hour), EndTime: end}
		}},
		{"in memory", func(n *nights, site *observatory.Observatory) {
			n.want(time.Now().Add(fiveYears), site, 2*time.Second)
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				server, site := clienttest.Start(t), siteAt(10)
				n := startNights(t, server)
				c.before(n, site)
				server.SetDown(true)
				if got := n.tonight(site); got != nil {
					t.Errorf("tonight at %s = %+v, want none", time.Now(), got)
				}
			})
		})
	}
}

// A refused question about an object that is gone is not asked again, so
// nothing else would remove it.
func TestTheOperatorForgetsOldRefusals(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server, _ := refusing(t)
		n, began := startNights(t, server), time.Now()
		for hour := range 100 {
			n.dawnAfter(began.Add(time.Duration(hour)*time.Hour), siteAt(80))
			time.Sleep(time.Hour)
		}
		n.mu.Lock()
		defer n.mu.Unlock()
		if got := len(n.refused); got > 2 {
			t.Errorf("the operator remembers %d refusals after 100 hours, want at most 2", got)
		}
	})
}

// The operator can know tomorrow night and not this one, after a client
// whose clock is ahead wrote a SetUp. NightKnown is about this one.
func TestNightKnownIsAboutThePresentNight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server, site := clienttest.Start(t), siteAt(10)
		n := startNights(t, server)
		n.want(time.Now().Add(20*time.Hour), site, 2*time.Second)
		server.SetDown(true)
		n.tonight(site)
		time.Sleep(time.Minute)
		if c, _ := n.nightCondition(site); c.Status != observatory.ConditionFalse || c.Reason != observatory.ReasonSkyNoAnswer {
			t.Errorf("without sky, NightKnown = %+v, want False with the reason SkyNoAnswer", c)
		}
		server.SetDown(false)
		time.Sleep(time.Minute)
		want := "The night ends at " + labDawn(time.Now()).Format(time.RFC3339)
		if c, _ := n.nightCondition(site); c.Status != observatory.ConditionTrue || c.Message != want {
			t.Errorf("with sky, NightKnown = %+v, want True and %q", c, want)
		}
	})
}
