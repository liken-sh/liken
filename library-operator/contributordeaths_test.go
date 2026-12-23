package main

// What these tests read: the one ask a day and the list it leaves on the
// volume, the entry before and after TMDb confirms a death, corrects it, or
// takes it back, and the Job that the end of a day starts.

import (
	"bytes"
	"fmt"
	"maps"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

// One person of Wikidata's answer.
type wikidataDeath struct {
	imdb, tmdb, died string
}

// The query service over a list of deaths. It answers with the ones at or
// after the first date of the query, as the service does.
type fakeDeaths struct {
	status  int
	deaths  []wikidataDeath
	queries []string
}

func (f *fakeDeaths) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query().Get("query")
	f.queries = append(f.queries, query)
	if f.status != 0 {
		w.WriteHeader(f.status)
		return
	}
	_, after, _ := strings.Cut(query, `>= "`)
	var rows []string
	for _, death := range f.deaths {
		if death.died < after[:len(time.DateOnly)] {
			continue
		}
		for scheme, id := range map[string]string{"imdb": death.imdb, "tmdb": death.tmdb} {
			if id != "" {
				rows = append(rows, fmt.Sprintf(`{"died":{"value":"%sT00:00:00Z"},"%s":{"value":"%s"}}`, death.died, scheme, id))
			}
		}
	}
	fmt.Fprintf(w, `{"results":{"bindings":[%s]}}`, strings.Join(rows, ","))
}

// One library's contributors phase over one volume, with both services.
type deathsRig struct {
	work     *enricher
	catalog  *Catalog
	root     string
	log      *bytes.Buffer
	wikidata *fakeDeaths
	requests providerRequests
	tmdb     *fakeTMDb
	client   *tmdbClient
}

const (
	adaPath   = ".contributors/ad/ada-example"
	adaPerson = "/3/person/9001"
	adaEntry  = "name: Ada Example\nids: {imdb: nm9000001, tmdb: 9001}\nborn: \"1930-04-02\"\n"
	// Somebody the library doesn't hold, who is in every answer.
	strangerID = "nm9999999"
)

func adaAnswer(deathday string) string {
	return `{"id":9001,"name":"Ada Example","birthday":"1930-04-02","deathday":` + deathday + `}`
}

// The rig on a volume whose one person is alive, as far as anyone knows.
func newDeathsRig(t *testing.T) *deathsRig {
	t.Helper()
	root := t.TempDir()
	seedEntry(t, root, "ada-example", adaEntry)
	return deathsRigOn(t, root)
}

func deathsRigOn(t *testing.T, root string) *deathsRig {
	t.Helper()
	catalog, _ := newSQLiteCatalog(t)
	work, log := testEnricher(t, libraryKindMovies, root, catalog)
	fake := &fakeDeaths{deaths: []wikidataDeath{{imdb: strangerID, died: "2100-01-01"}}}
	client, tmdb := newFakeTMDb(t, map[string]string{
		tmdbKey(adaPerson, "", ""):                 adaAnswer("null"),
		tmdbKey(adaPerson+"/external_ids", "", ""): `{"imdb_id":"nm9000001"}`,
	})
	return &deathsRig{work: work, catalog: catalog, root: root, log: log, wikidata: fake, client: client, tmdb: tmdb,
		requests: newProviderRequests(providerBlockWikidata, apiservertest.Host, apiservertest.Start(t, fake),
			func(request *http.Request) { authorizeWikidata(request, "") })}
}

// One walk Job: the walk of the people, and then the two facts.
func (r *deathsRig) run(t *testing.T) {
	t.Helper()
	if err := upsertWalk(t.Context(), r.catalog,
		collectFolders(walkContributors(t.Context(), r.root, contributorLibrary))); err != nil {
		t.Fatal(err)
	}
	if err := r.work.contributorDeaths(t.Context(), r.requests); err != nil {
		t.Fatal(err)
	}
	if err := r.work.contributorGap(t.Context(), factContributorIDs, r.client); err != nil {
		t.Fatal(err)
	}
}

// days runs one Job a day, and a minute more each day, which is what an
// hourly schedule comes to.
func (r *deathsRig) days(t *testing.T, count int) {
	t.Helper()
	for range count {
		r.run(t)
		time.Sleep(24*time.Hour + time.Minute)
	}
}

func (r *deathsRig) entry(t *testing.T) string {
	t.Helper()
	return readFileString(t, filepath.Join(r.root, adaPath, contributorFileName))
}

func (r *deathsRig) asked() int { return r.tmdb.served[tmdbKey(adaPerson, "", "")] }

func (r *deathsRig) list(t *testing.T) likenLedger {
	t.Helper()
	return artLedger(t, filepath.Join(r.root, contributorsDirectory), factContributorDeaths)
}

func daysAgo(days int) string { return time.Now().UTC().AddDate(0, 0, -days).Format(time.DateOnly) }

// The first walk asks, and three days of hourly walks ask three times. No
// request names a person.
func TestTheDeathsAreAskedForOnceADay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newDeathsRig(t)

		rig.run(t)
		if len(rig.wikidata.queries) != 1 {
			t.Fatalf("requests = %d after the first walk, want 1", len(rig.wikidata.queries))
		}
		for range 71 {
			time.Sleep(time.Hour)
			rig.run(t)
		}

		if len(rig.wikidata.queries) != 3 {
			t.Errorf("requests = %d in 72 hourly walks, want 3", len(rig.wikidata.queries))
		}
		query := rig.wikidata.queries[0]
		if !strings.Contains(query, `>= "1999-12-02T00:00:00Z"`) || !strings.Contains(query, `< "2000-01-02T00:00:00Z"`) {
			t.Errorf("query = %q, want the last 30 days and today", query)
		}
		if strings.Contains(query, "9000001") || strings.Contains(query, "9001") || strings.Contains(query, "Ada") {
			t.Errorf("query = %q, want nobody of the library in it", query)
		}
		if rig.asked() != 0 {
			t.Errorf("TMDb was asked %d times about a person nobody listed", rig.asked())
		}
	})
}

// A match writes no date. TMDb's date is written on the day TMDb has it, with
// that day, and the catalog's row follows.
func TestADeathIsWrittenWhenTMDbConfirmsIt(t *testing.T) {
	for _, ids := range []wikidataDeath{{imdb: "nm9000001"}, {tmdb: "9001"}} {
		t.Run(ids.imdb+ids.tmdb, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newDeathsRig(t)
				rig.wikidata.deaths = append(rig.wikidata.deaths, wikidataDeath{imdb: ids.imdb, tmdb: ids.tmdb, died: daysAgo(3)})

				rig.days(t, 2)
				if entry := rig.entry(t); entry != adaEntry {
					t.Fatalf("contributor.yaml = %q, want no date from Wikidata alone", entry)
				}
				rig.tmdb.answers[tmdbKey(adaPerson, "", "")] = adaAnswer(`"1999-12-28"`)
				rig.days(t, 1)

				want := adaEntry + "died: \"1999-12-28\"\ndiedFound: \"2000-01-03\"\n"
				if entry := rig.entry(t); entry != want {
					t.Errorf("contributor.yaml = %q, want %q", entry, want)
				}
				rows := catalogLines(t, rig.catalog, `SELECT died || '|' || died_found FROM contributors WHERE library = ?`)
				if !slices.Equal(rows, []string{"1999-12-28|2000-01-03"}) {
					t.Errorf("contributors = %v, want both dates", rows)
				}
			})
		})
	}
}

// TMDb is asked once a day, and no longer once the date is out of the window.
func TestADeathTMDbNeverConfirmsIsDroppedAfterThirtyDays(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newDeathsRig(t)
		rig.wikidata.deaths = append(rig.wikidata.deaths, wikidataDeath{imdb: "nm9000001", died: daysAgo(0)})

		rig.days(t, 31)
		asked := rig.asked()
		rig.days(t, 5)

		if asked != 31 || rig.asked() != asked {
			t.Errorf("TMDb was asked %d times and then %d more, want 31 and none", asked, rig.asked()-asked)
		}
		if entry := rig.entry(t); entry != adaEntry {
			t.Errorf("contributor.yaml = %q, want it unchanged", entry)
		}
		if list := rig.list(t); len(list.Deaths) != 0 {
			t.Errorf("deaths = %+v, want none", list.Deaths)
		}
		rows := catalogLines(t, rig.catalog, `SELECT item FROM attempts WHERE library = ? AND concern = '`+factContributorDeaths+`'`)
		if !slices.Equal(rows, []string{contributorsDirectory}) {
			t.Errorf("attempts = %v, want the store's row alone", rows)
		}
	})
}

// Only TMDb's own answer about this person takes a date out, and only a date
// this fact found lately.
func TestADateIsRemovedOnlyWhenTMDbTakesItBack(t *testing.T) {
	const found = "died: \"1999-12-20\"\ndiedFound: \"1999-12-25\"\n"
	person, ids := tmdbKey(adaPerson, "", ""), tmdbKey(adaPerson+"/external_ids", "", "")
	cases := []struct {
		name     string
		dates    string
		answer   string
		statuses map[string]int
		want     string
	}{
		{name: "an answer with no date", dates: found, answer: adaAnswer("null"), want: ""},
		{name: "an answer with an empty date", dates: found, answer: adaAnswer(`""`), want: ""},
		{name: "an answer with the date", dates: found, answer: adaAnswer(`"1999-12-20"`), want: found},
		{name: "an answer with another date", dates: found, answer: adaAnswer(`"1999-12-21"`),
			want: "died: \"1999-12-21\"\ndiedFound: \"1999-12-25\"\n"},
		{name: "a 404", dates: found, statuses: map[string]int{person: http.StatusNotFound}, want: found},
		{name: "a refusal", dates: found, statuses: map[string]int{person: http.StatusUnauthorized}, want: found},
		{name: "an error", dates: found, statuses: map[string]int{person: http.StatusBadGateway}, want: found},
		{name: "an error of the second call", dates: found, answer: adaAnswer("null"),
			statuses: map[string]int{ids: http.StatusBadGateway}, want: found},
		{name: "a 404 of the second call", dates: found, answer: adaAnswer("null"),
			statuses: map[string]int{ids: http.StatusNotFound}, want: found},
		{name: "a body that is no JSON", dates: found, answer: "<html>", want: found},
		{name: "a body cut short", dates: found, answer: `{"id":9001,"name":"Ada`, want: found},
		{name: "a body with no person", dates: found, answer: `{}`, want: found},
		{name: "another person's answer", dates: found, answer: `{"id":9002,"deathday":null}`, want: found},
		{name: "a date the fact did not find", dates: "died: \"1999-12-20\"\n", answer: adaAnswer("null"),
			want: "died: \"1999-12-20\"\n"},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newDeathsRig(t)
				seedEntry(t, rig.root, "ada-example", adaEntry+one.dates)
				rig.tmdb.answers[person] = one.answer
				maps.Copy(rig.tmdb.statuses, one.statuses)

				rig.run(t)

				if rig.asked() == 0 {
					t.Error("TMDb was not asked about a recent death")
				}
				if entry := rig.entry(t); entry != adaEntry+one.want {
					t.Errorf("contributor.yaml = %q, want %q", entry, adaEntry+one.want)
				}
			})
		})
	}
}

// The same failures write no date for a person Wikidata lists.
func TestAFailedAnswerWritesNoDate(t *testing.T) {
	cases := []struct {
		name   string
		answer string
		status int
	}{
		{name: "a 404", status: http.StatusNotFound},
		{name: "a refusal", status: http.StatusUnauthorized},
		{name: "an error", status: http.StatusBadGateway},
		{name: "a body that is no JSON", answer: "<html>"},
		{name: "a body with no person", answer: `{}`},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newDeathsRig(t)
				rig.wikidata.deaths = append(rig.wikidata.deaths, wikidataDeath{imdb: "nm9000001", died: daysAgo(1)})
				rig.tmdb.answers[tmdbKey(adaPerson, "", "")] = one.answer
				if one.status != 0 {
					rig.tmdb.statuses[tmdbKey(adaPerson, "", "")] = one.status
				}

				rig.run(t)

				if entry := rig.entry(t); rig.asked() != 1 || entry != adaEntry {
					t.Errorf("asked %d times, contributor.yaml = %q, want one ask and no date", rig.asked(), entry)
				}
			})
		})
	}
}

// The daily read of a listed person writes the death, and leaves the birth
// date and every id as they are.
func TestADailyReadLeavesTheRestOfTheEntry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newDeathsRig(t)
		entry := "name: Ada Example\nids: {imdb: nm9000001, tmdb: 9001, wikidata: Q9001}\nborn: \"1930-04-02\"\n"
		seedEntry(t, rig.root, "ada-example", entry)
		rig.wikidata.deaths = append(rig.wikidata.deaths, wikidataDeath{imdb: "nm9000001", died: daysAgo(1)})
		rig.tmdb.answers[tmdbKey(adaPerson, "", "")] = `{"id":9001,"name":"A. Example","birthday":"1931-01-01","deathday":"1999-12-31"}`
		rig.tmdb.answers[tmdbKey(adaPerson+"/external_ids", "", "")] = `{"wikidata_id":"Q1"}`

		rig.run(t)

		if got, want := rig.entry(t), entry+"died: \"1999-12-31\"\ndiedFound: \"2000-01-01\"\n"; got != want {
			t.Errorf("contributor.yaml = %q, want %q", got, want)
		}
	})
}

// A person's own edit is not read again and is no new fight, on the day the
// edit is found or after it.
func TestAnEditedEntryIsNotListed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newDeathsRig(t)
		rig.wikidata.deaths = append(rig.wikidata.deaths, wikidataDeath{imdb: "nm9000001", died: daysAgo(1)})
		rig.days(t, 1)
		edited := strings.Replace(adaEntry, "1930", "1929", 1)
		seedEntry(t, rig.root, "ada-example", edited)
		asked := rig.asked()

		rig.days(t, 3)

		fights, err := rig.catalog.fightCount(t.Context(), contributorLibrary)
		if err != nil || fights != 0 {
			t.Errorf("fights = %d, %v, want none", fights, err)
		}
		if rig.asked() != asked || rig.entry(t) != edited {
			t.Errorf("asked %d more times, contributor.yaml = %q, want the edit left alone", rig.asked()-asked, rig.entry(t))
		}
		ledger, err := readLikenLedger(filepath.Join(rig.root, contributorsDirectory), factContributorDeaths)
		if err != nil || len(ledger.Deaths) != 0 {
			t.Errorf("the list = %v, %v, want nobody", ledger.Deaths, err)
		}
	})
}

// An entry that is edited between the list and the read is left, too.
func TestAnEditAfterTheListIsNoFight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newDeathsRig(t)
		rig.wikidata.deaths = append(rig.wikidata.deaths, wikidataDeath{imdb: "nm9000001", died: daysAgo(1)})
		rig.days(t, 1)
		if err := rig.work.contributorDeaths(t.Context(), rig.requests); err != nil {
			t.Fatal(err)
		}
		seedEntry(t, rig.root, "ada-example", strings.Replace(adaEntry, "1930", "1929", 1))

		if err := rig.work.contributorGap(t.Context(), factContributorIDs, rig.client); err != nil {
			t.Fatal(err)
		}

		fights, err := rig.catalog.fightCount(t.Context(), contributorLibrary)
		if err != nil || fights != 0 || rig.asked() != 1 {
			t.Errorf("fights = %d, %v, asked %d times, want no fight and the one ask", fights, err, rig.asked())
		}
	})
}

// A day with no answer keeps the people of the last one, so TMDb is still
// asked about them, and the next ask is a day later.
func TestADayWithNoAnswerKeepsTheList(t *testing.T) {
	cases := []struct {
		name   string
		status int
		deaths []wikidataDeath
	}{
		{name: "the service is down", status: http.StatusBadGateway},
		{name: "an answer with nobody in it"},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newDeathsRig(t)
				rig.wikidata.deaths = append(rig.wikidata.deaths, wikidataDeath{imdb: "nm9000001", died: daysAgo(28)})
				rig.days(t, 1)
				rig.wikidata.status, rig.wikidata.deaths = one.status, one.deaths

				rig.run(t)
				time.Sleep(time.Hour)
				rig.run(t)

				list := rig.list(t)
				if len(list.Deaths) != 1 || list.Attempts[0].Result != attemptError {
					t.Errorf("ledger = %+v, want the person and an error", list)
				}
				if len(rig.wikidata.queries) != 2 || rig.asked() != 2 {
					t.Errorf("Wikidata was asked %d times and TMDb %d, want one of each a day", len(rig.wikidata.queries), rig.asked())
				}

				time.Sleep(48 * time.Hour)
				rig.run(t)
				if list := rig.list(t); len(list.Deaths) != 0 {
					t.Errorf("deaths = %+v, want none after 30 days", list.Deaths)
				}
			})
		})
	}
}

// A volume that takes no write costs no request.
func TestAnAskThatCannotBeRecordedIsNotMade(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newDeathsRig(t)
		rig.run(t)
		rig.work.refresh.Refresh = refreshTimes{factContributorDeaths: time.Now().Add(time.Second)}
		time.Sleep(time.Minute)
		ledger := filepath.Join(rig.root, contributorsDirectory, likenDirectory, likenLedgerName(factContributorDeaths))
		writeFile(t, ledger, "attempts: [")

		if err := rig.work.contributorDeaths(t.Context(), rig.requests); err != nil {
			t.Fatal(err)
		}

		if len(rig.wikidata.queries) != 1 {
			t.Errorf("requests = %d, want the first alone", len(rig.wikidata.queries))
		}
	})
}

// A catalog built again gets the clock, the list, and both dates from the
// volume, and asks nobody.
func TestACatalogBuiltAgainKeepsTheClockAndTheDates(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first := newDeathsRig(t)
		first.wikidata.deaths = append(first.wikidata.deaths, wikidataDeath{imdb: "nm9000001", died: daysAgo(3)})
		first.tmdb.answers[tmdbKey(adaPerson, "", "")] = adaAnswer(`"1999-12-28"`)
		first.run(t)
		rows := `SELECT item || '|' || at || '|' || result FROM attempts WHERE library = ? ORDER BY item, concern`

		time.Sleep(time.Hour)
		again := deathsRigOn(t, first.root)
		again.run(t)

		if len(again.wikidata.queries) != 0 || again.asked() != 0 {
			t.Errorf("asked Wikidata %d times and TMDb %d, want neither", len(again.wikidata.queries), again.asked())
		}
		if got, want := catalogLines(t, again.catalog, rows), catalogLines(t, first.catalog, rows); !slices.Equal(got, want) {
			t.Errorf("attempts = %v, want %v", got, want)
		}
		dates := catalogLines(t, again.catalog, `SELECT died || '|' || died_found FROM contributors WHERE library = ?`)
		if !slices.Equal(dates, []string{"1999-12-28|2000-01-01"}) {
			t.Errorf("contributors = %v, want both dates", dates)
		}
	})
}

// A run whose catalog has not read the ledger yet reads it before it asks.
func TestTheLedgerIsTheClock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first := newDeathsRig(t)
		first.run(t)
		behind := deathsRigOn(t, first.root)
		seedWalkedEntry(t, behind.catalog, first.root, "ada-example", adaEntry)

		if err := behind.work.contributorDeaths(t.Context(), behind.requests); err != nil {
			t.Fatal(err)
		}

		gap, err := behind.work.gaps(t.Context(), factContributorDeaths, time.Now().UTC())
		if err != nil || len(gap) != 0 || len(behind.wikidata.queries) != 0 {
			t.Errorf("gap = %v, %v, after %d requests, want it closed with none", gap, err, len(behind.wikidata.queries))
		}
	})
}

// The merge of two entries takes the day of discovery with the date.
func TestAMergeKeepsTheDayADeathWasFound(t *testing.T) {
	catalog, _ := newSQLiteCatalog(t)
	root := t.TempDir()
	seedWalkedEntry(t, catalog, root, "ada-example", adaEntry)
	seedWalkedEntry(t, catalog, root, "ada-example-tmdb-9001",
		"name: Ada Example\nids: {tmdb: 9001}\ndied: \"2026-12-09\"\ndiedFound: \"2026-12-14\"\n")
	work, _ := testEnricher(t, libraryKindMovies, root, catalog)

	if err := work.mergeContributors(t.Context()); err != nil {
		t.Fatal(err)
	}

	want := adaEntry + "died: \"2026-12-09\"\ndiedFound: \"2026-12-14\"\n"
	if got := readFileString(t, filepath.Join(root, adaPath, contributorFileName)); got != want {
		t.Errorf("contributor.yaml = %q, want %q", got, want)
	}
}

// The rows of the list are the fact's own. What the report says of every other
// fact, its gap, its oldest attempt, and its oldest miss, is what it was.
func TestTheListChangesNoOtherFactsReport(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newDeathsRig(t)
		rig.wikidata.deaths = append(rig.wikidata.deaths, wikidataDeath{imdb: "nm9000001", died: daysAgo(1)})
		seedEntry(t, rig.root, "bo-sample", "name: Bo Sample\nids: {tmdb: 9002}\n")
		folder := filepath.Join(rig.root, adaPath)
		rig.work.recordContributor(folder, factContributorBiography, "", attemptNothing, "")
		rig.work.recordContributor(folder, factContributorHeadshot, "", attemptError, "")
		time.Sleep(time.Hour)
		if err := upsertWalk(t.Context(), rig.catalog,
			collectFolders(walkContributors(t.Context(), rig.root, contributorLibrary))); err != nil {
			t.Fatal(err)
		}
		before := deathsReport(t, rig.catalog)

		if err := rig.work.contributorDeaths(t.Context(), rig.requests); err != nil {
			t.Fatal(err)
		}
		listed := deathsReport(t, rig.catalog)
		if err := rig.work.contributorGap(t.Context(), factContributorIDs, rig.client); err != nil {
			t.Fatal(err)
		}
		after := deathsReport(t, rig.catalog)

		if before.Gaps[factContributorIDs] != 1 || listed.Gaps[factContributorIDs] != 2 || after.Gaps[factContributorIDs] != 0 {
			t.Errorf("ids gap = %d, %d, %d, want the listed person in it until TMDb is asked",
				before.Gaps[factContributorIDs], listed.Gaps[factContributorIDs], after.Gaps[factContributorIDs])
		}
		if before.Gaps[factContributorDeaths] != 1 || after.Gaps[factContributorDeaths] != 0 {
			t.Errorf("deaths gap = %d then %d, want 1 then 0", before.Gaps[factContributorDeaths], after.Gaps[factContributorDeaths])
		}
		for _, report := range []*libraryReport{before, listed} {
			delete(report.Gaps, factContributorIDs)
			delete(report.Gaps, factContributorDeaths)
			delete(report.OldestAttempts, factContributorDeaths)
			delete(report.OldestMisses, factContributorDeaths)
		}
		if !maps.Equal(before.Gaps, listed.Gaps) || !maps.Equal(before.OldestAttempts, listed.OldestAttempts) ||
			!maps.Equal(before.OldestMisses, listed.OldestMisses) {
			t.Errorf("report = %+v, want %+v", listed, before)
		}
	})
}

func deathsReport(t *testing.T, catalog *Catalog) *libraryReport {
	t.Helper()
	gaps, err := catalog.gapCounts(t.Context(), contributorLibrary, time.Now().UTC(), reopenTimes{})
	if err != nil {
		t.Fatal(err)
	}
	oldest, misses, err := catalog.oldestAttempts(t.Context(), contributorLibrary)
	if err != nil {
		t.Fatal(err)
	}
	return &libraryReport{Gaps: gaps, OldestAttempts: oldest, OldestMisses: misses}
}

// A Library with the two sources, in the order a person may write them.
func mourningLibrary(sources ...string) (*Library, providerSet) {
	library := studioMovies()
	library.Spec.Sources = sources
	wikidata := readyProvider("wikidata", "house")
	wikidata.Spec.TMDb, wikidata.Spec.Wikidata = nil, &ProviderWikidata{}
	return library, providerSet{
		libraryKey("house", "tmdb"):     readyProvider("tmdb", "house"),
		libraryKey("house", "wikidata"): wikidata,
	}
}

// The fact runs first in the contributors container, and only where TMDb can
// confirm what it finds.
func TestTheDeathsRunWhereBothSourcesServe(t *testing.T) {
	people := strings.Join(contributorFactNames, ",")
	cases := []struct {
		name    string
		sources []string
		want    string
	}{
		{name: "both", sources: []string{"tmdb", "wikidata"}, want: factContributorDeaths + "," + people},
		{name: "both, Wikidata first", sources: []string{"wikidata", "tmdb"}, want: factContributorDeaths + "," + people},
		{name: "TMDb alone", sources: []string{"tmdb"}, want: people},
		{name: "Wikidata alone", sources: []string{"wikidata"}},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			library, providers := mourningLibrary(one.sources...)

			if got := strings.Join(servedContributorFacts(library, providers), ","); got != one.want {
				t.Errorf("facts = %q, want %q", got, one.want)
			}
		})
	}
}

// An operator that was just upgraded has a report with nothing about the fact.
// Its first walk carries the fact, with TMDb's key beside it.
func TestTheFirstWalkAfterAnUpgradeAsks(t *testing.T) {
	library, providers := mourningLibrary("wikidata", "tmdb")
	report := &libraryReport{Runs: walkedRuns(testNow.Add(-time.Hour)), Gaps: map[string]int{factProbe: 0}}

	plan, due := nextLibraryJob(library, report, nil, providers, nil, testNow)

	if !due || plan.mode != jobModeWalk {
		t.Fatalf("plan = %s, due %v, want the walk", plan.mode, due)
	}
	job := buildLibraryJob(library, providers, nil, plan, testJobImages, testJobBus, testNow)
	container := jobContainer(job, contributorsContainerName)
	if container == nil {
		t.Fatalf("containers = %v, want the people's", jobContainerNames(job))
	}
	facts := containerEnvironment(*container)[libraryFactsVariable]
	if !strings.HasPrefix(facts, factContributorDeaths+","+factContributorIDs) {
		t.Errorf("%s = %q, want the deaths and then the ids", libraryFactsVariable, facts)
	}
	if !slices.ContainsFunc(container.Env, func(env EnvVar) bool { return env.Name == tmdbTokenVariable }) {
		t.Errorf("env = %+v, want TMDb's key", container.Env)
	}
}

// The end of the day starts one Job where no walk has come, whatever the
// count of the last report says, and the Job that started after it is the
// answer.
func TestTheEndOfTheDayStartsOneJob(t *testing.T) {
	cases := []struct {
		name    string
		sources []string
		asked   time.Duration
		started time.Duration
		gap     int
		want    []string
	}{
		{name: "a day has passed", sources: []string{"tmdb", "wikidata"}, asked: 25 * time.Hour, started: 25 * time.Hour,
			want: []string{contributorsContainerName}},
		{name: "a day has passed, and a Job ran since", sources: []string{"tmdb", "wikidata"},
			asked: 25 * time.Hour, started: 30 * time.Minute, gap: 1},
		{name: "inside the day", sources: []string{"tmdb", "wikidata"}, asked: 23 * time.Hour, started: 23 * time.Hour},
		{name: "inside the day, with an old count", sources: []string{"tmdb", "wikidata"},
			asked: 2 * time.Hour, started: 2 * time.Hour, gap: 1},
		{name: "no Wikidata", sources: []string{"tmdb"}, asked: 25 * time.Hour, started: 25 * time.Hour, gap: 1},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			library, providers := mourningLibrary(one.sources...)
			started := testNow.Add(-one.started - time.Minute)
			report := &libraryReport{
				Gaps:           map[string]int{factContributorDeaths: one.gap},
				OldestAttempts: map[string]time.Time{factContributorDeaths: testNow.Add(-one.asked)},
				Runs: []libraryRun{{Worker: workerEnrich, Job: "last", Started: started,
					Finished: started.Add(5 * time.Minute)}},
			}

			var names []string
			for _, phase := range gapPhases(library, report, providers, servedPhases(library, providers), testNow) {
				names = append(names, phase.name)
			}

			if !slices.Equal(names, one.want) {
				t.Errorf("phases = %v, want %v", names, one.want)
			}
		})
	}
}

// The gap that waits for its day leaves a Library Idle, and a Library that
// never asks has no such gap.
func TestTheDailyGapKeepsNoLibraryEnriching(t *testing.T) {
	cases := []struct {
		name    string
		sources []string
		want    map[string]int
	}{
		{name: "both sources", sources: []string{"tmdb", "wikidata"}, want: map[string]int{factProbe: 0, factContributorDeaths: 1}},
		{name: "TMDb alone", sources: []string{"tmdb"}, want: map[string]int{factProbe: 0}},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			library, providers := mourningLibrary(one.sources...)
			counted := &libraryReport{Titles: 4, Runs: walkedRuns(testNow), Gaps: map[string]int{factProbe: 0, factContributorDeaths: 1}}
			seen := scanning()
			seen.report = reportFor(library, counted, providers)

			status := deriveLibraryStatus(library, seen, testNow)

			if status.Phase != phaseIdle || !maps.Equal(status.Gaps, one.want) {
				t.Errorf("phase = %s, gaps = %v, want %s and %v", status.Phase, status.Gaps, phaseIdle, one.want)
			}
			if len(counted.Gaps) != 2 {
				t.Errorf("the reporter's own counts = %v, want them left alone", counted.Gaps)
			}
		})
	}
}
