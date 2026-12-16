package main

// what these tests prove: what one item Jellyfin holds becomes on the bus,
// which items the run skips, that an item in both reads is published once,
// and what one user's failed read costs the run.

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/kubernetes/progressclock"
)

// a Jellyfin that answers the three calls the backfill makes from fixture
// values: the users, one user's items under each of the two filters, and one
// series. It records every query, so a test proves the paths. The refusals
// are what a test drives a failed read with: every call, or the item reads of
// one user, or that user's played read alone.
type fakeBackfillJellyfin struct {
	mutex     sync.Mutex
	users     []jellyfinUser
	resumable map[string][]jellyfinItem
	played    map[string][]jellyfinItem
	series    map[string]jellyfinItem
	refuse    string
	refuseOne bool
	refuseAll bool
	queries   []string
}

func (f *fakeBackfillJellyfin) ServeHTTP(w http.ResponseWriter, request *http.Request) {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	f.queries = append(f.queries, request.URL.RequestURI())
	switch {
	case request.URL.Path == "/Users":
		if f.refuseAll {
			http.Error(w, "the server refused", http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(f.users)
	case request.URL.Path == "/Items" && request.URL.Query().Get("ids") != "":
		item, held := f.series[request.URL.Query().Get("ids")]
		if !held {
			_ = json.NewEncoder(w).Encode(jellyfinItemList{})
			return
		}
		_ = json.NewEncoder(w).Encode(jellyfinItemList{Items: []jellyfinItem{item}})
	case request.URL.Path == "/Items":
		user := request.URL.Query().Get("userId")
		played := request.URL.Query().Get("isPlayed") == "true"
		if user == f.refuse && (played || !f.refuseOne) {
			http.Error(w, "the server refused", http.StatusInternalServerError)
			return
		}
		held := f.resumable[user]
		if played {
			held = f.played[user]
		}
		_ = json.NewEncoder(w).Encode(jellyfinItemList{Items: held})
	default:
		http.Error(w, "no such path", http.StatusNotFound)
	}
}

// the one series every episode of these tests belongs to.
func backfillSeries() map[string]jellyfinItem {
	return map[string]jellyfinItem{
		"item-series": {ID: "item-series", Type: "Series",
			ProviderIds: map[string]string{"Tmdb": "2101", "Tvdb": "3101"}},
	}
}

// take records one message as a bus that has room takes it.
func (m *jellyfinMessages) take(_ context.Context, topic string, payload []byte, retained bool) error {
	m.publish(topic, payload, retained)
	return nil
}

// one backfill over a fake Jellyfin, with a recording publish function and a
// log the test reads.
func standBackfill(t *testing.T, fake *fakeBackfillJellyfin) (
	*jellyfinBackfill, *jellyfinMessages, *strings.Builder) {
	t.Helper()
	server := apiservertest.Start(t, fake)
	logged := &strings.Builder{}
	messages := &jellyfinMessages{}
	backfill := newJellyfinBackfillOn("house", defaultTopicBase,
		newJellyfinAPI(apiservertest.Host, "the-key", server.Client()), messages.take, logged)
	backfill.index.now = newJellyfinClock().now
	return backfill, messages, logged
}

// every message the run published, read back as the payloads the progress
// role receives.
func (m *jellyfinMessages) outsidePlays(t *testing.T) map[string]outsidePlay {
	t.Helper()
	m.mutex.Lock()
	defer m.mutex.Unlock()
	plays := map[string]outsidePlay{}
	for _, message := range m.held {
		play := outsidePlay{}
		if err := json.Unmarshal(message.payload, &play); err != nil {
			t.Fatalf("reading the message back: %v", err)
		}
		plays[message.topic] = play
	}
	return plays
}

// one item of Jellyfin becomes one outside play, with the position and the
// duration in seconds, the identity the catalog gives the work, and the last
// played date as the recorded time.
func TestOneJellyfinItemBecomesAnOutsidePlay(t *testing.T) {
	played := time.Date(2026, 9, 7, 10, 54, 56, 0, time.UTC).Unix()
	for _, test := range []struct {
		name string
		item jellyfinItem
		play string
		want outsidePlay
	}{
		{
			name: "a film with a resume point",
			item: jellyfinItem{ID: "item-film", Type: "Movie",
				ProviderIds:  map[string]string{"Tmdb": "1101", "Imdb": "tt9001101"},
				RunTimeTicks: 81600000000,
				UserData: jellyfinUserData{PlaybackPositionTicks: 42100000000,
					LastPlayedDate: "2026-09-07T10:54:56.1234567Z"}},
			play: "jellyfin-user-a-item-film",
			want: outsidePlay{Player: "jellyfin", People: []string{"Person-A"},
				Aliases:  map[string]string{"tmdb": "1101", "imdb": "tt9001101"},
				Position: 4210, Duration: 8160, At: played},
		},
		{
			name: "an episode the person finished, under the series' ids",
			item: jellyfinItem{ID: "item-series-3-5", Type: "Episode", SeriesID: "item-series",
				ParentIndexNumber: 3, IndexNumber: 5,
				ProviderIds:  map[string]string{"Tmdb": "999"},
				RunTimeTicks: 13200000000,
				UserData: jellyfinUserData{PlaybackPositionTicks: 13200000000, Played: true,
					LastPlayedDate: "2026-09-07T10:54:56Z"}},
			play: "jellyfin-user-a-item-series-3-5",
			want: outsidePlay{Player: "jellyfin", People: []string{"Person-A"},
				Aliases: map[string]string{"tmdb": "2101", "tvdb": "3101"},
				Season:  3, Episode: 5, Position: 1320, Duration: 1320, Ended: true, At: played},
		},
		{
			name: "a double past its midpoint, under its first episode and at the file position",
			item: jellyfinItem{ID: "item-series-3-5", Type: "Episode", SeriesID: "item-series",
				ParentIndexNumber: 3, IndexNumber: 5, IndexNumberEnd: 6,
				ProviderIds:  map[string]string{"Tmdb": "998"},
				RunTimeTicks: 26400000000,
				UserData: jellyfinUserData{PlaybackPositionTicks: 18000000000,
					LastPlayedDate: "2026-09-07T10:54:56Z"}},
			play: "jellyfin-user-a-item-series-3-5",
			want: outsidePlay{Player: "jellyfin", People: []string{"Person-A"},
				Aliases: map[string]string{"tmdb": "2101", "tvdb": "3101"},
				Season:  3, Episode: 5, Position: 1800, Duration: 2640, At: played},
		},
		{
			name: "an item a person marked played by hand, at no position and with no date",
			item: jellyfinItem{ID: "item-other-film", Type: "Movie",
				ProviderIds:  map[string]string{"Tmdb": "1102"},
				RunTimeTicks: 71400000000,
				UserData:     jellyfinUserData{Played: true}},
			play: "jellyfin-user-a-item-other-film",
			want: outsidePlay{Player: "jellyfin", People: []string{"Person-A"},
				Aliases:  map[string]string{"tmdb": "1102"},
				Position: 7140, Duration: 7140, Ended: true, At: 1},
		},
		{
			name: "an item whose date is of another shape",
			item: jellyfinItem{ID: "item-other-film", Type: "Movie",
				ProviderIds: map[string]string{"Tmdb": "1102"},
				UserData:    jellyfinUserData{LastPlayedDate: "yesterday"}},
			play: "jellyfin-user-a-item-other-film",
			want: outsidePlay{Player: "jellyfin", People: []string{"Person-A"},
				Aliases: map[string]string{"tmdb": "1102"}, At: 1},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				backfill, messages, _ := standBackfill(t, &fakeBackfillJellyfin{
					users:     []jellyfinUser{{Name: "Person-A", ID: "user-a"}},
					resumable: map[string][]jellyfinItem{"user-a": {test.item}},
					series:    backfillSeries(),
				})

				counts, err := backfill.run(t.Context())

				if err != nil {
					t.Fatalf("running the backfill: %v", err)
				}
				if counts != (jellyfinBackfillCounts{users: 1, published: 1}) {
					t.Errorf("counts = %+v, want one user and one play", counts)
				}
				topic := playOutsideTopic(defaultTopicBase, "house", test.play)
				got, held := messages.outsidePlays(t)[topic]
				if !held {
					t.Fatalf("nothing was published on %q", topic)
				}
				if progressclock.Time(got.PositionVersion).Unix() != test.want.At {
					t.Errorf("position version = %q, want the date of the play", got.PositionVersion)
				}
				test.want.PositionVersion = got.PositionVersion
				if !reflect.DeepEqual(got, test.want) {
					t.Errorf("play = %+v, want %+v", got, test.want)
				}
			})
		})
	}
}

// the two reads name the user and the fields the mapping needs, and the
// message is not retained, because a rerun repeats the position.
func TestTheBackfillReadsBothFiltersAndRetainsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := &fakeBackfillJellyfin{
			users: []jellyfinUser{{Name: "Person-A", ID: "user-a"}},
			resumable: map[string][]jellyfinItem{"user-a": {{ID: "item-film", Type: "Movie",
				ProviderIds: map[string]string{"Tmdb": "1101"}}}},
		}
		backfill, messages, _ := standBackfill(t, fake)

		if _, err := backfill.run(t.Context()); err != nil {
			t.Fatalf("running the backfill: %v", err)
		}

		items := "/Items?userId=user-a&recursive=true&includeItemTypes=Movie,Episode" +
			"&collapseBoxSetItems=false&fields=ProviderIds&enableImages=false"
		want := []string{
			"/Users",
			items + "&filters=IsResumable&startIndex=0&limit=500",
			items + "&isPlayed=true&startIndex=0&limit=500",
		}
		if !reflect.DeepEqual(fake.queries, want) {
			t.Errorf("queries = %q, want %q", fake.queries, want)
		}
		if messages.held[0].retained {
			t.Error("the outside play was retained")
		}
	})
}

// an item that comes back in both reads is published once, and the played
// read is the one that stands, because it says the person finished.
func TestAnItemInBothReadsIsPublishedOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		backfill, messages, _ := standBackfill(t, &fakeBackfillJellyfin{
			users: []jellyfinUser{{Name: "Person-A", ID: "user-a"}},
			resumable: map[string][]jellyfinItem{"user-a": {{ID: "item-film", Type: "Movie",
				ProviderIds: map[string]string{"Tmdb": "1101"},
				UserData:    jellyfinUserData{PlaybackPositionTicks: 42100000000}}}},
			played: map[string][]jellyfinItem{"user-a": {{ID: "item-film", Type: "Movie",
				ProviderIds: map[string]string{"Tmdb": "1101"},
				UserData:    jellyfinUserData{PlaybackPositionTicks: 81600000000, Played: true}}}},
		})

		counts, err := backfill.run(t.Context())

		if err != nil {
			t.Fatalf("running the backfill: %v", err)
		}
		if counts.published != 1 {
			t.Fatalf("published = %d, want one", counts.published)
		}
		play := messages.outsidePlays(t)[playOutsideTopic(defaultTopicBase, "house",
			"jellyfin-user-a-item-film")]
		if play.Position != 8160 || !play.Ended {
			t.Errorf("play = %+v, want the played read's position and its ended mark", play)
		}
	})
}

// an item that names no work is skipped and counted, because the store has no
// identity to write it under.
func TestAnItemWithNoProviderIdsIsSkipped(t *testing.T) {
	for _, test := range []struct {
		name string
		item jellyfinItem
	}{
		{name: "a film with no provider ids", item: jellyfinItem{ID: "item-bare", Type: "Movie"}},
		{name: "an episode that names no series",
			item: jellyfinItem{ID: "item-bare", Type: "Episode", ProviderIds: map[string]string{"Tmdb": "999"}}},
		{name: "an episode of a series the server does not hold",
			item: jellyfinItem{ID: "item-bare", Type: "Episode", SeriesID: "item-none"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				backfill, messages, logged := standBackfill(t, &fakeBackfillJellyfin{
					users:     []jellyfinUser{{Name: "Person-A", ID: "user-a"}},
					resumable: map[string][]jellyfinItem{"user-a": {test.item}},
					series:    backfillSeries(),
				})

				counts, err := backfill.run(t.Context())

				if err != nil {
					t.Fatalf("running the backfill: %v", err)
				}
				if counts.skipped != 1 || counts.published != 0 {
					t.Errorf("counts = %+v, want one item skipped and nothing published", counts)
				}
				if len(messages.held) != 0 {
					t.Errorf("messages = %d, want none", len(messages.held))
				}
				if !strings.Contains(logged.String(), "names no provider ids") {
					t.Errorf("log = %q, want the item it skipped", logged.String())
				}
			})
		})
	}
}
