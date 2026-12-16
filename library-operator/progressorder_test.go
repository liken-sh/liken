package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/progressclock"
)

func observation(version, position string) []byte {
	return []byte(fmt.Sprintf(`{"item":1,"position":%q,"duration":"1:00:00","phase":"Finished","positionVersion":%q}`, position, version))
}

func TestDelayedFinalKeepsRewind(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		role, b, db := servingProgress(t)
		waitForTopic(t, b, role.availabilityTopic)
		var c progressclock.Clock
		old := observation(c.Next(time.Now()), "0:20:00")
		rewind := observation(c.Next(time.Now()), "0:05:03")
		topic := mediaPlayStatusTopic("house", "movie")
		ack := playRecordedTopic(defaultTopicBase, "house", "movie")
		role.onMessage(topic, rewind)
		waitForTopic(t, b, ack)
		time.Sleep(8 * time.Second)
		role.onMessage(playFinalTopic(defaultTopicBase, "house", "movie"), old)
		var recorded playRecorded
		if err := json.Unmarshal(waitForTopic(t, b, ack).payload, &recorded); err != nil {
			t.Fatal(err)
		}
		row := heldPlay(t, db, "movie")
		if row.Position != 303 || row.Ended == 0 || row.Recorded != time.Now().Unix()-8 || recorded.Position != "0:05:03" || !recorded.Ended {
			t.Fatal(row, recorded)
		}
	})
}

func TestReconnectCannotPromoteAPausedPlay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		role, db := recordingProgress(t)
		var c progressclock.Clock
		paused := observation(c.Next(time.Now()), "0:10:00")
		topic := mediaPlayStatusTopic("house", "movie")
		role.onMessage(topic, paused)
		before := heldPlay(t, db, "movie")
		time.Sleep(10 * time.Second)
		role.onMessage(topic, paused)
		if row := heldPlay(t, db, "movie"); row != before {
			t.Fatal(row, before)
		}
	})
}

func TestBrowserAndRecorderOrderTheSameVersions(t *testing.T) {
	data, err := os.ReadFile("../media-operator/testdata/progress-order.json")
	if err != nil {
		t.Fatal(err)
	}
	var pairs []struct {
		Name, A, B string
		Cmp        int
	}
	if err = json.Unmarshal(data, &pairs); err != nil {
		t.Fatal(err)
	}
	for _, pair := range pairs {
		t.Run(pair.Name, func(t *testing.T) {
			if !progressclock.Valid(pair.A) || !progressclock.Valid(pair.B) || strings.Compare(pair.A, pair.B) != pair.Cmp {
				t.Fatal(pair)
			}
		})
	}
}

func assignedReport(t *testing.T, c *progressclock.Clock, pod string, attempt int64, position string) []byte {
	t.Helper()
	data, err := json.Marshal(mediaPlayStatus{Item: 1, PlayUID: "uid", Pod: pod, Attempt: attempt, Position: position, Duration: "1:00:00", PositionVersion: c.Next(time.Now())})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestAssignmentConfirmsOnlyTheReplacement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		role, db := recordingProgress(t)
		var c progressclock.Clock
		topic := mediaPlayStatusTopic("house", "movie")
		audience := playAudienceTopic(defaultTopicBase, "house", "movie")
		role.onMessage(audience, []byte(`{"playUID":"uid","attempt":1,"pod":"first"}`))
		role.onMessage(topic, assignedReport(t, &c, "first", 1, "0:20:00"))
		role.onMessage(topic, assignedReport(t, &c, "next", 2, "0:03:00"))
		role.onMessage(topic, assignedReport(t, &c, "unconfirmed", 2, "0:07:00"))
		if row := heldPlay(t, db, "movie"); row.Position != 1200 {
			t.Fatal(row)
		}
		role.onMessage(audience, []byte(`{"playUID":"uid","attempt":2,"pod":"next"}`))
		role.onMessage(topic, assignedReport(t, &c, "first", 1, "0:20:05"))
		if row := heldPlay(t, db, "movie"); row.Position != 180 {
			t.Fatal(row)
		}
	})
}

func TestAnEarlierFinalMayArriveAfterClear(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		role, db := recordingProgress(t)
		var player, browser progressclock.Clock
		v := player.Next(time.Now())
		browser.Observe(v)
		clear := browser.Next(time.Now().Add(-time.Second))
		role.onMessage(playMarkTopic(defaultTopicBase, "house", "mark-screen-"+clear), []byte(fmt.Sprintf(`{"mark":"cleared","at":%d,"duration":3600,"positionVersion":%q}`, time.Now().Unix(), clear)))
		time.Sleep(5 * time.Second)
		role.onMessage(playFinalTopic(defaultTopicBase, "house", "movie"), observation(v, "0:10:00"))
		var winner string
		if err := db.QueryRow("SELECT play FROM plays ORDER BY position_version DESC LIMIT 1").Scan(&winner); err != nil || winner != "mark-screen-"+clear {
			t.Fatal(winner, err)
		}
	})
}

func TestClosingBeforeARewindDoesNotReopenThePlay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		role, db := recordingProgress(t)
		var c progressclock.Clock
		role.onMessage(playFinalTopic(defaultTopicBase, "house", "movie"), observation(c.Next(time.Now()), "0:10:00"))
		role.onMessage(mediaPlayStatusTopic("house", "movie"), observation(c.Next(time.Now()), "0:04:00"))
		if row := heldPlay(t, db, "movie"); row.Position != 240 || row.Ended == 0 || row.Phase != playPhaseFinished {
			t.Fatal(row)
		}
	})
}

func TestVersionedFinalBeforeAudienceClosesAnExistingRow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		role, db := recordingProgress(t)
		role.onMessage(playAudienceTopic(defaultTopicBase, "house", "movie"), []byte(`{"player":"screen"}`))
		var c progressclock.Clock
		final := playFinal{PlayUID: "uid", Pod: "current", Attempt: 1, Item: 1, Duration: "1:00:00", Phase: playPhaseFinished, Position: "0:07:00", PositionVersion: c.Next(time.Now())}
		data, err := json.Marshal(final)
		if err != nil {
			t.Fatal(err)
		}
		role.onMessage(playFinalTopic(defaultTopicBase, "house", "movie"), data)
		if row := heldPlay(t, db, "movie"); row.Ended == 0 || row.Position != 420 {
			t.Fatal(row)
		}
	})
}

func TestVersionedOutsideRewindWinsWithinOneSecond(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store, db := newSQLiteProgressStore(t)
		var c progressclock.Clock
		first := outsidePlay{PositionVersion: c.Next(time.Now()), Position: 600, At: time.Now().Unix()}
		rewind := outsidePlay{PositionVersion: c.Next(time.Now()), Position: 300, At: time.Now().Unix()}
		if err := store.recordOutside(t.Context(), "external", first); err != nil {
			t.Fatal(err)
		}
		if err := store.recordOutside(t.Context(), "external", rewind); err != nil {
			t.Fatal(err)
		}
		if err := store.recordOutside(t.Context(), "external", first); err != nil {
			t.Fatal(err)
		}
		if row := heldPlay(t, db, "external"); row.Position != 300 {
			t.Fatal(row)
		}
	})
}

func TestRecreatedPlayStartsWithNoPosition(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		role, db := recordingProgress(t)
		var c progressclock.Clock
		a := playAudienceTopic(defaultTopicBase, "house", "movie")
		role.onMessage(a, []byte(`{"playUID":"uid","attempt":1,"pod":"first"}`))
		report := assignedReport(t, &c, "first", 1, "0:07:30")
		role.onMessage(playFinalTopic(defaultTopicBase, "house", "movie"), report)
		role.onMessage(a, []byte(`{"playUID":"second","attempt":1,"pod":"next"}`))
		role.onMessage(playFinalTopic(defaultTopicBase, "house", "movie"), report)
		if row := heldPlay(t, db, "movie"); row.Ended != 0 || row.Recorded != 0 || row.Position != 0 {
			t.Fatal(row)
		}
	})
}

func TestUnassignedFinalCannotCloseAnAssignedPlay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		role, db := recordingProgress(t)
		role.onMessage(playAudienceTopic(defaultTopicBase, "house", "movie"), []byte(`{"playUID":"uid","attempt":1,"pod":"first"}`))
		role.onMessage(playFinalTopic(defaultTopicBase, "house", "movie"), observation("", "0:30:00"))
		if row := heldPlay(t, db, "movie"); row.Ended != 0 || row.Recorded != 0 {
			t.Fatal(row)
		}
	})
}

func TestNoObservationCannotResetProgress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		role, db := recordingProgress(t)
		role.onMessage(playFinalTopic(defaultTopicBase, "house", "movie"), []byte(`{"phase":"Failed"}`))
		if row := heldPlay(t, db, "movie"); row.Ended == 0 || row.Recorded != 0 {
			t.Fatal(row)
		}
	})
}

func TestReportBeforePodIdentity(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		role, db := recordingProgress(t)
		var c progressclock.Clock
		topic := mediaPlayStatusTopic("house", "movie")
		role.onMessage(topic, assignedReport(t, &c, "first", 1, "0:04:00"))
		a := playAudienceTopic(defaultTopicBase, "house", "movie")
		role.onMessage(a, []byte(`{"playUID":"uid","attempt":1}`))
		role.onMessage(a, []byte(`{"playUID":"uid","attempt":1,"pod":"first"}`))
		role.onMessage(playFinalTopic(defaultTopicBase, "house", "movie"), assignedReport(t, &c, "first", 1, "invalid"))
		if row := heldPlay(t, db, "movie"); row.Ended == 0 || row.Position != 240 {
			t.Fatal(row)
		}
	})
}

func TestVersionedReporterOnOldOperator(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		role, db := recordingProgress(t)
		var c progressclock.Clock
		role.onMessage(mediaPlayStatusTopic("house", "movie"), assignedReport(t, &c, "first", 0, "0:04:00"))
		if row := heldPlay(t, db, "movie"); row.Position != 240 {
			t.Fatal(row)
		}
	})
}

func TestNewAudienceBeforeTheFirstAssignmentKeepsTheOldHistorySeparate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		role, db := recordingProgress(t)
		var c progressclock.Clock
		a := playAudienceTopic(defaultTopicBase, "house", "movie")
		role.onMessage(a, []byte(`{"playUID":"uid","attempt":1,"pod":"first","people":["one"],"aliases":{"tmdb":"123"}}`))
		role.onMessage(playFinalTopic(defaultTopicBase, "house", "movie"), assignedReport(t, &c, "first", 1, "0:07:30"))
		role.onMessage(a, []byte(`{"people":["two"]}`))
		if row := heldPlay(t, db, "movie"); row.Recorded != 0 {
			t.Fatal(row)
		}
		if row := heldPlay(t, db, "movie:uid"); row.Position != 450 {
			t.Fatal(row)
		}
		if people := heldPeople(t, db, "movie:uid"); people["one"] != 1 || people["two"] != 0 {
			t.Fatal(people)
		}
		if aliases := heldAliases(t, db, "movie:uid"); aliases["tmdb"] != "123" {
			t.Fatal(aliases)
		}
	})
}

func TestFinalWithNoPodCarriesTheCheckpointOfItsAttempt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		role, db := recordingProgress(t)
		var c progressclock.Clock
		role.onMessage(playAudienceTopic(defaultTopicBase, "house", "movie"), []byte(`{"playUID":"uid","attempt":1,"pod":"first"}`))
		role.onMessage(playFinalTopic(defaultTopicBase, "house", "movie"), assignedReport(t, &c, "", 1, "0:07:30"))
		if row := heldPlay(t, db, "movie"); row.Position != 450 || row.Ended == 0 {
			t.Fatal(row)
		}
	})
}
