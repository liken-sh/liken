package main

// wikidata.go reads which films and series Wikidata puts in a class, such as
// "Christmas film" or "heist film". It asks for whole classes in one request
// and looks a title up in the answer, so no request says what a library
// holds. The answer is a map of IMDb ids, about 120 KB for the whole list in
// December 2026.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	wikidataAPIBase  = "https://query.wikidata.org"
	wikidataPath     = "/sparql"
	wikidataPace     = 5 * time.Second
	wikidataAskQuery = "?format=json&query=ASK%7B%7D"
)

// Wikimedia's policy asks every client to name itself, with its version and a
// place to reach its authors, and it can block one that does not. The name
// says nothing about who runs the program.
var wikidataUserAgent = "library-operator/" + version + " (https://liken.sh)"

func authorizeWikidata(request *http.Request, _ string) {
	request.Header.Set("User-Agent", wikidataUserAgent)
}

// One class of Wikidata, and the tag the fact writes for a member: the
// class's own English label in lower case, as TMDb writes its keywords.
type wikidataClass struct {
	id  string
	tag string
}

var wikidataClasses = []wikidataClass{
	{"Q28026639", "christmas film"},
	{"Q116918819", "halloween film"},
	{"Q496523", "heist film"},
	{"Q2421031", "neo-noir"},
	{"Q174526", "cyberpunk"},
	{"Q224700", "comedy horror"},
	{"Q1341051", "post-apocalyptic film"},
	{"Q20443008", "dystopian film"},
	{"Q2297927", "spy film"},
	{"Q2137852", "vampire film"},
	{"Q3072049", "zombie film"},
	{"Q853630", "slasher film"},
	{"Q1065444", "kaiju"},
	{"Q846544", "disaster film"},
	{"Q628165", "road movie"},
	{"Q1033891", "martial arts film"},
	{"Q468478", "space opera"},
	{"Q130130466", "sword and sorcery film"},
	{"Q7444356", "gangster film"},
	{"Q4984974", "buddy cop film"},
	{"Q459435", "mockumentary"},
	{"Q222639", "swashbuckler film"},
}

// The one request: every work whose genre (P136) is one of the classes, by its
// IMDb id (P345), as one row for each class.
func wikidataQuery() string {
	var ids strings.Builder
	for _, class := range wikidataClasses {
		ids.WriteString(" wd:" + class.id)
	}
	return `SELECT ?class (GROUP_CONCAT(DISTINCT ?id; separator=" ") AS ?ids) WHERE { ` +
		`VALUES ?class {` + ids.String() + ` } ?work wdt:P136 ?class ; wdt:P345 ?id } GROUP BY ?class`
}

// The members of each class, by the class's id on Wikidata, as IMDb ids.
type classMembers map[string][]string

// classCopy is the file the cache holds. The query service sends no ETag and
// no Last-Modified time, so the age of the copy says when to ask again.
type classCopy struct {
	Query   string       `json:"query"`
	Asked   time.Time    `json:"asked"`
	Members classMembers `json:"members"`
}

const classCopyName = "classes.json"

// How long a copy answers before the next run asks again. Wikidata's classes
// change by a few films a week.
const classCopyAge = 7 * 24 * time.Hour

// wikidataLists reads the classes once for a container, whichever title asks
// first, and answers every title from memory.
type wikidataLists struct {
	requests providerRequests
	// The directory of the cache, or empty where the container mounts none.
	cache  string
	writer *volumeWriter
	logf   func(string, ...any)

	once  sync.Once
	tags  map[string][]string
	asked error
}

func newWikidataLists(base string, transport http.RoundTripper, cache string, writer *volumeWriter,
	logf func(string, ...any)) *wikidataLists {
	return &wikidataLists{cache: cache, writer: writer, logf: logf,
		requests: newProviderRequests(providerBlockWikidata, base, transport,
			func(request *http.Request) { authorizeWikidata(request, "") })}
}

// tagsOf answers the tags of one IMDb id, or the error that kept the classes
// from being read.
func (w *wikidataLists) tagsOf(ctx context.Context, imdb string) ([]string, error) {
	w.once.Do(func() {
		members, err := w.members(ctx)
		if err != nil {
			w.asked = err
			w.logf("could not read the classes of Wikidata, so this run asks no more about them: %v", err)
			return
		}
		w.tags = map[string][]string{}
		for _, class := range wikidataClasses {
			for _, id := range members[class.id] {
				w.tags[id] = append(w.tags[id], class.tag)
			}
		}
	})
	return w.tags[imdb], w.asked
}

// members reads the cache, asks where the copy is old or answers another
// query, and uses an old copy where the service does not answer.
func (w *wikidataLists) members(ctx context.Context) (classMembers, error) {
	sum := sha256.Sum256([]byte(wikidataQuery()))
	query := hex.EncodeToString(sum[:8])
	held, cached := w.readCopy()
	// A copy from the future was written by a node whose clock was wrong, and
	// its age says nothing.
	age := time.Since(held.Asked)
	if cached && held.Query == query && age >= 0 && age < classCopyAge {
		return held.Members, nil
	}
	members, err := w.ask(ctx)
	if err != nil {
		if cached {
			w.logf("could not ask Wikidata for its classes, so this run uses the copy of %s: %v",
				held.Asked.Format(time.DateOnly), err)
			return held.Members, nil
		}
		return nil, err
	}
	if cached {
		w.keepClasses(members, held.Members)
	}
	w.writeCopy(classCopy{Query: query, Asked: time.Now().UTC(), Members: members})
	return members, nil
}

// keepClasses fills each class that the answer has no member of from the copy.
// None of the classes is small enough to lose every film in a week, so an
// empty one is a fault of the service or an edit on Wikidata that someone will
// repair, and believing it would take the tag off every title.
func (w *wikidataLists) keepClasses(members, held classMembers) {
	for _, class := range wikidataClasses {
		if len(members[class.id]) == 0 && len(held[class.id]) > 0 {
			members[class.id] = held[class.id]
			w.logf("the answer of Wikidata has no member for %s (%s), so this run keeps the copy's",
				class.id, class.tag)
		}
	}
}

func (w *wikidataLists) ask(ctx context.Context) (classMembers, error) {
	var answer struct {
		Results struct {
			Bindings []struct {
				Class struct {
					Value string `json:"value"`
				} `json:"class"`
				IDs struct {
					Value string `json:"value"`
				} `json:"ids"`
			} `json:"bindings"`
		} `json:"results"`
	}
	query := url.Values{"format": {"json"}, "query": {wikidataQuery()}}
	if err := w.requests.get(ctx, wikidataPath, query, &answer); err != nil {
		return nil, err
	}
	members := classMembers{}
	for _, row := range answer.Results.Bindings {
		for _, id := range strings.Fields(row.IDs.Value) {
			// A person can be in a genre too, and their id starts with nm.
			if strings.HasPrefix(id, "tt") {
				class := path.Base(row.Class.Value)
				members[class] = append(members[class], id)
			}
		}
	}
	// An answer with most of its classes empty is a fault of the service.
	// keepClasses takes care of a few empty ones.
	if len(members) < len(wikidataClasses)/2 {
		return nil, fmt.Errorf("%s %s: the answer has members for %d of %d classes",
			providerBlockWikidata, wikidataPath, len(members), len(wikidataClasses))
	}
	return members, nil
}

func (w *wikidataLists) readCopy() (classCopy, bool) {
	if w.cache == "" {
		return classCopy{}, false
	}
	data, err := os.ReadFile(filepath.Join(w.cache, classCopyName))
	if err != nil {
		return classCopy{}, false
	}
	var held classCopy
	if err := json.Unmarshal(data, &held); err != nil || len(held.Members) == 0 {
		return classCopy{}, false
	}
	return held, true
}

// A cache that takes no write costs the next run one request, so it is logged
// and the run goes on.
func (w *wikidataLists) writeCopy(held classCopy) {
	if w.cache == "" {
		return
	}
	// A map of strings and a time always encode.
	data, _ := json.Marshal(held)
	if err := w.writer.write(filepath.Join(w.cache, classCopyName), data); err != nil {
		w.logf("could not keep a copy of the classes of Wikidata: %v", err)
	}
}
