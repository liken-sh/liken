package main

// catalog.go is the write side of the catalog: the rows of its tables as
// batches of statements for this container's copy of the store. The media
// browser reads the SQLite file directly, and never through this side.

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
)

// The batch ceiling the proof of concept measured: 500 statements per transaction
// seeded 5000 titles in under half a second.
const maxBatch = 500

// Catalog reads and writes the rows of the catalog in one copy of the store.
type Catalog struct {
	copy storeCopy
	// Where a walk writes its marks. The reads of copy find them there.
	marks markStore
	// The copy of the Database in which the Job began (jobcopy.go), and 0 for
	// a program that is no Job and for a Corrosion agent.
	site int64
}

// NewCatalog builds the catalog that one Corrosion agent keeps, from the
// agent's base address and an HTTP client. A test gives the address and the
// client of its server.
func NewCatalog(base string, httpClient *http.Client) *Catalog {
	agent := &corrosionAgent{store: "catalog", base: base, http: httpClient}
	return &Catalog{copy: agent, marks: agent}
}

// apply runs the statements in transactions of at most maxBatch each.
// It returns the rows applied so far and stops at the first failure, so a caller
// sees both what landed and what broke.
func (c *Catalog) apply(ctx context.Context, statements []statement) (int, error) {
	made, err := c.applyMade(ctx, statements)
	return made.applied, err
}

// ApplyMade is apply with the write's own name kept: the actor
// and the newest version the batch made. A Job writes its run through this
// one, because the two values are what a confirmer proves it holds.
func (c *Catalog) applyMade(ctx context.Context, statements []statement) (writeMade, error) {
	return inBatches(ctx, c.copy, statements)
}

// applyMarks is apply for the marks of a walk.
func (c *Catalog) applyMarks(ctx context.Context, statements []statement) (int, error) {
	made, err := inBatches(ctx, c.marks, statements)
	return made.applied, err
}

func inBatches(ctx context.Context, into markStore, statements []statement) (writeMade, error) {
	made := writeMade{}
	for start := 0; start < len(statements); start += maxBatch {
		end := min(start+maxBatch, len(statements))
		chunk, err := into.apply(ctx, statements[start:end])
		made = made.and(chunk)
		if err != nil {
			return made, err
		}
	}
	return made, nil
}

// plainItemUpsert is the upsert for an item table that carries only the shared
// header and the slug, which series and sets do. Movies and episodes each
// carry a column beyond the header and have an upsert of their own. table is
// a constant this package names and never input, so naming it in the SQL text
// carries no injection.
//
// The conflict target is the whole primary key, (library, id), and the
// update names no primary-key column, because cr-sqlite reads a change
// to a key column as a delete and a create.
func plainItemUpsert(table string, params []any) statement {
	return statement{
		sql: `INSERT INTO ` + table + ` (library, id, kind, path, title, sort_key, released, added, art, duration, body, slug) ` +
			`VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ` +
			`ON CONFLICT (library, id) DO UPDATE SET ` +
			`kind = excluded.kind, path = excluded.path, title = excluded.title, ` +
			`sort_key = excluded.sort_key, released = excluded.released, added = excluded.added, art = excluded.art, ` +
			`duration = excluded.duration, body = excluded.body, slug = excluded.slug`,
		params: params,
	}
}

// itemParams marshals a body and lays the header out in column order.
//
// The library is the first parameter of every statement this file
// writes, because it leads every key.
func itemParams(library, id, kind, path, title, sortKey, released string, added int64, art string, duration int64, body any, slug string) []any {
	payload, _ := json.Marshal(body)
	return []any{library, id, kind, path, title, sortKey, released, added, art, duration, string(payload), slug}
}

// The two fields of a body that a card draws, read out of the body's own
// payload, so the content_rating and tagline columns always hold what the
// body holds. A body that names neither writes empty strings, which mark
// the row as written.
func cardFields(payload string) (string, string) {
	var fields struct {
		ContentRating string `json:"contentRating"`
		Tagline       string `json:"tagline"`
	}
	_ = json.Unmarshal([]byte(payload), &fields)
	return fields.ContentRating, fields.Tagline
}

// The arts column: the list as JSON, and an empty list for an item with none,
// so a reader always parses a list.
func artsParam(arts []string) string {
	if len(arts) == 0 {
		return "[]"
	}
	payload, _ := json.Marshal(arts)
	return string(payload)
}

// UpsertMovies writes movie rows in place, so a re-walk updates a title rather
// than dropping and recreating it. The movies table adds set_id after the
// header, so this upsert names its own columns.
func (c *Catalog) UpsertMovies(ctx context.Context, rows []movieRow) (int, error) {
	statements := make([]statement, len(rows))
	for i, row := range rows {
		params := itemParams(row.Library, row.Id, row.Kind, row.Path, row.Title, row.SortKey, row.Released, row.Added, row.Art, row.Duration, row.Body, row.Slug)
		certificate, tagline := cardFields(params[10].(string))
		statements[i] = statement{
			sql: `INSERT INTO movies (library, id, kind, path, title, sort_key, released, added, art, duration, body, slug, set_id, nfo_facts, arts, content_rating, tagline, rating) ` +
				`VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ` +
				`ON CONFLICT (library, id) DO UPDATE SET ` +
				`kind = excluded.kind, path = excluded.path, title = excluded.title, ` +
				`sort_key = excluded.sort_key, released = excluded.released, added = excluded.added, art = excluded.art, ` +
				`duration = excluded.duration, body = excluded.body, slug = excluded.slug, ` +
				`set_id = excluded.set_id, nfo_facts = excluded.nfo_facts, arts = excluded.arts, ` +
				`content_rating = excluded.content_rating, tagline = excluded.tagline, rating = excluded.rating`,
			params: append(params, row.SetID, row.NFOFacts, artsParam(row.Arts), certificate, tagline, wallRating(row.Body.Ratings)),
		}
	}
	return c.apply(ctx, statements)
}

// UpsertSets writes the derived set rows in place, so a walk that reads a new
// member updates the set rather than dropping and recreating it.
func (c *Catalog) UpsertSets(ctx context.Context, rows []setRow) (int, error) {
	statements := make([]statement, len(rows))
	for i, row := range rows {
		params := itemParams(row.Library, row.Id, row.Kind, row.Path, row.Title, row.SortKey, row.Released, row.Added, row.Art, row.Duration, row.Body, row.Slug)
		statements[i] = plainItemUpsert("sets", params)
	}
	return c.apply(ctx, statements)
}

// UpsertSeries writes series rows in place. The series table adds nfo_facts
// after the header, so this upsert names its own columns, as the movies one
// does.
func (c *Catalog) UpsertSeries(ctx context.Context, rows []seriesRow) (int, error) {
	statements := make([]statement, len(rows))
	for i, row := range rows {
		params := itemParams(row.Library, row.Id, row.Kind, row.Path, row.Title, row.SortKey, row.Released, row.Added, row.Art, row.Duration, row.Body, row.Slug)
		certificate, tagline := cardFields(params[10].(string))
		statements[i] = statement{
			sql: `INSERT INTO series (library, id, kind, path, title, sort_key, released, added, art, duration, body, slug, nfo_facts, arts, content_rating, tagline, rating) ` +
				`VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ` +
				`ON CONFLICT (library, id) DO UPDATE SET ` +
				`kind = excluded.kind, path = excluded.path, title = excluded.title, ` +
				`sort_key = excluded.sort_key, released = excluded.released, added = excluded.added, art = excluded.art, ` +
				`duration = excluded.duration, body = excluded.body, slug = excluded.slug, ` +
				`nfo_facts = excluded.nfo_facts, arts = excluded.arts, ` +
				`content_rating = excluded.content_rating, tagline = excluded.tagline, rating = excluded.rating`,
			params: append(params, row.NFOFacts, artsParam(row.Arts), certificate, tagline, wallRating(row.Body.Ratings)),
		}
	}
	return c.apply(ctx, statements)
}

// UpsertEpisodes writes episode rows in place, with the three columns that place
// an episode under its series.
func (c *Catalog) UpsertEpisodes(ctx context.Context, rows []episodeRow) (int, error) {
	statements := make([]statement, len(rows))
	for i, row := range rows {
		payload, _ := json.Marshal(row.Body)
		rating, tagline := cardFields(string(payload))
		statements[i] = statement{
			sql: `INSERT INTO episodes (library, id, kind, path, title, sort_key, released, added, art, duration, body, slug, series, season, episode, arts, nfo_facts, content_rating, tagline) ` +
				`VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ` +
				`ON CONFLICT (library, id) DO UPDATE SET ` +
				`kind = excluded.kind, path = excluded.path, title = excluded.title, ` +
				`sort_key = excluded.sort_key, released = excluded.released, added = excluded.added, art = excluded.art, ` +
				`duration = excluded.duration, body = excluded.body, slug = excluded.slug, ` +
				`series = excluded.series, season = excluded.season, episode = excluded.episode, arts = excluded.arts, ` +
				`nfo_facts = excluded.nfo_facts, content_rating = excluded.content_rating, tagline = excluded.tagline`,
			params: []any{row.Library, row.Id, row.Kind, row.Path, row.Title, row.SortKey, row.Released, row.Added, row.Art, row.Duration, string(payload), row.Slug, row.Series, row.Season, row.Episode, artsParam(row.Arts), row.NFOFacts, rating, tagline},
		}
	}
	return c.apply(ctx, statements)
}

// UpsertFiles writes file rows in place. present is carried as 1 or 0, because
// the column is an integer.
func (c *Catalog) UpsertFiles(ctx context.Context, rows []fileRow) (int, error) {
	statements := make([]statement, len(rows))
	for i, row := range rows {
		present := 0
		if row.Present {
			present = 1
		}
		statements[i] = statement{
			sql: `INSERT INTO files (library, path, container, video_codec, audio_codec, width, height, size_bytes, duration_ms, bitrate, probed, trickplay, present, type, role, language, modified, arrived, ` +
				`credits_chapter_ms, intro_chapter_start_ms, intro_chapter_end_ms, dialogue, events, faceless_tail_ms) ` +
				`VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ` +
				`ON CONFLICT (library, path) DO UPDATE SET ` +
				`container = excluded.container, video_codec = excluded.video_codec, ` +
				`audio_codec = excluded.audio_codec, width = excluded.width, height = excluded.height, ` +
				`size_bytes = excluded.size_bytes, duration_ms = excluded.duration_ms, ` +
				`bitrate = excluded.bitrate, probed = excluded.probed, ` +
				`trickplay = excluded.trickplay, present = excluded.present, ` +
				`type = excluded.type, role = excluded.role, language = excluded.language, modified = excluded.modified, arrived = excluded.arrived, ` +
				`credits_chapter_ms = excluded.credits_chapter_ms, intro_chapter_start_ms = excluded.intro_chapter_start_ms, ` +
				`intro_chapter_end_ms = excluded.intro_chapter_end_ms, dialogue = excluded.dialogue, events = excluded.events, ` +
				`faceless_tail_ms = excluded.faceless_tail_ms`,
			params: []any{row.Library, row.Path, row.Container, row.VideoCodec, row.AudioCodec, row.Width, row.Height, row.SizeBytes, row.DurationMs, row.Bitrate, row.Probed, row.Trickplay, present, row.Type, row.Role, row.Language, row.Modified, row.Arrived,
				row.CreditsChapterMs, row.IntroChapterStartMs, row.IntroChapterEndMs, row.Dialogue, row.Events,
				row.FacelessTailMs},
		}
	}
	return c.apply(ctx, statements)
}

// UpsertFileItems writes the many-to-many link, one row per (file, item) pair a
// file carries, with the item's place in the file.
//
// Every walk writes every link, so the update on a conflict runs only where
// the part or the parts differ. A repeat write changes no row and
// broadcasts nothing, and the first walk after the columns were added
// records them on every link of a file of several episodes.
func (c *Catalog) UpsertFileItems(ctx context.Context, rows []fileRow) (int, error) {
	var statements []statement
	for _, row := range rows {
		for _, item := range row.Items {
			statements = append(statements, statement{
				sql: `INSERT INTO file_items (library, path, item, part, parts) VALUES (?, ?, ?, ?, ?) ` +
					`ON CONFLICT (library, path, item) DO UPDATE SET part = excluded.part, parts = excluded.parts ` +
					`WHERE file_items.part IS NOT excluded.part OR file_items.parts IS NOT excluded.parts`,
				params: []any{row.Library, row.Path, item.Item, item.Part, item.Parts},
			})
		}
	}
	return c.apply(ctx, statements)
}

// The write of one trailer in place. The provider and that provider's own key
// name the row beside the item, so a re-run updates the row and never adds a
// second one for the same video.
func (c *Catalog) UpsertTrailers(ctx context.Context, rows []trailerRow) (int, error) {
	return c.apply(ctx, trailerUpserts(rows))
}

// A row that already holds these values takes no write.
func trailerUpserts(rows []trailerRow) []statement {
	statements := make([]statement, len(rows))
	for i, row := range rows {
		statements[i] = statement{
			sql: `INSERT INTO trailers (library, item, provider, key, site, url, name, kind, ` +
				`language, official, published, resolution, score, reason) ` +
				`VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ` +
				`ON CONFLICT (library, item, provider, key) DO UPDATE SET ` +
				`site = excluded.site, url = excluded.url, name = excluded.name, ` +
				`kind = excluded.kind, language = excluded.language, ` +
				`official = excluded.official, published = excluded.published, ` +
				`resolution = excluded.resolution, ` +
				`score = excluded.score, reason = excluded.reason ` +
				`WHERE trailers.site <> excluded.site OR trailers.url <> excluded.url ` +
				`OR trailers.name <> excluded.name OR trailers.kind <> excluded.kind ` +
				`OR trailers.language <> excluded.language OR trailers.official <> excluded.official ` +
				`OR trailers.published <> excluded.published OR trailers.resolution <> excluded.resolution ` +
				`OR trailers.score <> excluded.score OR trailers.reason <> excluded.reason`,
			params: []any{row.Library, row.Item, row.Provider, row.Key, row.Site, row.URL,
				row.Name, row.Kind, row.Language, presentValue(row.Official), row.Published,
				row.Resolution, row.Score, row.Reason},
		}
	}
	return statements
}

// ReplaceTrailers writes the trailers of one item as one set. A provider that
// dropped a video would otherwise leave its row behind. It deletes only the
// videos that no provider names any more, so a trailer that did not change is
// no new version for the copies of the catalog.
func (c *Catalog) ReplaceTrailers(ctx context.Context, library, item string, rows []trailerRow) (int, error) {
	params := []any{library, item}
	for _, row := range rows {
		params = append(params, row.Provider+linkKeySeparator+row.Key)
	}
	kept := strings.TrimSuffix(strings.Repeat("?, ", len(rows)), ", ")
	return c.apply(ctx, append([]statement{{
		sql: `DELETE FROM trailers WHERE library = ? AND item = ? ` +
			`AND provider || char(31) || key NOT IN (` + kept + `)`,
		params: params,
	}}, trailerUpserts(rows)...))
}

// The delete names every key column, so a sweep removes the rows it read and
// nothing from another library.
func (c *Catalog) DeleteTrailers(ctx context.Context, library string, keys []trailerKey) (int, error) {
	statements := make([]statement, len(keys))
	for i, key := range keys {
		statements[i] = statement{
			sql:    `DELETE FROM trailers WHERE library = ? AND item = ? AND provider = ? AND key = ?`,
			params: []any{library, key.Item, key.Provider, key.Key},
		}
	}
	return c.apply(ctx, statements)
}

// UpsertAliases writes alias rows in place, so every provider id and the folder
// key resolve to the item.
func (c *Catalog) UpsertAliases(ctx context.Context, rows []aliasRow) (int, error) {
	statements := make([]statement, len(rows))
	for i, row := range rows {
		statements[i] = statement{
			sql:    `INSERT INTO aliases (library, alias, item, source) VALUES (?, ?, ?, ?) ON CONFLICT (library, alias) DO UPDATE SET item = excluded.item, source = excluded.source`,
			params: []any{row.Library, row.Alias, row.Item, row.Source},
		}
	}
	return c.apply(ctx, statements)
}

// deleteByKey builds one delete per key against a two-column primary
// key, the library and the table's own key, so a delete reaches one
// library's row and never another library's row of the same name.
// table and column are constants this package names and never input.
func deleteByKey(table, column, library string, keys []string) []statement {
	statements := make([]statement, len(keys))
	for i, key := range keys {
		statements[i] = statement{
			sql:    `DELETE FROM ` + table + ` WHERE library = ? AND ` + column + ` = ?`,
			params: []any{library, key},
		}
	}
	return statements
}

// DeleteMovies removes movie rows whose titles left the volume.
func (c *Catalog) DeleteMovies(ctx context.Context, library string, ids []string) (int, error) {
	return c.apply(ctx, deleteByKey("movies", "id", library, ids))
}

// DeleteSets removes set rows whose last member left the library.
func (c *Catalog) DeleteSets(ctx context.Context, library string, ids []string) (int, error) {
	return c.apply(ctx, deleteByKey("sets", "id", library, ids))
}

// DeleteSeries removes series rows whose titles left the volume.
func (c *Catalog) DeleteSeries(ctx context.Context, library string, ids []string) (int, error) {
	return c.apply(ctx, deleteByKey("series", "id", library, ids))
}

// DeleteEpisodes removes episode rows whose files left the volume.
func (c *Catalog) DeleteEpisodes(ctx context.Context, library string, ids []string) (int, error) {
	return c.apply(ctx, deleteByKey("episodes", "id", library, ids))
}

// DeleteFiles removes file rows whose files left the volume.
func (c *Catalog) DeleteFiles(ctx context.Context, library string, paths []string) (int, error) {
	return c.apply(ctx, deleteByKey("files", "path", library, paths))
}

// DeleteAliases removes alias rows a re-walk no longer produces.
func (c *Catalog) DeleteAliases(ctx context.Context, library string, aliases []string) (int, error) {
	return c.apply(ctx, deleteByKey("aliases", "alias", library, aliases))
}

// The replicated tables of the schema: the set the read of every
// library the catalog holds covers. A table added to the schema is one
// entry here. The runs table is one of them, so a library that has lost
// every item row but whose last Job wrote a run is still a library the
// reporter reports on.
var catalogTables = []string{"aliases", "movies", "sets", "series", "episodes", "file_items", "files", "streams", "marks", "dialogue", "runs", "confirmations", "attempts",
	"contributors", "contributor_aliases", "contributor_ids", "contributor_merges", "credits", "genres", "themes", "trailers",
	"franchises", "franchise_members", "franchise_runs", "tallies"}

// DeleteFileItems names all three columns of the link row, because all
// three are the primary key. A delete by fewer would take every other
// link the library, the file, or the item holds with it.
func (c *Catalog) DeleteFileItems(ctx context.Context, library string, links []fileItemKey) (int, error) {
	statements := make([]statement, len(links))
	for i, link := range links {
		statements[i] = statement{
			sql:    `DELETE FROM file_items WHERE library = ? AND path = ? AND item = ?`,
			params: []any{library, link.Path, link.Item},
		}
	}
	return c.apply(ctx, statements)
}
