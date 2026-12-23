package main

// attempts.go is the attempts table's Go side: the row, the writes, and how
// the scanner lifts a folder's .liken files into the rows the gap queries
// read. The rows are derived from the volume, so a lost catalog gets them
// back on the next walk.

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// The column of the attempts table that holds the fact. Corrosion applies the
// difference between the schema file and the database on every start. It adds
// tables, columns, and indexes, and it refuses to remove a column. This
// column is also part of the primary key, and Corrosion refuses to add a
// primary key column to a table that exists. So the column keeps the name it
// was created with, every Go name is fact, and this constant is the one place
// the two meet.
const attemptFactColumn = "concern"

// One enricher's last attempt at one item, as the attempts table holds it.
// For a file fact the item is the file's path under the library root.
type attemptRow struct {
	Library string
	Item    string
	Fact    string
	At      int64
	Result  string
	// The provider block that answered, empty for a fact that asks no provider.
	// A set fact joins the blocks it took the union of with commas.
	Provider string
	// The Last-Modified time, in Unix seconds, of the dataset file that answered
	// the attempt, and 0 where no dataset file answered it.
	DatasetModified int64
}

// One attempts row, by the two key columns that follow the library.
type attemptKey struct {
	Item string
	Fact string
}

// A repeat write updates the row in place, because one item and one fact
// hold one attempt, the latest. The update names no key column, so the row's
// identity never moves.
func (c *Catalog) UpsertAttempts(ctx context.Context, rows []attemptRow) (int, error) {
	statements := make([]statement, len(rows))
	for i, row := range rows {
		statements[i] = statement{
			sql: `INSERT INTO attempts (library, item, ` + attemptFactColumn + `, at, result, provider, dataset_modified) ` +
				`VALUES (?, ?, ?, ?, ?, ?, ?) ` +
				`ON CONFLICT (library, item, ` + attemptFactColumn + `) DO UPDATE SET at = excluded.at, ` +
				`result = excluded.result, provider = excluded.provider, dataset_modified = excluded.dataset_modified`,
			params: []any{row.Library, row.Item, row.Fact, row.At, row.Result, row.Provider, row.DatasetModified},
		}
	}
	return c.apply(ctx, statements)
}

// The delete names all three key columns, as the link table's delete does, so
// a sweep takes exactly the rows it marked.
func (c *Catalog) DeleteAttempts(ctx context.Context, library string, keys []attemptKey) (int, error) {
	statements := make([]statement, len(keys))
	for i, key := range keys {
		statements[i] = statement{
			sql:    `DELETE FROM attempts WHERE library = ? AND item = ? AND ` + attemptFactColumn + ` = ?`,
			params: []any{library, key.Item, key.Fact},
		}
	}
	return c.apply(ctx, statements)
}

// The two key columns travel as one string through a sweep, joined by a
// separator no path or id holds, so the sweep's mark table keeps one column
// for every table it covers.
func attemptKeys(keys []string) []attemptKey {
	out := make([]attemptKey, len(keys))
	for i, key := range keys {
		item, fact, _ := strings.Cut(key, linkKeySeparator)
		out[i] = attemptKey{Item: item, Fact: fact}
	}
	return out
}

func attemptSeenKey(row attemptRow) string {
	return row.Item + linkKeySeparator + row.Fact
}

// Reads the attempts this library holds that the current epoch did not mark,
// one bounded batch, with the two key columns joined the way the mark joined
// them.
func attemptPruneSQL() string {
	return `SELECT item || char(31) || ` + attemptFactColumn + ` FROM attempts` +
		` WHERE library = ?` +
		` AND ` + unmarkedClause(seenAttempt, `item || char(31) || `+attemptFactColumn) +
		` LIMIT ?`
}

// How a rescan reaches one folder's attempts: a file fact keys on a path
// under the folder, and an item fact keys on the id of an item the folder
// holds.
func scopedAttemptPruneSQL() string {
	scope := func(table string) string {
		return `SELECT id FROM ` + table + ` WHERE library = ? AND ` + pathScopeClause("path")
	}
	return `SELECT item || char(31) || ` + attemptFactColumn + ` FROM attempts` +
		` WHERE library = ?` +
		` AND ` + unmarkedClause(seenAttempt, `item || char(31) || `+attemptFactColumn) +
		` AND (` + pathScopeClause("item") +
		` OR item IN (` + scope("movies") + ` UNION ` + scope("series") + ` UNION ` + scope("episodes") + `))` +
		` LIMIT ?`
}

func scopedAttemptPruneParams(library, folder string, epoch int64) []any {
	params := []any{library, epoch}
	params = append(params, pathScopeParams(folder)...)
	for range 3 {
		params = append(params, library)
		params = append(params, pathScopeParams(folder)...)
	}
	return append(params, pruneBatch)
}

// What one folder's .liken directory means to the scanner: which item the
// folder's own entry names, and which item each file under it names.
type likenDir struct {
	root    string
	dir     string
	library string
	item    string
	items   map[string]string
	// The facts whose ledgers this folder can hold. A title folder holds the
	// title's own, which is the list below, and a person's directory holds the
	// three contributor facts and no other.
	facts []string
	// The season mapping each entry of a season fact is due to be asked
	// under. A folder of no series maps nothing.
	shows folderShows
	// Whether the title's .nfo file holds nothing the nfo facts write, and
	// whether the title holds no provider id. A folder that is not a title's
	// own leaves both false (lostnfo.go).
	emptyNFO bool
	unnamed  bool
	// The languages this cluster looks for in the dialogue, and none where it
	// looks for none, as where the Library turns the fact off.
	dialogueLanguages []string
}

// The facts this folder is read for, which is the title list where the caller
// names none.
func (s likenDir) ledgerFacts() []string {
	if s.facts != nil {
		return s.facts
	}
	return likenFacts
}

// The facts the scanner lifts out of a folder. A file fact keys on a
// path, because it works per file, and the identity fact keys on an item
// id, because it works per title.
var likenFacts = []string{factProbe, factArrival, factTrickplay, factIdentity,
	factOverview, factTagline, factCertification,
	factRatingTMDb, factRatingIMDb, factRatingRottenTomatoes, factRatingMetacritic,
	factCredits, factCreditsMove, factAlternateTitles, factKeywords,
	factPoster, factBackdrop, factLogo, factClearart, factBanner,
	factLandscape, factDiscart, factSeasonPoster, factSeasonBanner, factEpisodeThumb,
	factTrailer, factTrailerFile, factMarks, factAppearances, factTitles, factColor, factDialogue}

// The rows one folder's trailer ledger becomes: one per trailer the providers
// hold, keyed on the item its own entry names.
func (s likenDir) trailerRows(entries []trailerEntry) []trailerRow {
	rows := make([]trailerRow, 0, len(entries))
	for _, entry := range entries {
		item := s.itemOf(factTrailer, entry.Path)
		if item == "" || entry.Key == "" {
			continue
		}
		rows = append(rows, trailerRow{
			Library: s.library, Item: item, Provider: entry.Provider, Key: entry.Key,
			Site: entry.Site, URL: entry.URL, Name: entry.Name, Kind: entry.Kind,
			Language: entry.Language, Official: entry.Official, Published: entry.Published,
			Resolution: entry.Resolution, Score: entry.Score, Reason: entry.Reason,
		})
	}
	return rows
}

// The rows one folder's marks ledger becomes: one per span, keyed on the
// file its entry names, numbered in ledger order within each file.
func (s likenDir) markRows(entries []markEntry) []markRow {
	rows := make([]markRow, 0, len(entries))
	ordinals := map[string]int{}
	for _, entry := range entries {
		path := s.itemOf(factMarks, entry.Path)
		if path == "" || entry.Kind == "" {
			continue
		}
		rows = append(rows, markRow{
			Library: s.library, Path: path, Ordinal: ordinals[path],
			Kind: entry.Kind, Start: entry.Start, End: entry.End, Source: entry.Source,
		})
		ordinals[path]++
	}
	return rows
}

// What one folder's .liken files hold as rows: the attempts of every fact,
// and the three lists a fact keeps in its own ledger.
type likenRows struct {
	attempts []attemptRow
	credits  []creditRow
	trailers []trailerRow
	marks    []markRow
	// The alternate titles the folder's ledger holds for its own title.
	alternateTitles []alternateTitle
	// The keywords the folder's ledger holds for its own title.
	keywords []keywordEntry
	// The faceless end of each video the appearances ledger answers for.
	faceless []facelessAnswer
	// The measurements the color ledger holds.
	colors []notedColor
	// The texts the dialogue ledger names.
	dialogue []notedText
	// The videos whose found trickplay attempt predates the current tone
	// mapping.
	earlierTones []string
	// The stale partial files the listing of the .liken directory found.
	stale []string
	// The art files a fact wrote under a season mapping that is no longer the
	// season's, relative to the root.
	reshown []string
	// The facts of the attempts left out because the .nfo file lost what they
	// wrote.
	lost []string
	// The rating ledgers' entries, for the rows the .nfo files lack a score in.
	keptRatings []keptRating
	// The tagline ledger's entry, for the title whose .nfo file has none.
	keptTaglines []keptTagline
}

// Reads every .liken file the folder holds into attempts rows. A folder that
// holds none reads as no rows and not as an error, because most folders hold
// none.
// One pass answers for every kind of row, because the credits ledger, the
// trailer ledger, and the marks ledger are files this pass already opens.
//
// The pass lists the .liken directory once and opens only the ledgers the
// listing names. On a network volume one listing costs less than an open of
// each of the facts' ledgers, most of which a folder does not hold. The same
// listing names the stale partial files a stopped writer left.
func (s likenDir) read(now time.Time) (likenRows, error) {
	held := likenRows{}
	liken := filepath.Join(s.dir, likenDirectory)
	entries, err := os.ReadDir(liken)
	if errors.Is(err, fs.ErrNotExist) {
		return held, nil
	}
	if err != nil {
		return held, err
	}
	listed := make(map[string]bool, len(entries))
	for _, entry := range entries {
		listed[entry.Name()] = true
	}
	held.stale = stalePartialsIn(liken, entries, now)
	for _, directory := range toolRecordsDirectories {
		if listed[directory] {
			held.stale = append(held.stale, staleRecordPartials(liken, directory, now)...)
		}
	}
	for _, fact := range s.ledgerFacts() {
		if !listed[likenLedgerName(fact)] {
			continue
		}
		ledger, err := readLikenLedger(s.dir, fact)
		if err != nil {
			return held, err
		}
		reshown := s.reshownEntries(fact, ledger)
		held.reshown = append(held.reshown, s.reshownOutputs(fact, ledger)...)
		switch fact {
		case factCredits:
			held.credits = append(held.credits, creditRows(s.library, s.item, ledger.Credits)...)
		case factAlternateTitles:
			held.alternateTitles = ledger.AlternateTitles
		case factKeywords:
			held.keywords = ledger.Keywords
		case factTrailer:
			held.trailers = append(held.trailers, s.trailerRows(ledger.Trailers)...)
		case factMarks:
			held.marks = append(held.marks, s.markRows(slices.DeleteFunc(ledger.Marks,
				func(mark markEntry) bool { return reshown[mark.Path] }))...)
		case factDialogue:
			held.dialogue = append(held.dialogue, s.notedTexts(ledger.Dialogue)...)
		case factTrickplay:
			held.earlierTones = append(held.earlierTones, s.earlierTones(ledger)...)
		case factAppearances:
			held.faceless = append(held.faceless, s.facelessAnswers(ledger.Appearances)...)
		case factContributorDeaths:
			held.attempts = append(held.attempts, deathRows(s.library, ledger)...)
		case factColor:
			held.colors = append(held.colors, s.notedColors(ledger.Colors)...)
		}
		held.keptRatings = append(held.keptRatings, s.keptRatings(fact, ledger)...)
		held.keptTaglines = append(held.keptTaglines, s.keptTaglines(fact, ledger)...)
		for _, attempt := range ledger.Attempts {
			item := s.itemOf(fact, attempt.Path)
			if item == "" || attempt.Result == "" || reshown[attempt.Path] {
				continue
			}
			if s.lostAttempt(fact, ledger, attempt) {
				held.lost = append(held.lost, fact)
				continue
			}
			if fact == factDialogue && s.unansweredLanguage(attempt) {
				held.lost = append(held.lost, fact)
				continue
			}
			held.attempts = append(held.attempts, attemptRow{
				Library:         s.library,
				Item:            item,
				Fact:            fact,
				At:              attempt.At.Unix(),
				Result:          attempt.Result,
				Provider:        strings.Join(attempt.Provider, ","),
				DatasetModified: unixOrZero(attempt.DatasetModified),
			})
		}
	}
	return held, nil
}

// A time in Unix seconds, and 0 for the zero time, which the column holds for
// an attempt that no dataset file answered.
func unixOrZero(at time.Time) int64 {
	if at.IsZero() {
		return 0
	}
	return at.Unix()
}

// How an entry's path resolves: a file fact names the file itself, and an
// item fact names the title the folder holds.
func (s likenDir) itemOf(fact, path string) string {
	if _, art := artTypes[fact]; fact == factProbe || fact == factArrival || fact == factTrickplay ||
		fact == factMarks || fact == factAppearances || fact == factTitles || fact == factDialogue || art {
		return relativePath(s.root, filepath.Join(s.dir, path))
	}
	if path == likenSelfPath || path == "" {
		return s.item
	}
	return s.items[path]
}

// A folder whose .liken files cannot be read marks the pass incomplete, the
// way an unreadable .nfo file does, so the sweep never removes rows the volume
// still holds. It answers the alternate titles the folder's ledger holds for
// its own title, which go into that title's body.
func readLikenDir(liken likenDir, result *walkResult) []alternateTitle {
	held, err := liken.read(time.Now())
	result.noteReadError(err)
	result.stalePartials = append(result.stalePartials, held.stale...)
	result.attempts = append(result.attempts, held.attempts...)
	for _, fact := range held.lost {
		result.reopened.noteMissing(fact, 1)
	}
	result.keptRatings = append(result.keptRatings, held.keptRatings...)
	result.keptTaglines = append(result.keptTaglines, held.keptTaglines...)
	result.credits = append(result.credits, held.credits...)
	result.trailers = append(result.trailers, held.trailers...)
	result.marks = append(result.marks, held.marks...)
	result.faceless = append(result.faceless, held.faceless...)
	result.notedColors = append(result.notedColors, held.colors...)
	result.dialogueTexts = append(result.dialogueTexts, held.dialogue...)
	result.earlierTones = append(result.earlierTones, held.earlierTones...)
	result.reshown = append(result.reshown, held.reshown...)
	if len(held.keywords) > 0 {
		if result.keywords == nil {
			result.keywords = map[string][]keywordEntry{}
		}
		result.keywords[liken.item] = held.keywords
	}
	return held.alternateTitles
}

// The reporter counts a gap with the same query the container works from, so
// the number the operator schedules on and the rows the container finds are
// one set.
//
// The reporter runs in the catalog pod, which reads no Library, so it
// counts with the refresh and retry times the operator publishes on the bus
// for each Library. A Library with no such times counts each gap with none.
func (c *Catalog) gapCounts(ctx context.Context, library string, now time.Time,
	reopen reopenTimes) (map[string]int, error) {
	counts := map[string]int{}
	for fact, query := range gapQueries {
		count, err := c.queryInt(ctx, `SELECT count(*) FROM (`+query+`)`,
			gapParams(fact, library, now, reopen.of(fact)))
		if err != nil {
			return nil, err
		}
		counts[fact] = count
	}
	return counts, nil
}

// The oldest attempt one library holds for each fact, which is what
// says whether a refresh time has work left: an attempt older than the refresh
// is a title that fact asks about again. The oldest attempt that did not find
// its answer says the same for a retry time. A fact with no attempt at all
// has no entry, and the third column is NULL for a fact whose attempts all
// found their answer.
const oldestAttemptQuery = `SELECT ` + attemptFactColumn + `, min(at), ` +
	`min(CASE WHEN result != '` + attemptFound + `' THEN at END) FROM attempts ` +
	`WHERE library = ? GROUP BY ` + attemptFactColumn

// The oldest attempt and the oldest miss per fact, read with one statement,
// because a statement per fact is one round trip per fact on every report.
func (c *Catalog) oldestAttempts(ctx context.Context,
	library string) (oldest, misses map[string]time.Time, err error) {
	oldest, misses = map[string]time.Time{}, map[string]time.Time{}
	err = c.stream(ctx, oldestAttemptQuery, []any{library}, func(cells []any) error {
		if len(cells) < 3 {
			return nil
		}
		fact, _ := cells[0].(string)
		if fact == "" {
			return nil
		}
		oldest[fact] = time.Unix(cellNumber(cells[1]), 0).UTC()
		if cells[2] != nil {
			misses[fact] = time.Unix(cellNumber(cells[2]), 0).UTC()
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return oldest, misses, nil
}

// The fights of one library: the attempts that found an element group another
// writer had changed, over every fact. A person reads it on the Library, and
// the repair is to stop the other writer.
func (c *Catalog) fightCount(ctx context.Context, library string) (int, error) {
	return c.queryInt(ctx, fightsQuery, []any{library})
}

// The two counts a person reads on the Library beside the gaps: the titles
// that wait for a person, and the titles no provider could name.
func (c *Catalog) identityCounts(ctx context.Context, library string) (int, int, error) {
	waiting, err := c.queryInt(ctx, waitingQuery, []any{library})
	if err != nil {
		return 0, 0, err
	}
	unresolved, err := c.queryInt(ctx, unresolvedQuery, []any{library})
	if err != nil {
		return 0, 0, err
	}
	return waiting, unresolved, nil
}
