CREATE TABLE "plays__crsql_clock" (
      key INTEGER NOT NULL,
      col_name TEXT NOT NULL,
      col_version INTEGER NOT NULL,
      db_version INTEGER NOT NULL,
      site_id INTEGER NOT NULL DEFAULT 0,
      seq INTEGER NOT NULL,
      ts TEXT NOT NULL DEFAULT '0',

      PRIMARY KEY (key, col_name)
    ) WITHOUT ROWID, STRICT;
CREATE TABLE "plays__crsql_pks" (__crsql_key INTEGER PRIMARY KEY, "play");
CREATE TABLE "play_people__crsql_clock" (
      key INTEGER NOT NULL,
      col_name TEXT NOT NULL,
      col_version INTEGER NOT NULL,
      db_version INTEGER NOT NULL,
      site_id INTEGER NOT NULL DEFAULT 0,
      seq INTEGER NOT NULL,
      ts TEXT NOT NULL DEFAULT '0',

      PRIMARY KEY (key, col_name)
    ) WITHOUT ROWID, STRICT;
CREATE TABLE "play_people__crsql_pks" (__crsql_key INTEGER PRIMARY KEY, "play","person");
CREATE TABLE "play_aliases__crsql_clock" (
      key INTEGER NOT NULL,
      col_name TEXT NOT NULL,
      col_version INTEGER NOT NULL,
      db_version INTEGER NOT NULL,
      site_id INTEGER NOT NULL DEFAULT 0,
      seq INTEGER NOT NULL,
      ts TEXT NOT NULL DEFAULT '0',

      PRIMARY KEY (key, col_name)
    ) WITHOUT ROWID, STRICT;
CREATE TABLE "play_aliases__crsql_pks" (__crsql_key INTEGER PRIMARY KEY, "play","provider");
CREATE TABLE "recommendations__crsql_clock" (
      key INTEGER NOT NULL,
      col_name TEXT NOT NULL,
      col_version INTEGER NOT NULL,
      db_version INTEGER NOT NULL,
      site_id INTEGER NOT NULL DEFAULT 0,
      seq INTEGER NOT NULL,
      ts TEXT NOT NULL DEFAULT '0',

      PRIMARY KEY (key, col_name)
    ) WITHOUT ROWID, STRICT;
CREATE TABLE "recommendations__crsql_pks" (__crsql_key INTEGER PRIMARY KEY, "recommendation");
CREATE TABLE "recommendation_aliases__crsql_clock" (
      key INTEGER NOT NULL,
      col_name TEXT NOT NULL,
      col_version INTEGER NOT NULL,
      db_version INTEGER NOT NULL,
      site_id INTEGER NOT NULL DEFAULT 0,
      seq INTEGER NOT NULL,
      ts TEXT NOT NULL DEFAULT '0',

      PRIMARY KEY (key, col_name)
    ) WITHOUT ROWID, STRICT;
CREATE TABLE "recommendation_aliases__crsql_pks" (__crsql_key INTEGER PRIMARY KEY, "recommendation","provider");
CREATE TABLE "recommendation_people__crsql_clock" (
      key INTEGER NOT NULL,
      col_name TEXT NOT NULL,
      col_version INTEGER NOT NULL,
      db_version INTEGER NOT NULL,
      site_id INTEGER NOT NULL DEFAULT 0,
      seq INTEGER NOT NULL,
      ts TEXT NOT NULL DEFAULT '0',

      PRIMARY KEY (key, col_name)
    ) WITHOUT ROWID, STRICT;
CREATE TABLE "recommendation_people__crsql_pks" (__crsql_key INTEGER PRIMARY KEY, "recommendation","recommender","recipient");
CREATE TABLE "crsql_site_id" (site_id BLOB NOT NULL, ordinal INTEGER PRIMARY KEY);
INSERT INTO "plays" VALUES ('a-trip-to-the-moon', 'lab', 'media/films', '', 1700000000, 0, 1, 120, 780, 'Running', 0, 0, 1700000100, '1700000100.000000001', '00000000-0000-4000-8000-00000000000a', 1, '');
INSERT INTO "plays" VALUES ('metropolis', 'lab', 'media/films', '', 1700000000, 0, 1, 400, 780, 'Running', 0, 0, 1700000100, '1700000100.000000001', '00000000-0000-4000-8000-00000000000a', 1, '');
INSERT INTO "plays" VALUES ('the-general', 'lab', 'media/films', '', 1700000000, 0, 1, 300, 780, 'Running', 0, 0, 1700000100, '1700000100.000000001', '00000000-0000-4000-8000-00000000000a', 1, '');
INSERT INTO "play_people" VALUES ('a-trip-to-the-moon', 'person-a');
INSERT INTO "play_people" VALUES ('a-trip-to-the-moon', 'person-b');
INSERT INTO "play_people" VALUES ('metropolis', 'person-b');
INSERT INTO "play_people" VALUES ('the-general', 'person-a');
INSERT INTO "play_aliases" VALUES ('a-trip-to-the-moon', 'imdb', 'tt0000001');
INSERT INTO "recommendations" VALUES ('press-1', 'movie', 'lab', 1700000200);
INSERT INTO "recommendation_aliases" VALUES ('press-1', 'imdb', 'tt0000001');
INSERT INTO "recommendation_people" VALUES ('press-1', 'person-a', 'person-b', 0);
INSERT INTO "plays__crsql_clock" VALUES (1, 'attempt', 1, 1, 1, 14, '0');
INSERT INTO "plays__crsql_clock" VALUES (1, 'duration', 1, 1, 1, 7, '0');
INSERT INTO "plays__crsql_clock" VALUES (1, 'ended', 1, 1, 1, 4, '0');
INSERT INTO "plays__crsql_clock" VALUES (1, 'episode', 1, 1, 1, 10, '0');
INSERT INTO "plays__crsql_clock" VALUES (1, 'item', 1, 1, 1, 5, '0');
INSERT INTO "plays__crsql_clock" VALUES (1, 'library', 1, 1, 1, 1, '0');
INSERT INTO "plays__crsql_clock" VALUES (1, 'phase', 1, 1, 1, 8, '0');
INSERT INTO "plays__crsql_clock" VALUES (1, 'play_uid', 1, 1, 1, 13, '0');
INSERT INTO "plays__crsql_clock" VALUES (1, 'player', 1, 1, 1, 0, '0');
INSERT INTO "plays__crsql_clock" VALUES (1, 'pod_uid', 1, 1, 1, 15, '0');
INSERT INTO "plays__crsql_clock" VALUES (1, 'position', 1, 1, 1, 6, '0');
INSERT INTO "plays__crsql_clock" VALUES (1, 'position_version', 1, 1, 1, 12, '0');
INSERT INTO "plays__crsql_clock" VALUES (1, 'recorded', 1, 1, 1, 11, '0');
INSERT INTO "plays__crsql_clock" VALUES (1, 'season', 1, 1, 1, 9, '0');
INSERT INTO "plays__crsql_clock" VALUES (1, 'started', 1, 1, 1, 3, '0');
INSERT INTO "plays__crsql_clock" VALUES (1, 'watch', 1, 1, 1, 2, '0');
INSERT INTO "plays__crsql_clock" VALUES (2, 'attempt', 1, 4, 1, 14, '0');
INSERT INTO "plays__crsql_clock" VALUES (2, 'duration', 1, 4, 1, 7, '0');
INSERT INTO "plays__crsql_clock" VALUES (2, 'ended', 1, 4, 1, 4, '0');
INSERT INTO "plays__crsql_clock" VALUES (2, 'episode', 1, 4, 1, 10, '0');
INSERT INTO "plays__crsql_clock" VALUES (2, 'item', 1, 4, 1, 5, '0');
INSERT INTO "plays__crsql_clock" VALUES (2, 'library', 1, 4, 1, 1, '0');
INSERT INTO "plays__crsql_clock" VALUES (2, 'phase', 1, 4, 1, 8, '0');
INSERT INTO "plays__crsql_clock" VALUES (2, 'play_uid', 1, 4, 1, 13, '0');
INSERT INTO "plays__crsql_clock" VALUES (2, 'player', 1, 4, 1, 0, '0');
INSERT INTO "plays__crsql_clock" VALUES (2, 'pod_uid', 1, 4, 1, 15, '0');
INSERT INTO "plays__crsql_clock" VALUES (2, 'position', 1, 4, 1, 6, '0');
INSERT INTO "plays__crsql_clock" VALUES (2, 'position_version', 1, 4, 1, 12, '0');
INSERT INTO "plays__crsql_clock" VALUES (2, 'recorded', 1, 4, 1, 11, '0');
INSERT INTO "plays__crsql_clock" VALUES (2, 'season', 1, 4, 1, 9, '0');
INSERT INTO "plays__crsql_clock" VALUES (2, 'started', 1, 4, 1, 3, '0');
INSERT INTO "plays__crsql_clock" VALUES (2, 'watch', 1, 4, 1, 2, '0');
INSERT INTO "plays__crsql_clock" VALUES (3, 'attempt', 1, 6, 1, 14, '0');
INSERT INTO "plays__crsql_clock" VALUES (3, 'duration', 1, 6, 1, 7, '0');
INSERT INTO "plays__crsql_clock" VALUES (3, 'ended', 1, 6, 1, 4, '0');
INSERT INTO "plays__crsql_clock" VALUES (3, 'episode', 1, 6, 1, 10, '0');
INSERT INTO "plays__crsql_clock" VALUES (3, 'item', 1, 6, 1, 5, '0');
INSERT INTO "plays__crsql_clock" VALUES (3, 'library', 1, 6, 1, 1, '0');
INSERT INTO "plays__crsql_clock" VALUES (3, 'phase', 1, 6, 1, 8, '0');
INSERT INTO "plays__crsql_clock" VALUES (3, 'play_uid', 1, 6, 1, 13, '0');
INSERT INTO "plays__crsql_clock" VALUES (3, 'player', 1, 6, 1, 0, '0');
INSERT INTO "plays__crsql_clock" VALUES (3, 'pod_uid', 1, 6, 1, 15, '0');
INSERT INTO "plays__crsql_clock" VALUES (3, 'position', 1, 6, 1, 6, '0');
INSERT INTO "plays__crsql_clock" VALUES (3, 'position_version', 1, 6, 1, 12, '0');
INSERT INTO "plays__crsql_clock" VALUES (3, 'recorded', 1, 6, 1, 11, '0');
INSERT INTO "plays__crsql_clock" VALUES (3, 'season', 1, 6, 1, 9, '0');
INSERT INTO "plays__crsql_clock" VALUES (3, 'started', 1, 6, 1, 3, '0');
INSERT INTO "plays__crsql_clock" VALUES (3, 'watch', 1, 6, 1, 2, '0');
INSERT INTO "plays__crsql_pks" VALUES (1, 'a-trip-to-the-moon');
INSERT INTO "plays__crsql_pks" VALUES (2, 'the-general');
INSERT INTO "plays__crsql_pks" VALUES (3, 'metropolis');
INSERT INTO "play_people__crsql_clock" VALUES (1, '-1', 1, 2, 1, 0, '0');
INSERT INTO "play_people__crsql_clock" VALUES (2, '-1', 1, 2, 1, 1, '0');
INSERT INTO "play_people__crsql_clock" VALUES (3, '-1', 1, 5, 1, 0, '0');
INSERT INTO "play_people__crsql_clock" VALUES (4, '-1', 1, 7, 1, 0, '0');
INSERT INTO "play_people__crsql_pks" VALUES (1, 'a-trip-to-the-moon', 'person-a');
INSERT INTO "play_people__crsql_pks" VALUES (2, 'a-trip-to-the-moon', 'person-b');
INSERT INTO "play_people__crsql_pks" VALUES (3, 'the-general', 'person-a');
INSERT INTO "play_people__crsql_pks" VALUES (4, 'metropolis', 'person-b');
INSERT INTO "play_aliases__crsql_clock" VALUES (1, 'id', 1, 3, 1, 0, '0');
INSERT INTO "play_aliases__crsql_pks" VALUES (1, 'a-trip-to-the-moon', 'imdb');
INSERT INTO "recommendations__crsql_clock" VALUES (1, 'at', 1, 8, 1, 2, '0');
INSERT INTO "recommendations__crsql_clock" VALUES (1, 'kind', 1, 8, 1, 0, '0');
INSERT INTO "recommendations__crsql_clock" VALUES (1, 'player', 1, 8, 1, 1, '0');
INSERT INTO "recommendations__crsql_pks" VALUES (1, 'press-1');
INSERT INTO "recommendation_aliases__crsql_clock" VALUES (1, 'id', 1, 10, 1, 0, '0');
INSERT INTO "recommendation_aliases__crsql_pks" VALUES (1, 'press-1', 'imdb');
INSERT INTO "recommendation_people__crsql_clock" VALUES (1, 'withdrawn', 1, 9, 1, 0, '0');
INSERT INTO "recommendation_people__crsql_pks" VALUES (1, 'press-1', 'person-a', 'person-b');
INSERT INTO crsql_site_id VALUES (x'00000000000000000000000000000001', 0);
