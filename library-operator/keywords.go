package main

// keywords.go is the keywords fact: what a movie or a series is about, in the
// words of TMDb's keywords and of the classes Wikidata puts it in. Kodi and
// Jellyfin call them tags, so the fact writes <tag> elements in the .nfo
// file, and the walk scores the title's themes from them. Every source is
// asked and the answer is the union.
//
// Other programs and people write tags too, so this fact does not own the
// whole group as the other nfo facts own theirs. It adds a tag that is not
// there, takes out only a tag that it wrote and no source gives any more, and
// leaves every other byte.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// One provider of keywords. A title with no id that the provider asks by
// answers errNoKeywordID.
type keywordAnswerer interface {
	providerBlock() string
	keywords(ctx context.Context, title titleRef) ([]string, error)
}

// The provider was not asked, because the title has no id for it. That is no
// failure, and it says nothing about the title's keywords.
var errNoKeywordID = errors.New("the title has no id for the provider")

// The answer of one provider for one title.
type keywordAnswer struct {
	block string
	names []string
	err   error
}

type tmdbKeywordAnswerer struct{ client *tmdbClient }

func (a tmdbKeywordAnswerer) providerBlock() string { return providerBlockTMDb }

// TMDb names the list "keywords" for a movie and "results" for a series. The
// call is its own request, and not an append_to_response of the details call,
// because each fact has its own gap: a title that needs its keywords usually
// has its overview already.
func (a tmdbKeywordAnswerer) keywords(ctx context.Context, title titleRef) ([]string, error) {
	id, err := strconv.Atoi(title.ids[providerBlockTMDb])
	if err != nil || id <= 0 {
		return nil, errNoKeywordID
	}
	type named struct {
		Name string `json:"name"`
	}
	var answer struct {
		Keywords []named `json:"keywords"`
		Results  []named `json:"results"`
	}
	if err := a.client.get(ctx, tmdbTitlePath(title.kind, id)+"/keywords", nil, &answer); err != nil {
		return nil, err
	}
	var names []string
	for _, keyword := range append(answer.Keywords, answer.Results...) {
		names = append(names, keyword.Name)
	}
	return names, nil
}

type wikidataKeywordAnswerer struct{ lists *wikidataLists }

func (a wikidataKeywordAnswerer) providerBlock() string { return providerBlockWikidata }

func (a wikidataKeywordAnswerer) keywords(ctx context.Context, title titleRef) ([]string, error) {
	id := title.ids["imdb"]
	if id == "" {
		return nil, errNoKeywordID
	}
	return a.lists.tagsOf(ctx, id)
}

// The answerers of the container, in the order of the Library's sources. The
// variable names the blocks that serve this fact, because the container
// serves other facts from other blocks.
func (e *enricher) keywordAnswerers() []keywordAnswerer {
	return answerersOf(commaNames(os.Getenv(keywordSourcesVariable)), os.Getenv,
		map[string]func(base, token string) keywordAnswerer{
			providerBlockTMDb: func(base, token string) keywordAnswerer {
				client := newTMDbClient(base, token, e.providerTransport)
				client.recordTo(e.tallies)
				return tmdbKeywordAnswerer{client}
			},
			providerBlockWikidata: func(base, _ string) keywordAnswerer {
				lists := newWikidataLists(base, e.providerTransport, os.Getenv(wikidataCacheVariable), e.writer, e.logf)
				lists.requests.recordTo(e.tallies)
				return wikidataKeywordAnswerer{lists}
			},
		})
}

// The fact's run. The answerers are kept for the container, so the classes of
// Wikidata are read once.
func (e *enricher) keywordsFact(ctx context.Context) error {
	if e.keywordSources == nil {
		e.keywordSources = e.keywordAnswerers()
	}
	if len(e.keywordSources) == 0 {
		return fmt.Errorf("no source of the %s fact reached this container: name a Ready MetadataProvider "+
			"that serves it in spec.sources of the Library", factKeywords)
	}
	ids, err := e.gaps(ctx, factKeywords, time.Now().UTC())
	if err != nil {
		return err
	}
	written := 0
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return err
		}
		item, held, err := e.catalog.identityItem(ctx, e.library, id)
		if err != nil {
			return err
		}
		if held && e.inScope(item.path) && e.keywordsOfTitle(ctx, item) {
			written++
		}
	}
	e.logf("found the %s of %d of the %d titles the gap held", factKeywords, written, len(ids))
	return nil
}

// A document with no root element is one that another program is writing at
// this moment. It says nothing about the title, so the fact leaves it alone
// and the title is asked about again after the error window.
var errNFOWithoutRoot = errors.New("the .nfo file has no root element")

// takesTags tries an edit on a document. A file that takes none is no reason
// to ask a source, whose answer would have nowhere to go.
func takesTags(document []byte) error {
	if !hasRootElement(document) {
		return errNFOWithoutRoot
	}
	_, err := editTags(document, []string{"liken"}, nil)
	return err
}

// One title: the .nfo file is read, every source is asked, the tags are
// written, and the ledger says where each came from. It answers whether a
// source gave a keyword.
func (e *enricher) keywordsOfTitle(ctx context.Context, item identityItem) bool {
	folder := filepath.Join(e.root, item.path)
	nfoPath, _ := identityNFO(e.kind, folder)
	document, err := os.ReadFile(nfoPath)
	if err == nil {
		err = takesTags(document)
	}
	if err != nil {
		e.logf("could not read or edit the .nfo file of %s: %v", opaqueID(item.id), err)
		e.recordKeywords(folder, nil, attemptError, nil)
		return false
	}
	title := titleRef{kind: e.kind, ids: nfoIDs(document)}
	var answers []keywordAnswer
	for _, source := range e.keywordSources {
		names, err := source.keywords(ctx, title)
		answers = append(answers, keywordAnswer{block: source.providerBlock(), names: names, err: err})
		if err != nil && !errors.Is(err, errNoKeywordID) && source.providerBlock() != providerBlockWikidata {
			e.logf("could not ask for the %s of %s: %v", factKeywords, opaqueID(item.id), err)
		}
	}
	result, blocks := keywordsResult(answers)
	switch result {
	case "":
		// Wikidata was the only source and did not answer. An error attempt on
		// every title would write a ledger in every folder to say so once, so
		// the titles keep their gap for the next run.
		return false
	case attemptError:
		e.recordKeywords(folder, nil, result, blocks)
		return false
	}
	entries, err := e.writeTags(folder, nfoPath, answers)
	if err != nil {
		e.logf("could not write the %s of %s: %v", factKeywords, opaqueID(item.id), err)
		e.recordKeywords(folder, nil, attemptError, blocks)
		return false
	}
	e.recordKeywords(folder, entries, result, blocks)
	return len(entries) > 0
}

// What the answers of one title record, and the blocks that gave a keyword.
func keywordsResult(answers []keywordAnswer) (string, providerNames) {
	var gave providerNames
	answered, failed, unread := 0, 0, 0
	for _, answer := range answers {
		switch {
		case errors.Is(answer.err, errNoKeywordID):
		case answer.err != nil && answer.block == providerBlockWikidata:
			unread++
		case answer.err != nil:
			failed++
		default:
			answered++
			if len(answer.names) > 0 {
				gave = append(gave, answer.block)
			}
		}
	}
	switch {
	case answered == 0 && failed == 0 && unread > 0:
		return "", nil
	case answered == 0 && failed > 0:
		return attemptError, nil
	case failed+unread > 0:
		return attemptPartial, gave
	case len(gave) > 0:
		return attemptFound, gave
	}
	return attemptNothing, nil
}

// writeTags merges the answers with the ledger and the tags of the .nfo file
// under the file's lock, and writes the file only where a tag changes. The
// ledger names those tags first, as pending. A run that ends between the two
// writes would otherwise leave tags in the .nfo file that nothing says are the
// fact's own, or blame a person for a tag that the fact took out.
func (e *enricher) writeTags(folder, nfoPath string, answers []keywordAnswer) ([]keywordEntry, error) {
	release, err := lockNFO(e.writer.locks, nfoPath)
	if err != nil {
		return nil, err
	}
	defer release()
	var entries []keywordEntry
	_, err = e.writer.update(nfoPath, func(document []byte) ([]byte, error) {
		if !hasRootElement(document) {
			return nil, errNFOWithoutRoot
		}
		ledger, err := readLikenLedger(folder, factKeywords)
		if err != nil {
			return nil, err
		}
		tags, err := nfoTags(document)
		if err != nil {
			return nil, err
		}
		merge := mergeKeywords(ledger.Keywords, tags, answers)
		entries = merge.entries
		if len(merge.add) == 0 && len(merge.drop) == 0 {
			return nil, nil
		}
		edited, err := editTags(document, merge.add, merge.drop)
		if err != nil {
			return nil, err
		}
		return edited, e.writer.updateLikenLedger(folder, factKeywords, func(ledger *likenLedger) {
			ledger.Keywords = merge.pending(ledger.Keywords)
		})
	})
	return entries, err
}

// A list of nil leaves the ledger's own list as it is, because an ask that
// failed says nothing about the keywords the last one found.
func (e *enricher) recordKeywords(folder string, entries []keywordEntry, result string, names providerNames) {
	e.tallies.add(tallyAttempts, 1, "fact", factKeywords, "result", result)
	err := e.writer.updateLikenLedger(folder, factKeywords, func(ledger *likenLedger) {
		if result != attemptError {
			ledger.Keywords = entries
		}
		ledger.noteAttempt(likenAttempt{Path: likenSelfPath, At: time.Now().UTC(), Result: result, Provider: names})
	})
	if err != nil {
		e.logf("could not record the %s of %s: %v", factKeywords, e.named(folder), err)
		return
	}
	e.writeRows(factKeywords, folder, result != attemptError)
}

// The merge of one title: the ledger's new list, and the tags to add to the
// .nfo file and to take out of it.
type keywordMerge struct {
	entries   []keywordEntry
	add, drop []string
}

// pending is the ledger's list from before the merge, with a mark on each tag
// that the fact is about to write or to take out. The rest of the merge waits
// for the .nfo file.
func (m keywordMerge) pending(held []keywordEntry) []keywordEntry {
	held = slices.Clone(held)
	for _, name := range m.add {
		entry, _ := keywordAt(m.entries, name)
		entry.Pending = true
		held = slices.DeleteFunc(held, func(before keywordEntry) bool { return strings.EqualFold(before.Name, name) })
		held = append(held, entry)
	}
	for at := range held {
		if slices.Contains(m.drop, held[at].Name) {
			held[at].Pending = true
		}
	}
	return held
}

// mergeKeywords is the fact's whole rule. Only a source that answered can take
// back what the ledger says it gave before.
func mergeKeywords(held []keywordEntry, tags []string, answers []keywordAnswer) keywordMerge {
	entries := namedKeywords(held, answers)
	merge := keywordMerge{}
	for _, entry := range entries {
		before, known := keywordAt(held, entry.Name)
		present := hasTag(tags, entry.Name)
		if known {
			// The .nfo file has the spelling the fact wrote, whatever the
			// source says now.
			entry.Name, entry.Existing, entry.Removed = before.Name, before.Existing, before.Removed
		}
		switch {
		case present && (!known || before.Removed):
			entry.Existing, entry.Removed = true, false
		case present || before.Removed:
		case !known || before.Pending || keywordsRewritten(tags, held, before):
			entry.Existing = false
			merge.add = append(merge.add, entry.Name)
		default:
			entry.Removed = true
		}
		merge.entries = append(merge.entries, entry)
	}
	for _, before := range held {
		_, still := keywordAt(entries, before.Name)
		switch {
		case still || before.Existing:
		case before.Removed:
			// The source can give the keyword again later, and the person
			// still doesn't want the tag. A tag they put back is theirs.
			if !hasTag(tags, before.Name) {
				merge.entries = append(merge.entries, before)
			}
		case slices.Contains(tags, before.Name):
			merge.drop = append(merge.drop, before.Name)
		}
	}
	return merge
}

// The union of the answers, each name once with the blocks that gave it, in
// the order of the sources, and then what the ledger holds from every block
// that gave no answer: one that failed, one the title has no id for, and one
// whose provider is not Ready, which is not among the answers at all. Two
// spellings that differ only in case are one keyword.
func namedKeywords(held []keywordEntry, answers []keywordAnswer) []keywordEntry {
	var entries []keywordEntry
	give := func(name, block string) {
		if name = keywordText(name); name == "" {
			return
		}
		at := slices.IndexFunc(entries, func(entry keywordEntry) bool { return strings.EqualFold(entry.Name, name) })
		if at < 0 {
			at = len(entries)
			entries = append(entries, keywordEntry{Name: name})
		}
		if !slices.Contains(entries[at].Provider, block) {
			entries[at].Provider = append(entries[at].Provider, block)
		}
	}
	answered := map[string]bool{}
	for _, answer := range answers {
		if answer.err != nil {
			continue
		}
		answered[answer.block] = true
		for _, name := range answer.names {
			give(name, answer.block)
		}
	}
	for _, before := range held {
		for _, block := range before.Provider {
			if !answered[block] {
				give(before.Name, block)
			}
		}
	}
	return entries
}

// A keyword as one line of text. A control character has no form in XML 1.0,
// and one of them in the .nfo file makes the whole file unreadable.
func keywordText(name string) string {
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\uFFFE' || r == '\uFFFF' {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(name, ""))
	return strings.Join(strings.Fields(name), " ")
}

func keywordAt(entries []keywordEntry, name string) (keywordEntry, bool) {
	at := slices.IndexFunc(entries, func(entry keywordEntry) bool { return strings.EqualFold(entry.Name, name) })
	if at < 0 {
		return keywordEntry{}, false
	}
	return entries[at], true
}

// The gap: every movie and series with a provider id and no attempt inside
// its window. No condition says that a title is filled, because people add
// keywords and classes to a title for years, so a found answer is asked for
// again after the window as well.
func keywordsGapQuery() string {
	return `SELECT id FROM (` +
		`SELECT library, id FROM movies WHERE id NOT LIKE 'movie:path:%' ` +
		`UNION ALL SELECT library, id FROM series WHERE id NOT LIKE 'series:path:%') AS items ` +
		`WHERE library = ?1 AND ` + gapClause(factKeywords, "id", `1`)
}
