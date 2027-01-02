-- What sqlite-operator makes of a schema. A test of the repository writes this file.
PRAGMA page_size = 4096;
PRAGMA journal_mode = wal;
CREATE TABLE liken_state(
  id INTEGER PRIMARY KEY CHECK (id = 1),
  site INTEGER NOT NULL,
  seq INTEGER NOT NULL,
  sealed_through INTEGER NOT NULL,
  held_through INTEGER NOT NULL,
  stamps INTEGER NOT NULL,
  sealed_edits INTEGER NOT NULL,
  whole INTEGER NOT NULL);
CREATE TABLE liken_copy(
  id INTEGER PRIMARY KEY CHECK (id = 1),
  format INTEGER NOT NULL,
  boot TEXT NOT NULL,
  inode INTEGER NOT NULL,
  schema TEXT NOT NULL);
CREATE TABLE liken_sites(site INTEGER PRIMARY KEY);
CREATE TABLE liken_lost(
  day INTEGER NOT NULL,
  reason TEXT NOT NULL,
  table_name TEXT NOT NULL,
  key TEXT NOT NULL,
  dead INTEGER NOT NULL,
  contents TEXT NOT NULL,
  at INTEGER NOT NULL,
  site INTEGER NOT NULL,
  n INTEGER NOT NULL,
  sum BLOB PRIMARY KEY NOT NULL,
  row BLOB NOT NULL) WITHOUT ROWID;
CREATE INDEX liken_lost_day ON liken_lost(day);
CREATE TABLE movies (
    library TEXT NOT NULL DEFAULT '',
    id TEXT NOT NULL,
    kind TEXT NOT NULL DEFAULT '',
    path TEXT NOT NULL DEFAULT '',
    title TEXT NOT NULL DEFAULT '',
    sort_key TEXT NOT NULL DEFAULT '',
    released TEXT NOT NULL DEFAULT '',
    added INTEGER NOT NULL DEFAULT 0,
    art TEXT NOT NULL DEFAULT '',
    arts TEXT NOT NULL DEFAULT '[]',
    duration INTEGER NOT NULL DEFAULT 0,
    body TEXT NOT NULL DEFAULT '{}',
    slug TEXT NOT NULL DEFAULT '',
    set_id TEXT NOT NULL DEFAULT '',
    nfo_facts TEXT NOT NULL DEFAULT '',
    content_rating TEXT,
    tagline TEXT,
    rating REAL,
    PRIMARY KEY (library, id)
);
CREATE TABLE sets (
    library TEXT NOT NULL DEFAULT '',
    id TEXT NOT NULL,
    kind TEXT NOT NULL DEFAULT '',
    path TEXT NOT NULL DEFAULT '',
    title TEXT NOT NULL DEFAULT '',
    sort_key TEXT NOT NULL DEFAULT '',
    released TEXT NOT NULL DEFAULT '',
    added INTEGER NOT NULL DEFAULT 0,
    art TEXT NOT NULL DEFAULT '',
    duration INTEGER NOT NULL DEFAULT 0,
    body TEXT NOT NULL DEFAULT '{}',
    slug TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (library, id)
);
CREATE TABLE series (
    library TEXT NOT NULL DEFAULT '',
    id TEXT NOT NULL,
    kind TEXT NOT NULL DEFAULT '',
    path TEXT NOT NULL DEFAULT '',
    title TEXT NOT NULL DEFAULT '',
    sort_key TEXT NOT NULL DEFAULT '',
    released TEXT NOT NULL DEFAULT '',
    added INTEGER NOT NULL DEFAULT 0,
    art TEXT NOT NULL DEFAULT '',
    arts TEXT NOT NULL DEFAULT '[]',
    duration INTEGER NOT NULL DEFAULT 0,
    body TEXT NOT NULL DEFAULT '{}',
    slug TEXT NOT NULL DEFAULT '',
    nfo_facts TEXT NOT NULL DEFAULT '',
    content_rating TEXT,
    tagline TEXT,
    rating REAL,
    PRIMARY KEY (library, id)
);
CREATE TABLE episodes (
    library TEXT NOT NULL DEFAULT '',
    id TEXT NOT NULL,
    kind TEXT NOT NULL DEFAULT '',
    path TEXT NOT NULL DEFAULT '',
    title TEXT NOT NULL DEFAULT '',
    sort_key TEXT NOT NULL DEFAULT '',
    released TEXT NOT NULL DEFAULT '',
    added INTEGER NOT NULL DEFAULT 0,
    art TEXT NOT NULL DEFAULT '',
    arts TEXT NOT NULL DEFAULT '[]',
    duration INTEGER NOT NULL DEFAULT 0,
    body TEXT NOT NULL DEFAULT '{}',
    slug TEXT NOT NULL DEFAULT '',
    series TEXT NOT NULL DEFAULT '',
    season INTEGER NOT NULL DEFAULT 0,
    episode INTEGER NOT NULL DEFAULT 0,
    nfo_facts TEXT NOT NULL DEFAULT '',
    content_rating TEXT,
    tagline TEXT,
    PRIMARY KEY (library, id)
);
CREATE TABLE files (
    library TEXT NOT NULL DEFAULT '',
    path TEXT NOT NULL DEFAULT '',
    container TEXT NOT NULL DEFAULT '',
    video_codec TEXT NOT NULL DEFAULT '',
    audio_codec TEXT NOT NULL DEFAULT '',
    width INTEGER NOT NULL DEFAULT 0,
    height INTEGER NOT NULL DEFAULT 0,
    size_bytes INTEGER NOT NULL DEFAULT 0,
    duration_ms INTEGER NOT NULL DEFAULT 0,
    trickplay TEXT NOT NULL DEFAULT '',
    present INTEGER NOT NULL DEFAULT 1,
    type TEXT NOT NULL DEFAULT '',
    role TEXT NOT NULL DEFAULT '',
    language TEXT NOT NULL DEFAULT '',
    modified INTEGER NOT NULL DEFAULT 0,
    arrived INTEGER NOT NULL DEFAULT 0,
    -- bitrate is the container's bit rate in bits per second, from the
    -- probe ledger. probed is the modified value the file carried when a
    -- probe last read it. Where no probe has read it, probed is 0, or -1 for
    -- a file whose modified is itself 0. The probe gap is every media file
    -- where probed differs from modified.
    bitrate INTEGER NOT NULL DEFAULT 0,
    probed INTEGER NOT NULL DEFAULT 0,
    -- The clues the marks estimate reads, from the probe ledger. On a
    -- video, credits_chapter_ms is the start of the earliest chapter in
    -- the second half whose title names the credits, and 0 for none, and
    -- the two intro columns are the earliest chapter in the first half
    -- whose title names the intro, with an end of 0 for none. On a text
    -- subtitle file, dialogue is JSON of the stretches with no dialogue,
    -- and empty where the probe read none. See markestimate.go.
    credits_chapter_ms INTEGER NOT NULL DEFAULT 0,
    intro_chapter_start_ms INTEGER NOT NULL DEFAULT 0,
    intro_chapter_end_ms INTEGER NOT NULL DEFAULT 0,
    dialogue TEXT NOT NULL DEFAULT '',
    -- On a text subtitle file, events is how many timed cues the file
    -- holds, from the probe ledger. It is null on every other file and on a
    -- subtitle file the probe has not counted, because no count is not a
    -- count of zero. The streams table holds the count of an embedded track.
    events INTEGER,
    -- On a video, faceless_tail_ms is the start of the final run of
    -- samples with no face in the detections record of the appearances
    -- tool, from the appearances ledger, and 0 where the record ends on a
    -- face or the ledger holds no answer for the file. The marks estimate
    -- reads it as the last clue to a film's credits. See markfaces.go.
    faceless_tail_ms INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (library, path)
);
CREATE TABLE streams (
    library TEXT NOT NULL DEFAULT '',
    path TEXT NOT NULL DEFAULT '',
    ordinal INTEGER NOT NULL DEFAULT 0,
    kind TEXT NOT NULL DEFAULT '',
    codec TEXT NOT NULL DEFAULT '',
    profile TEXT NOT NULL DEFAULT '',
    width INTEGER NOT NULL DEFAULT 0,
    height INTEGER NOT NULL DEFAULT 0,
    depth INTEGER NOT NULL DEFAULT 0,
    frame_rate TEXT NOT NULL DEFAULT '',
    color_primaries TEXT NOT NULL DEFAULT '',
    color_transfer TEXT NOT NULL DEFAULT '',
    color_space TEXT NOT NULL DEFAULT '',
    dolby_vision INTEGER NOT NULL DEFAULT 0,
    channels INTEGER NOT NULL DEFAULT 0,
    layout TEXT NOT NULL DEFAULT '',
    sample_rate INTEGER NOT NULL DEFAULT 0,
    bitrate INTEGER NOT NULL DEFAULT 0,
    language TEXT NOT NULL DEFAULT '',
    title TEXT NOT NULL DEFAULT '',
    is_default INTEGER NOT NULL DEFAULT 0,
    forced INTEGER NOT NULL DEFAULT 0,
    present INTEGER NOT NULL DEFAULT 1,
    events INTEGER,
    image_canvas_height INTEGER,
    image_line_height INTEGER,
    image_ink_bottom INTEGER,
    active_left INTEGER,
    active_top INTEGER,
    active_width INTEGER,
    active_height INTEGER,
    PRIMARY KEY (library, path, ordinal)
);
CREATE TABLE marks (
    library TEXT NOT NULL DEFAULT '',
    path TEXT NOT NULL DEFAULT '',
    ordinal INTEGER NOT NULL DEFAULT 0,
    kind TEXT NOT NULL DEFAULT '',
    start_ms INTEGER,
    end_ms INTEGER,
    source TEXT NOT NULL DEFAULT '',
    confidence REAL,
    PRIMARY KEY (library, path, ordinal)
);
CREATE TABLE dialogue (
    library TEXT NOT NULL DEFAULT '',
    path TEXT NOT NULL DEFAULT '',
    language TEXT NOT NULL DEFAULT '',
    text TEXT NOT NULL DEFAULT '',
    source TEXT NOT NULL DEFAULT '',
    modified INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (library, path, language)
);
CREATE TABLE file_items (
    library TEXT NOT NULL DEFAULT '',
    path TEXT NOT NULL DEFAULT '',
    item TEXT NOT NULL DEFAULT '',
    part INTEGER NOT NULL DEFAULT 0,
    parts INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (library, path, item)
);
CREATE TABLE aliases (
    library TEXT NOT NULL DEFAULT '',
    alias TEXT NOT NULL DEFAULT '',
    item TEXT NOT NULL DEFAULT '',
    source TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (library, alias)
);
CREATE TABLE runs (
    library TEXT NOT NULL DEFAULT '',
    worker TEXT NOT NULL DEFAULT '',
    job TEXT NOT NULL DEFAULT '',
    started INTEGER NOT NULL DEFAULT 0,
    finished INTEGER NOT NULL DEFAULT 0,
    unidentified INTEGER NOT NULL DEFAULT 0,
    removed INTEGER NOT NULL DEFAULT 0,
    commit_id TEXT NOT NULL DEFAULT '',
    failure TEXT NOT NULL DEFAULT '',
    actor TEXT NOT NULL DEFAULT '',
    version INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (library, worker)
);
CREATE TABLE confirmations (
    library TEXT NOT NULL DEFAULT '',
    worker TEXT NOT NULL DEFAULT '',
    job TEXT NOT NULL DEFAULT '',
    confirmer TEXT NOT NULL DEFAULT '',
    confirmed INTEGER NOT NULL DEFAULT 0,
    version INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (library, worker, job, confirmer)
);
CREATE TABLE attempts (
    library TEXT NOT NULL DEFAULT '',
    item TEXT NOT NULL DEFAULT '',
    concern TEXT NOT NULL DEFAULT '',
    at INTEGER NOT NULL DEFAULT 0,
    result TEXT NOT NULL DEFAULT '',
    provider TEXT NOT NULL DEFAULT '',
    dataset_modified INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (library, item, concern)
);
CREATE TABLE contributors (
    library TEXT NOT NULL DEFAULT '',
    path TEXT NOT NULL DEFAULT '',
    name TEXT NOT NULL DEFAULT '',
    born TEXT NOT NULL DEFAULT '',
    died TEXT NOT NULL DEFAULT '',
    biography INTEGER NOT NULL DEFAULT 0,
    headshot INTEGER NOT NULL DEFAULT 0,
    died_found TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (library, path)
);
CREATE TABLE contributor_aliases (
    library TEXT NOT NULL DEFAULT '',
    scheme TEXT NOT NULL DEFAULT '',
    id TEXT NOT NULL DEFAULT '',
    path TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (library, scheme, id)
);
CREATE TABLE contributor_ids (
    library TEXT NOT NULL DEFAULT '',
    path TEXT NOT NULL DEFAULT '',
    scheme TEXT NOT NULL DEFAULT '',
    id TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (library, path, scheme)
);
CREATE TABLE contributor_merges (
    library TEXT NOT NULL DEFAULT '',
    path TEXT NOT NULL DEFAULT '',
    merged_into TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (library, path)
);
CREATE TABLE credits (
    library TEXT NOT NULL DEFAULT '',
    item TEXT NOT NULL DEFAULT '',
    billing INTEGER NOT NULL DEFAULT 0,
    contributor TEXT NOT NULL DEFAULT '',
    name TEXT NOT NULL DEFAULT '',
    part TEXT NOT NULL DEFAULT '',
    role TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (library, item, billing)
);
CREATE TABLE genres (
    library TEXT NOT NULL DEFAULT '',
    item TEXT NOT NULL DEFAULT '',
    rank INTEGER NOT NULL DEFAULT 0,
    genre TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (library, item, rank)
);
CREATE TABLE themes (
    library TEXT NOT NULL DEFAULT '',
    item TEXT NOT NULL DEFAULT '',
    theme TEXT NOT NULL DEFAULT '',
    kind TEXT NOT NULL DEFAULT '',
    name TEXT NOT NULL DEFAULT '',
    season INTEGER NOT NULL DEFAULT 0,
    score INTEGER NOT NULL DEFAULT 0,
    evidence TEXT NOT NULL DEFAULT '[]',
    PRIMARY KEY (library, item, theme)
);
CREATE TABLE franchises (
    library TEXT NOT NULL DEFAULT '',
    id TEXT NOT NULL,
    kind TEXT NOT NULL DEFAULT '',
    path TEXT NOT NULL DEFAULT '',
    title TEXT NOT NULL DEFAULT '',
    sort_key TEXT NOT NULL DEFAULT '',
    released TEXT NOT NULL DEFAULT '',
    added INTEGER NOT NULL DEFAULT 0,
    art TEXT NOT NULL DEFAULT '',
    arts TEXT NOT NULL DEFAULT '[]',
    duration INTEGER NOT NULL DEFAULT 0,
    body TEXT NOT NULL DEFAULT '{}',
    slug TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (library, id)
);
CREATE TABLE franchise_members (
    library TEXT NOT NULL DEFAULT '',
    franchise TEXT NOT NULL DEFAULT '',
    position INTEGER NOT NULL DEFAULT 0,
    kind TEXT NOT NULL DEFAULT '',
    alias TEXT NOT NULL DEFAULT '',
    title TEXT NOT NULL DEFAULT '',
    released TEXT NOT NULL DEFAULT '',
    release_year INTEGER NOT NULL DEFAULT 0,
    timed INTEGER NOT NULL DEFAULT 0,
    time_from REAL NOT NULL DEFAULT 0,
    time_to REAL NOT NULL DEFAULT 0,
    universes TEXT NOT NULL DEFAULT '[]',
    PRIMARY KEY (library, franchise, position)
);
CREATE TABLE franchise_runs (
    library TEXT NOT NULL DEFAULT '',
    franchise TEXT NOT NULL DEFAULT '',
    position INTEGER NOT NULL DEFAULT 0,
    season INTEGER NOT NULL DEFAULT 0,
    episode INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (library, franchise, position, season, episode)
);
CREATE TABLE trailers (
    library TEXT NOT NULL DEFAULT '',
    item TEXT NOT NULL DEFAULT '',
    provider TEXT NOT NULL DEFAULT '',
    key TEXT NOT NULL DEFAULT '',
    site TEXT NOT NULL DEFAULT '',
    url TEXT NOT NULL DEFAULT '',
    name TEXT NOT NULL DEFAULT '',
    kind TEXT NOT NULL DEFAULT '',
    language TEXT NOT NULL DEFAULT '',
    official INTEGER NOT NULL DEFAULT 0,
    published TEXT NOT NULL DEFAULT '',
    resolution INTEGER NOT NULL DEFAULT 0,
    score INTEGER NOT NULL DEFAULT 0,
    reason TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (library, item, provider, key)
);
CREATE TABLE tallies (
    library TEXT NOT NULL DEFAULT '',
    worker TEXT NOT NULL DEFAULT '',
    job TEXT NOT NULL DEFAULT '',
    container TEXT NOT NULL DEFAULT '',
    started INTEGER NOT NULL DEFAULT 0,
    metric TEXT NOT NULL DEFAULT '',
    labels TEXT NOT NULL DEFAULT '',
    value REAL NOT NULL DEFAULT 0,
    PRIMARY KEY (library, worker, job, started, container, metric, labels)
);
CREATE INDEX movies_library_sort_key ON movies (library, sort_key);
CREATE INDEX movies_library_released ON movies (library, released);
CREATE INDEX movies_library_added ON movies (library, added);
CREATE INDEX movies_library_rating ON movies (library, rating);
CREATE INDEX movies_library_set_id ON movies (library, set_id);
CREATE INDEX sets_library_sort_key ON sets (library, sort_key);
CREATE INDEX series_library_sort_key ON series (library, sort_key);
CREATE INDEX series_library_released ON series (library, released);
CREATE INDEX series_library_added ON series (library, added);
CREATE INDEX series_library_rating ON series (library, rating);
CREATE INDEX episodes_library_series_season_episode ON episodes (library, series, season, episode);
CREATE INDEX episodes_library_released ON episodes (library, released);
CREATE INDEX episodes_library_added ON episodes (library, added);
CREATE INDEX files_library_arrived ON files (library, arrived);
CREATE INDEX file_items_library_item ON file_items (library, item);
CREATE INDEX aliases_library_item ON aliases (library, item);
CREATE INDEX contributors_library_name ON contributors (library, name);
CREATE INDEX contributor_aliases_library_path ON contributor_aliases (library, path);
CREATE INDEX contributor_aliases_scheme_id ON contributor_aliases (scheme, id);
CREATE INDEX contributor_ids_library_scheme_id ON contributor_ids (library, scheme, id);
CREATE INDEX credits_library_contributor ON credits (library, contributor);
CREATE INDEX credits_library_contributor_item ON credits (library, contributor, item);
CREATE INDEX genres_library_genre ON genres (library, genre);
CREATE INDEX themes_library_theme_score ON themes (library, theme, kind, score);
CREATE INDEX franchises_library_sort_key ON franchises (library, sort_key);
CREATE INDEX franchise_members_library_alias ON franchise_members (library, alias);
CREATE INDEX aliases_alias ON aliases (alias);
CREATE TABLE "liken_sync_movies"("library" TEXT NOT NULL, "id" TEXT NOT NULL,
  liken_seq INTEGER NOT NULL,
  liken_edits INTEGER NOT NULL,
  liken_at INTEGER NOT NULL,
  liken_site INTEGER NOT NULL,
  liken_n INTEGER NOT NULL,
  liken_lo INTEGER NOT NULL,
  liken_past TEXT NOT NULL,
  liken_dead INTEGER NOT NULL,
  liken_sum BLOB,
  liken_sealed INTEGER NOT NULL,
  liken_leaf INTEGER,
  PRIMARY KEY ("library", "id"));
CREATE INDEX "liken_seq_movies" ON "liken_sync_movies"(liken_seq, liken_edits);
CREATE INDEX "liken_leaf_movies" ON "liken_sync_movies"(liken_leaf, liken_sum) WHERE liken_leaf IS NOT NULL;
CREATE INDEX "liken_doubtful_movies" ON "liken_sync_movies"(liken_at) WHERE liken_at < 0;
CREATE TRIGGER "liken_insert_movies" AFTER INSERT ON "movies" BEGIN
  SELECT RAISE(ABORT, 'a row of table "movies" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."id") IN ('text', 'blob') THEN length(CAST(new."id" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."kind") IN ('text', 'blob') THEN length(CAST(new."kind" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."path") IN ('text', 'blob') THEN length(CAST(new."path" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."title") IN ('text', 'blob') THEN length(CAST(new."title" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."sort_key") IN ('text', 'blob') THEN length(CAST(new."sort_key" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."released") IN ('text', 'blob') THEN length(CAST(new."released" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."added") IN ('text', 'blob') THEN length(CAST(new."added" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."art") IN ('text', 'blob') THEN length(CAST(new."art" AS BLOB)) ELSE 0 END)))) + (((CASE WHEN typeof(new."arts") IN ('text', 'blob') THEN length(CAST(new."arts" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."duration") IN ('text', 'blob') THEN length(CAST(new."duration" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."body") IN ('text', 'blob') THEN length(CAST(new."body" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."slug") IN ('text', 'blob') THEN length(CAST(new."slug" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."set_id") IN ('text', 'blob') THEN length(CAST(new."set_id" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."nfo_facts") IN ('text', 'blob') THEN length(CAST(new."nfo_facts" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."content_rating") IN ('text', 'blob') THEN length(CAST(new."content_rating" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."tagline") IN ('text', 'blob') THEN length(CAST(new."tagline" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."rating") IN ('text', 'blob') THEN length(CAST(new."rating" AS BLOB)) ELSE 0 END))))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_movies"("library", "id", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."id", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "movies" AS x WHERE x."library" = new."library" AND x."id" = new."id"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "id") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_delete_movies" AFTER DELETE ON "movies" BEGIN
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_movies"("library", "id", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."id", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "movies" AS x WHERE x."library" = old."library" AND x."id" = old."id"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "id") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_move_movies" AFTER UPDATE OF "library", "id" ON "movies" WHEN (old."library", old."id") IS NOT (new."library", new."id") BEGIN
  SELECT RAISE(ABORT, 'a row of table "movies" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."id") IN ('text', 'blob') THEN length(CAST(new."id" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."kind") IN ('text', 'blob') THEN length(CAST(new."kind" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."path") IN ('text', 'blob') THEN length(CAST(new."path" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."title") IN ('text', 'blob') THEN length(CAST(new."title" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."sort_key") IN ('text', 'blob') THEN length(CAST(new."sort_key" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."released") IN ('text', 'blob') THEN length(CAST(new."released" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."added") IN ('text', 'blob') THEN length(CAST(new."added" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."art") IN ('text', 'blob') THEN length(CAST(new."art" AS BLOB)) ELSE 0 END)))) + (((CASE WHEN typeof(new."arts") IN ('text', 'blob') THEN length(CAST(new."arts" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."duration") IN ('text', 'blob') THEN length(CAST(new."duration" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."body") IN ('text', 'blob') THEN length(CAST(new."body" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."slug") IN ('text', 'blob') THEN length(CAST(new."slug" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."set_id") IN ('text', 'blob') THEN length(CAST(new."set_id" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."nfo_facts") IN ('text', 'blob') THEN length(CAST(new."nfo_facts" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."content_rating") IN ('text', 'blob') THEN length(CAST(new."content_rating" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."tagline") IN ('text', 'blob') THEN length(CAST(new."tagline" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."rating") IN ('text', 'blob') THEN length(CAST(new."rating" AS BLOB)) ELSE 0 END))))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_movies"("library", "id", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."id", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "movies" AS x WHERE x."library" = old."library" AND x."id" = old."id"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "id") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_movies"("library", "id", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."id", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "movies" AS x WHERE x."library" = new."library" AND x."id" = new."id"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "id") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_update_movies" AFTER UPDATE ON "movies" WHEN NOT ((old."library", old."id") IS NOT (new."library", new."id")) AND ((old."kind" COLLATE BINARY, old."path" COLLATE BINARY, old."title" COLLATE BINARY, old."sort_key" COLLATE BINARY, old."released" COLLATE BINARY, old."added" COLLATE BINARY, old."art" COLLATE BINARY, old."arts" COLLATE BINARY, old."duration" COLLATE BINARY, old."body" COLLATE BINARY, old."slug" COLLATE BINARY, old."set_id" COLLATE BINARY, old."nfo_facts" COLLATE BINARY, old."content_rating" COLLATE BINARY, old."tagline" COLLATE BINARY, old."rating" COLLATE BINARY) IS NOT (new."kind" COLLATE BINARY, new."path" COLLATE BINARY, new."title" COLLATE BINARY, new."sort_key" COLLATE BINARY, new."released" COLLATE BINARY, new."added" COLLATE BINARY, new."art" COLLATE BINARY, new."arts" COLLATE BINARY, new."duration" COLLATE BINARY, new."body" COLLATE BINARY, new."slug" COLLATE BINARY, new."set_id" COLLATE BINARY, new."nfo_facts" COLLATE BINARY, new."content_rating" COLLATE BINARY, new."tagline" COLLATE BINARY, new."rating" COLLATE BINARY) OR (typeof(old."kind"), typeof(old."path"), typeof(old."title"), typeof(old."sort_key"), typeof(old."released"), typeof(old."added"), typeof(old."art"), typeof(old."arts"), typeof(old."duration"), typeof(old."body"), typeof(old."slug"), typeof(old."set_id"), typeof(old."nfo_facts"), typeof(old."content_rating"), typeof(old."tagline"), typeof(old."rating")) IS NOT (typeof(new."kind"), typeof(new."path"), typeof(new."title"), typeof(new."sort_key"), typeof(new."released"), typeof(new."added"), typeof(new."art"), typeof(new."arts"), typeof(new."duration"), typeof(new."body"), typeof(new."slug"), typeof(new."set_id"), typeof(new."nfo_facts"), typeof(new."content_rating"), typeof(new."tagline"), typeof(new."rating")) OR EXISTS (SELECT 1 FROM "liken_sync_movies" AS s WHERE s."library" = new."library" AND s."id" = new."id" AND s.liken_at < 0)) BEGIN
  SELECT RAISE(ABORT, 'a row of table "movies" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."id") IN ('text', 'blob') THEN length(CAST(new."id" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."kind") IN ('text', 'blob') THEN length(CAST(new."kind" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."path") IN ('text', 'blob') THEN length(CAST(new."path" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."title") IN ('text', 'blob') THEN length(CAST(new."title" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."sort_key") IN ('text', 'blob') THEN length(CAST(new."sort_key" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."released") IN ('text', 'blob') THEN length(CAST(new."released" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."added") IN ('text', 'blob') THEN length(CAST(new."added" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."art") IN ('text', 'blob') THEN length(CAST(new."art" AS BLOB)) ELSE 0 END)))) + (((CASE WHEN typeof(new."arts") IN ('text', 'blob') THEN length(CAST(new."arts" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."duration") IN ('text', 'blob') THEN length(CAST(new."duration" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."body") IN ('text', 'blob') THEN length(CAST(new."body" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."slug") IN ('text', 'blob') THEN length(CAST(new."slug" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."set_id") IN ('text', 'blob') THEN length(CAST(new."set_id" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."nfo_facts") IN ('text', 'blob') THEN length(CAST(new."nfo_facts" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."content_rating") IN ('text', 'blob') THEN length(CAST(new."content_rating" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."tagline") IN ('text', 'blob') THEN length(CAST(new."tagline" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."rating") IN ('text', 'blob') THEN length(CAST(new."rating" AS BLOB)) ELSE 0 END))))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_movies"("library", "id", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."id", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "movies" AS x WHERE x."library" = new."library" AND x."id" = new."id"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "id") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TABLE "liken_sync_sets"("library" TEXT NOT NULL, "id" TEXT NOT NULL,
  liken_seq INTEGER NOT NULL,
  liken_edits INTEGER NOT NULL,
  liken_at INTEGER NOT NULL,
  liken_site INTEGER NOT NULL,
  liken_n INTEGER NOT NULL,
  liken_lo INTEGER NOT NULL,
  liken_past TEXT NOT NULL,
  liken_dead INTEGER NOT NULL,
  liken_sum BLOB,
  liken_sealed INTEGER NOT NULL,
  liken_leaf INTEGER,
  PRIMARY KEY ("library", "id"));
CREATE INDEX "liken_seq_sets" ON "liken_sync_sets"(liken_seq, liken_edits);
CREATE INDEX "liken_leaf_sets" ON "liken_sync_sets"(liken_leaf, liken_sum) WHERE liken_leaf IS NOT NULL;
CREATE INDEX "liken_doubtful_sets" ON "liken_sync_sets"(liken_at) WHERE liken_at < 0;
CREATE TRIGGER "liken_insert_sets" AFTER INSERT ON "sets" BEGIN
  SELECT RAISE(ABORT, 'a row of table "sets" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE (((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."id") IN ('text', 'blob') THEN length(CAST(new."id" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."kind") IN ('text', 'blob') THEN length(CAST(new."kind" AS BLOB)) ELSE 0 END)) + (CASE WHEN typeof(new."path") IN ('text', 'blob') THEN length(CAST(new."path" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."title") IN ('text', 'blob') THEN length(CAST(new."title" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."sort_key") IN ('text', 'blob') THEN length(CAST(new."sort_key" AS BLOB)) ELSE 0 END))) + ((CASE WHEN typeof(new."released") IN ('text', 'blob') THEN length(CAST(new."released" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."added") IN ('text', 'blob') THEN length(CAST(new."added" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."art") IN ('text', 'blob') THEN length(CAST(new."art" AS BLOB)) ELSE 0 END)) + (CASE WHEN typeof(new."duration") IN ('text', 'blob') THEN length(CAST(new."duration" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."body") IN ('text', 'blob') THEN length(CAST(new."body" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."slug") IN ('text', 'blob') THEN length(CAST(new."slug" AS BLOB)) ELSE 0 END)))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_sets"("library", "id", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."id", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "sets" AS x WHERE x."library" = new."library" AND x."id" = new."id"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "id") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_delete_sets" AFTER DELETE ON "sets" BEGIN
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_sets"("library", "id", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."id", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "sets" AS x WHERE x."library" = old."library" AND x."id" = old."id"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "id") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_move_sets" AFTER UPDATE OF "library", "id" ON "sets" WHEN (old."library", old."id") IS NOT (new."library", new."id") BEGIN
  SELECT RAISE(ABORT, 'a row of table "sets" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE (((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."id") IN ('text', 'blob') THEN length(CAST(new."id" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."kind") IN ('text', 'blob') THEN length(CAST(new."kind" AS BLOB)) ELSE 0 END)) + (CASE WHEN typeof(new."path") IN ('text', 'blob') THEN length(CAST(new."path" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."title") IN ('text', 'blob') THEN length(CAST(new."title" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."sort_key") IN ('text', 'blob') THEN length(CAST(new."sort_key" AS BLOB)) ELSE 0 END))) + ((CASE WHEN typeof(new."released") IN ('text', 'blob') THEN length(CAST(new."released" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."added") IN ('text', 'blob') THEN length(CAST(new."added" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."art") IN ('text', 'blob') THEN length(CAST(new."art" AS BLOB)) ELSE 0 END)) + (CASE WHEN typeof(new."duration") IN ('text', 'blob') THEN length(CAST(new."duration" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."body") IN ('text', 'blob') THEN length(CAST(new."body" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."slug") IN ('text', 'blob') THEN length(CAST(new."slug" AS BLOB)) ELSE 0 END)))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_sets"("library", "id", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."id", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "sets" AS x WHERE x."library" = old."library" AND x."id" = old."id"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "id") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_sets"("library", "id", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."id", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "sets" AS x WHERE x."library" = new."library" AND x."id" = new."id"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "id") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_update_sets" AFTER UPDATE ON "sets" WHEN NOT ((old."library", old."id") IS NOT (new."library", new."id")) AND ((old."kind" COLLATE BINARY, old."path" COLLATE BINARY, old."title" COLLATE BINARY, old."sort_key" COLLATE BINARY, old."released" COLLATE BINARY, old."added" COLLATE BINARY, old."art" COLLATE BINARY, old."duration" COLLATE BINARY, old."body" COLLATE BINARY, old."slug" COLLATE BINARY) IS NOT (new."kind" COLLATE BINARY, new."path" COLLATE BINARY, new."title" COLLATE BINARY, new."sort_key" COLLATE BINARY, new."released" COLLATE BINARY, new."added" COLLATE BINARY, new."art" COLLATE BINARY, new."duration" COLLATE BINARY, new."body" COLLATE BINARY, new."slug" COLLATE BINARY) OR (typeof(old."kind"), typeof(old."path"), typeof(old."title"), typeof(old."sort_key"), typeof(old."released"), typeof(old."added"), typeof(old."art"), typeof(old."duration"), typeof(old."body"), typeof(old."slug")) IS NOT (typeof(new."kind"), typeof(new."path"), typeof(new."title"), typeof(new."sort_key"), typeof(new."released"), typeof(new."added"), typeof(new."art"), typeof(new."duration"), typeof(new."body"), typeof(new."slug")) OR EXISTS (SELECT 1 FROM "liken_sync_sets" AS s WHERE s."library" = new."library" AND s."id" = new."id" AND s.liken_at < 0)) BEGIN
  SELECT RAISE(ABORT, 'a row of table "sets" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE (((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."id") IN ('text', 'blob') THEN length(CAST(new."id" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."kind") IN ('text', 'blob') THEN length(CAST(new."kind" AS BLOB)) ELSE 0 END)) + (CASE WHEN typeof(new."path") IN ('text', 'blob') THEN length(CAST(new."path" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."title") IN ('text', 'blob') THEN length(CAST(new."title" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."sort_key") IN ('text', 'blob') THEN length(CAST(new."sort_key" AS BLOB)) ELSE 0 END))) + ((CASE WHEN typeof(new."released") IN ('text', 'blob') THEN length(CAST(new."released" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."added") IN ('text', 'blob') THEN length(CAST(new."added" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."art") IN ('text', 'blob') THEN length(CAST(new."art" AS BLOB)) ELSE 0 END)) + (CASE WHEN typeof(new."duration") IN ('text', 'blob') THEN length(CAST(new."duration" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."body") IN ('text', 'blob') THEN length(CAST(new."body" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."slug") IN ('text', 'blob') THEN length(CAST(new."slug" AS BLOB)) ELSE 0 END)))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_sets"("library", "id", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."id", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "sets" AS x WHERE x."library" = new."library" AND x."id" = new."id"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "id") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TABLE "liken_sync_series"("library" TEXT NOT NULL, "id" TEXT NOT NULL,
  liken_seq INTEGER NOT NULL,
  liken_edits INTEGER NOT NULL,
  liken_at INTEGER NOT NULL,
  liken_site INTEGER NOT NULL,
  liken_n INTEGER NOT NULL,
  liken_lo INTEGER NOT NULL,
  liken_past TEXT NOT NULL,
  liken_dead INTEGER NOT NULL,
  liken_sum BLOB,
  liken_sealed INTEGER NOT NULL,
  liken_leaf INTEGER,
  PRIMARY KEY ("library", "id"));
CREATE INDEX "liken_seq_series" ON "liken_sync_series"(liken_seq, liken_edits);
CREATE INDEX "liken_leaf_series" ON "liken_sync_series"(liken_leaf, liken_sum) WHERE liken_leaf IS NOT NULL;
CREATE INDEX "liken_doubtful_series" ON "liken_sync_series"(liken_at) WHERE liken_at < 0;
CREATE TRIGGER "liken_insert_series" AFTER INSERT ON "series" BEGIN
  SELECT RAISE(ABORT, 'a row of table "series" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."id") IN ('text', 'blob') THEN length(CAST(new."id" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."kind") IN ('text', 'blob') THEN length(CAST(new."kind" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."path") IN ('text', 'blob') THEN length(CAST(new."path" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."title") IN ('text', 'blob') THEN length(CAST(new."title" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."sort_key") IN ('text', 'blob') THEN length(CAST(new."sort_key" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."released") IN ('text', 'blob') THEN length(CAST(new."released" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."added") IN ('text', 'blob') THEN length(CAST(new."added" AS BLOB)) ELSE 0 END))) + (((CASE WHEN typeof(new."art") IN ('text', 'blob') THEN length(CAST(new."art" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."arts") IN ('text', 'blob') THEN length(CAST(new."arts" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."duration") IN ('text', 'blob') THEN length(CAST(new."duration" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."body") IN ('text', 'blob') THEN length(CAST(new."body" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."slug") IN ('text', 'blob') THEN length(CAST(new."slug" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."nfo_facts") IN ('text', 'blob') THEN length(CAST(new."nfo_facts" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."content_rating") IN ('text', 'blob') THEN length(CAST(new."content_rating" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."tagline") IN ('text', 'blob') THEN length(CAST(new."tagline" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."rating") IN ('text', 'blob') THEN length(CAST(new."rating" AS BLOB)) ELSE 0 END))))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_series"("library", "id", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."id", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "series" AS x WHERE x."library" = new."library" AND x."id" = new."id"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "id") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_delete_series" AFTER DELETE ON "series" BEGIN
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_series"("library", "id", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."id", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "series" AS x WHERE x."library" = old."library" AND x."id" = old."id"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "id") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_move_series" AFTER UPDATE OF "library", "id" ON "series" WHEN (old."library", old."id") IS NOT (new."library", new."id") BEGIN
  SELECT RAISE(ABORT, 'a row of table "series" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."id") IN ('text', 'blob') THEN length(CAST(new."id" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."kind") IN ('text', 'blob') THEN length(CAST(new."kind" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."path") IN ('text', 'blob') THEN length(CAST(new."path" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."title") IN ('text', 'blob') THEN length(CAST(new."title" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."sort_key") IN ('text', 'blob') THEN length(CAST(new."sort_key" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."released") IN ('text', 'blob') THEN length(CAST(new."released" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."added") IN ('text', 'blob') THEN length(CAST(new."added" AS BLOB)) ELSE 0 END))) + (((CASE WHEN typeof(new."art") IN ('text', 'blob') THEN length(CAST(new."art" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."arts") IN ('text', 'blob') THEN length(CAST(new."arts" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."duration") IN ('text', 'blob') THEN length(CAST(new."duration" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."body") IN ('text', 'blob') THEN length(CAST(new."body" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."slug") IN ('text', 'blob') THEN length(CAST(new."slug" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."nfo_facts") IN ('text', 'blob') THEN length(CAST(new."nfo_facts" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."content_rating") IN ('text', 'blob') THEN length(CAST(new."content_rating" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."tagline") IN ('text', 'blob') THEN length(CAST(new."tagline" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."rating") IN ('text', 'blob') THEN length(CAST(new."rating" AS BLOB)) ELSE 0 END))))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_series"("library", "id", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."id", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "series" AS x WHERE x."library" = old."library" AND x."id" = old."id"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "id") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_series"("library", "id", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."id", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "series" AS x WHERE x."library" = new."library" AND x."id" = new."id"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "id") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_update_series" AFTER UPDATE ON "series" WHEN NOT ((old."library", old."id") IS NOT (new."library", new."id")) AND ((old."kind" COLLATE BINARY, old."path" COLLATE BINARY, old."title" COLLATE BINARY, old."sort_key" COLLATE BINARY, old."released" COLLATE BINARY, old."added" COLLATE BINARY, old."art" COLLATE BINARY, old."arts" COLLATE BINARY, old."duration" COLLATE BINARY, old."body" COLLATE BINARY, old."slug" COLLATE BINARY, old."nfo_facts" COLLATE BINARY, old."content_rating" COLLATE BINARY, old."tagline" COLLATE BINARY, old."rating" COLLATE BINARY) IS NOT (new."kind" COLLATE BINARY, new."path" COLLATE BINARY, new."title" COLLATE BINARY, new."sort_key" COLLATE BINARY, new."released" COLLATE BINARY, new."added" COLLATE BINARY, new."art" COLLATE BINARY, new."arts" COLLATE BINARY, new."duration" COLLATE BINARY, new."body" COLLATE BINARY, new."slug" COLLATE BINARY, new."nfo_facts" COLLATE BINARY, new."content_rating" COLLATE BINARY, new."tagline" COLLATE BINARY, new."rating" COLLATE BINARY) OR (typeof(old."kind"), typeof(old."path"), typeof(old."title"), typeof(old."sort_key"), typeof(old."released"), typeof(old."added"), typeof(old."art"), typeof(old."arts"), typeof(old."duration"), typeof(old."body"), typeof(old."slug"), typeof(old."nfo_facts"), typeof(old."content_rating"), typeof(old."tagline"), typeof(old."rating")) IS NOT (typeof(new."kind"), typeof(new."path"), typeof(new."title"), typeof(new."sort_key"), typeof(new."released"), typeof(new."added"), typeof(new."art"), typeof(new."arts"), typeof(new."duration"), typeof(new."body"), typeof(new."slug"), typeof(new."nfo_facts"), typeof(new."content_rating"), typeof(new."tagline"), typeof(new."rating")) OR EXISTS (SELECT 1 FROM "liken_sync_series" AS s WHERE s."library" = new."library" AND s."id" = new."id" AND s.liken_at < 0)) BEGIN
  SELECT RAISE(ABORT, 'a row of table "series" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."id") IN ('text', 'blob') THEN length(CAST(new."id" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."kind") IN ('text', 'blob') THEN length(CAST(new."kind" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."path") IN ('text', 'blob') THEN length(CAST(new."path" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."title") IN ('text', 'blob') THEN length(CAST(new."title" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."sort_key") IN ('text', 'blob') THEN length(CAST(new."sort_key" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."released") IN ('text', 'blob') THEN length(CAST(new."released" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."added") IN ('text', 'blob') THEN length(CAST(new."added" AS BLOB)) ELSE 0 END))) + (((CASE WHEN typeof(new."art") IN ('text', 'blob') THEN length(CAST(new."art" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."arts") IN ('text', 'blob') THEN length(CAST(new."arts" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."duration") IN ('text', 'blob') THEN length(CAST(new."duration" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."body") IN ('text', 'blob') THEN length(CAST(new."body" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."slug") IN ('text', 'blob') THEN length(CAST(new."slug" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."nfo_facts") IN ('text', 'blob') THEN length(CAST(new."nfo_facts" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."content_rating") IN ('text', 'blob') THEN length(CAST(new."content_rating" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."tagline") IN ('text', 'blob') THEN length(CAST(new."tagline" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."rating") IN ('text', 'blob') THEN length(CAST(new."rating" AS BLOB)) ELSE 0 END))))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_series"("library", "id", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."id", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "series" AS x WHERE x."library" = new."library" AND x."id" = new."id"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "id") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TABLE "liken_sync_episodes"("library" TEXT NOT NULL, "id" TEXT NOT NULL,
  liken_seq INTEGER NOT NULL,
  liken_edits INTEGER NOT NULL,
  liken_at INTEGER NOT NULL,
  liken_site INTEGER NOT NULL,
  liken_n INTEGER NOT NULL,
  liken_lo INTEGER NOT NULL,
  liken_past TEXT NOT NULL,
  liken_dead INTEGER NOT NULL,
  liken_sum BLOB,
  liken_sealed INTEGER NOT NULL,
  liken_leaf INTEGER,
  PRIMARY KEY ("library", "id"));
CREATE INDEX "liken_seq_episodes" ON "liken_sync_episodes"(liken_seq, liken_edits);
CREATE INDEX "liken_leaf_episodes" ON "liken_sync_episodes"(liken_leaf, liken_sum) WHERE liken_leaf IS NOT NULL;
CREATE INDEX "liken_doubtful_episodes" ON "liken_sync_episodes"(liken_at) WHERE liken_at < 0;
CREATE TRIGGER "liken_insert_episodes" AFTER INSERT ON "episodes" BEGIN
  SELECT RAISE(ABORT, 'a row of table "episodes" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."id") IN ('text', 'blob') THEN length(CAST(new."id" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."kind") IN ('text', 'blob') THEN length(CAST(new."kind" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."path") IN ('text', 'blob') THEN length(CAST(new."path" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."title") IN ('text', 'blob') THEN length(CAST(new."title" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."sort_key") IN ('text', 'blob') THEN length(CAST(new."sort_key" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."released") IN ('text', 'blob') THEN length(CAST(new."released" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."added") IN ('text', 'blob') THEN length(CAST(new."added" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."art") IN ('text', 'blob') THEN length(CAST(new."art" AS BLOB)) ELSE 0 END)))) + (((CASE WHEN typeof(new."arts") IN ('text', 'blob') THEN length(CAST(new."arts" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."duration") IN ('text', 'blob') THEN length(CAST(new."duration" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."body") IN ('text', 'blob') THEN length(CAST(new."body" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."slug") IN ('text', 'blob') THEN length(CAST(new."slug" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."series") IN ('text', 'blob') THEN length(CAST(new."series" AS BLOB)) ELSE 0 END))) + ((CASE WHEN typeof(new."season") IN ('text', 'blob') THEN length(CAST(new."season" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."episode") IN ('text', 'blob') THEN length(CAST(new."episode" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."nfo_facts") IN ('text', 'blob') THEN length(CAST(new."nfo_facts" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."content_rating") IN ('text', 'blob') THEN length(CAST(new."content_rating" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."tagline") IN ('text', 'blob') THEN length(CAST(new."tagline" AS BLOB)) ELSE 0 END))))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_episodes"("library", "id", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."id", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "episodes" AS x WHERE x."library" = new."library" AND x."id" = new."id"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "id") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_delete_episodes" AFTER DELETE ON "episodes" BEGIN
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_episodes"("library", "id", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."id", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "episodes" AS x WHERE x."library" = old."library" AND x."id" = old."id"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "id") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_move_episodes" AFTER UPDATE OF "library", "id" ON "episodes" WHEN (old."library", old."id") IS NOT (new."library", new."id") BEGIN
  SELECT RAISE(ABORT, 'a row of table "episodes" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."id") IN ('text', 'blob') THEN length(CAST(new."id" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."kind") IN ('text', 'blob') THEN length(CAST(new."kind" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."path") IN ('text', 'blob') THEN length(CAST(new."path" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."title") IN ('text', 'blob') THEN length(CAST(new."title" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."sort_key") IN ('text', 'blob') THEN length(CAST(new."sort_key" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."released") IN ('text', 'blob') THEN length(CAST(new."released" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."added") IN ('text', 'blob') THEN length(CAST(new."added" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."art") IN ('text', 'blob') THEN length(CAST(new."art" AS BLOB)) ELSE 0 END)))) + (((CASE WHEN typeof(new."arts") IN ('text', 'blob') THEN length(CAST(new."arts" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."duration") IN ('text', 'blob') THEN length(CAST(new."duration" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."body") IN ('text', 'blob') THEN length(CAST(new."body" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."slug") IN ('text', 'blob') THEN length(CAST(new."slug" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."series") IN ('text', 'blob') THEN length(CAST(new."series" AS BLOB)) ELSE 0 END))) + ((CASE WHEN typeof(new."season") IN ('text', 'blob') THEN length(CAST(new."season" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."episode") IN ('text', 'blob') THEN length(CAST(new."episode" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."nfo_facts") IN ('text', 'blob') THEN length(CAST(new."nfo_facts" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."content_rating") IN ('text', 'blob') THEN length(CAST(new."content_rating" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."tagline") IN ('text', 'blob') THEN length(CAST(new."tagline" AS BLOB)) ELSE 0 END))))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_episodes"("library", "id", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."id", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "episodes" AS x WHERE x."library" = old."library" AND x."id" = old."id"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "id") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_episodes"("library", "id", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."id", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "episodes" AS x WHERE x."library" = new."library" AND x."id" = new."id"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "id") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_update_episodes" AFTER UPDATE ON "episodes" WHEN NOT ((old."library", old."id") IS NOT (new."library", new."id")) AND ((old."kind" COLLATE BINARY, old."path" COLLATE BINARY, old."title" COLLATE BINARY, old."sort_key" COLLATE BINARY, old."released" COLLATE BINARY, old."added" COLLATE BINARY, old."art" COLLATE BINARY, old."arts" COLLATE BINARY, old."duration" COLLATE BINARY, old."body" COLLATE BINARY, old."slug" COLLATE BINARY, old."series" COLLATE BINARY, old."season" COLLATE BINARY, old."episode" COLLATE BINARY, old."nfo_facts" COLLATE BINARY, old."content_rating" COLLATE BINARY, old."tagline" COLLATE BINARY) IS NOT (new."kind" COLLATE BINARY, new."path" COLLATE BINARY, new."title" COLLATE BINARY, new."sort_key" COLLATE BINARY, new."released" COLLATE BINARY, new."added" COLLATE BINARY, new."art" COLLATE BINARY, new."arts" COLLATE BINARY, new."duration" COLLATE BINARY, new."body" COLLATE BINARY, new."slug" COLLATE BINARY, new."series" COLLATE BINARY, new."season" COLLATE BINARY, new."episode" COLLATE BINARY, new."nfo_facts" COLLATE BINARY, new."content_rating" COLLATE BINARY, new."tagline" COLLATE BINARY) OR (typeof(old."kind"), typeof(old."path"), typeof(old."title"), typeof(old."sort_key"), typeof(old."released"), typeof(old."added"), typeof(old."art"), typeof(old."arts"), typeof(old."duration"), typeof(old."body"), typeof(old."slug"), typeof(old."series"), typeof(old."season"), typeof(old."episode"), typeof(old."nfo_facts"), typeof(old."content_rating"), typeof(old."tagline")) IS NOT (typeof(new."kind"), typeof(new."path"), typeof(new."title"), typeof(new."sort_key"), typeof(new."released"), typeof(new."added"), typeof(new."art"), typeof(new."arts"), typeof(new."duration"), typeof(new."body"), typeof(new."slug"), typeof(new."series"), typeof(new."season"), typeof(new."episode"), typeof(new."nfo_facts"), typeof(new."content_rating"), typeof(new."tagline")) OR EXISTS (SELECT 1 FROM "liken_sync_episodes" AS s WHERE s."library" = new."library" AND s."id" = new."id" AND s.liken_at < 0)) BEGIN
  SELECT RAISE(ABORT, 'a row of table "episodes" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."id") IN ('text', 'blob') THEN length(CAST(new."id" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."kind") IN ('text', 'blob') THEN length(CAST(new."kind" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."path") IN ('text', 'blob') THEN length(CAST(new."path" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."title") IN ('text', 'blob') THEN length(CAST(new."title" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."sort_key") IN ('text', 'blob') THEN length(CAST(new."sort_key" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."released") IN ('text', 'blob') THEN length(CAST(new."released" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."added") IN ('text', 'blob') THEN length(CAST(new."added" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."art") IN ('text', 'blob') THEN length(CAST(new."art" AS BLOB)) ELSE 0 END)))) + (((CASE WHEN typeof(new."arts") IN ('text', 'blob') THEN length(CAST(new."arts" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."duration") IN ('text', 'blob') THEN length(CAST(new."duration" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."body") IN ('text', 'blob') THEN length(CAST(new."body" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."slug") IN ('text', 'blob') THEN length(CAST(new."slug" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."series") IN ('text', 'blob') THEN length(CAST(new."series" AS BLOB)) ELSE 0 END))) + ((CASE WHEN typeof(new."season") IN ('text', 'blob') THEN length(CAST(new."season" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."episode") IN ('text', 'blob') THEN length(CAST(new."episode" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."nfo_facts") IN ('text', 'blob') THEN length(CAST(new."nfo_facts" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."content_rating") IN ('text', 'blob') THEN length(CAST(new."content_rating" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."tagline") IN ('text', 'blob') THEN length(CAST(new."tagline" AS BLOB)) ELSE 0 END))))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_episodes"("library", "id", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."id", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "episodes" AS x WHERE x."library" = new."library" AND x."id" = new."id"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "id") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TABLE "liken_sync_files"("library" TEXT NOT NULL, "path" TEXT NOT NULL,
  liken_seq INTEGER NOT NULL,
  liken_edits INTEGER NOT NULL,
  liken_at INTEGER NOT NULL,
  liken_site INTEGER NOT NULL,
  liken_n INTEGER NOT NULL,
  liken_lo INTEGER NOT NULL,
  liken_past TEXT NOT NULL,
  liken_dead INTEGER NOT NULL,
  liken_sum BLOB,
  liken_sealed INTEGER NOT NULL,
  liken_leaf INTEGER,
  PRIMARY KEY ("library", "path"));
CREATE INDEX "liken_seq_files" ON "liken_sync_files"(liken_seq, liken_edits);
CREATE INDEX "liken_leaf_files" ON "liken_sync_files"(liken_leaf, liken_sum) WHERE liken_leaf IS NOT NULL;
CREATE INDEX "liken_doubtful_files" ON "liken_sync_files"(liken_at) WHERE liken_at < 0;
CREATE TRIGGER "liken_insert_files" AFTER INSERT ON "files" BEGIN
  SELECT RAISE(ABORT, 'a row of table "files" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."path") IN ('text', 'blob') THEN length(CAST(new."path" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."container") IN ('text', 'blob') THEN length(CAST(new."container" AS BLOB)) ELSE 0 END)) + (CASE WHEN typeof(new."video_codec") IN ('text', 'blob') THEN length(CAST(new."video_codec" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."audio_codec") IN ('text', 'blob') THEN length(CAST(new."audio_codec" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."width") IN ('text', 'blob') THEN length(CAST(new."width" AS BLOB)) ELSE 0 END))) + ((CASE WHEN typeof(new."height") IN ('text', 'blob') THEN length(CAST(new."height" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."size_bytes") IN ('text', 'blob') THEN length(CAST(new."size_bytes" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."duration_ms") IN ('text', 'blob') THEN length(CAST(new."duration_ms" AS BLOB)) ELSE 0 END)) + (CASE WHEN typeof(new."trickplay") IN ('text', 'blob') THEN length(CAST(new."trickplay" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."present") IN ('text', 'blob') THEN length(CAST(new."present" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."type") IN ('text', 'blob') THEN length(CAST(new."type" AS BLOB)) ELSE 0 END)))) + (((CASE WHEN typeof(new."role") IN ('text', 'blob') THEN length(CAST(new."role" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."language") IN ('text', 'blob') THEN length(CAST(new."language" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."modified") IN ('text', 'blob') THEN length(CAST(new."modified" AS BLOB)) ELSE 0 END)) + (CASE WHEN typeof(new."arrived") IN ('text', 'blob') THEN length(CAST(new."arrived" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."bitrate") IN ('text', 'blob') THEN length(CAST(new."bitrate" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."probed") IN ('text', 'blob') THEN length(CAST(new."probed" AS BLOB)) ELSE 0 END))) + ((CASE WHEN typeof(new."credits_chapter_ms") IN ('text', 'blob') THEN length(CAST(new."credits_chapter_ms" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."intro_chapter_start_ms") IN ('text', 'blob') THEN length(CAST(new."intro_chapter_start_ms" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."intro_chapter_end_ms") IN ('text', 'blob') THEN length(CAST(new."intro_chapter_end_ms" AS BLOB)) ELSE 0 END)) + (CASE WHEN typeof(new."dialogue") IN ('text', 'blob') THEN length(CAST(new."dialogue" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."events") IN ('text', 'blob') THEN length(CAST(new."events" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."faceless_tail_ms") IN ('text', 'blob') THEN length(CAST(new."faceless_tail_ms" AS BLOB)) ELSE 0 END))))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_files"("library", "path", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."path", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "files" AS x WHERE x."library" = new."library" AND x."path" = new."path"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "path") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_delete_files" AFTER DELETE ON "files" BEGIN
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_files"("library", "path", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."path", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "files" AS x WHERE x."library" = old."library" AND x."path" = old."path"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "path") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_move_files" AFTER UPDATE OF "library", "path" ON "files" WHEN (old."library", old."path") IS NOT (new."library", new."path") BEGIN
  SELECT RAISE(ABORT, 'a row of table "files" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."path") IN ('text', 'blob') THEN length(CAST(new."path" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."container") IN ('text', 'blob') THEN length(CAST(new."container" AS BLOB)) ELSE 0 END)) + (CASE WHEN typeof(new."video_codec") IN ('text', 'blob') THEN length(CAST(new."video_codec" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."audio_codec") IN ('text', 'blob') THEN length(CAST(new."audio_codec" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."width") IN ('text', 'blob') THEN length(CAST(new."width" AS BLOB)) ELSE 0 END))) + ((CASE WHEN typeof(new."height") IN ('text', 'blob') THEN length(CAST(new."height" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."size_bytes") IN ('text', 'blob') THEN length(CAST(new."size_bytes" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."duration_ms") IN ('text', 'blob') THEN length(CAST(new."duration_ms" AS BLOB)) ELSE 0 END)) + (CASE WHEN typeof(new."trickplay") IN ('text', 'blob') THEN length(CAST(new."trickplay" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."present") IN ('text', 'blob') THEN length(CAST(new."present" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."type") IN ('text', 'blob') THEN length(CAST(new."type" AS BLOB)) ELSE 0 END)))) + (((CASE WHEN typeof(new."role") IN ('text', 'blob') THEN length(CAST(new."role" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."language") IN ('text', 'blob') THEN length(CAST(new."language" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."modified") IN ('text', 'blob') THEN length(CAST(new."modified" AS BLOB)) ELSE 0 END)) + (CASE WHEN typeof(new."arrived") IN ('text', 'blob') THEN length(CAST(new."arrived" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."bitrate") IN ('text', 'blob') THEN length(CAST(new."bitrate" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."probed") IN ('text', 'blob') THEN length(CAST(new."probed" AS BLOB)) ELSE 0 END))) + ((CASE WHEN typeof(new."credits_chapter_ms") IN ('text', 'blob') THEN length(CAST(new."credits_chapter_ms" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."intro_chapter_start_ms") IN ('text', 'blob') THEN length(CAST(new."intro_chapter_start_ms" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."intro_chapter_end_ms") IN ('text', 'blob') THEN length(CAST(new."intro_chapter_end_ms" AS BLOB)) ELSE 0 END)) + (CASE WHEN typeof(new."dialogue") IN ('text', 'blob') THEN length(CAST(new."dialogue" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."events") IN ('text', 'blob') THEN length(CAST(new."events" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."faceless_tail_ms") IN ('text', 'blob') THEN length(CAST(new."faceless_tail_ms" AS BLOB)) ELSE 0 END))))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_files"("library", "path", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."path", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "files" AS x WHERE x."library" = old."library" AND x."path" = old."path"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "path") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_files"("library", "path", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."path", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "files" AS x WHERE x."library" = new."library" AND x."path" = new."path"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "path") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_update_files" AFTER UPDATE ON "files" WHEN NOT ((old."library", old."path") IS NOT (new."library", new."path")) AND ((old."container" COLLATE BINARY, old."video_codec" COLLATE BINARY, old."audio_codec" COLLATE BINARY, old."width" COLLATE BINARY, old."height" COLLATE BINARY, old."size_bytes" COLLATE BINARY, old."duration_ms" COLLATE BINARY, old."trickplay" COLLATE BINARY, old."present" COLLATE BINARY, old."type" COLLATE BINARY, old."role" COLLATE BINARY, old."language" COLLATE BINARY, old."modified" COLLATE BINARY, old."arrived" COLLATE BINARY, old."bitrate" COLLATE BINARY, old."probed" COLLATE BINARY, old."credits_chapter_ms" COLLATE BINARY, old."intro_chapter_start_ms" COLLATE BINARY, old."intro_chapter_end_ms" COLLATE BINARY, old."dialogue" COLLATE BINARY, old."events" COLLATE BINARY, old."faceless_tail_ms" COLLATE BINARY) IS NOT (new."container" COLLATE BINARY, new."video_codec" COLLATE BINARY, new."audio_codec" COLLATE BINARY, new."width" COLLATE BINARY, new."height" COLLATE BINARY, new."size_bytes" COLLATE BINARY, new."duration_ms" COLLATE BINARY, new."trickplay" COLLATE BINARY, new."present" COLLATE BINARY, new."type" COLLATE BINARY, new."role" COLLATE BINARY, new."language" COLLATE BINARY, new."modified" COLLATE BINARY, new."arrived" COLLATE BINARY, new."bitrate" COLLATE BINARY, new."probed" COLLATE BINARY, new."credits_chapter_ms" COLLATE BINARY, new."intro_chapter_start_ms" COLLATE BINARY, new."intro_chapter_end_ms" COLLATE BINARY, new."dialogue" COLLATE BINARY, new."events" COLLATE BINARY, new."faceless_tail_ms" COLLATE BINARY) OR (typeof(old."container"), typeof(old."video_codec"), typeof(old."audio_codec"), typeof(old."width"), typeof(old."height"), typeof(old."size_bytes"), typeof(old."duration_ms"), typeof(old."trickplay"), typeof(old."present"), typeof(old."type"), typeof(old."role"), typeof(old."language"), typeof(old."modified"), typeof(old."arrived"), typeof(old."bitrate"), typeof(old."probed"), typeof(old."credits_chapter_ms"), typeof(old."intro_chapter_start_ms"), typeof(old."intro_chapter_end_ms"), typeof(old."dialogue"), typeof(old."events"), typeof(old."faceless_tail_ms")) IS NOT (typeof(new."container"), typeof(new."video_codec"), typeof(new."audio_codec"), typeof(new."width"), typeof(new."height"), typeof(new."size_bytes"), typeof(new."duration_ms"), typeof(new."trickplay"), typeof(new."present"), typeof(new."type"), typeof(new."role"), typeof(new."language"), typeof(new."modified"), typeof(new."arrived"), typeof(new."bitrate"), typeof(new."probed"), typeof(new."credits_chapter_ms"), typeof(new."intro_chapter_start_ms"), typeof(new."intro_chapter_end_ms"), typeof(new."dialogue"), typeof(new."events"), typeof(new."faceless_tail_ms")) OR EXISTS (SELECT 1 FROM "liken_sync_files" AS s WHERE s."library" = new."library" AND s."path" = new."path" AND s.liken_at < 0)) BEGIN
  SELECT RAISE(ABORT, 'a row of table "files" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."path") IN ('text', 'blob') THEN length(CAST(new."path" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."container") IN ('text', 'blob') THEN length(CAST(new."container" AS BLOB)) ELSE 0 END)) + (CASE WHEN typeof(new."video_codec") IN ('text', 'blob') THEN length(CAST(new."video_codec" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."audio_codec") IN ('text', 'blob') THEN length(CAST(new."audio_codec" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."width") IN ('text', 'blob') THEN length(CAST(new."width" AS BLOB)) ELSE 0 END))) + ((CASE WHEN typeof(new."height") IN ('text', 'blob') THEN length(CAST(new."height" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."size_bytes") IN ('text', 'blob') THEN length(CAST(new."size_bytes" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."duration_ms") IN ('text', 'blob') THEN length(CAST(new."duration_ms" AS BLOB)) ELSE 0 END)) + (CASE WHEN typeof(new."trickplay") IN ('text', 'blob') THEN length(CAST(new."trickplay" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."present") IN ('text', 'blob') THEN length(CAST(new."present" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."type") IN ('text', 'blob') THEN length(CAST(new."type" AS BLOB)) ELSE 0 END)))) + (((CASE WHEN typeof(new."role") IN ('text', 'blob') THEN length(CAST(new."role" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."language") IN ('text', 'blob') THEN length(CAST(new."language" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."modified") IN ('text', 'blob') THEN length(CAST(new."modified" AS BLOB)) ELSE 0 END)) + (CASE WHEN typeof(new."arrived") IN ('text', 'blob') THEN length(CAST(new."arrived" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."bitrate") IN ('text', 'blob') THEN length(CAST(new."bitrate" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."probed") IN ('text', 'blob') THEN length(CAST(new."probed" AS BLOB)) ELSE 0 END))) + ((CASE WHEN typeof(new."credits_chapter_ms") IN ('text', 'blob') THEN length(CAST(new."credits_chapter_ms" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."intro_chapter_start_ms") IN ('text', 'blob') THEN length(CAST(new."intro_chapter_start_ms" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."intro_chapter_end_ms") IN ('text', 'blob') THEN length(CAST(new."intro_chapter_end_ms" AS BLOB)) ELSE 0 END)) + (CASE WHEN typeof(new."dialogue") IN ('text', 'blob') THEN length(CAST(new."dialogue" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."events") IN ('text', 'blob') THEN length(CAST(new."events" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."faceless_tail_ms") IN ('text', 'blob') THEN length(CAST(new."faceless_tail_ms" AS BLOB)) ELSE 0 END))))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_files"("library", "path", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."path", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "files" AS x WHERE x."library" = new."library" AND x."path" = new."path"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "path") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TABLE "liken_sync_streams"("library" TEXT NOT NULL, "path" TEXT NOT NULL, "ordinal" INTEGER NOT NULL,
  liken_seq INTEGER NOT NULL,
  liken_edits INTEGER NOT NULL,
  liken_at INTEGER NOT NULL,
  liken_site INTEGER NOT NULL,
  liken_n INTEGER NOT NULL,
  liken_lo INTEGER NOT NULL,
  liken_past TEXT NOT NULL,
  liken_dead INTEGER NOT NULL,
  liken_sum BLOB,
  liken_sealed INTEGER NOT NULL,
  liken_leaf INTEGER,
  PRIMARY KEY ("library", "path", "ordinal"));
CREATE INDEX "liken_seq_streams" ON "liken_sync_streams"(liken_seq, liken_edits);
CREATE INDEX "liken_leaf_streams" ON "liken_sync_streams"(liken_leaf, liken_sum) WHERE liken_leaf IS NOT NULL;
CREATE INDEX "liken_doubtful_streams" ON "liken_sync_streams"(liken_at) WHERE liken_at < 0;
CREATE TRIGGER "liken_insert_streams" AFTER INSERT ON "streams" BEGIN
  SELECT RAISE(ABORT, 'a row of table "streams" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."path") IN ('text', 'blob') THEN length(CAST(new."path" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."ordinal") IN ('text', 'blob') THEN length(CAST(new."ordinal" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."kind") IN ('text', 'blob') THEN length(CAST(new."kind" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."codec") IN ('text', 'blob') THEN length(CAST(new."codec" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."profile") IN ('text', 'blob') THEN length(CAST(new."profile" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."width") IN ('text', 'blob') THEN length(CAST(new."width" AS BLOB)) ELSE 0 END))) + (((CASE WHEN typeof(new."height") IN ('text', 'blob') THEN length(CAST(new."height" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."depth") IN ('text', 'blob') THEN length(CAST(new."depth" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."frame_rate") IN ('text', 'blob') THEN length(CAST(new."frame_rate" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."color_primaries") IN ('text', 'blob') THEN length(CAST(new."color_primaries" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."color_transfer") IN ('text', 'blob') THEN length(CAST(new."color_transfer" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."color_space") IN ('text', 'blob') THEN length(CAST(new."color_space" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."dolby_vision") IN ('text', 'blob') THEN length(CAST(new."dolby_vision" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."channels") IN ('text', 'blob') THEN length(CAST(new."channels" AS BLOB)) ELSE 0 END)))) + ((((CASE WHEN typeof(new."layout") IN ('text', 'blob') THEN length(CAST(new."layout" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."sample_rate") IN ('text', 'blob') THEN length(CAST(new."sample_rate" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."bitrate") IN ('text', 'blob') THEN length(CAST(new."bitrate" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."language") IN ('text', 'blob') THEN length(CAST(new."language" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."title") IN ('text', 'blob') THEN length(CAST(new."title" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."is_default") IN ('text', 'blob') THEN length(CAST(new."is_default" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."forced") IN ('text', 'blob') THEN length(CAST(new."forced" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."present") IN ('text', 'blob') THEN length(CAST(new."present" AS BLOB)) ELSE 0 END))) + (((CASE WHEN typeof(new."events") IN ('text', 'blob') THEN length(CAST(new."events" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."image_canvas_height") IN ('text', 'blob') THEN length(CAST(new."image_canvas_height" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."image_line_height") IN ('text', 'blob') THEN length(CAST(new."image_line_height" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."image_ink_bottom") IN ('text', 'blob') THEN length(CAST(new."image_ink_bottom" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."active_left") IN ('text', 'blob') THEN length(CAST(new."active_left" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."active_top") IN ('text', 'blob') THEN length(CAST(new."active_top" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."active_width") IN ('text', 'blob') THEN length(CAST(new."active_width" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."active_height") IN ('text', 'blob') THEN length(CAST(new."active_height" AS BLOB)) ELSE 0 END))))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_streams"("library", "path", "ordinal", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."path", new."ordinal", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "streams" AS x WHERE x."library" = new."library" AND x."path" = new."path" AND x."ordinal" = new."ordinal"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "path", "ordinal") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_delete_streams" AFTER DELETE ON "streams" BEGIN
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_streams"("library", "path", "ordinal", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."path", old."ordinal", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "streams" AS x WHERE x."library" = old."library" AND x."path" = old."path" AND x."ordinal" = old."ordinal"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "path", "ordinal") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_move_streams" AFTER UPDATE OF "library", "path", "ordinal" ON "streams" WHEN (old."library", old."path", old."ordinal") IS NOT (new."library", new."path", new."ordinal") BEGIN
  SELECT RAISE(ABORT, 'a row of table "streams" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."path") IN ('text', 'blob') THEN length(CAST(new."path" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."ordinal") IN ('text', 'blob') THEN length(CAST(new."ordinal" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."kind") IN ('text', 'blob') THEN length(CAST(new."kind" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."codec") IN ('text', 'blob') THEN length(CAST(new."codec" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."profile") IN ('text', 'blob') THEN length(CAST(new."profile" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."width") IN ('text', 'blob') THEN length(CAST(new."width" AS BLOB)) ELSE 0 END))) + (((CASE WHEN typeof(new."height") IN ('text', 'blob') THEN length(CAST(new."height" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."depth") IN ('text', 'blob') THEN length(CAST(new."depth" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."frame_rate") IN ('text', 'blob') THEN length(CAST(new."frame_rate" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."color_primaries") IN ('text', 'blob') THEN length(CAST(new."color_primaries" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."color_transfer") IN ('text', 'blob') THEN length(CAST(new."color_transfer" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."color_space") IN ('text', 'blob') THEN length(CAST(new."color_space" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."dolby_vision") IN ('text', 'blob') THEN length(CAST(new."dolby_vision" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."channels") IN ('text', 'blob') THEN length(CAST(new."channels" AS BLOB)) ELSE 0 END)))) + ((((CASE WHEN typeof(new."layout") IN ('text', 'blob') THEN length(CAST(new."layout" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."sample_rate") IN ('text', 'blob') THEN length(CAST(new."sample_rate" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."bitrate") IN ('text', 'blob') THEN length(CAST(new."bitrate" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."language") IN ('text', 'blob') THEN length(CAST(new."language" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."title") IN ('text', 'blob') THEN length(CAST(new."title" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."is_default") IN ('text', 'blob') THEN length(CAST(new."is_default" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."forced") IN ('text', 'blob') THEN length(CAST(new."forced" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."present") IN ('text', 'blob') THEN length(CAST(new."present" AS BLOB)) ELSE 0 END))) + (((CASE WHEN typeof(new."events") IN ('text', 'blob') THEN length(CAST(new."events" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."image_canvas_height") IN ('text', 'blob') THEN length(CAST(new."image_canvas_height" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."image_line_height") IN ('text', 'blob') THEN length(CAST(new."image_line_height" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."image_ink_bottom") IN ('text', 'blob') THEN length(CAST(new."image_ink_bottom" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."active_left") IN ('text', 'blob') THEN length(CAST(new."active_left" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."active_top") IN ('text', 'blob') THEN length(CAST(new."active_top" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."active_width") IN ('text', 'blob') THEN length(CAST(new."active_width" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."active_height") IN ('text', 'blob') THEN length(CAST(new."active_height" AS BLOB)) ELSE 0 END))))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_streams"("library", "path", "ordinal", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."path", old."ordinal", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "streams" AS x WHERE x."library" = old."library" AND x."path" = old."path" AND x."ordinal" = old."ordinal"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "path", "ordinal") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_streams"("library", "path", "ordinal", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."path", new."ordinal", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "streams" AS x WHERE x."library" = new."library" AND x."path" = new."path" AND x."ordinal" = new."ordinal"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "path", "ordinal") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_update_streams" AFTER UPDATE ON "streams" WHEN NOT ((old."library", old."path", old."ordinal") IS NOT (new."library", new."path", new."ordinal")) AND ((old."kind" COLLATE BINARY, old."codec" COLLATE BINARY, old."profile" COLLATE BINARY, old."width" COLLATE BINARY, old."height" COLLATE BINARY, old."depth" COLLATE BINARY, old."frame_rate" COLLATE BINARY, old."color_primaries" COLLATE BINARY, old."color_transfer" COLLATE BINARY, old."color_space" COLLATE BINARY, old."dolby_vision" COLLATE BINARY, old."channels" COLLATE BINARY, old."layout" COLLATE BINARY, old."sample_rate" COLLATE BINARY, old."bitrate" COLLATE BINARY, old."language" COLLATE BINARY, old."title" COLLATE BINARY, old."is_default" COLLATE BINARY, old."forced" COLLATE BINARY, old."present" COLLATE BINARY, old."events" COLLATE BINARY, old."image_canvas_height" COLLATE BINARY, old."image_line_height" COLLATE BINARY, old."image_ink_bottom" COLLATE BINARY, old."active_left" COLLATE BINARY, old."active_top" COLLATE BINARY, old."active_width" COLLATE BINARY, old."active_height" COLLATE BINARY) IS NOT (new."kind" COLLATE BINARY, new."codec" COLLATE BINARY, new."profile" COLLATE BINARY, new."width" COLLATE BINARY, new."height" COLLATE BINARY, new."depth" COLLATE BINARY, new."frame_rate" COLLATE BINARY, new."color_primaries" COLLATE BINARY, new."color_transfer" COLLATE BINARY, new."color_space" COLLATE BINARY, new."dolby_vision" COLLATE BINARY, new."channels" COLLATE BINARY, new."layout" COLLATE BINARY, new."sample_rate" COLLATE BINARY, new."bitrate" COLLATE BINARY, new."language" COLLATE BINARY, new."title" COLLATE BINARY, new."is_default" COLLATE BINARY, new."forced" COLLATE BINARY, new."present" COLLATE BINARY, new."events" COLLATE BINARY, new."image_canvas_height" COLLATE BINARY, new."image_line_height" COLLATE BINARY, new."image_ink_bottom" COLLATE BINARY, new."active_left" COLLATE BINARY, new."active_top" COLLATE BINARY, new."active_width" COLLATE BINARY, new."active_height" COLLATE BINARY) OR (typeof(old."kind"), typeof(old."codec"), typeof(old."profile"), typeof(old."width"), typeof(old."height"), typeof(old."depth"), typeof(old."frame_rate"), typeof(old."color_primaries"), typeof(old."color_transfer"), typeof(old."color_space"), typeof(old."dolby_vision"), typeof(old."channels"), typeof(old."layout"), typeof(old."sample_rate"), typeof(old."bitrate"), typeof(old."language"), typeof(old."title"), typeof(old."is_default"), typeof(old."forced"), typeof(old."present"), typeof(old."events"), typeof(old."image_canvas_height"), typeof(old."image_line_height"), typeof(old."image_ink_bottom"), typeof(old."active_left"), typeof(old."active_top"), typeof(old."active_width"), typeof(old."active_height")) IS NOT (typeof(new."kind"), typeof(new."codec"), typeof(new."profile"), typeof(new."width"), typeof(new."height"), typeof(new."depth"), typeof(new."frame_rate"), typeof(new."color_primaries"), typeof(new."color_transfer"), typeof(new."color_space"), typeof(new."dolby_vision"), typeof(new."channels"), typeof(new."layout"), typeof(new."sample_rate"), typeof(new."bitrate"), typeof(new."language"), typeof(new."title"), typeof(new."is_default"), typeof(new."forced"), typeof(new."present"), typeof(new."events"), typeof(new."image_canvas_height"), typeof(new."image_line_height"), typeof(new."image_ink_bottom"), typeof(new."active_left"), typeof(new."active_top"), typeof(new."active_width"), typeof(new."active_height")) OR EXISTS (SELECT 1 FROM "liken_sync_streams" AS s WHERE s."library" = new."library" AND s."path" = new."path" AND s."ordinal" = new."ordinal" AND s.liken_at < 0)) BEGIN
  SELECT RAISE(ABORT, 'a row of table "streams" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."path") IN ('text', 'blob') THEN length(CAST(new."path" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."ordinal") IN ('text', 'blob') THEN length(CAST(new."ordinal" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."kind") IN ('text', 'blob') THEN length(CAST(new."kind" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."codec") IN ('text', 'blob') THEN length(CAST(new."codec" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."profile") IN ('text', 'blob') THEN length(CAST(new."profile" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."width") IN ('text', 'blob') THEN length(CAST(new."width" AS BLOB)) ELSE 0 END))) + (((CASE WHEN typeof(new."height") IN ('text', 'blob') THEN length(CAST(new."height" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."depth") IN ('text', 'blob') THEN length(CAST(new."depth" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."frame_rate") IN ('text', 'blob') THEN length(CAST(new."frame_rate" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."color_primaries") IN ('text', 'blob') THEN length(CAST(new."color_primaries" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."color_transfer") IN ('text', 'blob') THEN length(CAST(new."color_transfer" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."color_space") IN ('text', 'blob') THEN length(CAST(new."color_space" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."dolby_vision") IN ('text', 'blob') THEN length(CAST(new."dolby_vision" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."channels") IN ('text', 'blob') THEN length(CAST(new."channels" AS BLOB)) ELSE 0 END)))) + ((((CASE WHEN typeof(new."layout") IN ('text', 'blob') THEN length(CAST(new."layout" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."sample_rate") IN ('text', 'blob') THEN length(CAST(new."sample_rate" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."bitrate") IN ('text', 'blob') THEN length(CAST(new."bitrate" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."language") IN ('text', 'blob') THEN length(CAST(new."language" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."title") IN ('text', 'blob') THEN length(CAST(new."title" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."is_default") IN ('text', 'blob') THEN length(CAST(new."is_default" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."forced") IN ('text', 'blob') THEN length(CAST(new."forced" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."present") IN ('text', 'blob') THEN length(CAST(new."present" AS BLOB)) ELSE 0 END))) + (((CASE WHEN typeof(new."events") IN ('text', 'blob') THEN length(CAST(new."events" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."image_canvas_height") IN ('text', 'blob') THEN length(CAST(new."image_canvas_height" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."image_line_height") IN ('text', 'blob') THEN length(CAST(new."image_line_height" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."image_ink_bottom") IN ('text', 'blob') THEN length(CAST(new."image_ink_bottom" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."active_left") IN ('text', 'blob') THEN length(CAST(new."active_left" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."active_top") IN ('text', 'blob') THEN length(CAST(new."active_top" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."active_width") IN ('text', 'blob') THEN length(CAST(new."active_width" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."active_height") IN ('text', 'blob') THEN length(CAST(new."active_height" AS BLOB)) ELSE 0 END))))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_streams"("library", "path", "ordinal", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."path", new."ordinal", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "streams" AS x WHERE x."library" = new."library" AND x."path" = new."path" AND x."ordinal" = new."ordinal"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "path", "ordinal") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TABLE "liken_sync_marks"("library" TEXT NOT NULL, "path" TEXT NOT NULL, "ordinal" INTEGER NOT NULL,
  liken_seq INTEGER NOT NULL,
  liken_edits INTEGER NOT NULL,
  liken_at INTEGER NOT NULL,
  liken_site INTEGER NOT NULL,
  liken_n INTEGER NOT NULL,
  liken_lo INTEGER NOT NULL,
  liken_past TEXT NOT NULL,
  liken_dead INTEGER NOT NULL,
  liken_sum BLOB,
  liken_sealed INTEGER NOT NULL,
  liken_leaf INTEGER,
  PRIMARY KEY ("library", "path", "ordinal"));
CREATE INDEX "liken_seq_marks" ON "liken_sync_marks"(liken_seq, liken_edits);
CREATE INDEX "liken_leaf_marks" ON "liken_sync_marks"(liken_leaf, liken_sum) WHERE liken_leaf IS NOT NULL;
CREATE INDEX "liken_doubtful_marks" ON "liken_sync_marks"(liken_at) WHERE liken_at < 0;
CREATE TRIGGER "liken_insert_marks" AFTER INSERT ON "marks" BEGIN
  SELECT RAISE(ABORT, 'a row of table "marks" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE (((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."path") IN ('text', 'blob') THEN length(CAST(new."path" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."ordinal") IN ('text', 'blob') THEN length(CAST(new."ordinal" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."kind") IN ('text', 'blob') THEN length(CAST(new."kind" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."start_ms") IN ('text', 'blob') THEN length(CAST(new."start_ms" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."end_ms") IN ('text', 'blob') THEN length(CAST(new."end_ms" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."source") IN ('text', 'blob') THEN length(CAST(new."source" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."confidence") IN ('text', 'blob') THEN length(CAST(new."confidence" AS BLOB)) ELSE 0 END))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_marks"("library", "path", "ordinal", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."path", new."ordinal", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "marks" AS x WHERE x."library" = new."library" AND x."path" = new."path" AND x."ordinal" = new."ordinal"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "path", "ordinal") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_delete_marks" AFTER DELETE ON "marks" BEGIN
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_marks"("library", "path", "ordinal", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."path", old."ordinal", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "marks" AS x WHERE x."library" = old."library" AND x."path" = old."path" AND x."ordinal" = old."ordinal"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "path", "ordinal") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_move_marks" AFTER UPDATE OF "library", "path", "ordinal" ON "marks" WHEN (old."library", old."path", old."ordinal") IS NOT (new."library", new."path", new."ordinal") BEGIN
  SELECT RAISE(ABORT, 'a row of table "marks" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE (((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."path") IN ('text', 'blob') THEN length(CAST(new."path" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."ordinal") IN ('text', 'blob') THEN length(CAST(new."ordinal" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."kind") IN ('text', 'blob') THEN length(CAST(new."kind" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."start_ms") IN ('text', 'blob') THEN length(CAST(new."start_ms" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."end_ms") IN ('text', 'blob') THEN length(CAST(new."end_ms" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."source") IN ('text', 'blob') THEN length(CAST(new."source" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."confidence") IN ('text', 'blob') THEN length(CAST(new."confidence" AS BLOB)) ELSE 0 END))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_marks"("library", "path", "ordinal", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."path", old."ordinal", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "marks" AS x WHERE x."library" = old."library" AND x."path" = old."path" AND x."ordinal" = old."ordinal"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "path", "ordinal") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_marks"("library", "path", "ordinal", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."path", new."ordinal", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "marks" AS x WHERE x."library" = new."library" AND x."path" = new."path" AND x."ordinal" = new."ordinal"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "path", "ordinal") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_update_marks" AFTER UPDATE ON "marks" WHEN NOT ((old."library", old."path", old."ordinal") IS NOT (new."library", new."path", new."ordinal")) AND ((old."kind" COLLATE BINARY, old."start_ms" COLLATE BINARY, old."end_ms" COLLATE BINARY, old."source" COLLATE BINARY, old."confidence" COLLATE BINARY) IS NOT (new."kind" COLLATE BINARY, new."start_ms" COLLATE BINARY, new."end_ms" COLLATE BINARY, new."source" COLLATE BINARY, new."confidence" COLLATE BINARY) OR (typeof(old."kind"), typeof(old."start_ms"), typeof(old."end_ms"), typeof(old."source"), typeof(old."confidence")) IS NOT (typeof(new."kind"), typeof(new."start_ms"), typeof(new."end_ms"), typeof(new."source"), typeof(new."confidence")) OR EXISTS (SELECT 1 FROM "liken_sync_marks" AS s WHERE s."library" = new."library" AND s."path" = new."path" AND s."ordinal" = new."ordinal" AND s.liken_at < 0)) BEGIN
  SELECT RAISE(ABORT, 'a row of table "marks" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE (((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."path") IN ('text', 'blob') THEN length(CAST(new."path" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."ordinal") IN ('text', 'blob') THEN length(CAST(new."ordinal" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."kind") IN ('text', 'blob') THEN length(CAST(new."kind" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."start_ms") IN ('text', 'blob') THEN length(CAST(new."start_ms" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."end_ms") IN ('text', 'blob') THEN length(CAST(new."end_ms" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."source") IN ('text', 'blob') THEN length(CAST(new."source" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."confidence") IN ('text', 'blob') THEN length(CAST(new."confidence" AS BLOB)) ELSE 0 END))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_marks"("library", "path", "ordinal", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."path", new."ordinal", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "marks" AS x WHERE x."library" = new."library" AND x."path" = new."path" AND x."ordinal" = new."ordinal"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "path", "ordinal") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TABLE "liken_sync_dialogue"("library" TEXT NOT NULL, "path" TEXT NOT NULL, "language" TEXT NOT NULL,
  liken_seq INTEGER NOT NULL,
  liken_edits INTEGER NOT NULL,
  liken_at INTEGER NOT NULL,
  liken_site INTEGER NOT NULL,
  liken_n INTEGER NOT NULL,
  liken_lo INTEGER NOT NULL,
  liken_past TEXT NOT NULL,
  liken_dead INTEGER NOT NULL,
  liken_sum BLOB,
  liken_sealed INTEGER NOT NULL,
  liken_leaf INTEGER,
  PRIMARY KEY ("library", "path", "language"));
CREATE INDEX "liken_seq_dialogue" ON "liken_sync_dialogue"(liken_seq, liken_edits);
CREATE INDEX "liken_leaf_dialogue" ON "liken_sync_dialogue"(liken_leaf, liken_sum) WHERE liken_leaf IS NOT NULL;
CREATE INDEX "liken_doubtful_dialogue" ON "liken_sync_dialogue"(liken_at) WHERE liken_at < 0;
CREATE TRIGGER "liken_insert_dialogue" AFTER INSERT ON "dialogue" BEGIN
  SELECT RAISE(ABORT, 'a row of table "dialogue" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."path") IN ('text', 'blob') THEN length(CAST(new."path" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."language") IN ('text', 'blob') THEN length(CAST(new."language" AS BLOB)) ELSE 0 END)) + (CASE WHEN typeof(new."text") IN ('text', 'blob') THEN length(CAST(new."text" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."source") IN ('text', 'blob') THEN length(CAST(new."source" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."modified") IN ('text', 'blob') THEN length(CAST(new."modified" AS BLOB)) ELSE 0 END))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_dialogue"("library", "path", "language", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."path", new."language", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "dialogue" AS x WHERE x."library" = new."library" AND x."path" = new."path" AND x."language" = new."language"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "path", "language") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_delete_dialogue" AFTER DELETE ON "dialogue" BEGIN
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_dialogue"("library", "path", "language", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."path", old."language", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "dialogue" AS x WHERE x."library" = old."library" AND x."path" = old."path" AND x."language" = old."language"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "path", "language") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_move_dialogue" AFTER UPDATE OF "library", "path", "language" ON "dialogue" WHEN (old."library", old."path", old."language") IS NOT (new."library", new."path", new."language") BEGIN
  SELECT RAISE(ABORT, 'a row of table "dialogue" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."path") IN ('text', 'blob') THEN length(CAST(new."path" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."language") IN ('text', 'blob') THEN length(CAST(new."language" AS BLOB)) ELSE 0 END)) + (CASE WHEN typeof(new."text") IN ('text', 'blob') THEN length(CAST(new."text" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."source") IN ('text', 'blob') THEN length(CAST(new."source" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."modified") IN ('text', 'blob') THEN length(CAST(new."modified" AS BLOB)) ELSE 0 END))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_dialogue"("library", "path", "language", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."path", old."language", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "dialogue" AS x WHERE x."library" = old."library" AND x."path" = old."path" AND x."language" = old."language"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "path", "language") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_dialogue"("library", "path", "language", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."path", new."language", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "dialogue" AS x WHERE x."library" = new."library" AND x."path" = new."path" AND x."language" = new."language"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "path", "language") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_update_dialogue" AFTER UPDATE ON "dialogue" WHEN NOT ((old."library", old."path", old."language") IS NOT (new."library", new."path", new."language")) AND ((old."text" COLLATE BINARY, old."source" COLLATE BINARY, old."modified" COLLATE BINARY) IS NOT (new."text" COLLATE BINARY, new."source" COLLATE BINARY, new."modified" COLLATE BINARY) OR (typeof(old."text"), typeof(old."source"), typeof(old."modified")) IS NOT (typeof(new."text"), typeof(new."source"), typeof(new."modified")) OR EXISTS (SELECT 1 FROM "liken_sync_dialogue" AS s WHERE s."library" = new."library" AND s."path" = new."path" AND s."language" = new."language" AND s.liken_at < 0)) BEGIN
  SELECT RAISE(ABORT, 'a row of table "dialogue" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."path") IN ('text', 'blob') THEN length(CAST(new."path" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."language") IN ('text', 'blob') THEN length(CAST(new."language" AS BLOB)) ELSE 0 END)) + (CASE WHEN typeof(new."text") IN ('text', 'blob') THEN length(CAST(new."text" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."source") IN ('text', 'blob') THEN length(CAST(new."source" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."modified") IN ('text', 'blob') THEN length(CAST(new."modified" AS BLOB)) ELSE 0 END))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_dialogue"("library", "path", "language", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."path", new."language", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "dialogue" AS x WHERE x."library" = new."library" AND x."path" = new."path" AND x."language" = new."language"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "path", "language") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TABLE "liken_sync_file_items"("library" TEXT NOT NULL, "path" TEXT NOT NULL, "item" TEXT NOT NULL,
  liken_seq INTEGER NOT NULL,
  liken_edits INTEGER NOT NULL,
  liken_at INTEGER NOT NULL,
  liken_site INTEGER NOT NULL,
  liken_n INTEGER NOT NULL,
  liken_lo INTEGER NOT NULL,
  liken_past TEXT NOT NULL,
  liken_dead INTEGER NOT NULL,
  liken_sum BLOB,
  liken_sealed INTEGER NOT NULL,
  liken_leaf INTEGER,
  PRIMARY KEY ("library", "path", "item"));
CREATE INDEX "liken_seq_file_items" ON "liken_sync_file_items"(liken_seq, liken_edits);
CREATE INDEX "liken_leaf_file_items" ON "liken_sync_file_items"(liken_leaf, liken_sum) WHERE liken_leaf IS NOT NULL;
CREATE INDEX "liken_doubtful_file_items" ON "liken_sync_file_items"(liken_at) WHERE liken_at < 0;
CREATE TRIGGER "liken_insert_file_items" AFTER INSERT ON "file_items" BEGIN
  SELECT RAISE(ABORT, 'a row of table "file_items" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."path") IN ('text', 'blob') THEN length(CAST(new."path" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."item") IN ('text', 'blob') THEN length(CAST(new."item" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."part") IN ('text', 'blob') THEN length(CAST(new."part" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."parts") IN ('text', 'blob') THEN length(CAST(new."parts" AS BLOB)) ELSE 0 END))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_file_items"("library", "path", "item", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."path", new."item", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "file_items" AS x WHERE x."library" = new."library" AND x."path" = new."path" AND x."item" = new."item"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "path", "item") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_delete_file_items" AFTER DELETE ON "file_items" BEGIN
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_file_items"("library", "path", "item", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."path", old."item", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "file_items" AS x WHERE x."library" = old."library" AND x."path" = old."path" AND x."item" = old."item"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "path", "item") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_move_file_items" AFTER UPDATE OF "library", "path", "item" ON "file_items" WHEN (old."library", old."path", old."item") IS NOT (new."library", new."path", new."item") BEGIN
  SELECT RAISE(ABORT, 'a row of table "file_items" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."path") IN ('text', 'blob') THEN length(CAST(new."path" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."item") IN ('text', 'blob') THEN length(CAST(new."item" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."part") IN ('text', 'blob') THEN length(CAST(new."part" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."parts") IN ('text', 'blob') THEN length(CAST(new."parts" AS BLOB)) ELSE 0 END))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_file_items"("library", "path", "item", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."path", old."item", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "file_items" AS x WHERE x."library" = old."library" AND x."path" = old."path" AND x."item" = old."item"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "path", "item") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_file_items"("library", "path", "item", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."path", new."item", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "file_items" AS x WHERE x."library" = new."library" AND x."path" = new."path" AND x."item" = new."item"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "path", "item") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_update_file_items" AFTER UPDATE ON "file_items" WHEN NOT ((old."library", old."path", old."item") IS NOT (new."library", new."path", new."item")) AND ((old."part" COLLATE BINARY, old."parts" COLLATE BINARY) IS NOT (new."part" COLLATE BINARY, new."parts" COLLATE BINARY) OR (typeof(old."part"), typeof(old."parts")) IS NOT (typeof(new."part"), typeof(new."parts")) OR EXISTS (SELECT 1 FROM "liken_sync_file_items" AS s WHERE s."library" = new."library" AND s."path" = new."path" AND s."item" = new."item" AND s.liken_at < 0)) BEGIN
  SELECT RAISE(ABORT, 'a row of table "file_items" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."path") IN ('text', 'blob') THEN length(CAST(new."path" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."item") IN ('text', 'blob') THEN length(CAST(new."item" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."part") IN ('text', 'blob') THEN length(CAST(new."part" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."parts") IN ('text', 'blob') THEN length(CAST(new."parts" AS BLOB)) ELSE 0 END))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_file_items"("library", "path", "item", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."path", new."item", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "file_items" AS x WHERE x."library" = new."library" AND x."path" = new."path" AND x."item" = new."item"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "path", "item") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TABLE "liken_sync_aliases"("library" TEXT NOT NULL, "alias" TEXT NOT NULL,
  liken_seq INTEGER NOT NULL,
  liken_edits INTEGER NOT NULL,
  liken_at INTEGER NOT NULL,
  liken_site INTEGER NOT NULL,
  liken_n INTEGER NOT NULL,
  liken_lo INTEGER NOT NULL,
  liken_past TEXT NOT NULL,
  liken_dead INTEGER NOT NULL,
  liken_sum BLOB,
  liken_sealed INTEGER NOT NULL,
  liken_leaf INTEGER,
  PRIMARY KEY ("library", "alias"));
CREATE INDEX "liken_seq_aliases" ON "liken_sync_aliases"(liken_seq, liken_edits);
CREATE INDEX "liken_leaf_aliases" ON "liken_sync_aliases"(liken_leaf, liken_sum) WHERE liken_leaf IS NOT NULL;
CREATE INDEX "liken_doubtful_aliases" ON "liken_sync_aliases"(liken_at) WHERE liken_at < 0;
CREATE TRIGGER "liken_insert_aliases" AFTER INSERT ON "aliases" BEGIN
  SELECT RAISE(ABORT, 'a row of table "aliases" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."alias") IN ('text', 'blob') THEN length(CAST(new."alias" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."item") IN ('text', 'blob') THEN length(CAST(new."item" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."source") IN ('text', 'blob') THEN length(CAST(new."source" AS BLOB)) ELSE 0 END)) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_aliases"("library", "alias", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."alias", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "aliases" AS x WHERE x."library" = new."library" AND x."alias" = new."alias"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "alias") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_delete_aliases" AFTER DELETE ON "aliases" BEGIN
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_aliases"("library", "alias", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."alias", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "aliases" AS x WHERE x."library" = old."library" AND x."alias" = old."alias"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "alias") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_move_aliases" AFTER UPDATE OF "library", "alias" ON "aliases" WHEN (old."library", old."alias") IS NOT (new."library", new."alias") BEGIN
  SELECT RAISE(ABORT, 'a row of table "aliases" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."alias") IN ('text', 'blob') THEN length(CAST(new."alias" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."item") IN ('text', 'blob') THEN length(CAST(new."item" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."source") IN ('text', 'blob') THEN length(CAST(new."source" AS BLOB)) ELSE 0 END)) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_aliases"("library", "alias", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."alias", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "aliases" AS x WHERE x."library" = old."library" AND x."alias" = old."alias"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "alias") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_aliases"("library", "alias", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."alias", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "aliases" AS x WHERE x."library" = new."library" AND x."alias" = new."alias"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "alias") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_update_aliases" AFTER UPDATE ON "aliases" WHEN NOT ((old."library", old."alias") IS NOT (new."library", new."alias")) AND ((old."item" COLLATE BINARY, old."source" COLLATE BINARY) IS NOT (new."item" COLLATE BINARY, new."source" COLLATE BINARY) OR (typeof(old."item"), typeof(old."source")) IS NOT (typeof(new."item"), typeof(new."source")) OR EXISTS (SELECT 1 FROM "liken_sync_aliases" AS s WHERE s."library" = new."library" AND s."alias" = new."alias" AND s.liken_at < 0)) BEGIN
  SELECT RAISE(ABORT, 'a row of table "aliases" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."alias") IN ('text', 'blob') THEN length(CAST(new."alias" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."item") IN ('text', 'blob') THEN length(CAST(new."item" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."source") IN ('text', 'blob') THEN length(CAST(new."source" AS BLOB)) ELSE 0 END)) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_aliases"("library", "alias", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."alias", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "aliases" AS x WHERE x."library" = new."library" AND x."alias" = new."alias"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "alias") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TABLE "liken_sync_runs"("library" TEXT NOT NULL, "worker" TEXT NOT NULL,
  liken_seq INTEGER NOT NULL,
  liken_edits INTEGER NOT NULL,
  liken_at INTEGER NOT NULL,
  liken_site INTEGER NOT NULL,
  liken_n INTEGER NOT NULL,
  liken_lo INTEGER NOT NULL,
  liken_past TEXT NOT NULL,
  liken_dead INTEGER NOT NULL,
  liken_sum BLOB,
  liken_sealed INTEGER NOT NULL,
  liken_leaf INTEGER,
  PRIMARY KEY ("library", "worker"));
CREATE INDEX "liken_seq_runs" ON "liken_sync_runs"(liken_seq, liken_edits);
CREATE INDEX "liken_leaf_runs" ON "liken_sync_runs"(liken_leaf, liken_sum) WHERE liken_leaf IS NOT NULL;
CREATE INDEX "liken_doubtful_runs" ON "liken_sync_runs"(liken_at) WHERE liken_at < 0;
CREATE TRIGGER "liken_insert_runs" AFTER INSERT ON "runs" BEGIN
  SELECT RAISE(ABORT, 'a row of table "runs" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE (((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."worker") IN ('text', 'blob') THEN length(CAST(new."worker" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."job") IN ('text', 'blob') THEN length(CAST(new."job" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."started") IN ('text', 'blob') THEN length(CAST(new."started" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."finished") IN ('text', 'blob') THEN length(CAST(new."finished" AS BLOB)) ELSE 0 END))) + ((CASE WHEN typeof(new."unidentified") IN ('text', 'blob') THEN length(CAST(new."unidentified" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."removed") IN ('text', 'blob') THEN length(CAST(new."removed" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."commit_id") IN ('text', 'blob') THEN length(CAST(new."commit_id" AS BLOB)) ELSE 0 END)) + (CASE WHEN typeof(new."failure") IN ('text', 'blob') THEN length(CAST(new."failure" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."actor") IN ('text', 'blob') THEN length(CAST(new."actor" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."version") IN ('text', 'blob') THEN length(CAST(new."version" AS BLOB)) ELSE 0 END)))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_runs"("library", "worker", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."worker", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "runs" AS x WHERE x."library" = new."library" AND x."worker" = new."worker"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "worker") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_delete_runs" AFTER DELETE ON "runs" BEGIN
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_runs"("library", "worker", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."worker", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "runs" AS x WHERE x."library" = old."library" AND x."worker" = old."worker"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "worker") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_move_runs" AFTER UPDATE OF "library", "worker" ON "runs" WHEN (old."library", old."worker") IS NOT (new."library", new."worker") BEGIN
  SELECT RAISE(ABORT, 'a row of table "runs" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE (((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."worker") IN ('text', 'blob') THEN length(CAST(new."worker" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."job") IN ('text', 'blob') THEN length(CAST(new."job" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."started") IN ('text', 'blob') THEN length(CAST(new."started" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."finished") IN ('text', 'blob') THEN length(CAST(new."finished" AS BLOB)) ELSE 0 END))) + ((CASE WHEN typeof(new."unidentified") IN ('text', 'blob') THEN length(CAST(new."unidentified" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."removed") IN ('text', 'blob') THEN length(CAST(new."removed" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."commit_id") IN ('text', 'blob') THEN length(CAST(new."commit_id" AS BLOB)) ELSE 0 END)) + (CASE WHEN typeof(new."failure") IN ('text', 'blob') THEN length(CAST(new."failure" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."actor") IN ('text', 'blob') THEN length(CAST(new."actor" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."version") IN ('text', 'blob') THEN length(CAST(new."version" AS BLOB)) ELSE 0 END)))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_runs"("library", "worker", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."worker", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "runs" AS x WHERE x."library" = old."library" AND x."worker" = old."worker"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "worker") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_runs"("library", "worker", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."worker", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "runs" AS x WHERE x."library" = new."library" AND x."worker" = new."worker"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "worker") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_update_runs" AFTER UPDATE ON "runs" WHEN NOT ((old."library", old."worker") IS NOT (new."library", new."worker")) AND ((old."job" COLLATE BINARY, old."started" COLLATE BINARY, old."finished" COLLATE BINARY, old."unidentified" COLLATE BINARY, old."removed" COLLATE BINARY, old."commit_id" COLLATE BINARY, old."failure" COLLATE BINARY, old."actor" COLLATE BINARY, old."version" COLLATE BINARY) IS NOT (new."job" COLLATE BINARY, new."started" COLLATE BINARY, new."finished" COLLATE BINARY, new."unidentified" COLLATE BINARY, new."removed" COLLATE BINARY, new."commit_id" COLLATE BINARY, new."failure" COLLATE BINARY, new."actor" COLLATE BINARY, new."version" COLLATE BINARY) OR (typeof(old."job"), typeof(old."started"), typeof(old."finished"), typeof(old."unidentified"), typeof(old."removed"), typeof(old."commit_id"), typeof(old."failure"), typeof(old."actor"), typeof(old."version")) IS NOT (typeof(new."job"), typeof(new."started"), typeof(new."finished"), typeof(new."unidentified"), typeof(new."removed"), typeof(new."commit_id"), typeof(new."failure"), typeof(new."actor"), typeof(new."version")) OR EXISTS (SELECT 1 FROM "liken_sync_runs" AS s WHERE s."library" = new."library" AND s."worker" = new."worker" AND s.liken_at < 0)) BEGIN
  SELECT RAISE(ABORT, 'a row of table "runs" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE (((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."worker") IN ('text', 'blob') THEN length(CAST(new."worker" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."job") IN ('text', 'blob') THEN length(CAST(new."job" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."started") IN ('text', 'blob') THEN length(CAST(new."started" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."finished") IN ('text', 'blob') THEN length(CAST(new."finished" AS BLOB)) ELSE 0 END))) + ((CASE WHEN typeof(new."unidentified") IN ('text', 'blob') THEN length(CAST(new."unidentified" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."removed") IN ('text', 'blob') THEN length(CAST(new."removed" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."commit_id") IN ('text', 'blob') THEN length(CAST(new."commit_id" AS BLOB)) ELSE 0 END)) + (CASE WHEN typeof(new."failure") IN ('text', 'blob') THEN length(CAST(new."failure" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."actor") IN ('text', 'blob') THEN length(CAST(new."actor" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."version") IN ('text', 'blob') THEN length(CAST(new."version" AS BLOB)) ELSE 0 END)))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_runs"("library", "worker", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."worker", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "runs" AS x WHERE x."library" = new."library" AND x."worker" = new."worker"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "worker") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TABLE "liken_sync_confirmations"("library" TEXT NOT NULL, "worker" TEXT NOT NULL, "job" TEXT NOT NULL, "confirmer" TEXT NOT NULL,
  liken_seq INTEGER NOT NULL,
  liken_edits INTEGER NOT NULL,
  liken_at INTEGER NOT NULL,
  liken_site INTEGER NOT NULL,
  liken_n INTEGER NOT NULL,
  liken_lo INTEGER NOT NULL,
  liken_past TEXT NOT NULL,
  liken_dead INTEGER NOT NULL,
  liken_sum BLOB,
  liken_sealed INTEGER NOT NULL,
  liken_leaf INTEGER,
  PRIMARY KEY ("library", "worker", "job", "confirmer"));
CREATE INDEX "liken_seq_confirmations" ON "liken_sync_confirmations"(liken_seq, liken_edits);
CREATE INDEX "liken_leaf_confirmations" ON "liken_sync_confirmations"(liken_leaf, liken_sum) WHERE liken_leaf IS NOT NULL;
CREATE INDEX "liken_doubtful_confirmations" ON "liken_sync_confirmations"(liken_at) WHERE liken_at < 0;
CREATE TRIGGER "liken_insert_confirmations" AFTER INSERT ON "confirmations" BEGIN
  SELECT RAISE(ABORT, 'a row of table "confirmations" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."worker") IN ('text', 'blob') THEN length(CAST(new."worker" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."job") IN ('text', 'blob') THEN length(CAST(new."job" AS BLOB)) ELSE 0 END)) + (CASE WHEN typeof(new."confirmer") IN ('text', 'blob') THEN length(CAST(new."confirmer" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."confirmed") IN ('text', 'blob') THEN length(CAST(new."confirmed" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."version") IN ('text', 'blob') THEN length(CAST(new."version" AS BLOB)) ELSE 0 END))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_confirmations"("library", "worker", "job", "confirmer", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."worker", new."job", new."confirmer", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "confirmations" AS x WHERE x."library" = new."library" AND x."worker" = new."worker" AND x."job" = new."job" AND x."confirmer" = new."confirmer"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "worker", "job", "confirmer") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_delete_confirmations" AFTER DELETE ON "confirmations" BEGIN
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_confirmations"("library", "worker", "job", "confirmer", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."worker", old."job", old."confirmer", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "confirmations" AS x WHERE x."library" = old."library" AND x."worker" = old."worker" AND x."job" = old."job" AND x."confirmer" = old."confirmer"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "worker", "job", "confirmer") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_move_confirmations" AFTER UPDATE OF "library", "worker", "job", "confirmer" ON "confirmations" WHEN (old."library", old."worker", old."job", old."confirmer") IS NOT (new."library", new."worker", new."job", new."confirmer") BEGIN
  SELECT RAISE(ABORT, 'a row of table "confirmations" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."worker") IN ('text', 'blob') THEN length(CAST(new."worker" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."job") IN ('text', 'blob') THEN length(CAST(new."job" AS BLOB)) ELSE 0 END)) + (CASE WHEN typeof(new."confirmer") IN ('text', 'blob') THEN length(CAST(new."confirmer" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."confirmed") IN ('text', 'blob') THEN length(CAST(new."confirmed" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."version") IN ('text', 'blob') THEN length(CAST(new."version" AS BLOB)) ELSE 0 END))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_confirmations"("library", "worker", "job", "confirmer", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."worker", old."job", old."confirmer", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "confirmations" AS x WHERE x."library" = old."library" AND x."worker" = old."worker" AND x."job" = old."job" AND x."confirmer" = old."confirmer"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "worker", "job", "confirmer") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_confirmations"("library", "worker", "job", "confirmer", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."worker", new."job", new."confirmer", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "confirmations" AS x WHERE x."library" = new."library" AND x."worker" = new."worker" AND x."job" = new."job" AND x."confirmer" = new."confirmer"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "worker", "job", "confirmer") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_update_confirmations" AFTER UPDATE ON "confirmations" WHEN NOT ((old."library", old."worker", old."job", old."confirmer") IS NOT (new."library", new."worker", new."job", new."confirmer")) AND ((old."confirmed" COLLATE BINARY, old."version" COLLATE BINARY) IS NOT (new."confirmed" COLLATE BINARY, new."version" COLLATE BINARY) OR (typeof(old."confirmed"), typeof(old."version")) IS NOT (typeof(new."confirmed"), typeof(new."version")) OR EXISTS (SELECT 1 FROM "liken_sync_confirmations" AS s WHERE s."library" = new."library" AND s."worker" = new."worker" AND s."job" = new."job" AND s."confirmer" = new."confirmer" AND s.liken_at < 0)) BEGIN
  SELECT RAISE(ABORT, 'a row of table "confirmations" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."worker") IN ('text', 'blob') THEN length(CAST(new."worker" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."job") IN ('text', 'blob') THEN length(CAST(new."job" AS BLOB)) ELSE 0 END)) + (CASE WHEN typeof(new."confirmer") IN ('text', 'blob') THEN length(CAST(new."confirmer" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."confirmed") IN ('text', 'blob') THEN length(CAST(new."confirmed" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."version") IN ('text', 'blob') THEN length(CAST(new."version" AS BLOB)) ELSE 0 END))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_confirmations"("library", "worker", "job", "confirmer", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."worker", new."job", new."confirmer", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "confirmations" AS x WHERE x."library" = new."library" AND x."worker" = new."worker" AND x."job" = new."job" AND x."confirmer" = new."confirmer"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "worker", "job", "confirmer") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TABLE "liken_sync_attempts"("library" TEXT NOT NULL, "item" TEXT NOT NULL, "concern" TEXT NOT NULL,
  liken_seq INTEGER NOT NULL,
  liken_edits INTEGER NOT NULL,
  liken_at INTEGER NOT NULL,
  liken_site INTEGER NOT NULL,
  liken_n INTEGER NOT NULL,
  liken_lo INTEGER NOT NULL,
  liken_past TEXT NOT NULL,
  liken_dead INTEGER NOT NULL,
  liken_sum BLOB,
  liken_sealed INTEGER NOT NULL,
  liken_leaf INTEGER,
  PRIMARY KEY ("library", "item", "concern"));
CREATE INDEX "liken_seq_attempts" ON "liken_sync_attempts"(liken_seq, liken_edits);
CREATE INDEX "liken_leaf_attempts" ON "liken_sync_attempts"(liken_leaf, liken_sum) WHERE liken_leaf IS NOT NULL;
CREATE INDEX "liken_doubtful_attempts" ON "liken_sync_attempts"(liken_at) WHERE liken_at < 0;
CREATE TRIGGER "liken_insert_attempts" AFTER INSERT ON "attempts" BEGIN
  SELECT RAISE(ABORT, 'a row of table "attempts" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."item") IN ('text', 'blob') THEN length(CAST(new."item" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."concern") IN ('text', 'blob') THEN length(CAST(new."concern" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."at") IN ('text', 'blob') THEN length(CAST(new."at" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."result") IN ('text', 'blob') THEN length(CAST(new."result" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."provider") IN ('text', 'blob') THEN length(CAST(new."provider" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."dataset_modified") IN ('text', 'blob') THEN length(CAST(new."dataset_modified" AS BLOB)) ELSE 0 END))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_attempts"("library", "item", "concern", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."item", new."concern", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "attempts" AS x WHERE x."library" = new."library" AND x."item" = new."item" AND x."concern" = new."concern"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "item", "concern") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_delete_attempts" AFTER DELETE ON "attempts" BEGIN
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_attempts"("library", "item", "concern", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."item", old."concern", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "attempts" AS x WHERE x."library" = old."library" AND x."item" = old."item" AND x."concern" = old."concern"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "item", "concern") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_move_attempts" AFTER UPDATE OF "library", "item", "concern" ON "attempts" WHEN (old."library", old."item", old."concern") IS NOT (new."library", new."item", new."concern") BEGIN
  SELECT RAISE(ABORT, 'a row of table "attempts" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."item") IN ('text', 'blob') THEN length(CAST(new."item" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."concern") IN ('text', 'blob') THEN length(CAST(new."concern" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."at") IN ('text', 'blob') THEN length(CAST(new."at" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."result") IN ('text', 'blob') THEN length(CAST(new."result" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."provider") IN ('text', 'blob') THEN length(CAST(new."provider" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."dataset_modified") IN ('text', 'blob') THEN length(CAST(new."dataset_modified" AS BLOB)) ELSE 0 END))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_attempts"("library", "item", "concern", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."item", old."concern", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "attempts" AS x WHERE x."library" = old."library" AND x."item" = old."item" AND x."concern" = old."concern"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "item", "concern") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_attempts"("library", "item", "concern", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."item", new."concern", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "attempts" AS x WHERE x."library" = new."library" AND x."item" = new."item" AND x."concern" = new."concern"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "item", "concern") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_update_attempts" AFTER UPDATE ON "attempts" WHEN NOT ((old."library", old."item", old."concern") IS NOT (new."library", new."item", new."concern")) AND ((old."at" COLLATE BINARY, old."result" COLLATE BINARY, old."provider" COLLATE BINARY, old."dataset_modified" COLLATE BINARY) IS NOT (new."at" COLLATE BINARY, new."result" COLLATE BINARY, new."provider" COLLATE BINARY, new."dataset_modified" COLLATE BINARY) OR (typeof(old."at"), typeof(old."result"), typeof(old."provider"), typeof(old."dataset_modified")) IS NOT (typeof(new."at"), typeof(new."result"), typeof(new."provider"), typeof(new."dataset_modified")) OR EXISTS (SELECT 1 FROM "liken_sync_attempts" AS s WHERE s."library" = new."library" AND s."item" = new."item" AND s."concern" = new."concern" AND s.liken_at < 0)) BEGIN
  SELECT RAISE(ABORT, 'a row of table "attempts" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."item") IN ('text', 'blob') THEN length(CAST(new."item" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."concern") IN ('text', 'blob') THEN length(CAST(new."concern" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."at") IN ('text', 'blob') THEN length(CAST(new."at" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."result") IN ('text', 'blob') THEN length(CAST(new."result" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."provider") IN ('text', 'blob') THEN length(CAST(new."provider" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."dataset_modified") IN ('text', 'blob') THEN length(CAST(new."dataset_modified" AS BLOB)) ELSE 0 END))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_attempts"("library", "item", "concern", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."item", new."concern", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "attempts" AS x WHERE x."library" = new."library" AND x."item" = new."item" AND x."concern" = new."concern"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "item", "concern") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TABLE "liken_sync_contributors"("library" TEXT NOT NULL, "path" TEXT NOT NULL,
  liken_seq INTEGER NOT NULL,
  liken_edits INTEGER NOT NULL,
  liken_at INTEGER NOT NULL,
  liken_site INTEGER NOT NULL,
  liken_n INTEGER NOT NULL,
  liken_lo INTEGER NOT NULL,
  liken_past TEXT NOT NULL,
  liken_dead INTEGER NOT NULL,
  liken_sum BLOB,
  liken_sealed INTEGER NOT NULL,
  liken_leaf INTEGER,
  PRIMARY KEY ("library", "path"));
CREATE INDEX "liken_seq_contributors" ON "liken_sync_contributors"(liken_seq, liken_edits);
CREATE INDEX "liken_leaf_contributors" ON "liken_sync_contributors"(liken_leaf, liken_sum) WHERE liken_leaf IS NOT NULL;
CREATE INDEX "liken_doubtful_contributors" ON "liken_sync_contributors"(liken_at) WHERE liken_at < 0;
CREATE TRIGGER "liken_insert_contributors" AFTER INSERT ON "contributors" BEGIN
  SELECT RAISE(ABORT, 'a row of table "contributors" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE (((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."path") IN ('text', 'blob') THEN length(CAST(new."path" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."name") IN ('text', 'blob') THEN length(CAST(new."name" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."born") IN ('text', 'blob') THEN length(CAST(new."born" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."died") IN ('text', 'blob') THEN length(CAST(new."died" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."biography") IN ('text', 'blob') THEN length(CAST(new."biography" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."headshot") IN ('text', 'blob') THEN length(CAST(new."headshot" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."died_found") IN ('text', 'blob') THEN length(CAST(new."died_found" AS BLOB)) ELSE 0 END))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_contributors"("library", "path", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."path", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "contributors" AS x WHERE x."library" = new."library" AND x."path" = new."path"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "path") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_delete_contributors" AFTER DELETE ON "contributors" BEGIN
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_contributors"("library", "path", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."path", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "contributors" AS x WHERE x."library" = old."library" AND x."path" = old."path"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "path") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_move_contributors" AFTER UPDATE OF "library", "path" ON "contributors" WHEN (old."library", old."path") IS NOT (new."library", new."path") BEGIN
  SELECT RAISE(ABORT, 'a row of table "contributors" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE (((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."path") IN ('text', 'blob') THEN length(CAST(new."path" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."name") IN ('text', 'blob') THEN length(CAST(new."name" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."born") IN ('text', 'blob') THEN length(CAST(new."born" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."died") IN ('text', 'blob') THEN length(CAST(new."died" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."biography") IN ('text', 'blob') THEN length(CAST(new."biography" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."headshot") IN ('text', 'blob') THEN length(CAST(new."headshot" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."died_found") IN ('text', 'blob') THEN length(CAST(new."died_found" AS BLOB)) ELSE 0 END))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_contributors"("library", "path", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."path", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "contributors" AS x WHERE x."library" = old."library" AND x."path" = old."path"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "path") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_contributors"("library", "path", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."path", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "contributors" AS x WHERE x."library" = new."library" AND x."path" = new."path"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "path") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_update_contributors" AFTER UPDATE ON "contributors" WHEN NOT ((old."library", old."path") IS NOT (new."library", new."path")) AND ((old."name" COLLATE BINARY, old."born" COLLATE BINARY, old."died" COLLATE BINARY, old."biography" COLLATE BINARY, old."headshot" COLLATE BINARY, old."died_found" COLLATE BINARY) IS NOT (new."name" COLLATE BINARY, new."born" COLLATE BINARY, new."died" COLLATE BINARY, new."biography" COLLATE BINARY, new."headshot" COLLATE BINARY, new."died_found" COLLATE BINARY) OR (typeof(old."name"), typeof(old."born"), typeof(old."died"), typeof(old."biography"), typeof(old."headshot"), typeof(old."died_found")) IS NOT (typeof(new."name"), typeof(new."born"), typeof(new."died"), typeof(new."biography"), typeof(new."headshot"), typeof(new."died_found")) OR EXISTS (SELECT 1 FROM "liken_sync_contributors" AS s WHERE s."library" = new."library" AND s."path" = new."path" AND s.liken_at < 0)) BEGIN
  SELECT RAISE(ABORT, 'a row of table "contributors" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE (((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."path") IN ('text', 'blob') THEN length(CAST(new."path" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."name") IN ('text', 'blob') THEN length(CAST(new."name" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."born") IN ('text', 'blob') THEN length(CAST(new."born" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."died") IN ('text', 'blob') THEN length(CAST(new."died" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."biography") IN ('text', 'blob') THEN length(CAST(new."biography" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."headshot") IN ('text', 'blob') THEN length(CAST(new."headshot" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."died_found") IN ('text', 'blob') THEN length(CAST(new."died_found" AS BLOB)) ELSE 0 END))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_contributors"("library", "path", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."path", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "contributors" AS x WHERE x."library" = new."library" AND x."path" = new."path"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "path") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TABLE "liken_sync_contributor_aliases"("library" TEXT NOT NULL, "scheme" TEXT NOT NULL, "id" TEXT NOT NULL,
  liken_seq INTEGER NOT NULL,
  liken_edits INTEGER NOT NULL,
  liken_at INTEGER NOT NULL,
  liken_site INTEGER NOT NULL,
  liken_n INTEGER NOT NULL,
  liken_lo INTEGER NOT NULL,
  liken_past TEXT NOT NULL,
  liken_dead INTEGER NOT NULL,
  liken_sum BLOB,
  liken_sealed INTEGER NOT NULL,
  liken_leaf INTEGER,
  PRIMARY KEY ("library", "scheme", "id"));
CREATE INDEX "liken_seq_contributor_aliases" ON "liken_sync_contributor_aliases"(liken_seq, liken_edits);
CREATE INDEX "liken_leaf_contributor_aliases" ON "liken_sync_contributor_aliases"(liken_leaf, liken_sum) WHERE liken_leaf IS NOT NULL;
CREATE INDEX "liken_doubtful_contributor_aliases" ON "liken_sync_contributor_aliases"(liken_at) WHERE liken_at < 0;
CREATE TRIGGER "liken_insert_contributor_aliases" AFTER INSERT ON "contributor_aliases" BEGIN
  SELECT RAISE(ABORT, 'a row of table "contributor_aliases" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."scheme") IN ('text', 'blob') THEN length(CAST(new."scheme" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."id") IN ('text', 'blob') THEN length(CAST(new."id" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."path") IN ('text', 'blob') THEN length(CAST(new."path" AS BLOB)) ELSE 0 END)) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_contributor_aliases"("library", "scheme", "id", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."scheme", new."id", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "contributor_aliases" AS x WHERE x."library" = new."library" AND x."scheme" = new."scheme" AND x."id" = new."id"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "scheme", "id") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_delete_contributor_aliases" AFTER DELETE ON "contributor_aliases" BEGIN
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_contributor_aliases"("library", "scheme", "id", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."scheme", old."id", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "contributor_aliases" AS x WHERE x."library" = old."library" AND x."scheme" = old."scheme" AND x."id" = old."id"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "scheme", "id") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_move_contributor_aliases" AFTER UPDATE OF "library", "scheme", "id" ON "contributor_aliases" WHEN (old."library", old."scheme", old."id") IS NOT (new."library", new."scheme", new."id") BEGIN
  SELECT RAISE(ABORT, 'a row of table "contributor_aliases" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."scheme") IN ('text', 'blob') THEN length(CAST(new."scheme" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."id") IN ('text', 'blob') THEN length(CAST(new."id" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."path") IN ('text', 'blob') THEN length(CAST(new."path" AS BLOB)) ELSE 0 END)) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_contributor_aliases"("library", "scheme", "id", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."scheme", old."id", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "contributor_aliases" AS x WHERE x."library" = old."library" AND x."scheme" = old."scheme" AND x."id" = old."id"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "scheme", "id") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_contributor_aliases"("library", "scheme", "id", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."scheme", new."id", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "contributor_aliases" AS x WHERE x."library" = new."library" AND x."scheme" = new."scheme" AND x."id" = new."id"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "scheme", "id") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_update_contributor_aliases" AFTER UPDATE ON "contributor_aliases" WHEN NOT ((old."library", old."scheme", old."id") IS NOT (new."library", new."scheme", new."id")) AND ((old."path" COLLATE BINARY) IS NOT (new."path" COLLATE BINARY) OR (typeof(old."path")) IS NOT (typeof(new."path")) OR EXISTS (SELECT 1 FROM "liken_sync_contributor_aliases" AS s WHERE s."library" = new."library" AND s."scheme" = new."scheme" AND s."id" = new."id" AND s.liken_at < 0)) BEGIN
  SELECT RAISE(ABORT, 'a row of table "contributor_aliases" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."scheme") IN ('text', 'blob') THEN length(CAST(new."scheme" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."id") IN ('text', 'blob') THEN length(CAST(new."id" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."path") IN ('text', 'blob') THEN length(CAST(new."path" AS BLOB)) ELSE 0 END)) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_contributor_aliases"("library", "scheme", "id", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."scheme", new."id", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "contributor_aliases" AS x WHERE x."library" = new."library" AND x."scheme" = new."scheme" AND x."id" = new."id"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "scheme", "id") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TABLE "liken_sync_contributor_ids"("library" TEXT NOT NULL, "path" TEXT NOT NULL, "scheme" TEXT NOT NULL,
  liken_seq INTEGER NOT NULL,
  liken_edits INTEGER NOT NULL,
  liken_at INTEGER NOT NULL,
  liken_site INTEGER NOT NULL,
  liken_n INTEGER NOT NULL,
  liken_lo INTEGER NOT NULL,
  liken_past TEXT NOT NULL,
  liken_dead INTEGER NOT NULL,
  liken_sum BLOB,
  liken_sealed INTEGER NOT NULL,
  liken_leaf INTEGER,
  PRIMARY KEY ("library", "path", "scheme"));
CREATE INDEX "liken_seq_contributor_ids" ON "liken_sync_contributor_ids"(liken_seq, liken_edits);
CREATE INDEX "liken_leaf_contributor_ids" ON "liken_sync_contributor_ids"(liken_leaf, liken_sum) WHERE liken_leaf IS NOT NULL;
CREATE INDEX "liken_doubtful_contributor_ids" ON "liken_sync_contributor_ids"(liken_at) WHERE liken_at < 0;
CREATE TRIGGER "liken_insert_contributor_ids" AFTER INSERT ON "contributor_ids" BEGIN
  SELECT RAISE(ABORT, 'a row of table "contributor_ids" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."path") IN ('text', 'blob') THEN length(CAST(new."path" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."scheme") IN ('text', 'blob') THEN length(CAST(new."scheme" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."id") IN ('text', 'blob') THEN length(CAST(new."id" AS BLOB)) ELSE 0 END)) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_contributor_ids"("library", "path", "scheme", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."path", new."scheme", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "contributor_ids" AS x WHERE x."library" = new."library" AND x."path" = new."path" AND x."scheme" = new."scheme"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "path", "scheme") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_delete_contributor_ids" AFTER DELETE ON "contributor_ids" BEGIN
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_contributor_ids"("library", "path", "scheme", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."path", old."scheme", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "contributor_ids" AS x WHERE x."library" = old."library" AND x."path" = old."path" AND x."scheme" = old."scheme"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "path", "scheme") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_move_contributor_ids" AFTER UPDATE OF "library", "path", "scheme" ON "contributor_ids" WHEN (old."library", old."path", old."scheme") IS NOT (new."library", new."path", new."scheme") BEGIN
  SELECT RAISE(ABORT, 'a row of table "contributor_ids" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."path") IN ('text', 'blob') THEN length(CAST(new."path" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."scheme") IN ('text', 'blob') THEN length(CAST(new."scheme" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."id") IN ('text', 'blob') THEN length(CAST(new."id" AS BLOB)) ELSE 0 END)) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_contributor_ids"("library", "path", "scheme", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."path", old."scheme", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "contributor_ids" AS x WHERE x."library" = old."library" AND x."path" = old."path" AND x."scheme" = old."scheme"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "path", "scheme") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_contributor_ids"("library", "path", "scheme", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."path", new."scheme", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "contributor_ids" AS x WHERE x."library" = new."library" AND x."path" = new."path" AND x."scheme" = new."scheme"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "path", "scheme") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_update_contributor_ids" AFTER UPDATE ON "contributor_ids" WHEN NOT ((old."library", old."path", old."scheme") IS NOT (new."library", new."path", new."scheme")) AND ((old."id" COLLATE BINARY) IS NOT (new."id" COLLATE BINARY) OR (typeof(old."id")) IS NOT (typeof(new."id")) OR EXISTS (SELECT 1 FROM "liken_sync_contributor_ids" AS s WHERE s."library" = new."library" AND s."path" = new."path" AND s."scheme" = new."scheme" AND s.liken_at < 0)) BEGIN
  SELECT RAISE(ABORT, 'a row of table "contributor_ids" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."path") IN ('text', 'blob') THEN length(CAST(new."path" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."scheme") IN ('text', 'blob') THEN length(CAST(new."scheme" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."id") IN ('text', 'blob') THEN length(CAST(new."id" AS BLOB)) ELSE 0 END)) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_contributor_ids"("library", "path", "scheme", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."path", new."scheme", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "contributor_ids" AS x WHERE x."library" = new."library" AND x."path" = new."path" AND x."scheme" = new."scheme"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "path", "scheme") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TABLE "liken_sync_contributor_merges"("library" TEXT NOT NULL, "path" TEXT NOT NULL,
  liken_seq INTEGER NOT NULL,
  liken_edits INTEGER NOT NULL,
  liken_at INTEGER NOT NULL,
  liken_site INTEGER NOT NULL,
  liken_n INTEGER NOT NULL,
  liken_lo INTEGER NOT NULL,
  liken_past TEXT NOT NULL,
  liken_dead INTEGER NOT NULL,
  liken_sum BLOB,
  liken_sealed INTEGER NOT NULL,
  liken_leaf INTEGER,
  PRIMARY KEY ("library", "path"));
CREATE INDEX "liken_seq_contributor_merges" ON "liken_sync_contributor_merges"(liken_seq, liken_edits);
CREATE INDEX "liken_leaf_contributor_merges" ON "liken_sync_contributor_merges"(liken_leaf, liken_sum) WHERE liken_leaf IS NOT NULL;
CREATE INDEX "liken_doubtful_contributor_merges" ON "liken_sync_contributor_merges"(liken_at) WHERE liken_at < 0;
CREATE TRIGGER "liken_insert_contributor_merges" AFTER INSERT ON "contributor_merges" BEGIN
  SELECT RAISE(ABORT, 'a row of table "contributor_merges" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE (CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."path") IN ('text', 'blob') THEN length(CAST(new."path" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."merged_into") IN ('text', 'blob') THEN length(CAST(new."merged_into" AS BLOB)) ELSE 0 END)) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_contributor_merges"("library", "path", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."path", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "contributor_merges" AS x WHERE x."library" = new."library" AND x."path" = new."path"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "path") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_delete_contributor_merges" AFTER DELETE ON "contributor_merges" BEGIN
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_contributor_merges"("library", "path", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."path", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "contributor_merges" AS x WHERE x."library" = old."library" AND x."path" = old."path"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "path") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_move_contributor_merges" AFTER UPDATE OF "library", "path" ON "contributor_merges" WHEN (old."library", old."path") IS NOT (new."library", new."path") BEGIN
  SELECT RAISE(ABORT, 'a row of table "contributor_merges" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE (CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."path") IN ('text', 'blob') THEN length(CAST(new."path" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."merged_into") IN ('text', 'blob') THEN length(CAST(new."merged_into" AS BLOB)) ELSE 0 END)) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_contributor_merges"("library", "path", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."path", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "contributor_merges" AS x WHERE x."library" = old."library" AND x."path" = old."path"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "path") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_contributor_merges"("library", "path", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."path", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "contributor_merges" AS x WHERE x."library" = new."library" AND x."path" = new."path"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "path") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_update_contributor_merges" AFTER UPDATE ON "contributor_merges" WHEN NOT ((old."library", old."path") IS NOT (new."library", new."path")) AND ((old."merged_into" COLLATE BINARY) IS NOT (new."merged_into" COLLATE BINARY) OR (typeof(old."merged_into")) IS NOT (typeof(new."merged_into")) OR EXISTS (SELECT 1 FROM "liken_sync_contributor_merges" AS s WHERE s."library" = new."library" AND s."path" = new."path" AND s.liken_at < 0)) BEGIN
  SELECT RAISE(ABORT, 'a row of table "contributor_merges" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE (CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."path") IN ('text', 'blob') THEN length(CAST(new."path" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."merged_into") IN ('text', 'blob') THEN length(CAST(new."merged_into" AS BLOB)) ELSE 0 END)) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_contributor_merges"("library", "path", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."path", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "contributor_merges" AS x WHERE x."library" = new."library" AND x."path" = new."path"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "path") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TABLE "liken_sync_credits"("library" TEXT NOT NULL, "item" TEXT NOT NULL, "billing" INTEGER NOT NULL,
  liken_seq INTEGER NOT NULL,
  liken_edits INTEGER NOT NULL,
  liken_at INTEGER NOT NULL,
  liken_site INTEGER NOT NULL,
  liken_n INTEGER NOT NULL,
  liken_lo INTEGER NOT NULL,
  liken_past TEXT NOT NULL,
  liken_dead INTEGER NOT NULL,
  liken_sum BLOB,
  liken_sealed INTEGER NOT NULL,
  liken_leaf INTEGER,
  PRIMARY KEY ("library", "item", "billing"));
CREATE INDEX "liken_seq_credits" ON "liken_sync_credits"(liken_seq, liken_edits);
CREATE INDEX "liken_leaf_credits" ON "liken_sync_credits"(liken_leaf, liken_sum) WHERE liken_leaf IS NOT NULL;
CREATE INDEX "liken_doubtful_credits" ON "liken_sync_credits"(liken_at) WHERE liken_at < 0;
CREATE TRIGGER "liken_insert_credits" AFTER INSERT ON "credits" BEGIN
  SELECT RAISE(ABORT, 'a row of table "credits" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."item") IN ('text', 'blob') THEN length(CAST(new."item" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."billing") IN ('text', 'blob') THEN length(CAST(new."billing" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."contributor") IN ('text', 'blob') THEN length(CAST(new."contributor" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."name") IN ('text', 'blob') THEN length(CAST(new."name" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."part") IN ('text', 'blob') THEN length(CAST(new."part" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."role") IN ('text', 'blob') THEN length(CAST(new."role" AS BLOB)) ELSE 0 END))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_credits"("library", "item", "billing", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."item", new."billing", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "credits" AS x WHERE x."library" = new."library" AND x."item" = new."item" AND x."billing" = new."billing"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "item", "billing") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_delete_credits" AFTER DELETE ON "credits" BEGIN
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_credits"("library", "item", "billing", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."item", old."billing", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "credits" AS x WHERE x."library" = old."library" AND x."item" = old."item" AND x."billing" = old."billing"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "item", "billing") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_move_credits" AFTER UPDATE OF "library", "item", "billing" ON "credits" WHEN (old."library", old."item", old."billing") IS NOT (new."library", new."item", new."billing") BEGIN
  SELECT RAISE(ABORT, 'a row of table "credits" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."item") IN ('text', 'blob') THEN length(CAST(new."item" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."billing") IN ('text', 'blob') THEN length(CAST(new."billing" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."contributor") IN ('text', 'blob') THEN length(CAST(new."contributor" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."name") IN ('text', 'blob') THEN length(CAST(new."name" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."part") IN ('text', 'blob') THEN length(CAST(new."part" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."role") IN ('text', 'blob') THEN length(CAST(new."role" AS BLOB)) ELSE 0 END))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_credits"("library", "item", "billing", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."item", old."billing", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "credits" AS x WHERE x."library" = old."library" AND x."item" = old."item" AND x."billing" = old."billing"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "item", "billing") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_credits"("library", "item", "billing", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."item", new."billing", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "credits" AS x WHERE x."library" = new."library" AND x."item" = new."item" AND x."billing" = new."billing"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "item", "billing") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_update_credits" AFTER UPDATE ON "credits" WHEN NOT ((old."library", old."item", old."billing") IS NOT (new."library", new."item", new."billing")) AND ((old."contributor" COLLATE BINARY, old."name" COLLATE BINARY, old."part" COLLATE BINARY, old."role" COLLATE BINARY) IS NOT (new."contributor" COLLATE BINARY, new."name" COLLATE BINARY, new."part" COLLATE BINARY, new."role" COLLATE BINARY) OR (typeof(old."contributor"), typeof(old."name"), typeof(old."part"), typeof(old."role")) IS NOT (typeof(new."contributor"), typeof(new."name"), typeof(new."part"), typeof(new."role")) OR EXISTS (SELECT 1 FROM "liken_sync_credits" AS s WHERE s."library" = new."library" AND s."item" = new."item" AND s."billing" = new."billing" AND s.liken_at < 0)) BEGIN
  SELECT RAISE(ABORT, 'a row of table "credits" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."item") IN ('text', 'blob') THEN length(CAST(new."item" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."billing") IN ('text', 'blob') THEN length(CAST(new."billing" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."contributor") IN ('text', 'blob') THEN length(CAST(new."contributor" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."name") IN ('text', 'blob') THEN length(CAST(new."name" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."part") IN ('text', 'blob') THEN length(CAST(new."part" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."role") IN ('text', 'blob') THEN length(CAST(new."role" AS BLOB)) ELSE 0 END))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_credits"("library", "item", "billing", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."item", new."billing", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "credits" AS x WHERE x."library" = new."library" AND x."item" = new."item" AND x."billing" = new."billing"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "item", "billing") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TABLE "liken_sync_genres"("library" TEXT NOT NULL, "item" TEXT NOT NULL, "rank" INTEGER NOT NULL,
  liken_seq INTEGER NOT NULL,
  liken_edits INTEGER NOT NULL,
  liken_at INTEGER NOT NULL,
  liken_site INTEGER NOT NULL,
  liken_n INTEGER NOT NULL,
  liken_lo INTEGER NOT NULL,
  liken_past TEXT NOT NULL,
  liken_dead INTEGER NOT NULL,
  liken_sum BLOB,
  liken_sealed INTEGER NOT NULL,
  liken_leaf INTEGER,
  PRIMARY KEY ("library", "item", "rank"));
CREATE INDEX "liken_seq_genres" ON "liken_sync_genres"(liken_seq, liken_edits);
CREATE INDEX "liken_leaf_genres" ON "liken_sync_genres"(liken_leaf, liken_sum) WHERE liken_leaf IS NOT NULL;
CREATE INDEX "liken_doubtful_genres" ON "liken_sync_genres"(liken_at) WHERE liken_at < 0;
CREATE TRIGGER "liken_insert_genres" AFTER INSERT ON "genres" BEGIN
  SELECT RAISE(ABORT, 'a row of table "genres" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."item") IN ('text', 'blob') THEN length(CAST(new."item" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."rank") IN ('text', 'blob') THEN length(CAST(new."rank" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."genre") IN ('text', 'blob') THEN length(CAST(new."genre" AS BLOB)) ELSE 0 END)) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_genres"("library", "item", "rank", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."item", new."rank", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "genres" AS x WHERE x."library" = new."library" AND x."item" = new."item" AND x."rank" = new."rank"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "item", "rank") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_delete_genres" AFTER DELETE ON "genres" BEGIN
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_genres"("library", "item", "rank", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."item", old."rank", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "genres" AS x WHERE x."library" = old."library" AND x."item" = old."item" AND x."rank" = old."rank"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "item", "rank") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_move_genres" AFTER UPDATE OF "library", "item", "rank" ON "genres" WHEN (old."library", old."item", old."rank") IS NOT (new."library", new."item", new."rank") BEGIN
  SELECT RAISE(ABORT, 'a row of table "genres" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."item") IN ('text', 'blob') THEN length(CAST(new."item" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."rank") IN ('text', 'blob') THEN length(CAST(new."rank" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."genre") IN ('text', 'blob') THEN length(CAST(new."genre" AS BLOB)) ELSE 0 END)) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_genres"("library", "item", "rank", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."item", old."rank", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "genres" AS x WHERE x."library" = old."library" AND x."item" = old."item" AND x."rank" = old."rank"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "item", "rank") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_genres"("library", "item", "rank", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."item", new."rank", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "genres" AS x WHERE x."library" = new."library" AND x."item" = new."item" AND x."rank" = new."rank"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "item", "rank") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_update_genres" AFTER UPDATE ON "genres" WHEN NOT ((old."library", old."item", old."rank") IS NOT (new."library", new."item", new."rank")) AND ((old."genre" COLLATE BINARY) IS NOT (new."genre" COLLATE BINARY) OR (typeof(old."genre")) IS NOT (typeof(new."genre")) OR EXISTS (SELECT 1 FROM "liken_sync_genres" AS s WHERE s."library" = new."library" AND s."item" = new."item" AND s."rank" = new."rank" AND s.liken_at < 0)) BEGIN
  SELECT RAISE(ABORT, 'a row of table "genres" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."item") IN ('text', 'blob') THEN length(CAST(new."item" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."rank") IN ('text', 'blob') THEN length(CAST(new."rank" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."genre") IN ('text', 'blob') THEN length(CAST(new."genre" AS BLOB)) ELSE 0 END)) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_genres"("library", "item", "rank", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."item", new."rank", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "genres" AS x WHERE x."library" = new."library" AND x."item" = new."item" AND x."rank" = new."rank"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "item", "rank") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TABLE "liken_sync_themes"("library" TEXT NOT NULL, "item" TEXT NOT NULL, "theme" TEXT NOT NULL,
  liken_seq INTEGER NOT NULL,
  liken_edits INTEGER NOT NULL,
  liken_at INTEGER NOT NULL,
  liken_site INTEGER NOT NULL,
  liken_n INTEGER NOT NULL,
  liken_lo INTEGER NOT NULL,
  liken_past TEXT NOT NULL,
  liken_dead INTEGER NOT NULL,
  liken_sum BLOB,
  liken_sealed INTEGER NOT NULL,
  liken_leaf INTEGER,
  PRIMARY KEY ("library", "item", "theme"));
CREATE INDEX "liken_seq_themes" ON "liken_sync_themes"(liken_seq, liken_edits);
CREATE INDEX "liken_leaf_themes" ON "liken_sync_themes"(liken_leaf, liken_sum) WHERE liken_leaf IS NOT NULL;
CREATE INDEX "liken_doubtful_themes" ON "liken_sync_themes"(liken_at) WHERE liken_at < 0;
CREATE TRIGGER "liken_insert_themes" AFTER INSERT ON "themes" BEGIN
  SELECT RAISE(ABORT, 'a row of table "themes" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE (((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."item") IN ('text', 'blob') THEN length(CAST(new."item" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."theme") IN ('text', 'blob') THEN length(CAST(new."theme" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."kind") IN ('text', 'blob') THEN length(CAST(new."kind" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."name") IN ('text', 'blob') THEN length(CAST(new."name" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."season") IN ('text', 'blob') THEN length(CAST(new."season" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."score") IN ('text', 'blob') THEN length(CAST(new."score" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."evidence") IN ('text', 'blob') THEN length(CAST(new."evidence" AS BLOB)) ELSE 0 END))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_themes"("library", "item", "theme", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."item", new."theme", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "themes" AS x WHERE x."library" = new."library" AND x."item" = new."item" AND x."theme" = new."theme"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "item", "theme") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_delete_themes" AFTER DELETE ON "themes" BEGIN
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_themes"("library", "item", "theme", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."item", old."theme", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "themes" AS x WHERE x."library" = old."library" AND x."item" = old."item" AND x."theme" = old."theme"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "item", "theme") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_move_themes" AFTER UPDATE OF "library", "item", "theme" ON "themes" WHEN (old."library", old."item", old."theme") IS NOT (new."library", new."item", new."theme") BEGIN
  SELECT RAISE(ABORT, 'a row of table "themes" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE (((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."item") IN ('text', 'blob') THEN length(CAST(new."item" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."theme") IN ('text', 'blob') THEN length(CAST(new."theme" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."kind") IN ('text', 'blob') THEN length(CAST(new."kind" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."name") IN ('text', 'blob') THEN length(CAST(new."name" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."season") IN ('text', 'blob') THEN length(CAST(new."season" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."score") IN ('text', 'blob') THEN length(CAST(new."score" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."evidence") IN ('text', 'blob') THEN length(CAST(new."evidence" AS BLOB)) ELSE 0 END))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_themes"("library", "item", "theme", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."item", old."theme", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "themes" AS x WHERE x."library" = old."library" AND x."item" = old."item" AND x."theme" = old."theme"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "item", "theme") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_themes"("library", "item", "theme", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."item", new."theme", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "themes" AS x WHERE x."library" = new."library" AND x."item" = new."item" AND x."theme" = new."theme"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "item", "theme") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_update_themes" AFTER UPDATE ON "themes" WHEN NOT ((old."library", old."item", old."theme") IS NOT (new."library", new."item", new."theme")) AND ((old."kind" COLLATE BINARY, old."name" COLLATE BINARY, old."season" COLLATE BINARY, old."score" COLLATE BINARY, old."evidence" COLLATE BINARY) IS NOT (new."kind" COLLATE BINARY, new."name" COLLATE BINARY, new."season" COLLATE BINARY, new."score" COLLATE BINARY, new."evidence" COLLATE BINARY) OR (typeof(old."kind"), typeof(old."name"), typeof(old."season"), typeof(old."score"), typeof(old."evidence")) IS NOT (typeof(new."kind"), typeof(new."name"), typeof(new."season"), typeof(new."score"), typeof(new."evidence")) OR EXISTS (SELECT 1 FROM "liken_sync_themes" AS s WHERE s."library" = new."library" AND s."item" = new."item" AND s."theme" = new."theme" AND s.liken_at < 0)) BEGIN
  SELECT RAISE(ABORT, 'a row of table "themes" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE (((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."item") IN ('text', 'blob') THEN length(CAST(new."item" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."theme") IN ('text', 'blob') THEN length(CAST(new."theme" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."kind") IN ('text', 'blob') THEN length(CAST(new."kind" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."name") IN ('text', 'blob') THEN length(CAST(new."name" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."season") IN ('text', 'blob') THEN length(CAST(new."season" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."score") IN ('text', 'blob') THEN length(CAST(new."score" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."evidence") IN ('text', 'blob') THEN length(CAST(new."evidence" AS BLOB)) ELSE 0 END))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_themes"("library", "item", "theme", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."item", new."theme", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "themes" AS x WHERE x."library" = new."library" AND x."item" = new."item" AND x."theme" = new."theme"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "item", "theme") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TABLE "liken_sync_franchises"("library" TEXT NOT NULL, "id" TEXT NOT NULL,
  liken_seq INTEGER NOT NULL,
  liken_edits INTEGER NOT NULL,
  liken_at INTEGER NOT NULL,
  liken_site INTEGER NOT NULL,
  liken_n INTEGER NOT NULL,
  liken_lo INTEGER NOT NULL,
  liken_past TEXT NOT NULL,
  liken_dead INTEGER NOT NULL,
  liken_sum BLOB,
  liken_sealed INTEGER NOT NULL,
  liken_leaf INTEGER,
  PRIMARY KEY ("library", "id"));
CREATE INDEX "liken_seq_franchises" ON "liken_sync_franchises"(liken_seq, liken_edits);
CREATE INDEX "liken_leaf_franchises" ON "liken_sync_franchises"(liken_leaf, liken_sum) WHERE liken_leaf IS NOT NULL;
CREATE INDEX "liken_doubtful_franchises" ON "liken_sync_franchises"(liken_at) WHERE liken_at < 0;
CREATE TRIGGER "liken_insert_franchises" AFTER INSERT ON "franchises" BEGIN
  SELECT RAISE(ABORT, 'a row of table "franchises" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE (((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."id") IN ('text', 'blob') THEN length(CAST(new."id" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."kind") IN ('text', 'blob') THEN length(CAST(new."kind" AS BLOB)) ELSE 0 END)) + (CASE WHEN typeof(new."path") IN ('text', 'blob') THEN length(CAST(new."path" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."title") IN ('text', 'blob') THEN length(CAST(new."title" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."sort_key") IN ('text', 'blob') THEN length(CAST(new."sort_key" AS BLOB)) ELSE 0 END))) + ((CASE WHEN typeof(new."released") IN ('text', 'blob') THEN length(CAST(new."released" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."added") IN ('text', 'blob') THEN length(CAST(new."added" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."art") IN ('text', 'blob') THEN length(CAST(new."art" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."arts") IN ('text', 'blob') THEN length(CAST(new."arts" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."duration") IN ('text', 'blob') THEN length(CAST(new."duration" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."body") IN ('text', 'blob') THEN length(CAST(new."body" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."slug") IN ('text', 'blob') THEN length(CAST(new."slug" AS BLOB)) ELSE 0 END)))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_franchises"("library", "id", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."id", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "franchises" AS x WHERE x."library" = new."library" AND x."id" = new."id"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "id") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_delete_franchises" AFTER DELETE ON "franchises" BEGIN
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_franchises"("library", "id", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."id", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "franchises" AS x WHERE x."library" = old."library" AND x."id" = old."id"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "id") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_move_franchises" AFTER UPDATE OF "library", "id" ON "franchises" WHEN (old."library", old."id") IS NOT (new."library", new."id") BEGIN
  SELECT RAISE(ABORT, 'a row of table "franchises" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE (((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."id") IN ('text', 'blob') THEN length(CAST(new."id" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."kind") IN ('text', 'blob') THEN length(CAST(new."kind" AS BLOB)) ELSE 0 END)) + (CASE WHEN typeof(new."path") IN ('text', 'blob') THEN length(CAST(new."path" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."title") IN ('text', 'blob') THEN length(CAST(new."title" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."sort_key") IN ('text', 'blob') THEN length(CAST(new."sort_key" AS BLOB)) ELSE 0 END))) + ((CASE WHEN typeof(new."released") IN ('text', 'blob') THEN length(CAST(new."released" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."added") IN ('text', 'blob') THEN length(CAST(new."added" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."art") IN ('text', 'blob') THEN length(CAST(new."art" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."arts") IN ('text', 'blob') THEN length(CAST(new."arts" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."duration") IN ('text', 'blob') THEN length(CAST(new."duration" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."body") IN ('text', 'blob') THEN length(CAST(new."body" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."slug") IN ('text', 'blob') THEN length(CAST(new."slug" AS BLOB)) ELSE 0 END)))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_franchises"("library", "id", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."id", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "franchises" AS x WHERE x."library" = old."library" AND x."id" = old."id"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "id") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_franchises"("library", "id", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."id", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "franchises" AS x WHERE x."library" = new."library" AND x."id" = new."id"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "id") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_update_franchises" AFTER UPDATE ON "franchises" WHEN NOT ((old."library", old."id") IS NOT (new."library", new."id")) AND ((old."kind" COLLATE BINARY, old."path" COLLATE BINARY, old."title" COLLATE BINARY, old."sort_key" COLLATE BINARY, old."released" COLLATE BINARY, old."added" COLLATE BINARY, old."art" COLLATE BINARY, old."arts" COLLATE BINARY, old."duration" COLLATE BINARY, old."body" COLLATE BINARY, old."slug" COLLATE BINARY) IS NOT (new."kind" COLLATE BINARY, new."path" COLLATE BINARY, new."title" COLLATE BINARY, new."sort_key" COLLATE BINARY, new."released" COLLATE BINARY, new."added" COLLATE BINARY, new."art" COLLATE BINARY, new."arts" COLLATE BINARY, new."duration" COLLATE BINARY, new."body" COLLATE BINARY, new."slug" COLLATE BINARY) OR (typeof(old."kind"), typeof(old."path"), typeof(old."title"), typeof(old."sort_key"), typeof(old."released"), typeof(old."added"), typeof(old."art"), typeof(old."arts"), typeof(old."duration"), typeof(old."body"), typeof(old."slug")) IS NOT (typeof(new."kind"), typeof(new."path"), typeof(new."title"), typeof(new."sort_key"), typeof(new."released"), typeof(new."added"), typeof(new."art"), typeof(new."arts"), typeof(new."duration"), typeof(new."body"), typeof(new."slug")) OR EXISTS (SELECT 1 FROM "liken_sync_franchises" AS s WHERE s."library" = new."library" AND s."id" = new."id" AND s.liken_at < 0)) BEGIN
  SELECT RAISE(ABORT, 'a row of table "franchises" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE (((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."id") IN ('text', 'blob') THEN length(CAST(new."id" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."kind") IN ('text', 'blob') THEN length(CAST(new."kind" AS BLOB)) ELSE 0 END)) + (CASE WHEN typeof(new."path") IN ('text', 'blob') THEN length(CAST(new."path" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."title") IN ('text', 'blob') THEN length(CAST(new."title" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."sort_key") IN ('text', 'blob') THEN length(CAST(new."sort_key" AS BLOB)) ELSE 0 END))) + ((CASE WHEN typeof(new."released") IN ('text', 'blob') THEN length(CAST(new."released" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."added") IN ('text', 'blob') THEN length(CAST(new."added" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."art") IN ('text', 'blob') THEN length(CAST(new."art" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."arts") IN ('text', 'blob') THEN length(CAST(new."arts" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."duration") IN ('text', 'blob') THEN length(CAST(new."duration" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."body") IN ('text', 'blob') THEN length(CAST(new."body" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."slug") IN ('text', 'blob') THEN length(CAST(new."slug" AS BLOB)) ELSE 0 END)))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_franchises"("library", "id", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."id", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "franchises" AS x WHERE x."library" = new."library" AND x."id" = new."id"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "id") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TABLE "liken_sync_franchise_members"("library" TEXT NOT NULL, "franchise" TEXT NOT NULL, "position" INTEGER NOT NULL,
  liken_seq INTEGER NOT NULL,
  liken_edits INTEGER NOT NULL,
  liken_at INTEGER NOT NULL,
  liken_site INTEGER NOT NULL,
  liken_n INTEGER NOT NULL,
  liken_lo INTEGER NOT NULL,
  liken_past TEXT NOT NULL,
  liken_dead INTEGER NOT NULL,
  liken_sum BLOB,
  liken_sealed INTEGER NOT NULL,
  liken_leaf INTEGER,
  PRIMARY KEY ("library", "franchise", "position"));
CREATE INDEX "liken_seq_franchise_members" ON "liken_sync_franchise_members"(liken_seq, liken_edits);
CREATE INDEX "liken_leaf_franchise_members" ON "liken_sync_franchise_members"(liken_leaf, liken_sum) WHERE liken_leaf IS NOT NULL;
CREATE INDEX "liken_doubtful_franchise_members" ON "liken_sync_franchise_members"(liken_at) WHERE liken_at < 0;
CREATE TRIGGER "liken_insert_franchise_members" AFTER INSERT ON "franchise_members" BEGIN
  SELECT RAISE(ABORT, 'a row of table "franchise_members" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE (((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."franchise") IN ('text', 'blob') THEN length(CAST(new."franchise" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."position") IN ('text', 'blob') THEN length(CAST(new."position" AS BLOB)) ELSE 0 END)) + (CASE WHEN typeof(new."kind") IN ('text', 'blob') THEN length(CAST(new."kind" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."alias") IN ('text', 'blob') THEN length(CAST(new."alias" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."title") IN ('text', 'blob') THEN length(CAST(new."title" AS BLOB)) ELSE 0 END))) + ((CASE WHEN typeof(new."released") IN ('text', 'blob') THEN length(CAST(new."released" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."release_year") IN ('text', 'blob') THEN length(CAST(new."release_year" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."timed") IN ('text', 'blob') THEN length(CAST(new."timed" AS BLOB)) ELSE 0 END)) + (CASE WHEN typeof(new."time_from") IN ('text', 'blob') THEN length(CAST(new."time_from" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."time_to") IN ('text', 'blob') THEN length(CAST(new."time_to" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."universes") IN ('text', 'blob') THEN length(CAST(new."universes" AS BLOB)) ELSE 0 END)))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_franchise_members"("library", "franchise", "position", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."franchise", new."position", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "franchise_members" AS x WHERE x."library" = new."library" AND x."franchise" = new."franchise" AND x."position" = new."position"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "franchise", "position") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_delete_franchise_members" AFTER DELETE ON "franchise_members" BEGIN
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_franchise_members"("library", "franchise", "position", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."franchise", old."position", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "franchise_members" AS x WHERE x."library" = old."library" AND x."franchise" = old."franchise" AND x."position" = old."position"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "franchise", "position") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_move_franchise_members" AFTER UPDATE OF "library", "franchise", "position" ON "franchise_members" WHEN (old."library", old."franchise", old."position") IS NOT (new."library", new."franchise", new."position") BEGIN
  SELECT RAISE(ABORT, 'a row of table "franchise_members" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE (((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."franchise") IN ('text', 'blob') THEN length(CAST(new."franchise" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."position") IN ('text', 'blob') THEN length(CAST(new."position" AS BLOB)) ELSE 0 END)) + (CASE WHEN typeof(new."kind") IN ('text', 'blob') THEN length(CAST(new."kind" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."alias") IN ('text', 'blob') THEN length(CAST(new."alias" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."title") IN ('text', 'blob') THEN length(CAST(new."title" AS BLOB)) ELSE 0 END))) + ((CASE WHEN typeof(new."released") IN ('text', 'blob') THEN length(CAST(new."released" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."release_year") IN ('text', 'blob') THEN length(CAST(new."release_year" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."timed") IN ('text', 'blob') THEN length(CAST(new."timed" AS BLOB)) ELSE 0 END)) + (CASE WHEN typeof(new."time_from") IN ('text', 'blob') THEN length(CAST(new."time_from" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."time_to") IN ('text', 'blob') THEN length(CAST(new."time_to" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."universes") IN ('text', 'blob') THEN length(CAST(new."universes" AS BLOB)) ELSE 0 END)))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_franchise_members"("library", "franchise", "position", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."franchise", old."position", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "franchise_members" AS x WHERE x."library" = old."library" AND x."franchise" = old."franchise" AND x."position" = old."position"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "franchise", "position") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_franchise_members"("library", "franchise", "position", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."franchise", new."position", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "franchise_members" AS x WHERE x."library" = new."library" AND x."franchise" = new."franchise" AND x."position" = new."position"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "franchise", "position") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_update_franchise_members" AFTER UPDATE ON "franchise_members" WHEN NOT ((old."library", old."franchise", old."position") IS NOT (new."library", new."franchise", new."position")) AND ((old."kind" COLLATE BINARY, old."alias" COLLATE BINARY, old."title" COLLATE BINARY, old."released" COLLATE BINARY, old."release_year" COLLATE BINARY, old."timed" COLLATE BINARY, old."time_from" COLLATE BINARY, old."time_to" COLLATE BINARY, old."universes" COLLATE BINARY) IS NOT (new."kind" COLLATE BINARY, new."alias" COLLATE BINARY, new."title" COLLATE BINARY, new."released" COLLATE BINARY, new."release_year" COLLATE BINARY, new."timed" COLLATE BINARY, new."time_from" COLLATE BINARY, new."time_to" COLLATE BINARY, new."universes" COLLATE BINARY) OR (typeof(old."kind"), typeof(old."alias"), typeof(old."title"), typeof(old."released"), typeof(old."release_year"), typeof(old."timed"), typeof(old."time_from"), typeof(old."time_to"), typeof(old."universes")) IS NOT (typeof(new."kind"), typeof(new."alias"), typeof(new."title"), typeof(new."released"), typeof(new."release_year"), typeof(new."timed"), typeof(new."time_from"), typeof(new."time_to"), typeof(new."universes")) OR EXISTS (SELECT 1 FROM "liken_sync_franchise_members" AS s WHERE s."library" = new."library" AND s."franchise" = new."franchise" AND s."position" = new."position" AND s.liken_at < 0)) BEGIN
  SELECT RAISE(ABORT, 'a row of table "franchise_members" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE (((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."franchise") IN ('text', 'blob') THEN length(CAST(new."franchise" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."position") IN ('text', 'blob') THEN length(CAST(new."position" AS BLOB)) ELSE 0 END)) + (CASE WHEN typeof(new."kind") IN ('text', 'blob') THEN length(CAST(new."kind" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."alias") IN ('text', 'blob') THEN length(CAST(new."alias" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."title") IN ('text', 'blob') THEN length(CAST(new."title" AS BLOB)) ELSE 0 END))) + ((CASE WHEN typeof(new."released") IN ('text', 'blob') THEN length(CAST(new."released" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."release_year") IN ('text', 'blob') THEN length(CAST(new."release_year" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."timed") IN ('text', 'blob') THEN length(CAST(new."timed" AS BLOB)) ELSE 0 END)) + (CASE WHEN typeof(new."time_from") IN ('text', 'blob') THEN length(CAST(new."time_from" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."time_to") IN ('text', 'blob') THEN length(CAST(new."time_to" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."universes") IN ('text', 'blob') THEN length(CAST(new."universes" AS BLOB)) ELSE 0 END)))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_franchise_members"("library", "franchise", "position", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."franchise", new."position", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "franchise_members" AS x WHERE x."library" = new."library" AND x."franchise" = new."franchise" AND x."position" = new."position"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "franchise", "position") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TABLE "liken_sync_franchise_runs"("library" TEXT NOT NULL, "franchise" TEXT NOT NULL, "position" INTEGER NOT NULL, "season" INTEGER NOT NULL, "episode" INTEGER NOT NULL,
  liken_seq INTEGER NOT NULL,
  liken_edits INTEGER NOT NULL,
  liken_at INTEGER NOT NULL,
  liken_site INTEGER NOT NULL,
  liken_n INTEGER NOT NULL,
  liken_lo INTEGER NOT NULL,
  liken_past TEXT NOT NULL,
  liken_dead INTEGER NOT NULL,
  liken_sum BLOB,
  liken_sealed INTEGER NOT NULL,
  liken_leaf INTEGER,
  PRIMARY KEY ("library", "franchise", "position", "season", "episode"));
CREATE INDEX "liken_seq_franchise_runs" ON "liken_sync_franchise_runs"(liken_seq, liken_edits);
CREATE INDEX "liken_leaf_franchise_runs" ON "liken_sync_franchise_runs"(liken_leaf, liken_sum) WHERE liken_leaf IS NOT NULL;
CREATE INDEX "liken_doubtful_franchise_runs" ON "liken_sync_franchise_runs"(liken_at) WHERE liken_at < 0;
CREATE TRIGGER "liken_insert_franchise_runs" AFTER INSERT ON "franchise_runs" BEGIN
  SELECT RAISE(ABORT, 'a row of table "franchise_runs" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."franchise") IN ('text', 'blob') THEN length(CAST(new."franchise" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."position") IN ('text', 'blob') THEN length(CAST(new."position" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."season") IN ('text', 'blob') THEN length(CAST(new."season" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."episode") IN ('text', 'blob') THEN length(CAST(new."episode" AS BLOB)) ELSE 0 END))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_franchise_runs"("library", "franchise", "position", "season", "episode", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."franchise", new."position", new."season", new."episode", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "franchise_runs" AS x WHERE x."library" = new."library" AND x."franchise" = new."franchise" AND x."position" = new."position" AND x."season" = new."season" AND x."episode" = new."episode"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "franchise", "position", "season", "episode") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_delete_franchise_runs" AFTER DELETE ON "franchise_runs" BEGIN
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_franchise_runs"("library", "franchise", "position", "season", "episode", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."franchise", old."position", old."season", old."episode", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "franchise_runs" AS x WHERE x."library" = old."library" AND x."franchise" = old."franchise" AND x."position" = old."position" AND x."season" = old."season" AND x."episode" = old."episode"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "franchise", "position", "season", "episode") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_move_franchise_runs" AFTER UPDATE OF "library", "franchise", "position", "season", "episode" ON "franchise_runs" WHEN (old."library", old."franchise", old."position", old."season", old."episode") IS NOT (new."library", new."franchise", new."position", new."season", new."episode") BEGIN
  SELECT RAISE(ABORT, 'a row of table "franchise_runs" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."franchise") IN ('text', 'blob') THEN length(CAST(new."franchise" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."position") IN ('text', 'blob') THEN length(CAST(new."position" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."season") IN ('text', 'blob') THEN length(CAST(new."season" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."episode") IN ('text', 'blob') THEN length(CAST(new."episode" AS BLOB)) ELSE 0 END))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_franchise_runs"("library", "franchise", "position", "season", "episode", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."franchise", old."position", old."season", old."episode", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "franchise_runs" AS x WHERE x."library" = old."library" AND x."franchise" = old."franchise" AND x."position" = old."position" AND x."season" = old."season" AND x."episode" = old."episode"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "franchise", "position", "season", "episode") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_franchise_runs"("library", "franchise", "position", "season", "episode", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."franchise", new."position", new."season", new."episode", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "franchise_runs" AS x WHERE x."library" = new."library" AND x."franchise" = new."franchise" AND x."position" = new."position" AND x."season" = new."season" AND x."episode" = new."episode"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "franchise", "position", "season", "episode") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_update_franchise_runs" AFTER UPDATE ON "franchise_runs" WHEN NOT ((old."library", old."franchise", old."position", old."season", old."episode") IS NOT (new."library", new."franchise", new."position", new."season", new."episode")) AND (EXISTS (SELECT 1 FROM "liken_sync_franchise_runs" AS s WHERE s."library" = new."library" AND s."franchise" = new."franchise" AND s."position" = new."position" AND s."season" = new."season" AND s."episode" = new."episode" AND s.liken_at < 0)) BEGIN
  SELECT RAISE(ABORT, 'a row of table "franchise_runs" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."franchise") IN ('text', 'blob') THEN length(CAST(new."franchise" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."position") IN ('text', 'blob') THEN length(CAST(new."position" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."season") IN ('text', 'blob') THEN length(CAST(new."season" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."episode") IN ('text', 'blob') THEN length(CAST(new."episode" AS BLOB)) ELSE 0 END))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_franchise_runs"("library", "franchise", "position", "season", "episode", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."franchise", new."position", new."season", new."episode", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "franchise_runs" AS x WHERE x."library" = new."library" AND x."franchise" = new."franchise" AND x."position" = new."position" AND x."season" = new."season" AND x."episode" = new."episode"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "franchise", "position", "season", "episode") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TABLE "liken_sync_trailers"("library" TEXT NOT NULL, "item" TEXT NOT NULL, "provider" TEXT NOT NULL, "key" TEXT NOT NULL,
  liken_seq INTEGER NOT NULL,
  liken_edits INTEGER NOT NULL,
  liken_at INTEGER NOT NULL,
  liken_site INTEGER NOT NULL,
  liken_n INTEGER NOT NULL,
  liken_lo INTEGER NOT NULL,
  liken_past TEXT NOT NULL,
  liken_dead INTEGER NOT NULL,
  liken_sum BLOB,
  liken_sealed INTEGER NOT NULL,
  liken_leaf INTEGER,
  PRIMARY KEY ("library", "item", "provider", "key"));
CREATE INDEX "liken_seq_trailers" ON "liken_sync_trailers"(liken_seq, liken_edits);
CREATE INDEX "liken_leaf_trailers" ON "liken_sync_trailers"(liken_leaf, liken_sum) WHERE liken_leaf IS NOT NULL;
CREATE INDEX "liken_doubtful_trailers" ON "liken_sync_trailers"(liken_at) WHERE liken_at < 0;
CREATE TRIGGER "liken_insert_trailers" AFTER INSERT ON "trailers" BEGIN
  SELECT RAISE(ABORT, 'a row of table "trailers" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE (((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."item") IN ('text', 'blob') THEN length(CAST(new."item" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."provider") IN ('text', 'blob') THEN length(CAST(new."provider" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."key") IN ('text', 'blob') THEN length(CAST(new."key" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."site") IN ('text', 'blob') THEN length(CAST(new."site" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."url") IN ('text', 'blob') THEN length(CAST(new."url" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."name") IN ('text', 'blob') THEN length(CAST(new."name" AS BLOB)) ELSE 0 END))) + ((CASE WHEN typeof(new."kind") IN ('text', 'blob') THEN length(CAST(new."kind" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."language") IN ('text', 'blob') THEN length(CAST(new."language" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."official") IN ('text', 'blob') THEN length(CAST(new."official" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."published") IN ('text', 'blob') THEN length(CAST(new."published" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."resolution") IN ('text', 'blob') THEN length(CAST(new."resolution" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."score") IN ('text', 'blob') THEN length(CAST(new."score" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."reason") IN ('text', 'blob') THEN length(CAST(new."reason" AS BLOB)) ELSE 0 END)))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_trailers"("library", "item", "provider", "key", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."item", new."provider", new."key", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "trailers" AS x WHERE x."library" = new."library" AND x."item" = new."item" AND x."provider" = new."provider" AND x."key" = new."key"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "item", "provider", "key") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_delete_trailers" AFTER DELETE ON "trailers" BEGIN
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_trailers"("library", "item", "provider", "key", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."item", old."provider", old."key", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "trailers" AS x WHERE x."library" = old."library" AND x."item" = old."item" AND x."provider" = old."provider" AND x."key" = old."key"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "item", "provider", "key") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_move_trailers" AFTER UPDATE OF "library", "item", "provider", "key" ON "trailers" WHEN (old."library", old."item", old."provider", old."key") IS NOT (new."library", new."item", new."provider", new."key") BEGIN
  SELECT RAISE(ABORT, 'a row of table "trailers" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE (((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."item") IN ('text', 'blob') THEN length(CAST(new."item" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."provider") IN ('text', 'blob') THEN length(CAST(new."provider" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."key") IN ('text', 'blob') THEN length(CAST(new."key" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."site") IN ('text', 'blob') THEN length(CAST(new."site" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."url") IN ('text', 'blob') THEN length(CAST(new."url" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."name") IN ('text', 'blob') THEN length(CAST(new."name" AS BLOB)) ELSE 0 END))) + ((CASE WHEN typeof(new."kind") IN ('text', 'blob') THEN length(CAST(new."kind" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."language") IN ('text', 'blob') THEN length(CAST(new."language" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."official") IN ('text', 'blob') THEN length(CAST(new."official" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."published") IN ('text', 'blob') THEN length(CAST(new."published" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."resolution") IN ('text', 'blob') THEN length(CAST(new."resolution" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."score") IN ('text', 'blob') THEN length(CAST(new."score" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."reason") IN ('text', 'blob') THEN length(CAST(new."reason" AS BLOB)) ELSE 0 END)))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_trailers"("library", "item", "provider", "key", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."item", old."provider", old."key", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "trailers" AS x WHERE x."library" = old."library" AND x."item" = old."item" AND x."provider" = old."provider" AND x."key" = old."key"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "item", "provider", "key") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_trailers"("library", "item", "provider", "key", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."item", new."provider", new."key", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "trailers" AS x WHERE x."library" = new."library" AND x."item" = new."item" AND x."provider" = new."provider" AND x."key" = new."key"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "item", "provider", "key") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_update_trailers" AFTER UPDATE ON "trailers" WHEN NOT ((old."library", old."item", old."provider", old."key") IS NOT (new."library", new."item", new."provider", new."key")) AND ((old."site" COLLATE BINARY, old."url" COLLATE BINARY, old."name" COLLATE BINARY, old."kind" COLLATE BINARY, old."language" COLLATE BINARY, old."official" COLLATE BINARY, old."published" COLLATE BINARY, old."resolution" COLLATE BINARY, old."score" COLLATE BINARY, old."reason" COLLATE BINARY) IS NOT (new."site" COLLATE BINARY, new."url" COLLATE BINARY, new."name" COLLATE BINARY, new."kind" COLLATE BINARY, new."language" COLLATE BINARY, new."official" COLLATE BINARY, new."published" COLLATE BINARY, new."resolution" COLLATE BINARY, new."score" COLLATE BINARY, new."reason" COLLATE BINARY) OR (typeof(old."site"), typeof(old."url"), typeof(old."name"), typeof(old."kind"), typeof(old."language"), typeof(old."official"), typeof(old."published"), typeof(old."resolution"), typeof(old."score"), typeof(old."reason")) IS NOT (typeof(new."site"), typeof(new."url"), typeof(new."name"), typeof(new."kind"), typeof(new."language"), typeof(new."official"), typeof(new."published"), typeof(new."resolution"), typeof(new."score"), typeof(new."reason")) OR EXISTS (SELECT 1 FROM "liken_sync_trailers" AS s WHERE s."library" = new."library" AND s."item" = new."item" AND s."provider" = new."provider" AND s."key" = new."key" AND s.liken_at < 0)) BEGIN
  SELECT RAISE(ABORT, 'a row of table "trailers" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE (((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."item") IN ('text', 'blob') THEN length(CAST(new."item" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."provider") IN ('text', 'blob') THEN length(CAST(new."provider" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."key") IN ('text', 'blob') THEN length(CAST(new."key" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."site") IN ('text', 'blob') THEN length(CAST(new."site" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."url") IN ('text', 'blob') THEN length(CAST(new."url" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."name") IN ('text', 'blob') THEN length(CAST(new."name" AS BLOB)) ELSE 0 END))) + ((CASE WHEN typeof(new."kind") IN ('text', 'blob') THEN length(CAST(new."kind" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."language") IN ('text', 'blob') THEN length(CAST(new."language" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."official") IN ('text', 'blob') THEN length(CAST(new."official" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."published") IN ('text', 'blob') THEN length(CAST(new."published" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."resolution") IN ('text', 'blob') THEN length(CAST(new."resolution" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."score") IN ('text', 'blob') THEN length(CAST(new."score" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."reason") IN ('text', 'blob') THEN length(CAST(new."reason" AS BLOB)) ELSE 0 END)))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_trailers"("library", "item", "provider", "key", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."item", new."provider", new."key", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "trailers" AS x WHERE x."library" = new."library" AND x."item" = new."item" AND x."provider" = new."provider" AND x."key" = new."key"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "item", "provider", "key") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TABLE "liken_sync_tallies"("library" TEXT NOT NULL, "worker" TEXT NOT NULL, "job" TEXT NOT NULL, "started" INTEGER NOT NULL, "container" TEXT NOT NULL, "metric" TEXT NOT NULL, "labels" TEXT NOT NULL,
  liken_seq INTEGER NOT NULL,
  liken_edits INTEGER NOT NULL,
  liken_at INTEGER NOT NULL,
  liken_site INTEGER NOT NULL,
  liken_n INTEGER NOT NULL,
  liken_lo INTEGER NOT NULL,
  liken_past TEXT NOT NULL,
  liken_dead INTEGER NOT NULL,
  liken_sum BLOB,
  liken_sealed INTEGER NOT NULL,
  liken_leaf INTEGER,
  PRIMARY KEY ("library", "worker", "job", "started", "container", "metric", "labels"));
CREATE INDEX "liken_seq_tallies" ON "liken_sync_tallies"(liken_seq, liken_edits);
CREATE INDEX "liken_leaf_tallies" ON "liken_sync_tallies"(liken_leaf, liken_sum) WHERE liken_leaf IS NOT NULL;
CREATE INDEX "liken_doubtful_tallies" ON "liken_sync_tallies"(liken_at) WHERE liken_at < 0;
CREATE TRIGGER "liken_insert_tallies" AFTER INSERT ON "tallies" BEGIN
  SELECT RAISE(ABORT, 'a row of table "tallies" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE (((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."worker") IN ('text', 'blob') THEN length(CAST(new."worker" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."job") IN ('text', 'blob') THEN length(CAST(new."job" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."container") IN ('text', 'blob') THEN length(CAST(new."container" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."started") IN ('text', 'blob') THEN length(CAST(new."started" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."metric") IN ('text', 'blob') THEN length(CAST(new."metric" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."labels") IN ('text', 'blob') THEN length(CAST(new."labels" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."value") IN ('text', 'blob') THEN length(CAST(new."value" AS BLOB)) ELSE 0 END))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_tallies"("library", "worker", "job", "started", "container", "metric", "labels", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."worker", new."job", new."started", new."container", new."metric", new."labels", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "tallies" AS x WHERE x."library" = new."library" AND x."worker" = new."worker" AND x."job" = new."job" AND x."started" = new."started" AND x."container" = new."container" AND x."metric" = new."metric" AND x."labels" = new."labels"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "worker", "job", "started", "container", "metric", "labels") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_delete_tallies" AFTER DELETE ON "tallies" BEGIN
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_tallies"("library", "worker", "job", "started", "container", "metric", "labels", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."worker", old."job", old."started", old."container", old."metric", old."labels", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "tallies" AS x WHERE x."library" = old."library" AND x."worker" = old."worker" AND x."job" = old."job" AND x."started" = old."started" AND x."container" = old."container" AND x."metric" = old."metric" AND x."labels" = old."labels"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "worker", "job", "started", "container", "metric", "labels") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_move_tallies" AFTER UPDATE OF "library", "worker", "job", "started", "container", "metric", "labels" ON "tallies" WHEN (old."library", old."worker", old."job", old."started", old."container", old."metric", old."labels") IS NOT (new."library", new."worker", new."job", new."started", new."container", new."metric", new."labels") BEGIN
  SELECT RAISE(ABORT, 'a row of table "tallies" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE (((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."worker") IN ('text', 'blob') THEN length(CAST(new."worker" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."job") IN ('text', 'blob') THEN length(CAST(new."job" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."container") IN ('text', 'blob') THEN length(CAST(new."container" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."started") IN ('text', 'blob') THEN length(CAST(new."started" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."metric") IN ('text', 'blob') THEN length(CAST(new."metric" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."labels") IN ('text', 'blob') THEN length(CAST(new."labels" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."value") IN ('text', 'blob') THEN length(CAST(new."value" AS BLOB)) ELSE 0 END))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_tallies"("library", "worker", "job", "started", "container", "metric", "labels", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."library", old."worker", old."job", old."started", old."container", old."metric", old."labels", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "tallies" AS x WHERE x."library" = old."library" AND x."worker" = old."worker" AND x."job" = old."job" AND x."started" = old."started" AND x."container" = old."container" AND x."metric" = old."metric" AND x."labels" = old."labels"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "worker", "job", "started", "container", "metric", "labels") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_tallies"("library", "worker", "job", "started", "container", "metric", "labels", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."worker", new."job", new."started", new."container", new."metric", new."labels", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "tallies" AS x WHERE x."library" = new."library" AND x."worker" = new."worker" AND x."job" = new."job" AND x."started" = new."started" AND x."container" = new."container" AND x."metric" = new."metric" AND x."labels" = new."labels"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "worker", "job", "started", "container", "metric", "labels") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
CREATE TRIGGER "liken_update_tallies" AFTER UPDATE ON "tallies" WHEN NOT ((old."library", old."worker", old."job", old."started", old."container", old."metric", old."labels") IS NOT (new."library", new."worker", new."job", new."started", new."container", new."metric", new."labels")) AND ((old."value" COLLATE BINARY) IS NOT (new."value" COLLATE BINARY) OR (typeof(old."value")) IS NOT (typeof(new."value")) OR EXISTS (SELECT 1 FROM "liken_sync_tallies" AS s WHERE s."library" = new."library" AND s."worker" = new."worker" AND s."job" = new."job" AND s."started" = new."started" AND s."container" = new."container" AND s."metric" = new."metric" AND s."labels" = new."labels" AND s.liken_at < 0)) BEGIN
  SELECT RAISE(ABORT, 'a row of table "tallies" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE (((CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."worker") IN ('text', 'blob') THEN length(CAST(new."worker" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."job") IN ('text', 'blob') THEN length(CAST(new."job" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."container") IN ('text', 'blob') THEN length(CAST(new."container" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."started") IN ('text', 'blob') THEN length(CAST(new."started" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."metric") IN ('text', 'blob') THEN length(CAST(new."metric" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."labels") IN ('text', 'blob') THEN length(CAST(new."labels" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."value") IN ('text', 'blob') THEN length(CAST(new."value" AS BLOB)) ELSE 0 END))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_tallies"("library", "worker", "job", "started", "container", "metric", "labels", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."library", new."worker", new."job", new."started", new."container", new."metric", new."labels", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "tallies" AS x WHERE x."library" = new."library" AND x."worker" = new."worker" AND x."job" = new."job" AND x."started" = new."started" AND x."container" = new."container" AND x."metric" = new."metric" AND x."labels" = new."labels"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("library", "worker", "job", "started", "container", "metric", "labels") DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < 7
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END;
END;
INSERT INTO liken_state (id, site, seq, sealed_through, held_through, stamps, sealed_edits, whole) VALUES (1, 5077331094372291473, 0, 0, 0, 0, 0, 0);
INSERT INTO liken_copy (id, format, boot, inode, schema) VALUES (1, 1, '00000000-0000-4000-8000-000000000001', 0, '-- The catalog''s schema, the tables of the Database <catalog>-catalog. The
-- operator puts it in the Database, and sqlite-operator applies the
-- difference to every copy. It adds tables, columns, and indexes, and it
-- refuses to drop any. It also needs a default on every non-null column, no
-- unique index beyond the primary key, and a primary key on every table.
--
-- Every item table starts with the item header: these twelve columns,
-- in this order, with the library first because the library scopes
-- every row, and (library, id) as the primary key. They are the
-- columns every kind shares and every list
-- sorts or filters on. The kind''s own shape is the body column, one
-- JSON document. So a new kind is a new item table, and never a new
-- nullable column on a table that other kinds share.
--
-- This file defines the item tables movies, sets, series, and episodes,
-- the runs table at the end,
-- and the shared files, file_items, and aliases tables. An item''s id is
-- provider-scoped and derived from the .nfo file, movie:tmdb:1001, so a
-- re-walk of an unchanged .nfo file reads the same id. A folder with no
-- provider id falls back to movie:path:<key>.
--
-- An id is unique inside one library and never across the namespace,
-- so the library and the id together name a row. Two libraries hold
-- the same id, or the same relative path, without touching each other.
--
--   library   the Library that holds the item, as namespace/name
--   id        the item''s provider-scoped id, derived from the .nfo file
--   kind      the kind that wrote the row
--   path      the item''s path on the volume, relative to the library root
--   title     the name a person reads
--   sort_key  the key a list sorts by; "The Long Survey" sorts under L
--   released  a year (1999) or an ISO date (2004-09-22); both sort as text
--   added     the time the item was added, in Unix seconds
--   art       the path of the primary art, relative to the library root
--   arts      every art file beside the item, as a JSON list of paths
--   duration  seconds, or 0 where none exists
--   body      the kind''s own shape, as JSON
--   slug      the legible display name, the-long-survey-1999, for a URL or a screen
--
-- Movies, series, and episodes also carry content_rating and tagline, the two
-- fields of the body that a card draws. Every list on a screen draws them for
-- each item, and parsing each body for them was most of the cost of a list.
-- Every writer of a body writes both from the same body in the same statement.
-- The two have no default, so a row that no writer has written since the
-- columns arrived holds NULL, and a reader takes the field out of the body
-- for that row alone.
--
-- Movies and series also carry rating, the one number a wall sorts by: the
-- body''s IMDb rating, or its TMDb rating where IMDb has none, to one decimal.
-- Both sites score out of 10. It is NULL where neither site scored the title,
-- and in a row that no writer has written since the column arrived. The next
-- full walk writes every row, so it fills the column of a title whose files
-- did not change. Until then a reader takes the number out of the body.
--
-- The seen table the scanner marks and sweeps against is not in this file.
-- Every table this file names is on every machine that has a copy, and
-- a mark on every row of every walk would flood the readers. The scanner
-- creates seen in a file of its Job instead. See prune.go.

CREATE TABLE movies (
    library TEXT NOT NULL DEFAULT '''',
    id TEXT NOT NULL,
    kind TEXT NOT NULL DEFAULT '''',
    path TEXT NOT NULL DEFAULT '''',
    title TEXT NOT NULL DEFAULT '''',
    sort_key TEXT NOT NULL DEFAULT '''',
    released TEXT NOT NULL DEFAULT '''',
    added INTEGER NOT NULL DEFAULT 0,
    art TEXT NOT NULL DEFAULT '''',
    arts TEXT NOT NULL DEFAULT ''[]'',
    duration INTEGER NOT NULL DEFAULT 0,
    body TEXT NOT NULL DEFAULT ''{}'',
    slug TEXT NOT NULL DEFAULT '''',
    set_id TEXT NOT NULL DEFAULT '''',
    nfo_facts TEXT NOT NULL DEFAULT '''',
    content_rating TEXT,
    tagline TEXT,
    rating REAL,
    PRIMARY KEY (library, id)
);

-- The movie item table adds one column after the header: set_id is the
-- id of the set the movie belongs to, a row of the sets table, or empty
-- where the .nfo file names none.
--
-- nfo_facts holds the names of the nfo facts the title''s .nfo file already
-- answers, each name wrapped in commas, as in ",overview,credits,". The
-- scanner derives it from the elements the .nfo file contains, and a gap
-- query reads it with instr(). The list stores the names only. It does not
-- store the values, so a new nfo fact needs no new column.
CREATE INDEX movies_library_sort_key ON movies (library, sort_key);
CREATE INDEX movies_library_released ON movies (library, released);
CREATE INDEX movies_library_added ON movies (library, added);
CREATE INDEX movies_library_rating ON movies (library, rating);

-- The one read a media browser makes of a set: every movie in it, in
-- release order, for the strip on a movie''s page.
CREATE INDEX movies_library_set_id ON movies (library, set_id);

-- The sets item table: the item header, and no body of its own. A set
-- is the collection a movie''s .nfo file names, such as a film and its
-- sequels, and the scanner derives every row from the movies that name
-- it. Its id is provider-scoped like a movie''s, set:tmdb:<id> from the
-- id the .nfo file contains, or set:name:<slug> where it contains a name
-- alone. Its released and art are its earliest member''s, so a set sorts
-- and draws by its first film. A set with no member leaves the catalog
-- with the prune, because nothing else holds it.
CREATE TABLE sets (
    library TEXT NOT NULL DEFAULT '''',
    id TEXT NOT NULL,
    kind TEXT NOT NULL DEFAULT '''',
    path TEXT NOT NULL DEFAULT '''',
    title TEXT NOT NULL DEFAULT '''',
    sort_key TEXT NOT NULL DEFAULT '''',
    released TEXT NOT NULL DEFAULT '''',
    added INTEGER NOT NULL DEFAULT 0,
    art TEXT NOT NULL DEFAULT '''',
    duration INTEGER NOT NULL DEFAULT 0,
    body TEXT NOT NULL DEFAULT ''{}'',
    slug TEXT NOT NULL DEFAULT '''',
    PRIMARY KEY (library, id)
);
CREATE INDEX sets_library_sort_key ON sets (library, sort_key);

-- The series item table: the same item header as movies, with the series body.
-- series carries the same nfo_facts column as movies, for the same
-- reason: a tvshow.nfo answers the same nfo facts a movie.nfo does.
CREATE TABLE series (
    library TEXT NOT NULL DEFAULT '''',
    id TEXT NOT NULL,
    kind TEXT NOT NULL DEFAULT '''',
    path TEXT NOT NULL DEFAULT '''',
    title TEXT NOT NULL DEFAULT '''',
    sort_key TEXT NOT NULL DEFAULT '''',
    released TEXT NOT NULL DEFAULT '''',
    added INTEGER NOT NULL DEFAULT 0,
    art TEXT NOT NULL DEFAULT '''',
    arts TEXT NOT NULL DEFAULT ''[]'',
    duration INTEGER NOT NULL DEFAULT 0,
    body TEXT NOT NULL DEFAULT ''{}'',
    slug TEXT NOT NULL DEFAULT '''',
    nfo_facts TEXT NOT NULL DEFAULT '''',
    content_rating TEXT,
    tagline TEXT,
    rating REAL,
    PRIMARY KEY (library, id)
);

-- The four sorts a media browser offers over one series library, each led by
-- the library column, as the movies indexes are.
CREATE INDEX series_library_sort_key ON series (library, sort_key);
CREATE INDEX series_library_released ON series (library, released);
CREATE INDEX series_library_added ON series (library, added);
CREATE INDEX series_library_rating ON series (library, rating);

-- The episode item table: the item header, then the three columns that place
-- the episode under its series. series is the parent series id, and season and
-- episode are its aired numbers.
--
-- nfo_facts is the column movies and series carry, read from the episode''s
-- own .nfo file. The rating.imdb gap reads it, because the imdb block rates
-- episodes too.
--
-- A join from the series column to a series id must match the library
-- as well, because an id names one row only inside its own library.
CREATE TABLE episodes (
    library TEXT NOT NULL DEFAULT '''',
    id TEXT NOT NULL,
    kind TEXT NOT NULL DEFAULT '''',
    path TEXT NOT NULL DEFAULT '''',
    title TEXT NOT NULL DEFAULT '''',
    sort_key TEXT NOT NULL DEFAULT '''',
    released TEXT NOT NULL DEFAULT '''',
    added INTEGER NOT NULL DEFAULT 0,
    art TEXT NOT NULL DEFAULT '''',
    arts TEXT NOT NULL DEFAULT ''[]'',
    duration INTEGER NOT NULL DEFAULT 0,
    body TEXT NOT NULL DEFAULT ''{}'',
    slug TEXT NOT NULL DEFAULT '''',
    series TEXT NOT NULL DEFAULT '''',
    season INTEGER NOT NULL DEFAULT 0,
    episode INTEGER NOT NULL DEFAULT 0,
    nfo_facts TEXT NOT NULL DEFAULT '''',
    content_rating TEXT,
    tagline TEXT,
    PRIMARY KEY (library, id)
);

-- The one order a media browser draws episodes in: a series, then its seasons,
-- then their episodes, within one library.
CREATE INDEX episodes_library_series_season_episode ON episodes (library, series, season, episode);

-- The two reads the home page''s recency strips make of episodes, newest
-- release first and newest arrival first, each led by the library column
-- the way the movies and series indexes are.
CREATE INDEX episodes_library_released ON episodes (library, released);
CREATE INDEX episodes_library_added ON episodes (library, added);

-- A file is one physical file on the volume, named by the library that
-- holds it and its path relative to the library root, which together
-- are the primary key. The row carries the file''s technical attributes
-- and its own trickplay path. Every file a title folder holds is a row
-- here, and not the video files alone, so a media
-- browser draws a title''s art, subtitles, and extras from the catalog and
-- never from the volume. The technical columns of a video or an audio
-- file come from the probe ledger, and the streams table holds the rest of
-- what the probe found.
--
-- present is 1 on every row the scanner writes. The mark-and-sweep pass
-- in prune.go deletes a file that left the volume rather than marking it
-- absent, so nothing ever writes 0.
--
-- Four columns say what a file is. The scanner reads all four off the file''s
-- name, the directory that holds it, and one stat, and it opens no file.
--
--   type      the category, one word from the closed set in files.go
--   role      which one of its kind the file is, in Jellyfin''s and Kodi''s words
--   language  the two-letter or three-letter tag the file name carries
--   modified  the time the file was last written, in Unix seconds
--
-- arrived is the time the arrival ledger beside the file holds for it, in
-- Unix seconds, and 0 where the ledger holds no entry. The walk writes it
-- from the ledger alone and never from the change time, so the arrival
-- fact''s gap is every video with 0 here.
--
-- The columns after arrived came later. SQLite adds a column to a table
-- that exists at its end, so a new column always goes last here.
CREATE TABLE files (
    library TEXT NOT NULL DEFAULT '''',
    path TEXT NOT NULL DEFAULT '''',
    container TEXT NOT NULL DEFAULT '''',
    video_codec TEXT NOT NULL DEFAULT '''',
    audio_codec TEXT NOT NULL DEFAULT '''',
    width INTEGER NOT NULL DEFAULT 0,
    height INTEGER NOT NULL DEFAULT 0,
    size_bytes INTEGER NOT NULL DEFAULT 0,
    duration_ms INTEGER NOT NULL DEFAULT 0,
    trickplay TEXT NOT NULL DEFAULT '''',
    present INTEGER NOT NULL DEFAULT 1,
    type TEXT NOT NULL DEFAULT '''',
    role TEXT NOT NULL DEFAULT '''',
    language TEXT NOT NULL DEFAULT '''',
    modified INTEGER NOT NULL DEFAULT 0,
    arrived INTEGER NOT NULL DEFAULT 0,
    -- bitrate is the container''s bit rate in bits per second, from the
    -- probe ledger. probed is the modified value the file carried when a
    -- probe last read it. Where no probe has read it, probed is 0, or -1 for
    -- a file whose modified is itself 0. The probe gap is every media file
    -- where probed differs from modified.
    bitrate INTEGER NOT NULL DEFAULT 0,
    probed INTEGER NOT NULL DEFAULT 0,
    -- The clues the marks estimate reads, from the probe ledger. On a
    -- video, credits_chapter_ms is the start of the earliest chapter in
    -- the second half whose title names the credits, and 0 for none, and
    -- the two intro columns are the earliest chapter in the first half
    -- whose title names the intro, with an end of 0 for none. On a text
    -- subtitle file, dialogue is JSON of the stretches with no dialogue,
    -- and empty where the probe read none. See markestimate.go.
    credits_chapter_ms INTEGER NOT NULL DEFAULT 0,
    intro_chapter_start_ms INTEGER NOT NULL DEFAULT 0,
    intro_chapter_end_ms INTEGER NOT NULL DEFAULT 0,
    dialogue TEXT NOT NULL DEFAULT '''',
    -- On a text subtitle file, events is how many timed cues the file
    -- holds, from the probe ledger. It is null on every other file and on a
    -- subtitle file the probe has not counted, because no count is not a
    -- count of zero. The streams table holds the count of an embedded track.
    events INTEGER,
    -- On a video, faceless_tail_ms is the start of the final run of
    -- samples with no face in the detections record of the appearances
    -- tool, from the appearances ledger, and 0 where the record ends on a
    -- face or the ledger holds no answer for the file. The marks estimate
    -- reads it as the last clue to a film''s credits. See markfaces.go.
    faceless_tail_ms INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (library, path)
);

-- The one read the arrival fact and the reporter make of files: every
-- video of one library with no arrival, led by the library column as every
-- index in this schema is.
CREATE INDEX files_library_arrived ON files (library, arrived);

-- One row per stream of one media file, keyed by the library, the file''s
-- path, and the stream''s ordinal in the container, so (library, path) names
-- the files row the stream belongs to. The walk writes every row from the
-- probe ledger, and a file''s streams leave with the file.
--
-- kind is one of video, audio, subtitle, image, and data. One wide table
-- holds all five, and a stream leaves the columns of the other kinds at
-- their defaults. codec and profile are ffprobe''s own names. depth is bits
-- per sample. The three color columns and dolby_vision are the raw facts a
-- reader derives HDR from; the table stores no hdr column of its own.
--
-- events is how many events a subtitle stream holds, from the
-- NUMBER_OF_FRAMES statistics tag that mkvmerge writes into the header.
-- media-operator reads it to tell a forced track from a full one. It is
-- null on every other kind and on a subtitle stream with no such tag, and
-- the column takes a null because a track with no count is unknown, not
-- empty.
--
-- The three image columns are the probe''s measurement of an image subtitle
-- stream, PGS or VobSub, in rows of the stream''s own canvas:
-- image_canvas_height is the height of the canvas, image_line_height is
-- the height of one line of its text, and image_ink_bottom is the row just
-- below the last row of text of a usual bottom cue. media-operator''s
-- display reads them to draw the track on the row and at the size of every
-- other subtitle. All three are null on every other kind, on a text
-- subtitle stream, and on an image stream that the probe has not measured
-- or that gave too few cues to measure.
--
-- The four active columns are the probe''s measurement of a video stream''s
-- active area, the rectangle of its frame that contains picture, in pixels
-- of the frame: active_left and active_top are its first column and row, and
-- active_width and active_height its size. A film stored with its letterbox
-- bars in the frame has an area smaller than the frame, and media-operator''s
-- display reads it to put a subtitle cue of two or more lines in those black
-- rows. All four are null on every other kind, on a video stream that the
-- probe has not measured, and on one whose samples did not agree.
--
-- The columns after present came later, and SQLite adds a column to a
-- table that exists at its end, so a new column always goes last here.
--
-- Every read of a file''s streams leads with the library and the path, which
-- the primary key covers, so the table carries no index of its own.
CREATE TABLE streams (
    library TEXT NOT NULL DEFAULT '''',
    path TEXT NOT NULL DEFAULT '''',
    ordinal INTEGER NOT NULL DEFAULT 0,
    kind TEXT NOT NULL DEFAULT '''',
    codec TEXT NOT NULL DEFAULT '''',
    profile TEXT NOT NULL DEFAULT '''',
    width INTEGER NOT NULL DEFAULT 0,
    height INTEGER NOT NULL DEFAULT 0,
    depth INTEGER NOT NULL DEFAULT 0,
    frame_rate TEXT NOT NULL DEFAULT '''',
    color_primaries TEXT NOT NULL DEFAULT '''',
    color_transfer TEXT NOT NULL DEFAULT '''',
    color_space TEXT NOT NULL DEFAULT '''',
    dolby_vision INTEGER NOT NULL DEFAULT 0,
    channels INTEGER NOT NULL DEFAULT 0,
    layout TEXT NOT NULL DEFAULT '''',
    sample_rate INTEGER NOT NULL DEFAULT 0,
    bitrate INTEGER NOT NULL DEFAULT 0,
    language TEXT NOT NULL DEFAULT '''',
    title TEXT NOT NULL DEFAULT '''',
    is_default INTEGER NOT NULL DEFAULT 0,
    forced INTEGER NOT NULL DEFAULT 0,
    present INTEGER NOT NULL DEFAULT 1,
    events INTEGER,
    image_canvas_height INTEGER,
    image_line_height INTEGER,
    image_ink_bottom INTEGER,
    active_left INTEGER,
    active_top INTEGER,
    active_width INTEGER,
    active_height INTEGER,
    PRIMARY KEY (library, path, ordinal)
);

-- One row per candidate span of one video file: where a community database
-- records the file''s intro, recap, credits, preview, or post-credits scene.
-- The key is the library, the file''s path, and the span''s ordinal among the
-- file''s spans, so (library, path) names the files row the span belongs to.
-- The walk writes every row from the marks ledger in .liken/marks.yaml, and a
-- file''s marks leave with the file.
--
-- A provider can answer several candidates of one kind, from several
-- submissions or several release versions, and the table holds every one in
-- the order the ledger holds them.
--
-- start_ms and end_ms are milliseconds from the start of the file. A null
-- start_ms is the start of the file, and a null end_ms is the end of the
-- file, as the provider answered. Both columns take a null, because an open
-- end is not zero. source is the provider block that answered, such as
-- theintrodb.
--
-- The rows with an ordinal below zero are not from the ledger. The operator
-- derives them, and the walk''s write leaves them in place. Three are the
-- answers a screen acts on: the one credits span and the one intro span the
-- operator chose for the file from every clue, and a post-credits span for
-- a scene that the providers state as a gap between two credits spans. A
-- screen reads those and no provider''s candidate of the credits or the
-- intro. The fourth is a clue: where the titles model placed the end
-- titles, which has the kind credits-placement.
-- confidence is how sure the model was of that placement, from 0 to 1, and
-- it is null on every other row. The column has
-- no default, so a row from before the column holds a null too.
--
-- Every read of a file''s marks leads with the library and the path, which
-- the primary key covers, so the table carries no index of its own.
CREATE TABLE marks (
    library TEXT NOT NULL DEFAULT '''',
    path TEXT NOT NULL DEFAULT '''',
    ordinal INTEGER NOT NULL DEFAULT 0,
    kind TEXT NOT NULL DEFAULT '''',
    start_ms INTEGER,
    end_ms INTEGER,
    source TEXT NOT NULL DEFAULT '''',
    confidence REAL,
    PRIMARY KEY (library, path, ordinal)
);

-- The words spoken in a video, as text on the volume: one row per main video
-- and language. The table holds no text. It says which text exists and which
-- file holds it, as an item''s art column does for an image, and a screen that
-- searches the text reads the file and keeps an index of its own.
--
-- path is the video, as in files.path. language is the shortest code of the
-- language, such as en, and empty where nothing names it. text is the text
-- file, relative to the library root: a SubRip file beside the video, whose
-- source is sidecar, or the file under .liken/dialogue/ that the dialogue fact
-- extracted from a track of the video, whose source is track. modified is the
-- text file''s modified time in Unix seconds, so a reader reads a file again
-- when its value changes.
--
-- Every read of a file''s texts leads with the library and the path, which
-- the primary key covers, so the table carries no index of its own.
CREATE TABLE dialogue (
    library TEXT NOT NULL DEFAULT '''',
    path TEXT NOT NULL DEFAULT '''',
    language TEXT NOT NULL DEFAULT '''',
    text TEXT NOT NULL DEFAULT '''',
    source TEXT NOT NULL DEFAULT '''',
    modified INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (library, path, language)
);

-- The many-to-many link between a file and the items it holds, within
-- one library: a multi-episode file names more than one item, and an
-- item with a second encoding holds more than one file. The library, the
-- path, and the item are the primary key.
--
-- part and parts place an episode in a file of several episodes, so a
-- read can split one position in the file into a position in each
-- episode. part is the episode''s place in the file, counted from 1 in the
-- order of the file name''s range marker, and parts is how many episodes
-- the file holds. The episodes split the file''s duration evenly. 0 in
-- both is a movie, or a link that no scan has written since the columns
-- were added, and a reader reads it as a file of one work. The columns
-- are on the link and not on the episode, because an episode with a
-- second encoding has two files, and only one of them can hold several
-- episodes. The scanner updates them only where they differ, so a repeat
-- write changes no row.
--
-- A join from the item column to an item id must match the library as
-- well, because an id names one row only inside its own library.
--
-- The columns after item came later. SQLite adds a column to a table
-- that exists at its end, so a new column always goes last here.
CREATE TABLE file_items (
    library TEXT NOT NULL DEFAULT '''',
    path TEXT NOT NULL DEFAULT '''',
    item TEXT NOT NULL DEFAULT '''',
    part INTEGER NOT NULL DEFAULT 0,
    parts INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (library, path, item)
);

-- The reverse lookup, from one library''s item to its files. It leads
-- with the library, as every index in this schema does.
CREATE INDEX file_items_library_item ON file_items (library, item);

-- An alias maps one of an item''s names to the item, inside one library: every
-- provider id the .nfo file contains, and the folder-name key. So several names
-- resolve to one work, and the folder-name key still resolves the folder after
-- its .nfo file is lost. The library and the alias together are the primary
-- key, and source records how the name was learned.
--
-- A join from the item column to an item id must match the library as
-- well, because an id names one row only inside its own library.
CREATE TABLE aliases (
    library TEXT NOT NULL DEFAULT '''',
    alias TEXT NOT NULL DEFAULT '''',
    item TEXT NOT NULL DEFAULT '''',
    source TEXT NOT NULL DEFAULT '''',
    PRIMARY KEY (library, alias)
);

-- The reverse lookup, from one library''s item to the names that
-- resolve to it. It leads with the library, as every index in this
-- schema does.
CREATE INDEX aliases_library_item ON aliases (library, item);

-- One row per library and worker, holding the Job that ran, when
-- it started and finished, and what it left behind. A Job writes the finish
-- last, once its other rows are safe on other machines.
--
-- Nothing reads or writes commit_id, actor, and version. sqlite-operator
-- refuses to remove a column, so they stay, and every insert leaves them at
-- their defaults.
CREATE TABLE runs (
    library TEXT NOT NULL DEFAULT '''',
    worker TEXT NOT NULL DEFAULT '''',
    job TEXT NOT NULL DEFAULT '''',
    started INTEGER NOT NULL DEFAULT 0,
    finished INTEGER NOT NULL DEFAULT 0,
    unidentified INTEGER NOT NULL DEFAULT 0,
    removed INTEGER NOT NULL DEFAULT 0,
    commit_id TEXT NOT NULL DEFAULT '''',
    failure TEXT NOT NULL DEFAULT '''',
    actor TEXT NOT NULL DEFAULT '''',
    version INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (library, worker)
);

-- Nothing reads or writes this table. It stays because sqlite-operator
-- refuses to remove a table.
CREATE TABLE confirmations (
    library TEXT NOT NULL DEFAULT '''',
    worker TEXT NOT NULL DEFAULT '''',
    job TEXT NOT NULL DEFAULT '''',
    confirmer TEXT NOT NULL DEFAULT '''',
    confirmed INTEGER NOT NULL DEFAULT 0,
    version INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (library, worker, job, confirmer)
);

-- One row per library, item, and fact: the last attempt an enricher
-- made and how it ended. The scanner lifts these from the ledger files
-- in each folder''s .liken/ directory, so a gap query can exclude an
-- item that was tried, and a lost catalog gets them back from the
-- volume. For a file fact the item column holds the file''s path. The
-- fact''s column is named concern: sqlite-operator refuses to remove a column,
-- and this one is part of the primary key, which it refuses to change in a
-- table that exists. attempts.go maps the two names.
--
-- provider names the provider block that answered, as in "tmdb", or the
-- blocks joined by commas where a set fact took the union of several. It
-- is empty for a fact that asks no provider, such as probe.
--
-- dataset_modified is the Last-Modified time, in Unix seconds, of the
-- dataset file that answered the attempt, and 0 for an attempt that no
-- dataset file answered. The rating.imdb gap compares it with the time of
-- the newest title.ratings, so no run reads the same file again for a
-- title it already read that file for.
CREATE TABLE attempts (
    library TEXT NOT NULL DEFAULT '''',
    item TEXT NOT NULL DEFAULT '''',
    concern TEXT NOT NULL DEFAULT '''',
    at INTEGER NOT NULL DEFAULT 0,
    result TEXT NOT NULL DEFAULT '''',
    provider TEXT NOT NULL DEFAULT '''',
    dataset_modified INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (library, item, concern)
);

-- One row per person a library''s .contributors/ store holds. The path is the
-- person''s own directory, relative to the library root, which is the key
-- credits.yaml names them by, so the join is one column against one column.
-- born and died are the dates the contributor.ids fact wrote. biography and
-- headshot are 1 where the file is beside the entry, and the gap query of each
-- of those two facts reads its own column. Each library holds its own copy of
-- a person, because two libraries may be separate volumes, and the ids below
-- are what join the two copies.
--
-- died_found is the day the fact first wrote died into an entry that had none,
-- and empty for a death that was known before the fact recorded the day. A
-- screen counts from the later of the two dates, so that a death found late is
-- still shown for its full time. It is the last column because SQLite adds
-- a column at the end of a table that exists.
CREATE TABLE contributors (
    library TEXT NOT NULL DEFAULT '''',
    path TEXT NOT NULL DEFAULT '''',
    name TEXT NOT NULL DEFAULT '''',
    born TEXT NOT NULL DEFAULT '''',
    died TEXT NOT NULL DEFAULT '''',
    biography INTEGER NOT NULL DEFAULT 0,
    headshot INTEGER NOT NULL DEFAULT 0,
    died_found TEXT NOT NULL DEFAULT '''',
    PRIMARY KEY (library, path)
);

-- The one order a media browser draws a library''s people in.
CREATE INDEX contributors_library_name ON contributors (library, name);

-- One id of one person, in the shape the item aliases take: the scheme and the
-- id name the person inside one library, and the path resolves to the row. One
-- person joins across libraries by an id two of them share, which is the one
-- thing a name cannot do.
CREATE TABLE contributor_aliases (
    library TEXT NOT NULL DEFAULT '''',
    scheme TEXT NOT NULL DEFAULT '''',
    id TEXT NOT NULL DEFAULT '''',
    path TEXT NOT NULL DEFAULT '''',
    PRIMARY KEY (library, scheme, id)
);

-- The reverse lookup, from one library''s person to the ids that resolve to
-- them. The contributor.ids gap query reads it.
CREATE INDEX contributor_aliases_library_path ON contributor_aliases (library, path);

-- A person joins across libraries by a shared id, with no library known
-- before the lookup.
CREATE INDEX contributor_aliases_scheme_id ON contributor_aliases (scheme, id);

-- Every id of every entry in a library''s .contributors/ store. The key is the
-- entry and the scheme, so two entries that hold the same id are two rows.
-- contributor_aliases keeps one path for each id, and it cannot show that
-- two entries are one person. The contributor.merge gap reads this table to
-- find those entries, and the credits fact reads it to find a person''s entry
-- by id before it looks by name.
CREATE TABLE contributor_ids (
    library TEXT NOT NULL DEFAULT '''',
    path TEXT NOT NULL DEFAULT '''',
    scheme TEXT NOT NULL DEFAULT '''',
    id TEXT NOT NULL DEFAULT '''',
    PRIMARY KEY (library, path, scheme)
);

-- The read from one id to every entry that holds it.
CREATE INDEX contributor_ids_library_scheme_id ON contributor_ids (library, scheme, id);

-- One entry of the .contributors/ store that a merge removed. Its
-- contributor.yaml holds only mergedInto, the path of the entry that stays.
-- The credits fact reads this table to find the credits that still name the
-- removed entry, and the contributor.ids fact deletes the entry when no
-- credit names it.
CREATE TABLE contributor_merges (
    library TEXT NOT NULL DEFAULT '''',
    path TEXT NOT NULL DEFAULT '''',
    merged_into TEXT NOT NULL DEFAULT '''',
    PRIMARY KEY (library, path)
);

-- One credited person on one title, lifted from the title''s own credits.yaml.
-- billing is the billing order, and it is the key beside the item because a
-- title gives each of its people one slot; the column is not named order,
-- which is a word SQL keeps for itself. contributor is the person''s directory,
-- empty for a person the store has no entry for.
-- part is actor, director, or writer, and tells the cast of a title from its
-- crew. role is the character an actor played, and the crew carry none. The
-- crew hold the billing after the cast, because the billing is the key.
CREATE TABLE credits (
    library TEXT NOT NULL DEFAULT '''',
    item TEXT NOT NULL DEFAULT '''',
    billing INTEGER NOT NULL DEFAULT 0,
    contributor TEXT NOT NULL DEFAULT '''',
    name TEXT NOT NULL DEFAULT '''',
    part TEXT NOT NULL DEFAULT '''',
    role TEXT NOT NULL DEFAULT '''',
    PRIMARY KEY (library, item, billing)
);

-- The read a person''s page makes: every title in this library that credits one
-- person.
CREATE INDEX credits_library_contributor ON credits (library, contributor);

-- The people pool counts distinct titles before reading each person''s name.
-- These columns cover both the grouping and the distinct title count.
CREATE INDEX credits_library_contributor_item ON credits (library, contributor, item);

-- One genre of one title, read from the .nfo file in the file''s order. The rank
-- is the key beside the item because the first genre is the title''s main genre,
-- and a genre strip puts the titles that lead with it first. This is a table
-- and not an array column because an index cannot name the values inside a JSON list. The
-- walk writes it, and the prune sweeps it the way it sweeps credits.
CREATE TABLE genres (
    library TEXT NOT NULL DEFAULT '''',
    item TEXT NOT NULL DEFAULT '''',
    rank INTEGER NOT NULL DEFAULT 0,
    genre TEXT NOT NULL DEFAULT '''',
    PRIMARY KEY (library, item, rank)
);

-- The two reads the home page makes: the titles of one genre as one range,
-- and every genre with its count as one grouped read.
CREATE INDEX genres_library_genre ON genres (library, genre);

-- One theme of one title, such as a film for Christmas or a heist. The walk
-- scores every title from what the volume holds and writes a row only for a
-- member, so a row''s presence is the answer, and the score is for an order or
-- a weight. The prune sweeps the table the way it sweeps genres.
--
--   theme     the theme''s name in a key, christmas or neo-noir
--   kind      the table that holds the item: movies, series, or episodes
--   name      the heading a person reads. It is here so that a theme the
--             operator adds needs no release of the media browser
--   season    1 for a theme that belongs to a time of the year, which a reader
--             shows only in its window of the Catalog''s spec.seasons, and 0
--             for a theme that suits any day
--   score     the points of the evidence, 4 or more
--   evidence  why, as JSON: a list of [signal, points, detail]
CREATE TABLE themes (
    library TEXT NOT NULL DEFAULT '''',
    item TEXT NOT NULL DEFAULT '''',
    theme TEXT NOT NULL DEFAULT '''',
    kind TEXT NOT NULL DEFAULT '''',
    name TEXT NOT NULL DEFAULT '''',
    season INTEGER NOT NULL DEFAULT 0,
    score INTEGER NOT NULL DEFAULT 0,
    evidence TEXT NOT NULL DEFAULT ''[]'',
    PRIMARY KEY (library, item, theme)
);

-- The read a strip makes: the titles of one kind in one theme, best first.
CREATE INDEX themes_library_theme_score ON themes (library, theme, kind, score);

-- The franchises item table: the item header, with the franchise''s
-- clock in the body. A franchise is one story across films and series
-- in story order, read from a franchise.yaml in a git repository that a
-- Library of kind franchises names, so a row''s library is that Library
-- and never the library of any member. The id is
-- franchise:name:<slug of the directory name>, because the file carries
-- no provider id. path is the directory inside the repository. released
-- is empty, because the scanner reads no member''s date, and a wall of
-- franchises sorts on sort_key. art and arts are the files beside the
-- yaml under Kodi''s names, and the enrichers fill art from the first
-- member where the directory holds none.
--
-- body holds what the page draws around the wall, as JSON with the
-- file''s own names: universe (the home universe), calendar (unit, zero,
-- before, after), eras (name, from, to), and sources. Eras are JSON and
-- not a table because the page reads every era of one franchise at
-- once and never one era across franchises.
CREATE TABLE franchises (
    library TEXT NOT NULL DEFAULT '''',
    id TEXT NOT NULL,
    kind TEXT NOT NULL DEFAULT '''',
    path TEXT NOT NULL DEFAULT '''',
    title TEXT NOT NULL DEFAULT '''',
    sort_key TEXT NOT NULL DEFAULT '''',
    released TEXT NOT NULL DEFAULT '''',
    added INTEGER NOT NULL DEFAULT 0,
    art TEXT NOT NULL DEFAULT '''',
    arts TEXT NOT NULL DEFAULT ''[]'',
    duration INTEGER NOT NULL DEFAULT 0,
    body TEXT NOT NULL DEFAULT ''{}'',
    slug TEXT NOT NULL DEFAULT '''',
    PRIMARY KEY (library, id)
);

-- The one order a wall of franchises draws.
CREATE INDEX franchises_library_sort_key ON franchises (library, sort_key);

-- One entry of one franchise''s order: a film, or one run of a series.
-- position is the entry''s place in story order, first to last, and it
-- is the key beside the franchise because the order is the whole point
-- of the row. A series that the story cuts into runs is several rows
-- with the same alias at different positions.
--
--   kind       movie or series
--   alias      the member as the provider alias the member''s own
--              library writes: movie:tmdb:1002 or series:tvdb:2001.
--              The join to the catalog is this column against
--              aliases.alias, across every library of the namespace.
--   title      the name from the file, drawn only when no library
--              holds the member
--   released   the real-world date the file gives, as much of it as
--              the author knows: 1999, 1999-05, or 1999-05-19, and
--              empty where the file gives none. On a film it is the
--              first public release, and on a series the day the
--              first episode aired.
--   release_year
--              the year of that date, or 0 where the file gives
--              none. It is derived from released, so the wall reads
--              one integer for its year label and never parses a
--              string. A gap whose release_year is after this year
--              draws as coming, and any other gap draws as missing.
--   timed      1 where the file gives the entry a time, else 0
--   time_from  the entry''s span in the calendar''s unit; both 0 when
--   time_to    timed is 0
--   universes  the universes the entry belongs to, as a JSON list of
--              names, and [] where it is in the home universe alone.
--              This is JSON and not a table because the page reads
--              every universe of one wall at once.
--
-- A series run''s seasons and episodes are the franchise_runs rows
-- below, and a series row with no runs is the whole show.
CREATE TABLE franchise_members (
    library TEXT NOT NULL DEFAULT '''',
    franchise TEXT NOT NULL DEFAULT '''',
    position INTEGER NOT NULL DEFAULT 0,
    kind TEXT NOT NULL DEFAULT '''',
    alias TEXT NOT NULL DEFAULT '''',
    title TEXT NOT NULL DEFAULT '''',
    released TEXT NOT NULL DEFAULT '''',
    release_year INTEGER NOT NULL DEFAULT 0,
    timed INTEGER NOT NULL DEFAULT 0,
    time_from REAL NOT NULL DEFAULT 0,
    time_to REAL NOT NULL DEFAULT 0,
    universes TEXT NOT NULL DEFAULT ''[]'',
    PRIMARY KEY (library, franchise, position)
);

-- The read a film''s or a series'' page makes to find its franchises:
-- the member rows whose alias is one of the item''s own aliases.
CREATE INDEX franchise_members_library_alias ON franchise_members (library, alias);

-- One season, or one episode, of one series run. A row with episode 0
-- is the whole season. An episodes range in the file, S03E03-S03E22,
-- is one row per episode here, because the file expands with no
-- catalog and a held-episode count is then one join. A run with no rows
-- is the whole show, and it counts every episode the catalog holds, so
-- an airing show fills in with no edit to the file.
CREATE TABLE franchise_runs (
    library TEXT NOT NULL DEFAULT '''',
    franchise TEXT NOT NULL DEFAULT '''',
    position INTEGER NOT NULL DEFAULT 0,
    season INTEGER NOT NULL DEFAULT 0,
    episode INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (library, franchise, position, season, episode)
);

-- The franchise join is the first read that resolves an alias across
-- every library of the namespace, with no library in hand, so the
-- alias needs an index of its own beside the primary key.
CREATE INDEX aliases_alias ON aliases (alias);

-- The two reads a media browser makes of a franchise. Both are one
-- statement, and they differ in one join.
--
-- The strip on a film''s or a series'' page: the whole franchise in
-- story order, with only the members some library holds, so the strip
-- draws what a person can play. The item''s own aliases find the
-- franchises, and an INNER JOIN through aliases to the item tables
-- keeps the held members. Where two libraries hold one member, the
-- read keeps the first library by name, which is the undecided rule
-- from plan 31 made deterministic.
--
--   WITH mine AS (
--     SELECT alias FROM aliases WHERE library = ?1 AND item = ?2
--   ), found AS (
--     SELECT DISTINCT library, franchise FROM franchise_members
--     WHERE alias IN (SELECT alias FROM mine)
--   ), items AS (
--     SELECT library, id, title, art, released, slug, ''movies'' AS kind FROM movies
--     UNION ALL
--     SELECT library, id, title, art, released, slug, ''series'' AS kind FROM series
--   )
--   SELECT m.library, m.franchise, m.position, m.kind, m.alias, m.title,
--          m.released, m.release_year, m.timed, m.time_from, m.time_to,
--          m.universes,
--          MIN(i.library) AS held_library, i.id, i.title, i.art, i.released, i.slug
--   FROM franchise_members m
--   JOIN found f ON f.library = m.library AND f.franchise = m.franchise
--   JOIN aliases a ON a.alias = m.alias
--   JOIN items i ON i.library = a.library AND i.id = a.item
--   GROUP BY m.library, m.franchise, m.position
--   ORDER BY m.library, m.franchise, m.position;
--
-- The wall on the franchise''s own page: every entry in story order,
-- held or not, so a gap draws with the file''s title as missing or as
-- coming. The same statement with LEFT JOIN on aliases and items, found
-- replaced by the one franchise, and one more column: the episodes the
-- catalog holds for a series run, which is the count over episodes
-- joined through the same alias and filtered by franchise_runs, or
-- every episode of the show where the run has no rows.
--
--   SELECT m.position, ..., MIN(i.library) AS held_library, i.id, ...,
--          (SELECT count(*) FROM episodes e
--           JOIN aliases sa ON sa.library = e.library AND sa.item = e.series
--           WHERE sa.alias = m.alias
--             AND (NOT EXISTS (SELECT 1 FROM franchise_runs r
--                              WHERE r.library = m.library AND r.franchise = m.franchise
--                                AND r.position = m.position)
--                  OR EXISTS (SELECT 1 FROM franchise_runs r
--                             WHERE r.library = m.library AND r.franchise = m.franchise
--                               AND r.position = m.position AND r.season = e.season
--                               AND r.episode IN (0, e.episode)))) AS held_episodes
--   FROM franchise_members m
--   LEFT JOIN aliases a ON a.alias = m.alias
--   LEFT JOIN items i ON i.library = a.library AND i.id = a.item
--   WHERE m.library = ?1 AND m.franchise = ?2
--   GROUP BY m.position
--   ORDER BY m.position;

-- One trailer a provider named for one title. The provider and that
-- provider''s own key for the video make the row unique beside the item,
-- because two providers can name the same video. site says where the video
-- plays from, and url is the page a person opens to watch it. kind is one
-- of trailer, teaser, spot, clip, or other. score is how sure the trailer
-- fact is that this video belongs to this title, from 0 to 100, and reason
-- says why in one line.
-- resolution is the height in lines the provider states, or 0 where it states
-- none. The rows are the projection of .liken/trailer.yaml, so the walk
-- writes them again from the file.
CREATE TABLE trailers (
    library TEXT NOT NULL DEFAULT '''',
    item TEXT NOT NULL DEFAULT '''',
    provider TEXT NOT NULL DEFAULT '''',
    key TEXT NOT NULL DEFAULT '''',
    site TEXT NOT NULL DEFAULT '''',
    url TEXT NOT NULL DEFAULT '''',
    name TEXT NOT NULL DEFAULT '''',
    kind TEXT NOT NULL DEFAULT '''',
    language TEXT NOT NULL DEFAULT '''',
    official INTEGER NOT NULL DEFAULT 0,
    published TEXT NOT NULL DEFAULT '''',
    resolution INTEGER NOT NULL DEFAULT 0,
    score INTEGER NOT NULL DEFAULT 0,
    reason TEXT NOT NULL DEFAULT '''',
    PRIMARY KEY (library, item, provider, key)
);

-- tallies holds one row per library, worker, job, run, container, metric,
-- and label set. Each row is a count a Job raised inside a container that
-- exits before a scrape can read it.
-- container is part of the key because one Job runs its facts as a sequence
-- of containers, each its own process counting from zero, and one row per Job
-- would let the later container overwrite the earlier one.
-- started is the Unix second the run began. It is part of the key because a
-- retried pod and a Job created again have the same name, so two runs under
-- that name would otherwise overwrite each other.
-- The next run of the same worker sweeps every row older than the retention.
-- labels is the metric''s label pairs, sorted by name, as name=value joined by
-- commas, and empty for a metric with none.
CREATE TABLE tallies (
    library TEXT NOT NULL DEFAULT '''',
    worker TEXT NOT NULL DEFAULT '''',
    job TEXT NOT NULL DEFAULT '''',
    container TEXT NOT NULL DEFAULT '''',
    started INTEGER NOT NULL DEFAULT 0,
    metric TEXT NOT NULL DEFAULT '''',
    labels TEXT NOT NULL DEFAULT '''',
    value REAL NOT NULL DEFAULT 0,
    PRIMARY KEY (library, worker, job, started, container, metric, labels)
);
');
INSERT INTO liken_sites (site) VALUES (5077331094372291473);
