-- Five films. A, B, and E have a reading on the volume. C has one that only the catalog knows, and D
-- has none. An earlier run placed the end titles of A, B, D, and E. Both of A's clues are for the
-- estimate of its credits.
INSERT INTO movies (library, id, kind, path) VALUES
  ('house/films', 'movie:tmdb:1', 'movies', 'A'), ('house/films', 'movie:tmdb:2', 'movies', 'B'),
  ('house/films', 'movie:tmdb:3', 'movies', 'C'), ('house/films', 'movie:tmdb:4', 'movies', 'D'),
  ('house/films', 'movie:tmdb:5', 'movies', 'E');
INSERT INTO files (library, path, type, role, present, duration_ms, credits_chapter_ms) VALUES
  ('house/films', 'A/a.mkv', 'video', 'primary', 1, 6000000, 5500000), ('house/films', 'B/b.mkv', 'video', 'primary', 1, 6000000, 0),
  ('house/films', 'C/c.mkv', 'video', 'primary', 1, 6000000, 0), ('house/films', 'D/d.mkv', 'video', 'primary', 1, 6000000, 0),
  ('house/films', 'E/e.mkv', 'video', 'primary', 1, 6000000, 0);
INSERT INTO file_items (library, path, item) VALUES
  ('house/films', 'A/a.mkv', 'movie:tmdb:1'), ('house/films', 'B/b.mkv', 'movie:tmdb:2'), ('house/films', 'C/c.mkv', 'movie:tmdb:3'),
  ('house/films', 'D/d.mkv', 'movie:tmdb:4'), ('house/films', 'E/e.mkv', 'movie:tmdb:5');
INSERT INTO attempts (library, item, concern, at, result) VALUES
  ('house/films', 'A/a.mkv', 'titles', 940000000, 'found'), ('house/films', 'B/b.mkv', 'titles', 940000100, 'found'),
  ('house/films', 'C/c.mkv', 'titles', 940000050, 'found'), ('house/films', 'D/d.mkv', 'titles', 940000200, 'nothing'),
  ('house/films', 'E/e.mkv', 'titles', 940000000, 'found');
INSERT INTO marks (library, path, ordinal, kind, start_ms, source, confidence) VALUES
  ('house/films', 'A/a.mkv', -3, 'credits-placement', 5000000, 'titles', 0.5),
  ('house/films', 'B/b.mkv', -3, 'credits-placement', 5200000, 'titles', 0.7),
  ('house/films', 'D/d.mkv', -3, 'credits-placement', 5300000, 'titles', 0.9),
  ('house/films', 'E/e.mkv', -3, 'credits-placement', 5450000, 'titles', 0.45);
