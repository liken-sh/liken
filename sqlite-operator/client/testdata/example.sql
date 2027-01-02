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
  id TEXT NOT NULL PRIMARY KEY,
  position INTEGER NOT NULL DEFAULT 0
) STRICT;
CREATE TABLE play_people (
  play TEXT NOT NULL,
  person TEXT NOT NULL,
  PRIMARY KEY (play, person)
) STRICT;
CREATE TABLE "liken_sync_plays"("id" TEXT NOT NULL,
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
  PRIMARY KEY ("id"));
CREATE INDEX "liken_seq_plays" ON "liken_sync_plays"(liken_seq, liken_edits);
CREATE INDEX "liken_leaf_plays" ON "liken_sync_plays"(liken_leaf, liken_sum) WHERE liken_leaf IS NOT NULL;
CREATE INDEX "liken_doubtful_plays" ON "liken_sync_plays"(liken_at) WHERE liken_at < 0;
CREATE TRIGGER "liken_insert_plays" AFTER INSERT ON "plays" BEGIN
  SELECT RAISE(ABORT, 'a row of table "plays" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE (CASE WHEN typeof(new."id") IN ('text', 'blob') THEN length(CAST(new."id" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."position") IN ('text', 'blob') THEN length(CAST(new."position" AS BLOB)) ELSE 0 END) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_plays"("id", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."id", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "plays" AS x WHERE x."id" = new."id"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("id") DO UPDATE SET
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
  INSERT INTO "liken_sync_plays"("id", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."id", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "plays" AS x WHERE x."id" = old."id"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("id") DO UPDATE SET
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
CREATE TRIGGER "liken_move_plays" AFTER UPDATE OF "id" ON "plays" WHEN (old."id") IS NOT (new."id") BEGIN
  SELECT RAISE(ABORT, 'a row of table "plays" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE (CASE WHEN typeof(new."id") IN ('text', 'blob') THEN length(CAST(new."id" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."position") IN ('text', 'blob') THEN length(CAST(new."position" AS BLOB)) ELSE 0 END) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_plays"("id", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT old."id", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "plays" AS x WHERE x."id" = old."id"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("id") DO UPDATE SET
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
  INSERT INTO "liken_sync_plays"("id", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."id", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "plays" AS x WHERE x."id" = new."id"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("id") DO UPDATE SET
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
CREATE TRIGGER "liken_update_plays" AFTER UPDATE ON "plays" WHEN NOT ((old."id") IS NOT (new."id")) AND ((old."position" COLLATE BINARY) IS NOT (new."position" COLLATE BINARY) OR (typeof(old."position")) IS NOT (typeof(new."position")) OR EXISTS (SELECT 1 FROM "liken_sync_plays" AS s WHERE s."id" = new."id" AND s.liken_at < 0)) BEGIN
  SELECT RAISE(ABORT, 'a row of table "plays" can have at most 1048576 bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row') WHERE (CASE WHEN typeof(new."id") IN ('text', 'blob') THEN length(CAST(new."id" AS BLOB)) ELSE 0 END + CASE WHEN typeof(new."position") IN ('text', 'blob') THEN length(CAST(new."position" AS BLOB)) ELSE 0 END) > 1048576;
  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO "liken_sync_plays"("id", liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT new."id", s.seq, max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER)), s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM "plays" AS x WHERE x."id" = new."id"), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT("id") DO UPDATE SET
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
INSERT INTO liken_state (id, site, seq, sealed_through, held_through, stamps, sealed_edits, whole) VALUES (1, 5077331094372291473, 0, 0, 0, 0, 0, 0);
INSERT INTO liken_copy (id, format, boot, inode, schema) VALUES (1, 1, '00000000-0000-4000-8000-000000000001', 0, 'CREATE TABLE plays (
  id TEXT NOT NULL PRIMARY KEY,
  position INTEGER NOT NULL DEFAULT 0
) STRICT;
CREATE TABLE play_people (
  play TEXT NOT NULL,
  person TEXT NOT NULL,
  PRIMARY KEY (play, person)
) STRICT;');
INSERT INTO liken_sites (site) VALUES (5077331094372291473);
