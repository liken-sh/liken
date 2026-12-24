package main

// What these tests prove: the topic a recommendation travels on, the rows
// the progress role writes from one, that the rows stand in whatever order
// and however often the bus delivers the messages, and that the role clears
// each message once the store has it.

import (
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

func TestTheRecommendationTopicsAreOneTopicForEachPress(t *testing.T) {
	if got, want := recommendationTopic(defaultTopicBase, "house", "recommend-den-1"),
		"liken/library/recommendations/house/recommend-den-1"; got != want {
		t.Errorf("topic = %q, want %q", got, want)
	}
	if got, want := recommendationFilter(defaultTopicBase, "house"),
		"liken/library/recommendations/house/+"; got != want {
		t.Errorf("filter = %q, want %q", got, want)
	}
}

func TestParsingARecommendationTopic(t *testing.T) {
	cases := []struct {
		name, topic     string
		namespace, held string
		ok              bool
	}{
		{name: "one press", topic: "liken/library/recommendations/house/recommend-den-1",
			namespace: "house", held: "recommend-den-1", ok: true},
		{name: "no press", topic: "liken/library/recommendations/house"},
		{name: "an empty name", topic: "liken/library/recommendations/house/"},
		{name: "a deeper topic", topic: "liken/library/recommendations/house/one/two"},
		{name: "a play", topic: "liken/library/plays/house/play-1/mark"},
	}
	for _, each := range cases {
		t.Run(each.name, func(t *testing.T) {
			namespace, held, ok := parseRecommendationTopic(defaultTopicBase, each.topic)
			if namespace != each.namespace || held != each.held || ok != each.ok {
				t.Errorf("read %q, %q, %v, want %q, %q, %v", namespace, held, ok, each.namespace, each.held, each.ok)
			}
		})
	}
}

// The messages below are the ones the media browser publishes, byte for
// byte, so a field renamed on this side fails here.
const (
	oneRecommend = `{"act":"recommend","kind":"movie","player":"den","from":["ada","bo"],"to":["cy","ada"],` +
		`"aliases":{"imdb":"tt2101","tmdb":"2101"},"at":1766500000}`
	oneWithdraw = `{"act":"withdraw","player":"den","rows":[` +
		`{"recommendation":"recommend-den-1","recommender":"ada","recipient":"cy"}],"at":1766500100}`
)

// deliver hands the role one press on its own topic.
func deliver(role *progress, name, payload string) {
	role.onMessage(recommendationTopic(defaultTopicBase, "house", name), []byte(payload))
}

// heldPairs is every pair of the store, as recommender>recipient, with a
// withdrawn one marked by its second.
func heldPairs(t *testing.T, db *sql.DB) []string {
	t.Helper()
	return heldLines(t, db, `SELECT recommender || '>' || recipient || iif(withdrawn = 0, '', '@' || withdrawn)`+
		` FROM recommendation_people ORDER BY 1`)
}

func heldLines(t *testing.T, db *sql.DB, query string) []string {
	t.Helper()
	rows, err := db.Query(query)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	lines := []string{}
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		lines = append(lines, line)
	}
	return lines
}

// One press is one row, an alias for each provider, and a pair for each
// person who recommends and each who is recommended to. A person who is on
// both sides makes no pair with themselves.
func TestARecommendationWritesItsRowItsAliasesAndItsPairs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		role, db := recordingProgress(t)

		deliver(role, "recommend-den-1", oneRecommend)

		press := heldLines(t, db, `SELECT recommendation || ' ' || kind || ' ' || player || ' ' || at FROM recommendations`)
		if want := []string{"recommend-den-1 movie den 1766500000"}; !slices.Equal(press, want) {
			t.Errorf("recommendations = %v, want %v", press, want)
		}
		aliases := heldLines(t, db, `SELECT recommendation || ' ' || provider || ':' || id FROM recommendation_aliases ORDER BY 1`)
		if want := []string{"recommend-den-1 imdb:tt2101", "recommend-den-1 tmdb:2101"}; !slices.Equal(aliases, want) {
			t.Errorf("aliases = %v, want %v", aliases, want)
		}
		if pairs, want := heldPairs(t, db), []string{"ada>cy", "bo>ada", "bo>cy"}; !slices.Equal(pairs, want) {
			t.Errorf("pairs = %v, want %v", pairs, want)
		}
	})
}

// The bus may deliver a press twice, and it delivers the retained messages
// in no order. Every order ends in the same rows, and a person who was
// forgotten does not come back with a message that is delivered again.
func TestThePairsStandInWhateverOrderTheMessagesArrive(t *testing.T) {
	recommend := func(role *progress) { deliver(role, "recommend-den-1", oneRecommend) }
	withdraw := func(role *progress) { deliver(role, "withdraw-den-2", oneWithdraw) }
	later := func(role *progress) {
		deliver(role, "withdraw-den-3", strings.Replace(oneWithdraw, "1766500100", "1766500200", 1))
	}
	forget := func(person string) func(*progress) {
		return func(role *progress) {
			role.onMessage(personForgetTopic(defaultTopicBase, person), []byte(`{"at":"2026-12-23T21:00:00Z"}`))
		}
	}
	cases := []struct {
		name  string
		steps []func(*progress)
		want  []string
	}{
		{"the press twice", []func(*progress){recommend, recommend}, []string{"ada>cy", "bo>ada", "bo>cy"}},
		{"the withdraw after it", []func(*progress){recommend, withdraw}, []string{"ada>cy@1766500100", "bo>ada", "bo>cy"}},
		{"the withdraw first", []func(*progress){withdraw, recommend}, []string{"ada>cy@1766500100", "bo>ada", "bo>cy"}},
		{"the withdraw twice", []func(*progress){recommend, withdraw, withdraw}, []string{"ada>cy@1766500100", "bo>ada", "bo>cy"}},
		{"the press again after the withdraw", []func(*progress){recommend, withdraw, recommend},
			[]string{"ada>cy@1766500100", "bo>ada", "bo>cy"}},
		{"a second withdraw keeps the first time", []func(*progress){recommend, withdraw, later},
			[]string{"ada>cy@1766500100", "bo>ada", "bo>cy"}},
		{"a recipient forgotten", []func(*progress){recommend, forget("cy")}, []string{"bo>ada"}},
		{"a person of both sides forgotten", []func(*progress){recommend, forget("ada")}, []string{"bo>cy"}},
		{"both again after the forget", []func(*progress){recommend, forget("cy"), recommend, withdraw}, []string{"bo>ada"}},
	}
	for _, each := range cases {
		t.Run(each.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				role, db := recordingProgress(t)
				for _, step := range each.steps {
					step(role)
				}
				if pairs := heldPairs(t, db); !slices.Equal(pairs, each.want) {
					t.Errorf("pairs = %v, want %v", pairs, each.want)
				}
			})
		})
	}
}

// The row of the press stays when everyone it names is forgotten, because
// it is how a message that arrives again is known.
func TestAForgottenPairLeavesTheRowOfItsPress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		role, db := recordingProgress(t)
		deliver(role, "recommend-den-1", oneRecommend)
		for _, person := range []string{"ada", "bo", "cy"} {
			role.onMessage(personForgetTopic(defaultTopicBase, person), []byte(`{"at":"2026-12-23T21:00:00Z"}`))
		}

		if held := heldLines(t, db, `SELECT recommendation FROM recommendations`); len(held) != 1 {
			t.Errorf("recommendations = %v, want the one press", held)
		}
		if pairs := heldPairs(t, db); len(pairs) != 0 {
			t.Errorf("pairs = %v, want none", pairs)
		}
	})
}

func TestARecommendationOfAnotherNamespaceWritesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		role, db := recordingProgress(t)

		role.onMessage(recommendationTopic(defaultTopicBase, "loft", "recommend-den-1"), []byte(oneRecommend))

		if pairs := heldPairs(t, db); len(pairs) != 0 {
			t.Errorf("pairs = %v, want none", pairs)
		}
	})
}

// A message that names nothing to record would stay on the broker for good,
// so the role clears it and writes no row.
func TestAMessageThatIsNoRecommendationIsCleared(t *testing.T) {
	cases := []struct{ name, payload string }{
		{"no JSON", `{"act":`},
		{"another act", strings.Replace(oneRecommend, `"recommend"`, `"praise"`, 1)},
		{"another kind", strings.Replace(oneRecommend, `"movie"`, `"episode"`, 1)},
		{"no aliases", strings.Replace(oneRecommend, `{"imdb":"tt2101","tmdb":"2101"}`, `{}`, 1)},
		{"nobody but themselves", strings.Replace(oneRecommend, `"from":["ada","bo"],"to":["cy","ada"]`, `"from":["ada"],"to":["ada"]`, 1)},
		{"no time", strings.Replace(oneRecommend, `"at":1766500000`, `"at":0`, 1)},
		{"a withdraw of nothing", `{"act":"withdraw","player":"den","rows":[],"at":1766500100}`},
		{"a withdraw with no time", strings.Replace(oneWithdraw, `"at":1766500100`, `"at":0`, 1)},
	}
	for _, each := range cases {
		t.Run(each.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				role, broker, db := servingProgress(t)
				waitForTopic(t, broker, role.availabilityTopic)

				deliver(role, "recommend-den-1", each.payload)

				published := waitForTopic(t, broker, recommendationTopic(defaultTopicBase, "house", "recommend-den-1"))
				if len(published.payload) != 0 || !published.retained {
					t.Errorf("message = %q retained %v, want the clear", published.payload, published.retained)
				}
				if held := heldLines(t, db, `SELECT recommendation FROM recommendations`); len(held)+len(heldPairs(t, db)) != 0 {
					t.Errorf("the role recorded %v from a message that is no recommendation", held)
				}
			})
		})
	}
}

// The role clears a press as soon as a peer can keep its rows. Jellyfin
// reads no recommendation, so nothing needs the message for longer.
func TestARecordedPressIsClearedOnceAPeerIsAlive(t *testing.T) {
	for _, each := range []struct{ name, payload string }{
		{"recommend-den-1", oneRecommend}, {"withdraw-den-2", oneWithdraw},
	} {
		t.Run(each.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				role, broker, db := servingProgress(t)
				waitForTopic(t, broker, role.availabilityTopic)
				role.copies = 2
				var logged lockedBuffer
				role.log = &logged
				setPeerState(t, db, "Down")
				topic := recommendationTopic(defaultTopicBase, "house", each.name)

				deliver(role, each.name, each.payload)
				time.Sleep(3*markPeerWait - time.Second)
				synctest.Wait()
				// The rows it recorded change the totals of the store too.
				for len(broker.pubs) > 0 {
					if published := <-broker.pubs; published.topic == topic {
						t.Fatalf("the role cleared %q while no peer was alive", published.topic)
					}
				}
				if held := strings.Count(logged.String(), "kept the recommendation "+each.name); held != 1 {
					t.Errorf("log = %q, want one line that the role kept the press", logged.String())
				}

				setPeerState(t, db, "Alive")
				time.Sleep(markPeerWait)
				if published := waitForTopic(t, broker, topic); len(published.payload) != 0 || !published.retained {
					t.Errorf("message = %q retained %v, want the clear", published.payload, published.retained)
				}
			})
		})
	}
}

// A press the store refused stays on the broker, and the next session
// delivers it again.
func TestAPressTheStoreRefusesStaysOnTheBroker(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		role, broker, _ := servingProgress(t)
		waitForTopic(t, broker, role.availabilityTopic)
		refusing := apiservertest.Start(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			io.WriteString(w, "no such table: recommendations")
		}))
		role.store = newProgressStore(apiservertest.Host, refusing.Client())
		var logged lockedBuffer
		role.log = &logged

		deliver(role, "recommend-den-1", oneRecommend)
		time.Sleep(time.Hour)
		synctest.Wait()

		select {
		case published := <-broker.pubs:
			t.Fatalf("the role published %q for a press it did not record", published.topic)
		default:
		}
		if !strings.Contains(logged.String(), "could not record the recommendation recommend-den-1") {
			t.Errorf("log = %q, want the failure", logged.String())
		}
	})
}

// A log line says how much a press wrote, and it names no person and no
// title, because the pod log is read by more people than the store is.
func TestAPressLeavesOneLineThatNamesNobody(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		role, broker, _ := servingProgress(t)
		waitForTopic(t, broker, role.availabilityTopic)
		var logged lockedBuffer
		role.log = &logged

		deliver(role, "recommend-den-1", oneRecommend)
		deliver(role, "withdraw-den-2", oneWithdraw)

		lines := strings.Split(strings.TrimSpace(logged.String()), "\n")
		if len(lines) != 2 || !strings.Contains(lines[0], "recommend-den-1") || !strings.Contains(lines[1], "withdraw-den-2") {
			t.Errorf("log = %q, want one line for each press", lines)
		}
		for _, name := range []string{"ada", "bo ", "cy", "2101"} {
			if strings.Contains(logged.String(), name) {
				t.Errorf("log = %q, want no %q in it", logged.String(), name)
			}
		}
	})
}

// The browser and the role read one shape, so the fields the browser writes
// are the ones this type reads, with none left over.
func TestARecommendationReadsEveryField(t *testing.T) {
	for _, payload := range []string{oneRecommend, oneWithdraw} {
		decoder := json.NewDecoder(strings.NewReader(payload))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&recommendationPress{}); err != nil {
			t.Error(err)
		}
	}
}
