package main

// What these tests prove: the progress role clears a message, or says that it
// recorded one, only once the rows are safe on another machine. When the
// store asks for the rows again, the role writes them again, also those that
// look right, and a repeat changes nothing that the first write did not mean.

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/progressclock"
)

// doubtingProgress is servingProgress with a store that answers waits. Its log
// and the broker are in the state after the role connected.
func doubtingProgress(t *testing.T, answers ...waitAnswer) (*progress, *fakeBroker, *sql.DB, *answeringCopy) {
	t.Helper()
	role, broker, db := servingProgress(t)
	waitForTopic(t, broker, role.availabilityTopic)
	store := &answeringCopy{storeCopy: role.store.copy, answers: answers}
	role.store.copy = store
	return role, broker, db, store
}

// publishesOn is every message that the role has published on a topic up to
// now.
func publishesOn(t *testing.T, role *progress, broker *fakeBroker, topic string) []brokerPublish {
	t.Helper()
	marker := personForgottenTopic(defaultTopicBase, "nobody", "house")
	role.answer(marker, nil)
	return publishesBefore(t, broker, topic, marker)
}

// watchProgress logs what changes in every table of the store.
func watchProgress(t *testing.T, db *sql.DB) func() []string {
	t.Helper()
	return watchRows(t, db, [][2]string{
		{"plays", "this.play"},
		{"play_people", "this.play || ' ' || this.person"},
		{"play_aliases", "this.play || ' ' || this.provider"},
		{"recommendations", "this.recommendation"},
		{"recommendation_aliases", "this.recommendation || ' ' || this.provider"},
		{"recommendation_people", "this.recommender || '>' || this.recipient"},
	})
}

// waitingMessage is one message that the role answers only when its rows are
// safe on another machine.
type waitingMessage struct {
	name string
	// The messages that come before it.
	before func(role *progress)
	topic  string
	body   func() []byte
	// The topic of the role's answer.
	answers string
	// One of the rows that the message wrote.
	own storeRow
	// The rows that a repeat writes, in the form of watchProgress.
	again []string
}

func waitingMessages(t *testing.T) []waitingMessage {
	var clock progressclock.Clock
	mark := playMarkTopic(defaultTopicBase, "house", "mark-den-1")
	finalTopic := playFinalTopic(defaultTopicBase, "house", "play-1")
	recorded := playRecordedTopic(defaultTopicBase, "house", "play-1")
	final := func() []byte {
		body, _ := json.Marshal(playFinal{Phase: "Finished", Item: 1, Position: "1:00:00", Duration: "1:00:00"})
		return body
	}
	return []waitingMessage{
		{name: "a mark", topic: mark, answers: mark,
			body: func() []byte { return markPayload(t, markWatched, 6000, markRetention+time.Hour) },
			own:  storeRow{table: "play_people", key: []string{"mark-den-1", "person-a"}},
			again: []string{"update play_aliases mark-den-1 tmdb", "update play_people mark-den-1 person-a",
				"update play_people mark-den-1 person-b", "update plays mark-den-1"}},
		{name: "a recommendation", topic: recommendationTopic(defaultTopicBase, "house", "recommend-den-1"),
			answers: recommendationTopic(defaultTopicBase, "house", "recommend-den-1"),
			body:    func() []byte { return []byte(oneRecommend) },
			own:     storeRow{table: "recommendations", key: []string{"recommend-den-1"}},
			again: []string{"update recommendation_aliases recommend-den-1 imdb",
				"update recommendation_aliases recommend-den-1 tmdb", "update recommendation_people ada>cy",
				"update recommendation_people bo>ada", "update recommendation_people bo>cy", "update recommendations recommend-den-1"}},
		{name: "a withdraw", topic: recommendationTopic(defaultTopicBase, "house", "withdraw-den-2"),
			answers: recommendationTopic(defaultTopicBase, "house", "withdraw-den-2"),
			body:    func() []byte { return []byte(oneWithdraw) },
			own:     storeRow{table: "recommendation_people", key: []string{"recommend-den-1", "ada", "cy"}},
			again:   []string{"update recommendation_people ada>cy"}},
		{name: "a person to forget", topic: personForgetTopic(defaultTopicBase, "person-b"),
			answers: personForgottenTopic(defaultTopicBase, "person-b", "house"),
			body:    func() []byte { return []byte(`{"at":"2026-09-06T21:00:00Z"}`) },
			before: func(role *progress) {
				role.onMessage(playAudienceTopic(defaultTopicBase, "house", "play-1"), []byte(`{"people":["person-a","person-b"]}`))
			},
			own:   storeRow{table: "play_people", key: []string{"play-1", "person-b"}},
			again: []string{"delete play_people play-1 person-b", "insert play_people play-1 person-b"}},
		{name: "a final", topic: finalTopic, answers: recorded, body: final,
			own:   storeRow{table: "plays", key: []string{"play-1"}},
			again: []string{"update plays play-1"}},
		{name: "a report after the final", topic: mediaPlayStatusTopic("house", "play-1"), answers: recorded,
			body: func() []byte { return observation(clock.Next(time.Now()), "0:04:00") },
			before: func(role *progress) {
				store := role.store.copy.(*answeringCopy)
				answers := store.answers
				store.answers = []waitAnswer{allSafe}
				role.onMessage(finalTopic, observation(clock.Next(time.Now()), "0:10:00"))
				store.answers, store.waits = answers, nil
			},
			own:   storeRow{table: "plays", key: []string{"play-1"}},
			again: []string{"update plays play-1"}},
	}
}

func eachWaitingMessage(t *testing.T, check func(t *testing.T, each waitingMessage)) {
	t.Helper()
	for _, each := range waitingMessages(t) {
		t.Run(each.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { check(t, each) })
		})
	}
}

// deliverTo hands the role what comes before a message, and then the message.
// It answers the log of the rows that change from then on.
func (m waitingMessage) deliverTo(t *testing.T, role *progress, broker *fakeBroker, db *sql.DB) func() []string {
	t.Helper()
	if m.before != nil {
		m.before(role)
		publishesOn(t, role, broker, m.answers)
	}
	changes := watchProgress(t, db)
	role.onMessage(m.topic, m.body())
	return changes
}

func TestAMessageIsAnsweredOnceItsRowsAreSafe(t *testing.T) {
	eachWaitingMessage(t, func(t *testing.T, each waitingMessage) {
		other := storeRow{table: "plays", key: []string{"play-of-others"}}
		role, broker, db, store := doubtingProgress(t, doubts(other))

		each.deliverTo(t, role, broker, db)

		if got := publishesOn(t, role, broker, each.answers); len(got) != 1 {
			t.Errorf("the role answered %d times, want once", len(got))
		}
		// One wait for the edits, and one for everything.
		if len(store.waits) != 2 {
			t.Errorf("the role waited %d times, want 2, because no row of its own was named", len(store.waits))
		}
	})
}

func TestAMessageWithNoSafeRowsIsNotAnswered(t *testing.T) {
	eachWaitingMessage(t, func(t *testing.T, each waitingMessage) {
		role, broker, db, store := doubtingProgress(t, siteChanged)
		var logged lockedBuffer
		role.log = &logged

		each.deliverTo(t, role, broker, db)
		time.Sleep(time.Hour)

		if got := publishesOn(t, role, broker, each.answers); len(got) != 0 {
			t.Errorf("the role answered with %q, want no answer", got[0].payload)
		}
		if len(store.waits) != 1+maxRewrites {
			t.Errorf("the role waited %d times, want %d", len(store.waits), 1+maxRewrites)
		}
		if !strings.Contains(logged.String(), errWriteAgain.Error()) {
			t.Errorf("log = %q, want why the role did not answer", logged.String())
		}
	})
}

// The rows have their contents already in both cases, and the role writes
// them again.
func TestTheRoleWritesItsRowsAgain(t *testing.T) {
	eachWaitingMessage(t, func(t *testing.T, each waitingMessage) {
		var changes func() []string
		role, broker, db, _ := doubtingProgress(t,
			func(own func(storeRow) bool) error { changes(); return doubts(each.own)(own) }, allSafe)
		if each.before != nil {
			each.before(role)
			publishesOn(t, role, broker, each.answers)
		}
		changes = watchProgress(t, db)

		role.onMessage(each.topic, each.body())

		got := slices.Compact(changes())
		if !slices.Equal(got, each.again) {
			t.Errorf("the repeat wrote\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(each.again, "\n"))
		}
		if got := publishesOn(t, role, broker, each.answers); len(got) != 1 {
			t.Errorf("the role answered %d times, want once", len(got))
		}
	})
}

// during is an answer that runs SQL first, as damage or another machine would
// change the copy while the role waits.
func during(t *testing.T, db **sql.DB, script string, then waitAnswer) waitAnswer {
	return func(own func(storeRow) bool) error {
		if _, err := (*db).Exec(script); err != nil {
			t.Error(err)
		}
		return then(own)
	}
}

// Each case changes the rows of one message while the role waits for them,
// and names what the store holds after the repeat.
func TestARepeatPutsBackWhatTheMessageSays(t *testing.T) {
	const plays = `SELECT play || ' ' || position || ' ' || (ended <> 0) FROM plays ORDER BY 1`
	const people = `SELECT play || ' ' || person FROM play_people ORDER BY 1`
	mark := playMarkTopic(defaultTopicBase, "house", "mark-den-1")
	press := recommendationTopic(defaultTopicBase, "house", "recommend-den-1")
	markBody := func() []byte { return markPayload(t, markWatched, 6000, time.Minute) }
	cases := []struct {
		name, topic string
		body        func() []byte
		// The message came once before, and this person was forgotten then.
		forgotten string
		change    string
		read      string
		want      []string
	}{
		{name: "a mark whose rows are gone", topic: mark, body: markBody,
			change: `DELETE FROM plays; DELETE FROM play_people`, read: people,
			want: []string{"mark-den-1 person-a", "mark-den-1 person-b"}},
		{name: "a mark with an older position", topic: mark, body: markBody,
			change: `UPDATE plays SET position = 7, recorded = 1`, read: plays, want: []string{"mark-den-1 6000 1"}},
		{name: "a mark whose row is newer now", topic: mark, body: markBody,
			change: `UPDATE plays SET position = 7, recorded = recorded + 5`, read: plays, want: []string{"mark-den-1 7 1"}},
		{name: "a mark with a person too many", topic: mark, body: markBody,
			change: `INSERT INTO play_people VALUES ('mark-den-1', 'person-c')`, read: people,
			want: []string{"mark-den-1 person-a", "mark-den-1 person-b"}},
		{name: "a mark delivered again, and a forgotten person", topic: mark, body: markBody, forgotten: "person-b",
			change: `SELECT 1`, read: people, want: []string{"mark-den-1 person-a"}},
		{name: "a recommendation whose rows are gone", topic: press, body: func() []byte { return []byte(oneRecommend) },
			change: `DELETE FROM recommendations; DELETE FROM recommendation_people`,
			read:   `SELECT recommender || '>' || recipient FROM recommendation_people ORDER BY 1`, want: []string{"ada>cy", "bo>ada", "bo>cy"}},
		{name: "a recommendation with one pair gone", topic: press, body: func() []byte { return []byte(oneRecommend) },
			change: `DELETE FROM recommendation_people WHERE recipient = 'cy'`,
			read:   `SELECT recommender || '>' || recipient FROM recommendation_people ORDER BY 1`, want: []string{"ada>cy", "bo>ada", "bo>cy"}},
		{name: "a recommendation with a withdrawn pair", topic: press, body: func() []byte { return []byte(oneRecommend) },
			change: `UPDATE recommendation_people SET withdrawn = 5 WHERE recipient = 'cy'`,
			read:   `SELECT recipient || withdrawn FROM recommendation_people ORDER BY 1`, want: []string{"ada0", "cy5", "cy5"}},
		{name: "a recommendation delivered again, and a forgotten person", topic: press, body: func() []byte { return []byte(oneRecommend) },
			forgotten: "cy", change: `SELECT 1`,
			read: `SELECT recommender || '>' || recipient FROM recommendation_people ORDER BY 1`, want: []string{"bo>ada"}},
		{name: "a withdrawn pair that stands again", topic: recommendationTopic(defaultTopicBase, "house", "withdraw-den-2"),
			body: func() []byte { return []byte(oneWithdraw) }, change: `UPDATE recommendation_people SET withdrawn = 0`,
			read: `SELECT recipient || withdrawn FROM recommendation_people`, want: []string{"cy1766500100"}},
		{name: "a forgotten person who is back", topic: personForgetTopic(defaultTopicBase, "person-b"),
			body: func() []byte { return []byte(`{"at":"2026-09-06T21:00:00Z"}`) }, read: people,
			change: `INSERT INTO play_people VALUES ('play-1', 'person-a'), ('play-1', 'person-b')`, want: []string{"play-1 person-a"}},
		{name: "a final whose row runs again", topic: playFinalTopic(defaultTopicBase, "house", "play-1"),
			body: func() []byte {
				return []byte(`{"phase":"Finished","item":1,"position":"1:00:00","duration":"1:00:00"}`)
			},
			change: `UPDATE plays SET ended = 0, position = 7`, read: plays, want: []string{"play-1 3600 1"}},
	}
	for _, each := range cases {
		t.Run(each.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var db *sql.DB
				role, _, held, store := doubtingProgress(t, allSafe)
				db = held
				body := each.body()
				if each.forgotten != "" {
					role.onMessage(each.topic, body)
					role.onMessage(personForgetTopic(defaultTopicBase, each.forgotten), []byte(`{"at":"2026-09-06T21:00:00Z"}`))
				}
				store.waits, store.answers = nil, []waitAnswer{during(t, &db, each.change, siteChanged), allSafe}

				role.onMessage(each.topic, body)

				if got := heldLines(t, db, each.read); !slices.Equal(got, each.want) {
					t.Errorf("the store holds %q, want %q", got, each.want)
				}
			})
		})
	}
}

// The store names a row that this copy no longer has, because the person in
// it was forgotten. The row stays deleted, and the deletion is an edit again.
func TestARepeatKeepsAForgottenPersonDeleted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		role, _, db, store := doubtingProgress(t, allSafe)
		topic := playMarkTopic(defaultTopicBase, "house", "mark-den-1")
		body := markPayload(t, markWatched, 6000, time.Minute)
		role.onMessage(topic, body)
		role.onMessage(personForgetTopic(defaultTopicBase, "person-b"), []byte(`{"at":"2026-09-06T21:00:00Z"}`))
		changes := watchProgress(t, db)
		store.waits = nil
		store.answers = []waitAnswer{doubts(storeRow{table: "play_people", key: []string{"mark-den-1", "person-b"}}), allSafe}

		role.onMessage(topic, body)

		if got := strings.Join(changes(), "\n"); !strings.Contains(got, "delete play_people mark-den-1 person-b\ninsert play_people mark-den-1 person-b") {
			t.Errorf("the repeat wrote\n%s\nwant person-b inserted and deleted", got)
		}
		if people := heldPeople(t, db, "mark-den-1"); len(people) != 1 || people["person-a"] != 1 {
			t.Errorf("people = %v, want person-a alone", people)
		}
	})
}

// A mark on several episodes has one wait, and a repeat writes the rows of
// each episode.
func TestAMarkOnSeveralEpisodesIsRepeatedWhole(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var changes func() []string
		role, _, db, store := doubtingProgress(t, func(own func(storeRow) bool) error {
			changes()
			return doubts(storeRow{table: "plays", key: []string{"mark-den-1-s0001e0002"}})(own)
		}, allSafe)
		changes = watchProgress(t, db)

		role.onMessage(playMarkTopic(defaultTopicBase, "house", "mark-den-1"), []byte(fmt.Sprintf(
			`{"mark":"watched","player":"den","at":%d,"episodes":[{"season":1,"episode":1,"position":9,"duration":9},{"season":1,"episode":2,"position":9,"duration":9}]}`,
			time.Now().Unix())))

		want := []string{"update plays mark-den-1-s0001e0001", "update plays mark-den-1-s0001e0002"}
		if got := changes(); !slices.Equal(got, want) {
			t.Errorf("the repeat wrote %q, want %q", got, want)
		}
		if len(store.waits) != 3 {
			t.Errorf("the role waited %d times, want 1 before the repeat and 2 after it", len(store.waits))
		}
	})
}

// Another recorder can write the row while this one waits. The role says what
// the row holds after the wait.
func TestTheRoleSaysWhatTheRowHoldsAfterTheWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var db *sql.DB
		role, broker, held, _ := doubtingProgress(t, during(t, &db, `UPDATE plays SET position = 7`, allSafe))
		db = held

		role.onMessage(playFinalTopic(defaultTopicBase, "house", "play-1"),
			[]byte(`{"phase":"Finished","item":1,"position":"1:00:00","duration":"1:00:00"}`))

		var recorded playRecorded
		if err := json.Unmarshal(waitForTopic(t, broker, playRecordedTopic(defaultTopicBase, "house", "play-1")).payload, &recorded); err != nil {
			t.Fatal(err)
		}
		if recorded.Position != "0:00:07" || !recorded.Ended {
			t.Errorf("recorded = %+v, want the position of the other recorder", recorded)
		}
	})
}

// The next message of these kinds comes soon, or comes again by itself, so
// the role waits for none of them.
func TestTheRoleDoesNotWaitForAPositionAnAudienceOrAnOutsidePlay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		role, _, _, store := doubtingProgress(t, siteChanged)
		var clock progressclock.Clock
		report := observation(clock.Next(time.Now()), "0:10:00")

		role.onMessage(playAudienceTopic(defaultTopicBase, "house", "play-1"), []byte(`{"people":["person-a"]}`))
		role.onMessage(mediaPlayStatusTopic("house", "play-1"), report)
		role.onMessage(mediaPlayStatusTopic("house", "play-1"), report)
		role.onMessage(mediaPlayStatusTopic("house", "play-2"), []byte(`{"item":0,"position":"0:10:00","duration":"1:30:00"}`))
		role.onMessage(playOutsideTopic(defaultTopicBase, "house", "outside-1"), []byte(`{"position":9,"duration":9,"at":1766500000}`))

		if len(store.waits) != 0 {
			t.Errorf("the role waited for %+v, want no wait", store.waits)
		}
	})
}

// lockedBuffer is a log that a role writes from its own goroutine and the test
// reads.
type lockedBuffer struct {
	mutex sync.Mutex
	text  strings.Builder
}

func (b *lockedBuffer) Write(line []byte) (int, error) {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	return b.text.Write(line)
}

func (b *lockedBuffer) String() string {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	return b.text.String()
}
