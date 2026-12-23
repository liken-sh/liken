package main

// themes.go is the themes table: one row per title and theme, such as a film
// for Christmas or a heist. The walk scores each title (themescore.go), and a
// title has a row only where the score makes it a member, so the media
// browser reads a strip as one range of one index and decides nothing. This
// file holds the row, the writes and deletes, and the sweep reads.

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
)

// One theme of one movie, series, or episode.
type themeRow struct {
	Library string
	Item    string
	Theme   string
	// The table that holds the item: movies, series, or episodes.
	Kind string
	// The heading a person reads. It is in the row so that a theme this
	// operator adds needs no release of the media browser.
	Name string
	// Whether the theme belongs to a time of the year. The browser draws such a
	// theme only inside its window of the Catalog's spec.seasons.
	Season   bool
	Score    int
	Evidence []themePoint
}

// One reason a title is in a theme: the signal, the points it gave, and what
// was found. It is written as a three-part JSON list, because the column has a
// copy on every screen.
type themePoint struct {
	Signal string
	Points int
	Detail string
}

func (p themePoint) MarshalJSON() ([]byte, error) {
	return json.Marshal([]any{p.Signal, p.Points, p.Detail})
}

// The insert of one row. A repeat write updates the row in place.
func themeUpsert(row themeRow) (statement, error) {
	evidence, err := json.Marshal(row.Evidence)
	if err != nil {
		return statement{}, err
	}
	return statement{
		sql: `INSERT INTO themes (library, item, theme, kind, name, season, score, evidence) ` +
			`VALUES (?, ?, ?, ?, ?, ?, ?, ?) ` +
			`ON CONFLICT (library, item, theme) DO UPDATE SET kind = excluded.kind, name = excluded.name, ` +
			`season = excluded.season, score = excluded.score, evidence = excluded.evidence`,
		params: []any{row.Library, row.Item, row.Theme, row.Kind, row.Name, flag(row.Season), row.Score, string(evidence)},
	}, nil
}

func (c *Catalog) UpsertThemes(ctx context.Context, rows []themeRow) (int, error) {
	statements := make([]statement, len(rows))
	for i, row := range rows {
		upsert, err := themeUpsert(row)
		if err != nil {
			return 0, err
		}
		statements[i] = upsert
	}
	return c.apply(ctx, statements)
}

// ReplaceThemes writes the themes of one title as one set. It deletes only a
// theme the title left, because a row that is deleted and written again is a
// new version that every copy of the catalog receives.
func (c *Catalog) ReplaceThemes(ctx context.Context, library, item string, rows []themeRow) (int, error) {
	statements := make([]statement, 0, len(rows)+1)
	params := []any{library, item}
	for _, row := range rows {
		upsert, err := themeUpsert(row)
		if err != nil {
			return 0, err
		}
		statements = append(statements, upsert)
		params = append(params, row.Theme)
	}
	holders := strings.TrimSuffix(strings.Repeat("?, ", len(rows)), ", ")
	return c.apply(ctx, append(statements, statement{
		sql:    `DELETE FROM themes WHERE library = ? AND item = ? AND theme NOT IN (` + holders + `)`,
		params: params,
	}))
}

// The two key columns after the library, as the sweep reads them back.
type themeKey struct {
	Item  string
	Theme string
}

func (c *Catalog) DeleteThemes(ctx context.Context, library string, keys []themeKey) (int, error) {
	statements := make([]statement, len(keys))
	for i, key := range keys {
		statements[i] = statement{
			sql:    `DELETE FROM themes WHERE library = ? AND item = ? AND theme = ?`,
			params: []any{library, key.Item, key.Theme},
		}
	}
	return c.apply(ctx, statements)
}

func themeSeenKey(row themeRow) string {
	return row.Item + linkKeySeparator + row.Theme
}

func themeKeys(keys []string) []themeKey {
	out := make([]themeKey, len(keys))
	for i, key := range keys {
		item, theme, _ := strings.Cut(key, linkKeySeparator)
		out[i] = themeKey{Item: item, Theme: theme}
	}
	return out
}

// The themes this library holds that the current epoch did not mark, one
// bounded batch: the themes of a title that left the volume, and a theme that
// a title no longer scores enough for.
//
// The facts run beside the walk, and one that writes a title after the walk
// read it can give it a theme the walk did not mark. So the sweep leaves a
// title with an attempt from after the walk's start to the next walk.
func themePruneSQL() string {
	return `SELECT item || char(31) || theme FROM themes` +
		` WHERE library = ?` +
		` AND '` + seenTheme + `' || item || char(31) || theme` +
		` NOT IN (SELECT id FROM seen WHERE epoch >= ?)` +
		` AND ` + themeUnattemptedClause +
		` LIMIT ?`
}

// The one parameter is the walk's start.
const themeUnattemptedClause = `NOT EXISTS (SELECT 1 FROM attempts` +
	` WHERE attempts.library = themes.library AND attempts.item = themes.item AND attempts.at >= ?)`

func themePruneParams(library string, epoch int64) []any {
	return []any{library, epoch, walkStart(epoch), pruneBatch}
}

// A rescan reaches one folder's themes through the movie, series, and episode
// rows the folder holds, so this sweep runs before the item sweeps take them.
func scopedThemePruneSQL() string {
	scope := func(table string) string {
		return `SELECT id FROM ` + table + ` WHERE library = ? AND ` + pathScopeClause("path")
	}
	return `SELECT item || char(31) || theme FROM themes` +
		` WHERE library = ?` +
		` AND '` + seenTheme + `' || item || char(31) || theme` +
		` NOT IN (SELECT id FROM seen WHERE epoch >= ?)` +
		` AND ` + themeUnattemptedClause +
		` AND item IN (` + scope("movies") + ` UNION ` + scope("series") + ` UNION ` + scope("episodes") + `)` +
		` LIMIT ?`
}

func scopedThemePruneParams(library, folder string, epoch int64) []any {
	return slices.Insert(scopedAliasPruneParams(library, folder, epoch), 2, any(walkStart(epoch)))
}

// One bounded batch of one library's themes, for the whole-library sweep.
func librarySweepThemeSQL() string {
	return `SELECT item || char(31) || theme FROM themes WHERE library = ? LIMIT ?`
}
