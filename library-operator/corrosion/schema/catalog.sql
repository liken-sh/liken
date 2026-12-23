-- The catalog's schema, in one file that every agent loads: from the
-- image at /etc/corrosion/schema, and from this directory in the
-- local/catalog harness. Corrosion applies the difference on every
-- start. It adds tables, columns, and indexes, and it refuses to drop
-- any. Its cr-sqlite layer imposes the rest: only CREATE TABLE and
-- CREATE INDEX, a default on every non-null column, no unique index
-- beyond the primary key, and a primary key on every table.
--
-- Every item table starts with the item header: these twelve columns,
-- in this order, with the library first because the library scopes
-- every row, and (library, id) as the primary key. They are the
-- columns every kind shares and every list
-- sorts or filters on. The kind's own shape is the body column, one
-- JSON document. So a new kind is a new item table, and never a new
-- nullable column on a table that other kinds share.
--
-- This file defines the item tables movies, sets, series, and episodes,
-- the runs table at the end,
-- and the shared files, file_items, and aliases tables. An item's id is
-- provider-scoped and derived from the .nfo file, movie:tmdb:1001, so a
-- re-walk of an unchanged .nfo file reads the same id. A folder with no
-- provider id falls back to movie:path:<key>.
--
-- An id is unique inside one library and never across the namespace,
-- so the library and the id together name a row. Two libraries hold
-- the same id, or the same relative path, without touching each other.
--
--   library   the Library that holds the item, as namespace/name
--   id        the item's provider-scoped id, derived from the .nfo file
--   kind      the kind that wrote the row
--   path      the item's path on the volume, relative to the library root
--   title     the name a person reads
--   sort_key  the key a list sorts by; "The Long Survey" sorts under L
--   released  a year (1999) or an ISO date (2004-09-22); both sort as text
--   added     the time the item was added, in Unix seconds
--   art       the path of the primary art, relative to the library root
--   arts      every art file beside the item, as a JSON list of paths
--   duration  seconds, or 0 where none exists
--   body      the kind's own shape, as JSON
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
-- body's IMDb rating, or its TMDb rating where IMDb has none, to one decimal.
-- Both sites score out of 10. It is NULL where neither site scored the title,
-- and in a row that no writer has written since the column arrived. The next
-- full walk writes every row, so it fills the column of a title whose files
-- did not change. Until then a reader takes the number out of the body.
--
-- The seen table the scanner marks and sweeps against is not in this file.
-- Every table this file names becomes a replicated table that gossips, and
-- a mark on every row of every walk would flood the readers. The scanner
-- creates seen through the write API instead, so it stays a local table
-- the agent never replicates. See prune.go.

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

-- The movie item table adds one column after the header: set_id is the
-- id of the set the movie belongs to, a row of the sets table, or empty
-- where the .nfo file names none.
--
-- nfo_facts holds the names of the nfo facts the title's .nfo file already
-- answers, each name wrapped in commas, as in ",overview,credits,". The
-- scanner derives it from the elements the .nfo file contains, and a gap
-- query reads it with instr(). The list stores the names only. It does not
-- store the values, so a new nfo fact needs no new column.
CREATE INDEX movies_library_sort_key ON movies (library, sort_key);
CREATE INDEX movies_library_released ON movies (library, released);
CREATE INDEX movies_library_added ON movies (library, added);
CREATE INDEX movies_library_rating ON movies (library, rating);

-- The one read a media browser makes of a set: every movie in it, in
-- release order, for the strip on a movie's page.
CREATE INDEX movies_library_set_id ON movies (library, set_id);

-- The sets item table: the item header, and no body of its own. A set
-- is the collection a movie's .nfo file names, such as a film and its
-- sequels, and the scanner derives every row from the movies that name
-- it. Its id is provider-scoped like a movie's, set:tmdb:<id> from the
-- id the .nfo file contains, or set:name:<slug> where it contains a name
-- alone. Its released and art are its earliest member's, so a set sorts
-- and draws by its first film. A set with no member leaves the catalog
-- with the prune, because nothing else holds it.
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
CREATE INDEX sets_library_sort_key ON sets (library, sort_key);

-- The series item table: the same item header as movies, with the series body.
-- series carries the same nfo_facts column as movies, for the same
-- reason: a tvshow.nfo answers the same nfo facts a movie.nfo does.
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
-- nfo_facts is the column movies and series carry, read from the episode's
-- own .nfo file. The rating.imdb gap reads it, because the imdb block rates
-- episodes too.
--
-- A join from the series column to a series id must match the library
-- as well, because an id names one row only inside its own library.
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

-- The one order a media browser draws episodes in: a series, then its seasons,
-- then their episodes, within one library.
CREATE INDEX episodes_library_series_season_episode ON episodes (library, series, season, episode);

-- The two reads the home page's recency strips make of episodes, newest
-- release first and newest arrival first, each led by the library column
-- the way the movies and series indexes are.
CREATE INDEX episodes_library_released ON episodes (library, released);
CREATE INDEX episodes_library_added ON episodes (library, added);

-- A file is one physical file on the volume, named by the library that
-- holds it and its path relative to the library root, which together
-- are the primary key. The row carries the file's technical attributes
-- and its own trickplay path. Every file a title folder holds is a row
-- here, and not the video files alone, so a media
-- browser draws a title's art, subtitles, and extras from the catalog and
-- never from the volume. The technical columns of a video or an audio
-- file come from the probe ledger, and the streams table holds the rest of
-- what the probe found.
--
-- present is 1 on every row the scanner writes. The mark-and-sweep pass
-- in prune.go deletes a file that left the volume rather than marking it
-- absent, so nothing ever writes 0.
--
-- Four columns say what a file is. The scanner reads all four off the file's
-- name, the directory that holds it, and one stat, and it opens no file.
--
--   type      the category, one word from the closed set in files.go
--   role      which one of its kind the file is, in Jellyfin's and Kodi's words
--   language  the two-letter or three-letter tag the file name carries
--   modified  the time the file was last written, in Unix seconds
--
-- arrived is the time the arrival ledger beside the file holds for it, in
-- Unix seconds, and 0 where the ledger holds no entry. The walk writes it
-- from the ledger alone and never from the change time, so the arrival
-- fact's gap is every video with 0 here.
--
-- The columns after arrived came later. Corrosion adds a column to a table
-- that exists at its end, so a new column always goes last here.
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

-- The one read the arrival fact and the reporter make of files: every
-- video of one library with no arrival, led by the library column as every
-- index in this schema is.
CREATE INDEX files_library_arrived ON files (library, arrived);

-- One row per stream of one media file, keyed by the library, the file's
-- path, and the stream's ordinal in the container, so (library, path) names
-- the files row the stream belongs to. The walk writes every row from the
-- probe ledger, and a file's streams leave with the file.
--
-- kind is one of video, audio, subtitle, image, and data. One wide table
-- holds all five, and a stream leaves the columns of the other kinds at
-- their defaults. codec and profile are ffprobe's own names. depth is bits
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
-- The three image columns are the probe's measurement of an image subtitle
-- stream, PGS or VobSub, in rows of the stream's own canvas:
-- image_canvas_height is the height of the canvas, image_line_height is
-- the height of one line of its text, and image_ink_bottom is the row just
-- below the last row of text of a usual bottom cue. media-operator's
-- display reads them to draw the track on the row and at the size of every
-- other subtitle. All three are null on every other kind, on a text
-- subtitle stream, and on an image stream that the probe has not measured
-- or that gave too few cues to measure.
--
-- The four active columns are the probe's measurement of a video stream's
-- active area, the rectangle of its frame that contains picture, in pixels
-- of the frame: active_left and active_top are its first column and row, and
-- active_width and active_height its size. A film stored with its letterbox
-- bars in the frame has an area smaller than the frame, and media-operator's
-- display reads it to put a subtitle cue of two or more lines in those black
-- rows. All four are null on every other kind, on a video stream that the
-- probe has not measured, and on one whose samples did not agree.
--
-- The columns after present came later, and Corrosion adds a column to a
-- table that exists at its end, so a new column always goes last here.
--
-- Every read of a file's streams leads with the library and the path, which
-- the primary key covers, so the table carries no index of its own.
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

-- One row per candidate span of one video file: where a community database
-- records the file's intro, recap, credits, preview, or post-credits scene.
-- The key is the library, the file's path, and the span's ordinal among the
-- file's spans, so (library, path) names the files row the span belongs to.
-- The walk writes every row from the marks ledger in .liken/marks.yaml, and a
-- file's marks leave with the file.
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
-- derives them, and the walk's write leaves them in place. Three are the
-- answers a screen acts on: the one credits span and the one intro span the
-- operator chose for the file from every clue, and a post-credits span for
-- a scene that the providers state as a gap between two credits spans. A
-- screen reads those and no provider's candidate of the credits or the
-- intro. The fourth is a clue: where the titles model placed the end
-- titles, which has the kind credits-placement.
-- confidence is how sure the model was of that placement, from 0 to 1, and
-- it is null on every other row. The column has
-- no default, so a row from before the column holds a null too.
--
-- Every read of a file's marks leads with the library and the path, which
-- the primary key covers, so the table carries no index of its own.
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

-- The words spoken in a video, as text on the volume: one row per main video
-- and language. The table holds no text. It says which text exists and which
-- file holds it, as an item's art column does for an image, and a screen that
-- searches the text reads the file and keeps an index of its own.
--
-- path is the video, as in files.path. language is the shortest code of the
-- language, such as en, and empty where nothing names it. text is the text
-- file, relative to the library root: a SubRip file beside the video, whose
-- source is sidecar, or the file under .liken/dialogue/ that the dialogue fact
-- extracted from a track of the video, whose source is track. modified is the
-- text file's modified time in Unix seconds, so a reader reads a file again
-- when its value changes.
--
-- Every read of a file's texts leads with the library and the path, which
-- the primary key covers, so the table carries no index of its own.
CREATE TABLE dialogue (
    library TEXT NOT NULL DEFAULT '',
    path TEXT NOT NULL DEFAULT '',
    language TEXT NOT NULL DEFAULT '',
    text TEXT NOT NULL DEFAULT '',
    source TEXT NOT NULL DEFAULT '',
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
-- episode. part is the episode's place in the file, counted from 1 in the
-- order of the file name's range marker, and parts is how many episodes
-- the file holds. The episodes split the file's duration evenly. 0 in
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
-- The columns after item came later. Corrosion adds a column to a table
-- that exists at its end, so a new column always goes last here.
CREATE TABLE file_items (
    library TEXT NOT NULL DEFAULT '',
    path TEXT NOT NULL DEFAULT '',
    item TEXT NOT NULL DEFAULT '',
    part INTEGER NOT NULL DEFAULT 0,
    parts INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (library, path, item)
);

-- The reverse lookup, from one library's item to its files. It leads
-- with the library, as every index in this schema does.
CREATE INDEX file_items_library_item ON file_items (library, item);

-- An alias maps one of an item's names to the item, inside one library: every
-- provider id the .nfo file contains, and the folder-name key. So several names
-- resolve to one work, and the folder-name key still resolves the folder after
-- its .nfo file is lost. The library and the alias together are the primary
-- key, and source records how the name was learned.
--
-- A join from the item column to an item id must match the library as
-- well, because an id names one row only inside its own library.
CREATE TABLE aliases (
    library TEXT NOT NULL DEFAULT '',
    alias TEXT NOT NULL DEFAULT '',
    item TEXT NOT NULL DEFAULT '',
    source TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (library, alias)
);

-- The reverse lookup, from one library's item to the names that
-- resolve to it. It leads with the library, as every index in this
-- schema does.
CREATE INDEX aliases_library_item ON aliases (library, item);

-- One row per library and worker, holding the Job that ran, when
-- it started and finished, and what it left behind; a Job writes it last
-- and waits for a catalog pod to confirm it.
--
-- Actor and version name the write a confirmer has to hold: the
-- writing agent's own id, and the db version of the finished-run write.
-- Both are zero until that write answers, and a row with version 0 is a
-- run no confirmer acts on.
--
-- Nothing reads or writes commit_id. Corrosion refuses to remove a
-- column, so the column stays, and every insert leaves it at its default.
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

-- One row per catalog pod that holds every version a finished run
-- wrote. The confirmer in each pod writes its own row, keyed by its pod
-- name, and the Job exits on the first row that names its own run at the
-- version that run carries. The key carries the confirmer rather than a
-- count, because three agents that each raised one counter cell would
-- merge to one.
--
-- Version is the run version this row proves. A retried pod of one
-- Job carries the Job's name and writes a version of its own, so a row
-- that proves the version before it must never end the retry's wait. The
-- version is a cell and not a key column, because one confirmer holds one
-- row per Job, and cr-sqlite reads a change to a key column as a delete
-- and a create.
CREATE TABLE confirmations (
    library TEXT NOT NULL DEFAULT '',
    worker TEXT NOT NULL DEFAULT '',
    job TEXT NOT NULL DEFAULT '',
    confirmer TEXT NOT NULL DEFAULT '',
    confirmed INTEGER NOT NULL DEFAULT 0,
    version INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (library, worker, job, confirmer)
);

-- One row per library, item, and fact: the last attempt an enricher
-- made and how it ended. The scanner lifts these from the ledger files
-- in each folder's .liken/ directory, so a gap query can exclude an
-- item that was tried, and a lost catalog gets them back from the
-- volume. For a file fact the item column holds the file's path. The
-- fact's column is named concern: Corrosion refuses to remove a column,
-- and this one is part of the primary key, which it refuses to add to a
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
    library TEXT NOT NULL DEFAULT '',
    item TEXT NOT NULL DEFAULT '',
    concern TEXT NOT NULL DEFAULT '',
    at INTEGER NOT NULL DEFAULT 0,
    result TEXT NOT NULL DEFAULT '',
    provider TEXT NOT NULL DEFAULT '',
    dataset_modified INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (library, item, concern)
);

-- One row per person a library's .contributors/ store holds. The path is the
-- person's own directory, relative to the library root, which is the key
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
-- still shown for its full time. It is the last column because Corrosion adds
-- a column at the end of a table that exists.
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

-- The one order a media browser draws a library's people in.
CREATE INDEX contributors_library_name ON contributors (library, name);

-- One id of one person, in the shape the item aliases take: the scheme and the
-- id name the person inside one library, and the path resolves to the row. One
-- person joins across libraries by an id two of them share, which is the one
-- thing a name cannot do.
CREATE TABLE contributor_aliases (
    library TEXT NOT NULL DEFAULT '',
    scheme TEXT NOT NULL DEFAULT '',
    id TEXT NOT NULL DEFAULT '',
    path TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (library, scheme, id)
);

-- The reverse lookup, from one library's person to the ids that resolve to
-- them. The contributor.ids gap query reads it.
CREATE INDEX contributor_aliases_library_path ON contributor_aliases (library, path);

-- A person joins across libraries by a shared id, with no library known
-- before the lookup.
CREATE INDEX contributor_aliases_scheme_id ON contributor_aliases (scheme, id);

-- Every id of every entry in a library's .contributors/ store. The key is the
-- entry and the scheme, so two entries that hold the same id are two rows.
-- contributor_aliases keeps one path for each id, and it cannot show that
-- two entries are one person. The contributor.merge gap reads this table to
-- find those entries, and the credits fact reads it to find a person's entry
-- by id before it looks by name.
CREATE TABLE contributor_ids (
    library TEXT NOT NULL DEFAULT '',
    path TEXT NOT NULL DEFAULT '',
    scheme TEXT NOT NULL DEFAULT '',
    id TEXT NOT NULL DEFAULT '',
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
    library TEXT NOT NULL DEFAULT '',
    path TEXT NOT NULL DEFAULT '',
    merged_into TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (library, path)
);

-- One credited person on one title, lifted from the title's own credits.yaml.
-- billing is the billing order, and it is the key beside the item because a
-- title gives each of its people one slot; the column is not named order,
-- which is a word SQL keeps for itself. contributor is the person's directory,
-- empty for a person the store has no entry for.
-- part is actor, director, or writer, and tells the cast of a title from its
-- crew. role is the character an actor played, and the crew carry none. The
-- crew hold the billing after the cast, because the billing is the key.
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

-- The read a person's page makes: every title in this library that credits one
-- person.
CREATE INDEX credits_library_contributor ON credits (library, contributor);

-- The people pool counts distinct titles before reading each person's name.
-- These columns cover both the grouping and the distinct title count.
CREATE INDEX credits_library_contributor_item ON credits (library, contributor, item);

-- One genre of one title, read from the .nfo file in the file's order. The rank
-- is the key beside the item because the first genre is the title's main genre,
-- and a genre strip puts the titles that lead with it first. This is a table
-- and not an array column because Corrosion indexes nothing inside JSON. The
-- walk writes it, and the prune sweeps it the way it sweeps credits.
CREATE TABLE genres (
    library TEXT NOT NULL DEFAULT '',
    item TEXT NOT NULL DEFAULT '',
    rank INTEGER NOT NULL DEFAULT 0,
    genre TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (library, item, rank)
);

-- The two reads the home page makes: the titles of one genre as one range,
-- and every genre with its count as one grouped read.
CREATE INDEX genres_library_genre ON genres (library, genre);

-- One theme of one title, such as a film for Christmas or a heist. The walk
-- scores every title from what the volume holds and writes a row only for a
-- member, so a row's presence is the answer, and the score is for an order or
-- a weight. The prune sweeps the table the way it sweeps genres.
--
--   theme     the theme's name in a key, christmas or neo-noir
--   kind      the table that holds the item: movies, series, or episodes
--   name      the heading a person reads. It is here so that a theme the
--             operator adds needs no release of the media browser
--   season    1 for a theme that belongs to a time of the year, which a reader
--             shows only in its window of the Catalog's spec.seasons, and 0
--             for a theme that suits any day
--   score     the points of the evidence, 4 or more
--   evidence  why, as JSON: a list of [signal, points, detail]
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

-- The read a strip makes: the titles of one kind in one theme, best first.
CREATE INDEX themes_library_theme_score ON themes (library, theme, kind, score);

-- The franchises item table: the item header, with the franchise's
-- clock in the body. A franchise is one story across films and series
-- in story order, read from a franchise.yaml in a git repository that a
-- Library of kind franchises names, so a row's library is that Library
-- and never the library of any member. The id is
-- franchise:name:<slug of the directory name>, because the file carries
-- no provider id. path is the directory inside the repository. released
-- is empty, because the scanner reads no member's date, and a wall of
-- franchises sorts on sort_key. art and arts are the files beside the
-- yaml under Kodi's names, and the enrichers fill art from the first
-- member where the directory holds none.
--
-- body holds what the page draws around the wall, as JSON with the
-- file's own names: universe (the home universe), calendar (unit, zero,
-- before, after), eras (name, from, to), and sources. Eras are JSON and
-- not a table because the page reads every era of one franchise at
-- once and never one era across franchises.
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

-- The one order a wall of franchises draws.
CREATE INDEX franchises_library_sort_key ON franchises (library, sort_key);

-- One entry of one franchise's order: a film, or one run of a series.
-- position is the entry's place in story order, first to last, and it
-- is the key beside the franchise because the order is the whole point
-- of the row. A series that the story cuts into runs is several rows
-- with the same alias at different positions.
--
--   kind       movie or series
--   alias      the member as the provider alias the member's own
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
--   time_from  the entry's span in the calendar's unit; both 0 when
--   time_to    timed is 0
--   universes  the universes the entry belongs to, as a JSON list of
--              names, and [] where it is in the home universe alone.
--              This is JSON and not a table because the page reads
--              every universe of one wall at once.
--
-- A series run's seasons and episodes are the franchise_runs rows
-- below, and a series row with no runs is the whole show.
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

-- The read a film's or a series' page makes to find its franchises:
-- the member rows whose alias is one of the item's own aliases.
CREATE INDEX franchise_members_library_alias ON franchise_members (library, alias);

-- One season, or one episode, of one series run. A row with episode 0
-- is the whole season. An episodes range in the file, S03E03-S03E22,
-- is one row per episode here, because the file expands with no
-- catalog and a held-episode count is then one join. A run with no rows
-- is the whole show, and it counts every episode the catalog holds, so
-- an airing show fills in with no edit to the file.
CREATE TABLE franchise_runs (
    library TEXT NOT NULL DEFAULT '',
    franchise TEXT NOT NULL DEFAULT '',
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
-- The strip on a film's or a series' page: the whole franchise in
-- story order, with only the members some library holds, so the strip
-- draws what a person can play. The item's own aliases find the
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
--     SELECT library, id, title, art, released, slug, 'movies' AS kind FROM movies
--     UNION ALL
--     SELECT library, id, title, art, released, slug, 'series' AS kind FROM series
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
-- The wall on the franchise's own page: every entry in story order,
-- held or not, so a gap draws with the file's title as missing or as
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
-- provider's own key for the video make the row unique beside the item,
-- because two providers can name the same video. site says where the video
-- plays from, and url is the page a person opens to watch it. kind is one
-- of trailer, teaser, spot, clip, or other. score is how sure the trailer
-- fact is that this video belongs to this title, from 0 to 100, and reason
-- says why in one line.
-- resolution is the height in lines the provider states, or 0 where it states
-- none. The rows are the projection of .liken/trailer.yaml, so the walk
-- writes them again from the file.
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
-- labels is the metric's label pairs, sorted by name, as name=value joined by
-- commas, and empty for a metric with none.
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
