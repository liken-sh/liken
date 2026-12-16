package main

import (
	"fmt"
	"io"
	"net/http"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

func jellyfinVersion(counter int) string {
	return fmt.Sprintf("%016x%08x%032x", markPressed*1000+123, counter, 1)
}

func jellyfinRecorded(position string, counter int, ended bool) []byte {
	return fmt.Appendf(nil, `{"position":%q,"duration":"2:16:00","positionVersion":%q,"ended":%t}`, position, jellyfinVersion(counter), ended)
}

func jellyfinFilm(t *testing.T, role *jellyfin) {
	t.Helper()
	role.onMessage(playAudienceTopic(defaultTopicBase, "house", "film"), jellyfinAudience(t, []string{"person-a"}, map[string]string{"tmdb": "1101"}, 0, 0))
}

func TestJellyfinCarriesTheRecordedRewindThroughStatusCleanup(t *testing.T) {
	fake := jellyfinFixture()
	role, _, _ := standJellyfinRole(t, fake)
	jellyfinFilm(t, role)
	recorded := playRecordedTopic(defaultTopicBase, "house", "film")
	role.onMessage(mediaPlayStatusTopic("house", "film"), jellyfinRecorded("0:20:00", 3, false))
	role.out.tick(t.Context())
	role.onMessage(recorded, jellyfinRecorded("0:20:00", 1, false))
	role.onMessage(mediaPlayStatusTopic("house", "film"), nil)
	role.onMessage(playFinalTopic(defaultTopicBase, "house", "film"), jellyfinRecorded("0:20:00", 1, true))
	role.onMessage(recorded, jellyfinRecorded("0:05:03", 2, true))
	role.onMessage(recorded, jellyfinRecorded("0:20:00", 1, true))
	role.onMessage(recorded, jellyfinRecorded("0:05:03", 2, true))
	role.onMessage(playFinalTopic(defaultTopicBase, "house", "film"), []byte(`{"position":"0:20:00","duration":"2:16:00"}`))
	if len(fake.writes) != 1 || fake.writes[0].data.PlaybackPositionTicks != jellyfinTicks(303) || fake.writes[0].data.LastPlayedDate != "2026-09-08T20:03:05.123Z" {
		t.Errorf("writes = %+v, want one rewind at the observation time", fake.writes)
	}
}

func TestJellyfinRechecksTheServerBeforeReplayingAFinal(t *testing.T) {
	fake := jellyfinFixture()
	fake.userData = map[string]jellyfinUserData{"user-a/item-film": {PlaybackPositionTicks: jellyfinTicks(306), LastPlayedDate: "2026-09-08T20:03:05.124Z"}}
	role, _, _ := standJellyfinRole(t, fake)
	jellyfinFilm(t, role)
	role.onMessage(playRecordedTopic(defaultTopicBase, "house", "film"), jellyfinRecorded("0:05:03", 1, true))
	if fake.userDataReads != 1 || len(fake.writes) != 0 {
		t.Errorf("reads = %d, writes = %+v, want to leave the later stop in Jellyfin", fake.userDataReads, fake.writes)
	}
}

func TestJellyfinRetriesAFailedFinalAfterCleanup(t *testing.T) {
	fake := jellyfinFixture()
	role, _, _ := standJellyfinRole(t, fake)
	jellyfinFilm(t, role)
	fake.refuseItem = "item-film"
	recorded := playRecordedTopic(defaultTopicBase, "house", "film")
	role.onMessage(recorded, jellyfinRecorded("0:05:03", 2, true))
	role.onMessage(playAudienceTopic(defaultTopicBase, "house", "film"), nil)
	role.onMessage(playFinalTopic(defaultTopicBase, "house", "film"), nil)
	role.onMessage(recorded, nil)
	fake.refuseItem = ""
	role.out.tick(t.Context())
	role.out.tick(t.Context())
	if len(fake.writes) != 1 || fake.writes[0].data.PlaybackPositionTicks != jellyfinTicks(303) {
		t.Errorf("writes = %+v, want one successful retry", fake.writes)
	}
}

func TestJellyfinOrdersAClearAndPlaybackInTheSameMillisecond(t *testing.T) {
	fake := jellyfinFixture()
	role, _, _ := standJellyfinRole(t, fake)
	jellyfinFilm(t, role)
	recorded := playRecordedTopic(defaultTopicBase, "house", "film")
	role.onMessage(recorded, jellyfinRecorded("0:05:03", 1, true))
	role.onMessage(markTopic("mark-film"), fmt.Appendf(nil, `{"mark":"cleared","people":["person-a"],"aliases":{"tmdb":"1101"},"duration":8160,"at":%d,"positionVersion":%q}`, markPressed, jellyfinVersion(3)))
	markPass(t, role)
	role.onMessage(recorded, jellyfinRecorded("0:06:00", 2, true))
	role.onMessage(recorded, jellyfinRecorded("0:00:12", 4, true))
	if len(fake.writes) != 3 || fake.writes[1].data.PlaybackPositionTicks != 0 || fake.writes[2].data.PlaybackPositionTicks != jellyfinTicks(12) {
		t.Errorf("writes = %+v, want 303 seconds, a clear, then 12 seconds", fake.writes)
	}
}

func TestJellyfinFinishesTheLiveWriteBeforeTheFinal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := jellyfinFixture()
		release := make(chan struct{})
		var posts atomic.Int32
		server := apiservertest.Start(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost && posts.Add(1) == 1 {
				select {
				case <-release:
				case <-r.Context().Done():
					return
				}
			}
			fake.ServeHTTP(w, r)
		}))
		role := newJellyfinOn("house", defaultTopicBase, defaultMediaTopicBase, "", newJellyfinAPI(apiservertest.Host, "the-key", server.Client()), newJellyfinClock().now, nil, io.Discard)
		jellyfinFilm(t, role)
		role.out.status("film", []byte(`{"position":"0:20:00","duration":"2:16:00"}`))
		go role.out.tick(t.Context())
		synctest.Wait()
		go role.out.final(t.Context(), "film", []byte(`{"position":"0:05:03","duration":"2:16:00"}`))
		synctest.Wait()
		close(release)
		synctest.Wait()
		if len(fake.writes) != 2 || fake.writes[1].data.PlaybackPositionTicks != jellyfinTicks(303) {
			t.Errorf("writes = %+v, want the rewind last", fake.writes)
		}
	})
}

func TestJellyfinKeepsAnExplicitUnplayAtAnEchoedPosition(t *testing.T) {
	role, messages, _ := standJellyfinRole(t, jellyfinFixture())
	role.out.echoes.remember("user-a", "item-film", 0)
	body := jellyfinPost(t, jellyfinEvent{Event: jellyfinUserDataEvent, User: "person-a", UserID: "user-a", ItemID: "item-film", ItemType: "Movie", Tmdb: "1101", SaveReason: jellyfinToggleReason, Played: "False", PositionTicks: "0"})
	jellyfinPosted(t, role, body)
	_, play := messages.outside(t)
	if play.Position != 0 {
		t.Errorf("position = %d, want the unplayed mark", play.Position)
	}
}

func TestJellyfinBackfillKeepsARewatchPosition(t *testing.T) {
	backfill, _, _ := standBackfill(t, &fakeBackfillJellyfin{})
	item := jellyfinItem{ID: "item-film", Type: "Movie", ProviderIds: map[string]string{"Tmdb": "1101"}, RunTimeTicks: jellyfinTicks(8160),
		UserData: jellyfinUserData{Played: true, PlaybackPositionTicks: jellyfinTicks(305), LastPlayedDate: "2026-09-08T20:03:05.1234567Z"}}
	_, play, ok := backfill.outsideOf(t.Context(), jellyfinUser{ID: "user-a", Name: "person-a"}, item)
	if !ok || play.Position != 305 {
		t.Errorf("play = %+v, want the rewatch at 305 seconds", play)
	}
}

func TestJellyfinStampsAWebhookBeforeItsSeriesLookup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := jellyfinFixture()
		release := make(chan struct{})
		var lookups atomic.Int32
		server := apiservertest.Start(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("ids") == "item-series" && lookups.Add(1) == 1 {
				select {
				case <-release:
				case <-r.Context().Done():
					return
				}
			}
			fake.ServeHTTP(w, r)
		}))
		role := newJellyfinOn("house", defaultTopicBase, defaultMediaTopicBase, "", newJellyfinAPI(apiservertest.Host, "the-key", server.Client()), newJellyfinClock().now, nil, io.Discard)
		event := jellyfinEvent{Event: jellyfinProgressEvent, User: "person-a", UserID: "user-a", ItemID: "item-series-3-5", ItemType: "Episode", SeriesID: "item-series", Season: "3", Episode: "5", PositionTicks: "6000000000", RunTimeTicks: "13200000000"}
		var first outsidePlay
		go func(post jellyfinEvent) { _, first, _ = role.outsideOf(t.Context(), post) }(event)
		synctest.Wait()
		event.Event = jellyfinStopEvent
		event.PositionTicks = "6100000000"
		_, stop, _ := role.outsideOf(t.Context(), event)
		close(release)
		synctest.Wait()
		if first.Position != 600 || stop.Position != 610 || first.PositionVersion == "" || first.PositionVersion >= stop.PositionVersion {
			t.Errorf("progress = %+v, stop = %+v, want the later stop to win", first, stop)
		}
	})
}

func TestJellyfinAStopSupersedesAPendingWrite(t *testing.T) {
	fake := jellyfinFixture()
	role, _, _ := standJellyfinRole(t, fake)
	jellyfinFilm(t, role)
	role.onMessage(playRecordedTopic(defaultTopicBase, "house", "film"), jellyfinRecorded("0:05:03", 1, false))
	body := jellyfinPost(t, jellyfinEvent{Event: jellyfinStopEvent, User: "person-a", UserID: "user-a", ItemID: "item-film", ItemType: "Movie", Tmdb: "1101", PositionTicks: "0"})
	jellyfinPosted(t, role, body)
	role.out.tick(t.Context())
	if len(fake.writes) != 0 {
		t.Errorf("writes = %+v, want to leave the newer stop alone", fake.writes)
	}
}

func TestJellyfinReplayKeepsTheWebhookTime(t *testing.T) {
	role, messages, _ := standJellyfinRole(t, jellyfinFixture())
	body := func(at string) []byte {
		return fmt.Appendf(nil, `{"event":"PlaybackStop","user":"person-a","userId":"user-a","itemId":"item-film","itemType":"Movie","tmdb":"1101","utcTimestamp":%q}`, at)
	}
	earlier := body("2026-09-08T20:03:05.1234567Z")
	later := body("2026-09-08T20:03:05.1234568Z")
	post := func(payload []byte) outsidePlay {
		t.Helper()
		jellyfinPosted(t, role, payload)
		_, play := messages.outside(t)
		messages.held = nil
		return play
	}
	first := post(earlier)
	second := post(later)
	replay := post(earlier)
	if first.At != markPressed || first.PositionVersion >= second.PositionVersion || replay.PositionVersion != first.PositionVersion {
		t.Errorf("first = %+v, second = %+v, replay = %+v, want the original order", first, second, replay)
	}
}

func TestJellyfinRequiresTheAudienceOfTheRecordedAttempt(t *testing.T) {
	fake := jellyfinFixture()
	role, _, _ := standJellyfinRole(t, fake)
	audience := playAudienceTopic(defaultTopicBase, "house", "film")
	recorded := playRecordedTopic(defaultTopicBase, "house", "film")
	role.onMessage(audience, []byte(`{"playUID":"uid","attempt":2,"people":["person-a"],"aliases":{"tmdb":"1101"}}`))
	role.onMessage(recorded, fmt.Appendf(nil, `{"playUID":"uid","attempt":1,"positionVersion":%q,"position":"0:05:03","duration":"2:16:00","ended":true}`, jellyfinVersion(5)))
	role.onMessage(recorded, fmt.Appendf(nil, `{"playUID":"older","attempt":2,"positionVersion":%q,"position":"0:05:04","duration":"2:16:00","ended":true}`, jellyfinVersion(6)))
	role.onMessage(recorded, fmt.Appendf(nil, `{"playUID":"uid","attempt":2,"positionVersion":%q,"position":"0:04:00","duration":"2:16:00","ended":true}`, jellyfinVersion(1)))
	if len(fake.writes) != 1 || fake.writes[0].data.PlaybackPositionTicks != jellyfinTicks(240) {
		t.Errorf("writes = %+v, want only the active attempt", fake.writes)
	}
}

func TestJellyfinSendsTheFinalWhenItsAudienceArrivesLast(t *testing.T) {
	fake := jellyfinFixture()
	role, _, _ := standJellyfinRole(t, fake)
	role.onMessage(playRecordedTopic(defaultTopicBase, "house", "film"), jellyfinRecorded("0:05:03", 1, true))
	jellyfinFilm(t, role)
	if len(fake.writes) != 1 || fake.writes[0].data.PlaybackPositionTicks != jellyfinTicks(303) {
		t.Errorf("writes = %+v, want the final when its audience arrives", fake.writes)
	}
}

func TestJellyfinFlushesTheSameObservationAtTheEnd(t *testing.T) {
	fake := jellyfinFixture()
	role, _, _ := standJellyfinRole(t, fake)
	jellyfinFilm(t, role)
	recorded := playRecordedTopic(defaultTopicBase, "house", "film")
	role.onMessage(recorded, jellyfinRecorded("0:05:03", 1, false))
	role.onMessage(recorded, jellyfinRecorded("0:05:03", 1, true))
	if len(fake.writes) != 1 || fake.writes[0].data.PlaybackPositionTicks != jellyfinTicks(303) {
		t.Errorf("writes = %+v, want the pending position without waiting for the next tick", fake.writes)
	}
}

func TestJellyfinKeepsADatedProgressPostByTheSamePosition(t *testing.T) {
	role, messages, _ := standJellyfinRole(t, jellyfinFixture())
	role.out.echoes.remember("user-a", "item-film", 100)
	body := jellyfinPost(t, jellyfinEvent{Event: jellyfinProgressEvent, User: "person-a", UserID: "user-a", ItemID: "item-film", ItemType: "Movie", Tmdb: "1101", PositionTicks: "1000000000", UTCTimestamp: "2026-09-08T20:04:05.456Z"})
	jellyfinPosted(t, role, body)
	_, play := messages.outside(t)
	if play.Position != 100 {
		t.Errorf("position = %d, want 100", play.Position)
	}
}

func TestJellyfinRechecksASecondPlayAfterMissingAWebhook(t *testing.T) {
	fake := jellyfinFixture()
	role, _, _ := standJellyfinRole(t, fake)
	jellyfinFilm(t, role)
	role.onMessage(playRecordedTopic(defaultTopicBase, "house", "film"), jellyfinRecorded("0:05:03", 1, true))
	fake.userData["user-a/item-film"] = jellyfinUserData{PlaybackPositionTicks: jellyfinTicks(12), LastPlayedDate: "2026-09-08T20:03:05.234Z"}
	role.onMessage(playAudienceTopic(defaultTopicBase, "house", "another"), jellyfinAudience(t, []string{"person-a"}, map[string]string{"tmdb": "1101"}, 0, 0))
	role.onMessage(playRecordedTopic(defaultTopicBase, "house", "another"), jellyfinRecorded("0:06:00", 2, true))
	if len(fake.writes) != 1 || fake.userData["user-a/item-film"].PlaybackPositionTicks != jellyfinTicks(12) {
		t.Errorf("writes = %+v, want to keep the later stop", fake.writes)
	}
}

func TestJellyfinBackfillChoosesTheLaterReadingOfARewatch(t *testing.T) {
	newer := jellyfinItem{ID: "item-film", Type: "Movie", ProviderIds: map[string]string{"Tmdb": "1101"}, RunTimeTicks: jellyfinTicks(8160), UserData: jellyfinUserData{Played: true, PlaybackPositionTicks: jellyfinTicks(5), LastPlayedDate: "2026-09-08T20:03:05.1234567Z"}}
	older := newer
	older.UserData = jellyfinUserData{Played: true, LastPlayedDate: "2026-09-08T20:03:05.1234566Z"}
	backfill, _, _ := standBackfill(t, &fakeBackfillJellyfin{resumable: map[string][]jellyfinItem{"user-a": {newer}}, played: map[string][]jellyfinItem{"user-a": {older}}})
	items, err := backfill.itemsOf(t.Context(), "user-a")
	if err != nil || len(items) != 1 || items[0].UserData != newer.UserData {
		t.Errorf("items = %+v, err = %v, want the later resume point", items, err)
	}
}
