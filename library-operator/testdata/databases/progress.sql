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
CREATE TABLE play_people (
    play TEXT NOT NULL DEFAULT '',
    person TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (play, person)
);
CREATE TABLE play_aliases (
    play TEXT NOT NULL DEFAULT '',
    provider TEXT NOT NULL DEFAULT '',
    id TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (play, provider)
);
CREATE TABLE recommendations (
    recommendation TEXT NOT NULL DEFAULT '',
    kind TEXT NOT NULL DEFAULT '',
    player TEXT NOT NULL DEFAULT '',
    at INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (recommendation)
);
CREATE TABLE recommendation_aliases (
    recommendation TEXT NOT NULL DEFAULT '',
    provider TEXT NOT NULL DEFAULT '',
    id TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (recommendation, provider)
);
CREATE TABLE recommendation_people (
    recommendation TEXT NOT NULL DEFAULT '',
    recommender TEXT NOT NULL DEFAULT '',
    recipient TEXT NOT NULL DEFAULT '',
    withdrawn INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (recommendation, recommender, recipient)
);
CREATE INDEX play_people_person ON play_people (person);
CREATE INDEX plays_watch ON plays (watch);
CREATE INDEX plays_player_recorded ON plays (player, recorded);
CREATE INDEX recommendation_people_recipient ON recommendation_people (recipient);
CREATE INDEX recommendation_people_recommender ON recommendation_people (recommender);
CREATE TABLE "liken_sync_plays"("play" TEXT NOT NULL,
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
  PRIMARY KEY ("play"));
CREATE INDEX "liken_seq_plays" ON "liken_sync_plays"(liken_seq, liken_edits);
CREATE INDEX "liken_leaf_plays" ON "liken_sync_plays"(liken_leaf, liken_sum) WHERE liken_leaf IS NOT NULL;
CREATE INDEX "liken_doubtful_plays" ON "liken_sync_plays"(liken_at) WHERE liken_at < 0;
CREATE TRIGGER "liken_insert_plays" AFTER INSERT ON "plays" BEGIN
  SELECT RAISE(ABORT, 'a row of table "plays" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((((CASE WHEN typeof(new."play") IN ('text', 'blob') THEN length(CAST(new."play" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."player") IN ('text', 'blob') THEN length(CAST(new."player" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."watch") IN ('text', 'blob') THEN length(CAST(new."watch" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."started") IN ('text', 'blob') THEN length(CAST(new."started" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."ended") IN ('text', 'blob') THEN length(CAST(new."ended" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."item") IN ('text', 'blob') THEN length(CAST(new."item" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."position") IN ('text', 'blob') THEN length(CAST(new."position" AS BLOB)) ELSE 0 END))) + (((CASE WHEN typeof(new."duration") IN ('text', 'blob') THEN length(CAST(new."duration" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."phase") IN ('text', 'blob') THEN length(CAST(new."phase" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."season") IN ('text', 'blob') THEN length(CAST(new."season" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."episode") IN ('text', 'blob') THEN length(CAST(new."episode" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."recorded") IN ('text', 'blob') THEN length(CAST(new."recorded" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."position_version") IN ('text', 'blob') THEN length(CAST(new."position_version" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."play_uid") IN ('text', 'blob') THEN length(CAST(new."play_uid" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."attempt") IN ('text', 'blob') THEN length(CAST(new."attempt" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."pod_uid") IN ('text', 'blob') THEN length(CAST(new."pod_uid" AS BLOB)) ELSE 0 END))))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_plays"("play", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."play", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "plays" AS x WHERE x."play" = new."play"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("play") DO UPDATE SET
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
CREATE TRIGGER "liken_delete_plays" AFTER DELETE ON "plays" BEGIN
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_plays"("play", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."play", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "plays" AS x WHERE x."play" = old."play"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("play") DO UPDATE SET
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
CREATE TRIGGER "liken_move_plays" AFTER UPDATE OF "play" ON "plays" WHEN (old."play") IS NOT (new."play") BEGIN
  SELECT RAISE(ABORT, 'a row of table "plays" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((((CASE WHEN typeof(new."play") IN ('text', 'blob') THEN length(CAST(new."play" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."player") IN ('text', 'blob') THEN length(CAST(new."player" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."watch") IN ('text', 'blob') THEN length(CAST(new."watch" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."started") IN ('text', 'blob') THEN length(CAST(new."started" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."ended") IN ('text', 'blob') THEN length(CAST(new."ended" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."item") IN ('text', 'blob') THEN length(CAST(new."item" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."position") IN ('text', 'blob') THEN length(CAST(new."position" AS BLOB)) ELSE 0 END))) + (((CASE WHEN typeof(new."duration") IN ('text', 'blob') THEN length(CAST(new."duration" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."phase") IN ('text', 'blob') THEN length(CAST(new."phase" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."season") IN ('text', 'blob') THEN length(CAST(new."season" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."episode") IN ('text', 'blob') THEN length(CAST(new."episode" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."recorded") IN ('text', 'blob') THEN length(CAST(new."recorded" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."position_version") IN ('text', 'blob') THEN length(CAST(new."position_version" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."play_uid") IN ('text', 'blob') THEN length(CAST(new."play_uid" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."attempt") IN ('text', 'blob') THEN length(CAST(new."attempt" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."pod_uid") IN ('text', 'blob') THEN length(CAST(new."pod_uid" AS BLOB)) ELSE 0 END))))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_plays"("play", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."play", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "plays" AS x WHERE x."play" = old."play"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("play") DO UPDATE SET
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
  INSERT INTO "liken_sync_plays"("play", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."play", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "plays" AS x WHERE x."play" = new."play"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("play") DO UPDATE SET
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
CREATE TRIGGER "liken_update_plays" AFTER UPDATE ON "plays" WHEN NOT ((old."play") IS NOT (new."play")) AND ((old."player" COLLATE BINARY, old."library" COLLATE BINARY, old."watch" COLLATE BINARY, old."started" COLLATE BINARY, old."ended" COLLATE BINARY, old."item" COLLATE BINARY, old."position" COLLATE BINARY, old."duration" COLLATE BINARY, old."phase" COLLATE BINARY, old."season" COLLATE BINARY, old."episode" COLLATE BINARY, old."recorded" COLLATE BINARY, old."position_version" COLLATE BINARY, old."play_uid" COLLATE BINARY, old."attempt" COLLATE BINARY, old."pod_uid" COLLATE BINARY) IS NOT (new."player" COLLATE BINARY, new."library" COLLATE BINARY, new."watch" COLLATE BINARY, new."started" COLLATE BINARY, new."ended" COLLATE BINARY, new."item" COLLATE BINARY, new."position" COLLATE BINARY, new."duration" COLLATE BINARY, new."phase" COLLATE BINARY, new."season" COLLATE BINARY, new."episode" COLLATE BINARY, new."recorded" COLLATE BINARY, new."position_version" COLLATE BINARY, new."play_uid" COLLATE BINARY, new."attempt" COLLATE BINARY, new."pod_uid" COLLATE BINARY) OR (typeof(old."player"), typeof(old."library"), typeof(old."watch"), typeof(old."started"), typeof(old."ended"), typeof(old."item"), typeof(old."position"), typeof(old."duration"), typeof(old."phase"), typeof(old."season"), typeof(old."episode"), typeof(old."recorded"), typeof(old."position_version"), typeof(old."play_uid"), typeof(old."attempt"), typeof(old."pod_uid")) IS NOT (typeof(new."player"), typeof(new."library"), typeof(new."watch"), typeof(new."started"), typeof(new."ended"), typeof(new."item"), typeof(new."position"), typeof(new."duration"), typeof(new."phase"), typeof(new."season"), typeof(new."episode"), typeof(new."recorded"), typeof(new."position_version"), typeof(new."play_uid"), typeof(new."attempt"), typeof(new."pod_uid")) OR EXISTS (SELECT 1 FROM "liken_sync_plays" AS s WHERE s."play" = new."play" AND s.liken_at < 0)) BEGIN
  SELECT RAISE(ABORT, 'a row of table "plays" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((((CASE WHEN typeof(new."play") IN ('text', 'blob') THEN length(CAST(new."play" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."player") IN ('text', 'blob') THEN length(CAST(new."player" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."library") IN ('text', 'blob') THEN length(CAST(new."library" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."watch") IN ('text', 'blob') THEN length(CAST(new."watch" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."started") IN ('text', 'blob') THEN length(CAST(new."started" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."ended") IN ('text', 'blob') THEN length(CAST(new."ended" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."item") IN ('text', 'blob') THEN length(CAST(new."item" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."position") IN ('text', 'blob') THEN length(CAST(new."position" AS BLOB)) ELSE 0 END))) + (((CASE WHEN typeof(new."duration") IN ('text', 'blob') THEN length(CAST(new."duration" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."phase") IN ('text', 'blob') THEN length(CAST(new."phase" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."season") IN ('text', 'blob') THEN length(CAST(new."season" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."episode") IN ('text', 'blob') THEN length(CAST(new."episode" AS BLOB)) ELSE 0 END)) + ((CASE WHEN typeof(new."recorded") IN ('text', 'blob') THEN length(CAST(new."recorded" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."position_version") IN ('text', 'blob') THEN length(CAST(new."position_version" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."play_uid") IN ('text', 'blob') THEN length(CAST(new."play_uid" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."attempt") IN ('text', 'blob') THEN length(CAST(new."attempt" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."pod_uid") IN ('text', 'blob') THEN length(CAST(new."pod_uid" AS BLOB)) ELSE 0 END))))) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_plays"("play", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."play", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "plays" AS x WHERE x."play" = new."play"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("play") DO UPDATE SET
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
CREATE TABLE "liken_sync_play_people"("play" TEXT NOT NULL, "person" TEXT NOT NULL,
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
  PRIMARY KEY ("play", "person"));
CREATE INDEX "liken_seq_play_people" ON "liken_sync_play_people"(liken_seq, liken_edits);
CREATE INDEX "liken_leaf_play_people" ON "liken_sync_play_people"(liken_leaf, liken_sum) WHERE liken_leaf IS NOT NULL;
CREATE INDEX "liken_doubtful_play_people" ON "liken_sync_play_people"(liken_at) WHERE liken_at < 0;
CREATE TRIGGER "liken_insert_play_people" AFTER INSERT ON "play_people" BEGIN
  SELECT RAISE(ABORT, 'a row of table "play_people" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE (CASE WHEN typeof(new."play") IN ('text', 'blob') THEN length(CAST(new."play" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."person") IN ('text', 'blob') THEN length(CAST(new."person" AS BLOB)) ELSE 0 END) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_play_people"("play", "person", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."play", new."person", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "play_people" AS x WHERE x."play" = new."play" AND x."person" = new."person"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("play", "person") DO UPDATE SET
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
CREATE TRIGGER "liken_delete_play_people" AFTER DELETE ON "play_people" BEGIN
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_play_people"("play", "person", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."play", old."person", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "play_people" AS x WHERE x."play" = old."play" AND x."person" = old."person"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("play", "person") DO UPDATE SET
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
CREATE TRIGGER "liken_move_play_people" AFTER UPDATE OF "play", "person" ON "play_people" WHEN (old."play", old."person") IS NOT (new."play", new."person") BEGIN
  SELECT RAISE(ABORT, 'a row of table "play_people" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE (CASE WHEN typeof(new."play") IN ('text', 'blob') THEN length(CAST(new."play" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."person") IN ('text', 'blob') THEN length(CAST(new."person" AS BLOB)) ELSE 0 END) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_play_people"("play", "person", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."play", old."person", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "play_people" AS x WHERE x."play" = old."play" AND x."person" = old."person"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("play", "person") DO UPDATE SET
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
  INSERT INTO "liken_sync_play_people"("play", "person", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."play", new."person", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "play_people" AS x WHERE x."play" = new."play" AND x."person" = new."person"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("play", "person") DO UPDATE SET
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
CREATE TRIGGER "liken_update_play_people" AFTER UPDATE ON "play_people" WHEN NOT ((old."play", old."person") IS NOT (new."play", new."person")) AND (EXISTS (SELECT 1 FROM "liken_sync_play_people" AS s WHERE s."play" = new."play" AND s."person" = new."person" AND s.liken_at < 0)) BEGIN
  SELECT RAISE(ABORT, 'a row of table "play_people" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE (CASE WHEN typeof(new."play") IN ('text', 'blob') THEN length(CAST(new."play" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."person") IN ('text', 'blob') THEN length(CAST(new."person" AS BLOB)) ELSE 0 END) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_play_people"("play", "person", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."play", new."person", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "play_people" AS x WHERE x."play" = new."play" AND x."person" = new."person"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("play", "person") DO UPDATE SET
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
CREATE TABLE "liken_sync_play_aliases"("play" TEXT NOT NULL, "provider" TEXT NOT NULL,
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
  PRIMARY KEY ("play", "provider"));
CREATE INDEX "liken_seq_play_aliases" ON "liken_sync_play_aliases"(liken_seq, liken_edits);
CREATE INDEX "liken_leaf_play_aliases" ON "liken_sync_play_aliases"(liken_leaf, liken_sum) WHERE liken_leaf IS NOT NULL;
CREATE INDEX "liken_doubtful_play_aliases" ON "liken_sync_play_aliases"(liken_at) WHERE liken_at < 0;
CREATE TRIGGER "liken_insert_play_aliases" AFTER INSERT ON "play_aliases" BEGIN
  SELECT RAISE(ABORT, 'a row of table "play_aliases" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE (CASE WHEN typeof(new."play") IN ('text', 'blob') THEN length(CAST(new."play" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."provider") IN ('text', 'blob') THEN length(CAST(new."provider" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."id") IN ('text', 'blob') THEN length(CAST(new."id" AS BLOB)) ELSE 0 END)) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_play_aliases"("play", "provider", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."play", new."provider", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "play_aliases" AS x WHERE x."play" = new."play" AND x."provider" = new."provider"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("play", "provider") DO UPDATE SET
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
CREATE TRIGGER "liken_delete_play_aliases" AFTER DELETE ON "play_aliases" BEGIN
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_play_aliases"("play", "provider", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."play", old."provider", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "play_aliases" AS x WHERE x."play" = old."play" AND x."provider" = old."provider"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("play", "provider") DO UPDATE SET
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
CREATE TRIGGER "liken_move_play_aliases" AFTER UPDATE OF "play", "provider" ON "play_aliases" WHEN (old."play", old."provider") IS NOT (new."play", new."provider") BEGIN
  SELECT RAISE(ABORT, 'a row of table "play_aliases" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE (CASE WHEN typeof(new."play") IN ('text', 'blob') THEN length(CAST(new."play" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."provider") IN ('text', 'blob') THEN length(CAST(new."provider" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."id") IN ('text', 'blob') THEN length(CAST(new."id" AS BLOB)) ELSE 0 END)) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_play_aliases"("play", "provider", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."play", old."provider", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "play_aliases" AS x WHERE x."play" = old."play" AND x."provider" = old."provider"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("play", "provider") DO UPDATE SET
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
  INSERT INTO "liken_sync_play_aliases"("play", "provider", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."play", new."provider", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "play_aliases" AS x WHERE x."play" = new."play" AND x."provider" = new."provider"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("play", "provider") DO UPDATE SET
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
CREATE TRIGGER "liken_update_play_aliases" AFTER UPDATE ON "play_aliases" WHEN NOT ((old."play", old."provider") IS NOT (new."play", new."provider")) AND ((old."id" COLLATE BINARY) IS NOT (new."id" COLLATE BINARY) OR (typeof(old."id")) IS NOT (typeof(new."id")) OR EXISTS (SELECT 1 FROM "liken_sync_play_aliases" AS s WHERE s."play" = new."play" AND s."provider" = new."provider" AND s.liken_at < 0)) BEGIN
  SELECT RAISE(ABORT, 'a row of table "play_aliases" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE (CASE WHEN typeof(new."play") IN ('text', 'blob') THEN length(CAST(new."play" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."provider") IN ('text', 'blob') THEN length(CAST(new."provider" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."id") IN ('text', 'blob') THEN length(CAST(new."id" AS BLOB)) ELSE 0 END)) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_play_aliases"("play", "provider", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."play", new."provider", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "play_aliases" AS x WHERE x."play" = new."play" AND x."provider" = new."provider"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("play", "provider") DO UPDATE SET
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
CREATE TABLE "liken_sync_recommendations"("recommendation" TEXT NOT NULL,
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
  PRIMARY KEY ("recommendation"));
CREATE INDEX "liken_seq_recommendations" ON "liken_sync_recommendations"(liken_seq, liken_edits);
CREATE INDEX "liken_leaf_recommendations" ON "liken_sync_recommendations"(liken_leaf, liken_sum) WHERE liken_leaf IS NOT NULL;
CREATE INDEX "liken_doubtful_recommendations" ON "liken_sync_recommendations"(liken_at) WHERE liken_at < 0;
CREATE TRIGGER "liken_insert_recommendations" AFTER INSERT ON "recommendations" BEGIN
  SELECT RAISE(ABORT, 'a row of table "recommendations" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((CASE WHEN typeof(new."recommendation") IN ('text', 'blob') THEN length(CAST(new."recommendation" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."kind") IN ('text', 'blob') THEN length(CAST(new."kind" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."player") IN ('text', 'blob') THEN length(CAST(new."player" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."at") IN ('text', 'blob') THEN length(CAST(new."at" AS BLOB)) ELSE 0 END)) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_recommendations"("recommendation", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."recommendation", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "recommendations" AS x WHERE x."recommendation" = new."recommendation"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("recommendation") DO UPDATE SET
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
CREATE TRIGGER "liken_delete_recommendations" AFTER DELETE ON "recommendations" BEGIN
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_recommendations"("recommendation", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."recommendation", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "recommendations" AS x WHERE x."recommendation" = old."recommendation"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("recommendation") DO UPDATE SET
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
CREATE TRIGGER "liken_move_recommendations" AFTER UPDATE OF "recommendation" ON "recommendations" WHEN (old."recommendation") IS NOT (new."recommendation") BEGIN
  SELECT RAISE(ABORT, 'a row of table "recommendations" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((CASE WHEN typeof(new."recommendation") IN ('text', 'blob') THEN length(CAST(new."recommendation" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."kind") IN ('text', 'blob') THEN length(CAST(new."kind" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."player") IN ('text', 'blob') THEN length(CAST(new."player" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."at") IN ('text', 'blob') THEN length(CAST(new."at" AS BLOB)) ELSE 0 END)) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_recommendations"("recommendation", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."recommendation", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "recommendations" AS x WHERE x."recommendation" = old."recommendation"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("recommendation") DO UPDATE SET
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
  INSERT INTO "liken_sync_recommendations"("recommendation", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."recommendation", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "recommendations" AS x WHERE x."recommendation" = new."recommendation"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("recommendation") DO UPDATE SET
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
CREATE TRIGGER "liken_update_recommendations" AFTER UPDATE ON "recommendations" WHEN NOT ((old."recommendation") IS NOT (new."recommendation")) AND ((old."kind" COLLATE BINARY, old."player" COLLATE BINARY, old."at" COLLATE BINARY) IS NOT (new."kind" COLLATE BINARY, new."player" COLLATE BINARY, new."at" COLLATE BINARY) OR (typeof(old."kind"), typeof(old."player"), typeof(old."at")) IS NOT (typeof(new."kind"), typeof(new."player"), typeof(new."at")) OR EXISTS (SELECT 1 FROM "liken_sync_recommendations" AS s WHERE s."recommendation" = new."recommendation" AND s.liken_at < 0)) BEGIN
  SELECT RAISE(ABORT, 'a row of table "recommendations" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((CASE WHEN typeof(new."recommendation") IN ('text', 'blob') THEN length(CAST(new."recommendation" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."kind") IN ('text', 'blob') THEN length(CAST(new."kind" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."player") IN ('text', 'blob') THEN length(CAST(new."player" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."at") IN ('text', 'blob') THEN length(CAST(new."at" AS BLOB)) ELSE 0 END)) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_recommendations"("recommendation", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."recommendation", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "recommendations" AS x WHERE x."recommendation" = new."recommendation"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("recommendation") DO UPDATE SET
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
CREATE TABLE "liken_sync_recommendation_aliases"("recommendation" TEXT NOT NULL, "provider" TEXT NOT NULL,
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
  PRIMARY KEY ("recommendation", "provider"));
CREATE INDEX "liken_seq_recommendation_aliases" ON "liken_sync_recommendation_aliases"(liken_seq, liken_edits);
CREATE INDEX "liken_leaf_recommendation_aliases" ON "liken_sync_recommendation_aliases"(liken_leaf, liken_sum) WHERE liken_leaf IS NOT NULL;
CREATE INDEX "liken_doubtful_recommendation_aliases" ON "liken_sync_recommendation_aliases"(liken_at) WHERE liken_at < 0;
CREATE TRIGGER "liken_insert_recommendation_aliases" AFTER INSERT ON "recommendation_aliases" BEGIN
  SELECT RAISE(ABORT, 'a row of table "recommendation_aliases" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE (CASE WHEN typeof(new."recommendation") IN ('text', 'blob') THEN length(CAST(new."recommendation" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."provider") IN ('text', 'blob') THEN length(CAST(new."provider" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."id") IN ('text', 'blob') THEN length(CAST(new."id" AS BLOB)) ELSE 0 END)) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_recommendation_aliases"("recommendation", "provider", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."recommendation", new."provider", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "recommendation_aliases" AS x WHERE x."recommendation" = new."recommendation" AND x."provider" = new."provider"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("recommendation", "provider") DO UPDATE SET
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
CREATE TRIGGER "liken_delete_recommendation_aliases" AFTER DELETE ON "recommendation_aliases" BEGIN
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_recommendation_aliases"("recommendation", "provider", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."recommendation", old."provider", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "recommendation_aliases" AS x WHERE x."recommendation" = old."recommendation" AND x."provider" = old."provider"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("recommendation", "provider") DO UPDATE SET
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
CREATE TRIGGER "liken_move_recommendation_aliases" AFTER UPDATE OF "recommendation", "provider" ON "recommendation_aliases" WHEN (old."recommendation", old."provider") IS NOT (new."recommendation", new."provider") BEGIN
  SELECT RAISE(ABORT, 'a row of table "recommendation_aliases" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE (CASE WHEN typeof(new."recommendation") IN ('text', 'blob') THEN length(CAST(new."recommendation" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."provider") IN ('text', 'blob') THEN length(CAST(new."provider" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."id") IN ('text', 'blob') THEN length(CAST(new."id" AS BLOB)) ELSE 0 END)) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_recommendation_aliases"("recommendation", "provider", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."recommendation", old."provider", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "recommendation_aliases" AS x WHERE x."recommendation" = old."recommendation" AND x."provider" = old."provider"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("recommendation", "provider") DO UPDATE SET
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
  INSERT INTO "liken_sync_recommendation_aliases"("recommendation", "provider", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."recommendation", new."provider", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "recommendation_aliases" AS x WHERE x."recommendation" = new."recommendation" AND x."provider" = new."provider"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("recommendation", "provider") DO UPDATE SET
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
CREATE TRIGGER "liken_update_recommendation_aliases" AFTER UPDATE ON "recommendation_aliases" WHEN NOT ((old."recommendation", old."provider") IS NOT (new."recommendation", new."provider")) AND ((old."id" COLLATE BINARY) IS NOT (new."id" COLLATE BINARY) OR (typeof(old."id")) IS NOT (typeof(new."id")) OR EXISTS (SELECT 1 FROM "liken_sync_recommendation_aliases" AS s WHERE s."recommendation" = new."recommendation" AND s."provider" = new."provider" AND s.liken_at < 0)) BEGIN
  SELECT RAISE(ABORT, 'a row of table "recommendation_aliases" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE (CASE WHEN typeof(new."recommendation") IN ('text', 'blob') THEN length(CAST(new."recommendation" AS BLOB)) ELSE 0 END + (CASE WHEN typeof(new."provider") IN ('text', 'blob') THEN length(CAST(new."provider" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."id") IN ('text', 'blob') THEN length(CAST(new."id" AS BLOB)) ELSE 0 END)) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_recommendation_aliases"("recommendation", "provider", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."recommendation", new."provider", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "recommendation_aliases" AS x WHERE x."recommendation" = new."recommendation" AND x."provider" = new."provider"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("recommendation", "provider") DO UPDATE SET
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
CREATE TABLE "liken_sync_recommendation_people"("recommendation" TEXT NOT NULL, "recommender" TEXT NOT NULL, "recipient" TEXT NOT NULL,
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
  PRIMARY KEY ("recommendation", "recommender", "recipient"));
CREATE INDEX "liken_seq_recommendation_people" ON "liken_sync_recommendation_people"(liken_seq, liken_edits);
CREATE INDEX "liken_leaf_recommendation_people" ON "liken_sync_recommendation_people"(liken_leaf, liken_sum) WHERE liken_leaf IS NOT NULL;
CREATE INDEX "liken_doubtful_recommendation_people" ON "liken_sync_recommendation_people"(liken_at) WHERE liken_at < 0;
CREATE TRIGGER "liken_insert_recommendation_people" AFTER INSERT ON "recommendation_people" BEGIN
  SELECT RAISE(ABORT, 'a row of table "recommendation_people" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((CASE WHEN typeof(new."recommendation") IN ('text', 'blob') THEN length(CAST(new."recommendation" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."recommender") IN ('text', 'blob') THEN length(CAST(new."recommender" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."recipient") IN ('text', 'blob') THEN length(CAST(new."recipient" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."withdrawn") IN ('text', 'blob') THEN length(CAST(new."withdrawn" AS BLOB)) ELSE 0 END)) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_recommendation_people"("recommendation", "recommender", "recipient", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."recommendation", new."recommender", new."recipient", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "recommendation_people" AS x WHERE x."recommendation" = new."recommendation" AND x."recommender" = new."recommender" AND x."recipient" = new."recipient"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("recommendation", "recommender", "recipient") DO UPDATE SET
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
CREATE TRIGGER "liken_delete_recommendation_people" AFTER DELETE ON "recommendation_people" BEGIN
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_recommendation_people"("recommendation", "recommender", "recipient", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."recommendation", old."recommender", old."recipient", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "recommendation_people" AS x WHERE x."recommendation" = old."recommendation" AND x."recommender" = old."recommender" AND x."recipient" = old."recipient"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("recommendation", "recommender", "recipient") DO UPDATE SET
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
CREATE TRIGGER "liken_move_recommendation_people" AFTER UPDATE OF "recommendation", "recommender", "recipient" ON "recommendation_people" WHEN (old."recommendation", old."recommender", old."recipient") IS NOT (new."recommendation", new."recommender", new."recipient") BEGIN
  SELECT RAISE(ABORT, 'a row of table "recommendation_people" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((CASE WHEN typeof(new."recommendation") IN ('text', 'blob') THEN length(CAST(new."recommendation" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."recommender") IN ('text', 'blob') THEN length(CAST(new."recommender" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."recipient") IN ('text', 'blob') THEN length(CAST(new."recipient" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."withdrawn") IN ('text', 'blob') THEN length(CAST(new."withdrawn" AS BLOB)) ELSE 0 END)) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_recommendation_people"("recommendation", "recommender", "recipient", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."recommendation", old."recommender", old."recipient", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "recommendation_people" AS x WHERE x."recommendation" = old."recommendation" AND x."recommender" = old."recommender" AND x."recipient" = old."recipient"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("recommendation", "recommender", "recipient") DO UPDATE SET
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
  INSERT INTO "liken_sync_recommendation_people"("recommendation", "recommender", "recipient", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."recommendation", new."recommender", new."recipient", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "recommendation_people" AS x WHERE x."recommendation" = new."recommendation" AND x."recommender" = new."recommender" AND x."recipient" = new."recipient"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("recommendation", "recommender", "recipient") DO UPDATE SET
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
CREATE TRIGGER "liken_update_recommendation_people" AFTER UPDATE ON "recommendation_people" WHEN NOT ((old."recommendation", old."recommender", old."recipient") IS NOT (new."recommendation", new."recommender", new."recipient")) AND ((old."withdrawn" COLLATE BINARY) IS NOT (new."withdrawn" COLLATE BINARY) OR (typeof(old."withdrawn")) IS NOT (typeof(new."withdrawn")) OR EXISTS (SELECT 1 FROM "liken_sync_recommendation_people" AS s WHERE s."recommendation" = new."recommendation" AND s."recommender" = new."recommender" AND s."recipient" = new."recipient" AND s.liken_at < 0)) BEGIN
  SELECT RAISE(ABORT, 'a row of table "recommendation_people" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE ((CASE WHEN typeof(new."recommendation") IN ('text', 'blob') THEN length(CAST(new."recommendation" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."recommender") IN ('text', 'blob') THEN length(CAST(new."recommender" AS BLOB)) ELSE 0 END) + (CASE WHEN typeof(new."recipient") IN ('text', 'blob') THEN length(CAST(new."recipient" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."withdrawn") IN ('text', 'blob') THEN length(CAST(new."withdrawn" AS BLOB)) ELSE 0 END)) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_recommendation_people"("recommendation", "recommender", "recipient", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."recommendation", new."recommender", new."recipient", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "recommendation_people" AS x WHERE x."recommendation" = new."recommendation" AND x."recommender" = new."recommender" AND x."recipient" = new."recipient"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("recommendation", "recommender", "recipient") DO UPDATE SET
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
INSERT INTO liken_copy (id, format, boot, inode, schema) VALUES (1, 1, '00000000-0000-4000-8000-000000000001', 0, '-- The progress store''s schema, the tables of the Database <catalog>-progress. The
-- operator puts it in the Database, and sqlite-operator applies the
-- difference to every copy. It adds tables, columns, and indexes, and it
-- refuses to drop any. It also needs a default on every non-null column, no
-- unique index beyond the primary key, and a primary key on every table.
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
-- it, and it stays because sqlite-operator refuses to drop a column.
CREATE TABLE plays (
    play TEXT NOT NULL DEFAULT '''',
    player TEXT NOT NULL DEFAULT '''',
    library TEXT NOT NULL DEFAULT '''',
    watch TEXT NOT NULL DEFAULT '''',
    started INTEGER NOT NULL DEFAULT 0,
    ended INTEGER NOT NULL DEFAULT 0,
    item INTEGER NOT NULL DEFAULT 0,
    position INTEGER NOT NULL DEFAULT 0,
    duration INTEGER NOT NULL DEFAULT 0,
    phase TEXT NOT NULL DEFAULT '''',
    season INTEGER NOT NULL DEFAULT 0,
    episode INTEGER NOT NULL DEFAULT 0,
    recorded INTEGER NOT NULL DEFAULT 0,
    position_version TEXT NOT NULL DEFAULT '''',
    play_uid TEXT NOT NULL DEFAULT '''',
    attempt INTEGER NOT NULL DEFAULT 0,
    pod_uid TEXT NOT NULL DEFAULT '''',
    PRIMARY KEY (play)
);

-- One row per person in one Play. The audience of a Play is a query
-- over this table and never a column, because a household watches in
-- subsets and a set of people is what a record belongs to.
CREATE TABLE play_people (
    play TEXT NOT NULL DEFAULT '''',
    person TEXT NOT NULL DEFAULT '''',
    PRIMARY KEY (play, person)
);

-- One row per provider id on one Play. The aliases are the work''s
-- identity: a 4K upgrade or a rename by the organizer is a new file and
-- the same position.
CREATE TABLE play_aliases (
    play TEXT NOT NULL DEFAULT '''',
    provider TEXT NOT NULL DEFAULT '''',
    id TEXT NOT NULL DEFAULT '''',
    PRIMARY KEY (play, provider)
);

-- "Continue watching for person-a" reads every Play one person was in, so
-- the person leads this index while the primary key leads with the Play.
CREATE INDEX play_people_person ON play_people (person);

-- No read takes this index. It stays because sqlite-operator refuses to drop one.
CREATE INDEX plays_watch ON plays (watch);

-- One Player''s Plays in the order they were recorded, which is a
-- screen''s history page read backward.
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
    recommendation TEXT NOT NULL DEFAULT '''',
    kind TEXT NOT NULL DEFAULT '''',
    player TEXT NOT NULL DEFAULT '''',
    at INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (recommendation)
);

-- One row per provider id of the work a press recommends.
CREATE TABLE recommendation_aliases (
    recommendation TEXT NOT NULL DEFAULT '''',
    provider TEXT NOT NULL DEFAULT '''',
    id TEXT NOT NULL DEFAULT '''',
    PRIMARY KEY (recommendation, provider)
);

-- One row per recommender and recipient of a press. withdrawn is 0 while
-- the recommendation stands, and the Unix second at which somebody took it
-- back. It never goes back to 0, so the order of the messages does not
-- matter. To recommend the title again is a new press.
CREATE TABLE recommendation_people (
    recommendation TEXT NOT NULL DEFAULT '''',
    recommender TEXT NOT NULL DEFAULT '''',
    recipient TEXT NOT NULL DEFAULT '''',
    withdrawn INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (recommendation, recommender, recipient)
);

-- A screen reads what was recommended to the people at it, and whom they
-- recommended a title to.
CREATE INDEX recommendation_people_recipient ON recommendation_people (recipient);
CREATE INDEX recommendation_people_recommender ON recommendation_people (recommender);
');
INSERT INTO liken_sites (site) VALUES (5077331094372291473);
