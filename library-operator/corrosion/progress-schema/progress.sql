-- The progress store's schema, in one file that every agent of the
-- progress cluster loads: from the image at
-- /etc/corrosion/progress-schema, and from this directory in a local
-- harness. Corrosion applies the difference on every start. It adds
-- tables, columns, and indexes, and it refuses to drop any. Its
-- cr-sqlite layer imposes the rest: only CREATE TABLE and CREATE INDEX,
-- a default on every non-null column, no unique index beyond the
-- primary key, and a primary key on every table.
--
-- The store records what each Play reached and what people recommended to
-- each other, and it holds no catalog id.
-- A work is named by its aliases and a person by their Person name, so
-- a reader joins progress to the catalog at read time, alias to alias,
-- and the store never reads the catalog.

-- The current Play uses its name. If that name is reused, the recorder
-- moves the previous viewing and its audience to name:uid.
--
-- The times are Unix seconds: started is the first write of the row,
-- recorded is the observation time or 0 before the first position,
-- and ended is 0 while the Play still runs. A nonempty position_version
-- orders observations, including rewinds within a second. The
-- position and the duration are seconds, so a reader sorts and
-- subtracts them without parsing.
--
-- player is the Player the Play ran on, so a Play that names no person
-- still has a row a screen can show. season and episode are 0 for a
-- work that has neither.
-- watch is empty on every row. No writer fills it and no reader takes
-- it, and it stays because Corrosion cannot drop a column.
CREATE TABLE plays (
    play TEXT NOT NULL DEFAULT '',
    player TEXT NOT NULL DEFAULT '',
    library TEXT NOT NULL DEFAULT '',
    watch TEXT NOT NULL DEFAULT '',
    started INTEGER NOT NULL DEFAULT 0,
    ended INTEGER NOT NULL DEFAULT 0,
    item INTEGER NOT NULL DEFAULT 0,
    position INTEGER NOT NULL DEFAULT 0,
    duration INTEGER NOT NULL DEFAULT 0,
    phase TEXT NOT NULL DEFAULT '',
    season INTEGER NOT NULL DEFAULT 0,
    episode INTEGER NOT NULL DEFAULT 0,
    recorded INTEGER NOT NULL DEFAULT 0,
    position_version TEXT NOT NULL DEFAULT '',
    play_uid TEXT NOT NULL DEFAULT '',
    attempt INTEGER NOT NULL DEFAULT 0,
    pod_uid TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (play)
);

-- One row per person in one Play. The audience of a Play is a query
-- over this table and never a column, because a household watches in
-- subsets and a set of people is what a record belongs to.
CREATE TABLE play_people (
    play TEXT NOT NULL DEFAULT '',
    person TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (play, person)
);

-- One row per provider id on one Play. The aliases are the work's
-- identity: a 4K upgrade or a rename by the organizer is a new file and
-- the same position.
CREATE TABLE play_aliases (
    play TEXT NOT NULL DEFAULT '',
    provider TEXT NOT NULL DEFAULT '',
    id TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (play, provider)
);

-- "Continue watching for person-a" reads every Play one person was in, so
-- the person leads this index while the primary key leads with the Play.
CREATE INDEX play_people_person ON play_people (person);

-- No read takes this index. It stays because Corrosion cannot drop one.
CREATE INDEX plays_watch ON plays (watch);

-- One Player's Plays in the order they were recorded, which is a
-- screen's history page read backward.
CREATE INDEX plays_player_recorded ON plays (player, recorded);

-- One row per press on the Recommend mark. The name is the one the media
-- browser gives the press, so a press that the bus delivers twice is one
-- row. The progress role writes this row last, so it also says that the
-- press was recorded, and it stays when every person it names is forgotten.
--
-- kind is movie or series, because a provider can number the two apart. at
-- is the Unix second of the press. No row says that a recommendation is
-- over: a reader joins the plays, so a play that is cleared brings it back.
CREATE TABLE recommendations (
    recommendation TEXT NOT NULL DEFAULT '',
    kind TEXT NOT NULL DEFAULT '',
    player TEXT NOT NULL DEFAULT '',
    at INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (recommendation)
);

-- One row per provider id of the work a press recommends.
CREATE TABLE recommendation_aliases (
    recommendation TEXT NOT NULL DEFAULT '',
    provider TEXT NOT NULL DEFAULT '',
    id TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (recommendation, provider)
);

-- One row per recommender and recipient of a press. withdrawn is 0 while
-- the recommendation stands, and the Unix second at which somebody took it
-- back. It never goes back to 0, so the order of the messages does not
-- matter. To recommend the title again is a new press.
CREATE TABLE recommendation_people (
    recommendation TEXT NOT NULL DEFAULT '',
    recommender TEXT NOT NULL DEFAULT '',
    recipient TEXT NOT NULL DEFAULT '',
    withdrawn INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (recommendation, recommender, recipient)
);

-- A screen reads what was recommended to the people at it, and whom they
-- recommended a title to.
CREATE INDEX recommendation_people_recipient ON recommendation_people (recipient);
CREATE INDEX recommendation_people_recommender ON recommendation_people (recommender);
