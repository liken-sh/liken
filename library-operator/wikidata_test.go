package main

// What these tests read: the one request for every class, the copy that
// answers for a week, and what a run does when the service does not answer.

import (
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

// The query service, answering with one film for every class, one more for
// the Christmas films, and a person among them.
type fakeWikidata struct {
	status   int
	classes  int
	requests []*http.Request
}

func (f *fakeWikidata) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.requests = append(f.requests, r)
	if f.status != 0 {
		w.WriteHeader(f.status)
		return
	}
	var rows []string
	for at, class := range wikidataClasses[:f.classes] {
		ids := fmt.Sprintf("tt80000%02d", at)
		if class.tag == "christmas film" {
			ids += " nm0000001 tt9000001"
		}
		rows = append(rows, fmt.Sprintf(`{"class":{"type":"uri","value":"http://www.wikidata.org/entity/%s"},`+
			`"ids":{"type":"literal","value":"%s"}}`, class.id, ids))
	}
	fmt.Fprintf(w, `{"head":{"vars":["class","ids"]},"results":{"bindings":[%s]}}`, strings.Join(rows, ","))
}

// The lists of one container over the service and one cache directory.
type wikidataRig struct {
	fake  *fakeWikidata
	lists func() *wikidataLists
	log   *strings.Builder
}

func newWikidataRig(t *testing.T, cache string) wikidataRig {
	t.Helper()
	fake := &fakeWikidata{classes: len(wikidataClasses)}
	server := apiservertest.Start(t, fake)
	log := &strings.Builder{}
	return wikidataRig{fake: fake, log: log, lists: func() *wikidataLists {
		return newWikidataLists(apiservertest.Host, server, cache, newVolumeWriter("movies-enrich"),
			func(format string, values ...any) { fmt.Fprintf(log, format+"\n", values...) })
	}}
}

func TestOneRequestNamesTheClassesAndNoTitle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newWikidataRig(t, "")
		lists := rig.lists()

		film, err := lists.tagsOf(t.Context(), "tt9000001")
		if err != nil || !slices.Equal(film, []string{"christmas film"}) {
			t.Errorf("tags = %v, %v, want the one class of the film", film, err)
		}
		other, err := lists.tagsOf(t.Context(), "tt9000002")
		if err != nil || len(other) != 0 {
			t.Errorf("tags = %v, %v, want none for a film in no class", other, err)
		}

		if len(rig.fake.requests) != 1 {
			t.Fatalf("requests = %d, want one for both titles", len(rig.fake.requests))
		}
		request := rig.fake.requests[0]
		if query := request.URL.Query().Get("query"); strings.Contains(query, "tt9") || !strings.Contains(query, "wd:Q28026639") {
			t.Errorf("query = %q, want the classes and no id of a title", query)
		}
		if agent := request.Header.Get("User-Agent"); agent != wikidataUserAgent {
			t.Errorf("User-Agent = %q, want %q", agent, wikidataUserAgent)
		}
	})
}

func TestTheCopyAnswersForAWeek(t *testing.T) {
	cases := []struct {
		name     string
		later    time.Duration
		status   int
		classes  int
		requests int
		log      string
	}{
		{name: "the next day", later: 24 * time.Hour, classes: len(wikidataClasses), requests: 1},
		{name: "after a week", later: 8 * 24 * time.Hour, classes: len(wikidataClasses), requests: 2},
		{name: "after a week, with the service down", later: 8 * 24 * time.Hour, status: http.StatusBadGateway,
			requests: 2, log: "so this run uses the copy of 2000-01-01"},
		{name: "after a week, with an answer that lost its classes", later: 8 * 24 * time.Hour, classes: 3,
			requests: 2, log: "the answer has members for 3 of 22 classes"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			cache := t.TempDir()
			synctest.Test(t, func(t *testing.T) {
				rig := newWikidataRig(t, cache)
				if _, err := rig.lists().tagsOf(t.Context(), "tt9000001"); err != nil {
					t.Fatal(err)
				}
				time.Sleep(test.later)
				rig.fake.status, rig.fake.classes = test.status, test.classes

				tags, err := rig.lists().tagsOf(t.Context(), "tt9000001")

				if err != nil || !slices.Equal(tags, []string{"christmas film"}) {
					t.Errorf("tags = %v, %v, want the class of the film", tags, err)
				}
				if len(rig.fake.requests) != test.requests {
					t.Errorf("requests = %d, want %d", len(rig.fake.requests), test.requests)
				}
				if !strings.Contains(rig.log.String(), test.log) {
					t.Errorf("log = %q, want %q", rig.log, test.log)
				}
			})
		})
	}
}

// A class that comes back empty keeps the members of the copy, in this run and
// in the copy it writes for the next.
func TestAnEmptyClassKeepsTheMembersOfTheCopy(t *testing.T) {
	cache := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		rig := newWikidataRig(t, cache)
		last := fmt.Sprintf("tt80000%02d", len(wikidataClasses)-1)
		want := []string{wikidataClasses[len(wikidataClasses)-1].tag}
		if _, err := rig.lists().tagsOf(t.Context(), last); err != nil {
			t.Fatal(err)
		}
		time.Sleep(8 * 24 * time.Hour)
		rig.fake.classes = len(wikidataClasses) / 2

		for _, run := range []string{"the run that asked", "the run after it"} {
			tags, err := rig.lists().tagsOf(t.Context(), last)
			if err != nil || !slices.Equal(tags, want) {
				t.Errorf("tags of %s = %v, %v, want %v", run, tags, err, want)
			}
		}
		if len(rig.fake.requests) != 2 || !strings.Contains(rig.log.String(), "has no member for") {
			t.Errorf("%d requests and the log %q, want 2 and the empty classes", len(rig.fake.requests), rig.log)
		}
	})
}

// A node whose clock was wrong dated the copy ten years ahead.
func TestACopyFromTheFutureIsOld(t *testing.T) {
	cache := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		rig := newWikidataRig(t, cache)
		if _, err := rig.lists().tagsOf(t.Context(), "tt9000001"); err != nil {
			t.Fatal(err)
		}
		copyPath := filepath.Join(cache, classCopyName)
		writeFile(t, copyPath, strings.Replace(readFileString(t, copyPath), `"asked":"2000-`, `"asked":"2010-`, 1))

		if _, err := rig.lists().tagsOf(t.Context(), "tt9000001"); err != nil {
			t.Fatal(err)
		}

		if len(rig.fake.requests) != 2 {
			t.Errorf("requests = %d, want a second one", len(rig.fake.requests))
		}
	})
}

// With no copy to use, the run logs the failure once and asks no more.
func TestAServiceThatIsDownIsAskedOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newWikidataRig(t, "")
		rig.fake.status = http.StatusServiceUnavailable
		lists := rig.lists()
		for _, id := range []string{"tt9000001", "tt9000002"} {
			if _, err := lists.tagsOf(t.Context(), id); !answeredWith(err, http.StatusServiceUnavailable) {
				t.Errorf("error = %v, want the 503", err)
			}
		}
		if len(rig.fake.requests) != 1 || strings.Count(rig.log.String(), "\n") != 1 {
			t.Errorf("%d requests and the log %q, want one of each", len(rig.fake.requests), rig.log)
		}
	})
}

func TestACacheThatTakesNoWriteIsLogged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newWikidataRig(t, "/does/not/exist")
		tags, err := rig.lists().tagsOf(t.Context(), "tt9000001")
		if err != nil || len(tags) != 1 {
			t.Errorf("tags = %v, %v, want the answer whatever the cache", tags, err)
		}
		if !strings.Contains(rig.log.String(), "could not keep a copy of the classes of Wikidata") {
			t.Errorf("log = %q, want the write that failed", rig.log)
		}
	})
}

// The check asks the smallest question the service answers, and stands a claim
// for the copy on a per-node class.
func TestTheCheckOfAWikidataProvider(t *testing.T) {
	cluster := newFakeCluster()
	seedStorageClass(cluster, "per-node", perNodeProvisioner)
	provider := seedIMDbProvider(cluster, "wikidata")
	provider.Spec = MetadataProviderSpec{Wikidata: &ProviderWikidata{}}
	server := newDatasetServer(t, testNow)
	var asked url.Values
	server.replace(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.Query()
		fmt.Fprint(w, `{"head":{},"boolean":true}`)
	}))
	operator := datasetOperator(t, cluster, server)
	operator.providerBases[providerBlockWikidata] = server.URL

	operator.checkProviders(t.Context(), []MetadataProvider{*provider}, testNow)

	written := cluster.heldProvider("wikidata")
	if !written.ready() || !written.cached() || !slices.Equal(written.Status.Facts, []string{factKeywords, factContributorDeaths}) {
		t.Errorf("status = %+v, want Ready and Cached with the block's two facts", written.Status)
	}
	if asked.Get("query") != "ASK{}" {
		t.Errorf("the check asked %v, want ASK{}", asked)
	}
	claim := cluster.heldClaim("wikidata-datasets")
	if claim == nil || claim.Spec.Resources.Requests["storage"] != wikidataClaimSize {
		t.Errorf("claim = %+v, want one of %s", claim, wikidataClaimSize)
	}
}
