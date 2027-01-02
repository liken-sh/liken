-- A catalog of four libraries, as the reporter finds it at its start.

-- house/films is complete. The films differ in what they miss, so most facts have a gap of their own.
INSERT INTO movies (library, id, path, title, released, nfo_facts) VALUES
  ('house/films', 'movie:tmdb:1001', 'The Long Survey (1982)', 'The Long Survey', '1982-05-01', ',overview,tagline,certification,rating.tmdb,rating.imdb,'),
  ('house/films', 'movie:tmdb:1002', 'Half-Light (2019)', 'Half-Light', '2019', ',overview,'),
  ('house/films', 'movie:tmdb:1003', 'A Quiet Harbor (2026)', 'A Quiet Harbor', '2026-02-20', ''),
  ('house/films', 'movie:path:no-year', 'No Year', 'No Year', '', '');
INSERT INTO sets (library, id, path) VALUES ('house/films', 'set:tmdb:7', '');
INSERT INTO aliases (library, alias, item, source) VALUES
  ('house/films', 'movie:tmdb:1001', 'movie:tmdb:1001', 'tmdb'),
  ('house/films', 'movie:imdb:tt9001001', 'movie:tmdb:1001', 'imdb'),
  ('house/films', 'movie:tmdb:1002', 'movie:tmdb:1002', 'tmdb'),
  ('house/films', 'movie:tmdb:1003', 'movie:tmdb:1003', 'tmdb'),
  ('house/films', 'movie:path:no-year', 'movie:path:no-year', 'path');
INSERT INTO files (library, path, type, role, present, modified, probed, duration_ms) VALUES
  ('house/films', 'The Long Survey (1982)/survey.mkv', 'video', 'primary', 1, 100, 100, 6000000),
  ('house/films', 'The Long Survey (1982)/poster.jpg', 'image', 'poster', 1, 100, 100, 0),
  ('house/films', 'The Long Survey (1982)/survey.en.srt', 'subtitle', 'full', 1, 100, 0, 0),
  ('house/films', 'Half-Light (2019)/half.mkv', 'video', 'primary', 1, 100, 0, 0),
  ('house/films', 'A Quiet Harbor (2026)/harbor.mkv', 'video', 'primary', 1, 100, 100, 5000000),
  ('house/films', 'A Quiet Harbor (2026)/gone.mkv', 'video', 'primary', 0, 100, 100, 5000000);
INSERT INTO file_items (library, path, item) VALUES
  ('house/films', 'The Long Survey (1982)/survey.mkv', 'movie:tmdb:1001'),
  ('house/films', 'The Long Survey (1982)/survey.en.srt', 'movie:tmdb:1001'),
  ('house/films', 'Half-Light (2019)/half.mkv', 'movie:tmdb:1002'),
  ('house/films', 'A Quiet Harbor (2026)/harbor.mkv', 'movie:tmdb:1003'),
  ('house/films', 'A Quiet Harbor (2026)/gone.mkv', 'movie:tmdb:1003');
INSERT INTO attempts (library, item, concern, at, result, provider) VALUES
  ('house/films', 'movie:tmdb:1001', 'credits', 1772300000, 'found', 'tmdb'),
  ('house/films', 'movie:tmdb:1002', 'credits', 1772200000, 'nothing', 'tmdb'),
  ('house/films', 'movie:tmdb:1003', 'credits', 1772290000, 'error', 'tmdb'),
  ('house/films', 'movie:tmdb:1003', 'trailer', 1771500000, 'nothing', 'tmdb'),
  ('house/films', 'movie:tmdb:1003', 'overview', 1772300000, 'fight', 'tmdb'),
  ('house/films', '.contributors/no/nora-vance', 'contributor.merge', 1772300000, 'held', ''),
  ('house/films', 'movie:path:no-year', 'identity', 1772300000, 'candidates', 'tmdb'),
  ('house/films', 'movie:path:gone', 'identity', 1772300000, 'nothing', 'tmdb'),
  ('house/films', 'movie:tmdb:1002', 'identity', 1772300000, 'nothing', 'tmdb'),
  ('house/films', 'The Long Survey (1982)/survey.mkv', 'titles', 1772100000, 'found', ''),
  ('house/films', 'A Quiet Harbor (2026)/harbor.mkv', 'titles', 1772300123, 'found', ''),
  ('house/films', 'A Quiet Harbor (2026)/gone.mkv', 'titles', 1772300999, 'found', ''),
  ('house/films', 'Half-Light (2019)/half.mkv', 'titles', 1772300999, 'nothing', '');
INSERT INTO marks (library, path, ordinal, kind, start_ms, end_ms, source, confidence) VALUES
  ('house/films', 'The Long Survey (1982)/survey.mkv', 0, 'credits', 5700000, NULL, 'theintrodb', NULL),
  ('house/films', 'The Long Survey (1982)/survey.mkv', -3, 'credits-placement', 5690000, NULL, 'titles', 0.9),
  ('house/films', 'A Quiet Harbor (2026)/harbor.mkv', 0, 'credits', NULL, 4900000, 'theintrodb', NULL),
  ('house/films', 'A Quiet Harbor (2026)/harbor.mkv', -1, 'credits', 4700000, NULL, 'estimate', NULL);
INSERT INTO contributors (library, path, name) VALUES ('house/films', '.contributors/no/nora-vance', 'Nora Vance');
INSERT INTO credits (library, item, billing, contributor, name) VALUES
  ('house/films', 'movie:tmdb:1001', 0, '.contributors/no/nora-vance', 'Nora Vance');
INSERT INTO runs (library, worker, job, started, finished, unidentified, removed, failure) VALUES
  ('house/films', 'scan', 'films-scan-1', 1772299000, 1772299100, 1, 9, ''),
  ('house/films', 'enrich', 'films-scan-1', 1772299000, 1772300300, 0, 0, 'the phase art failed: "<timeout>" & more'),
  ('house/films', 'rescan', 'films-rescan-4', 1772300400, 0, 0, 0, '');
-- The report has the last two runs of each worker.
INSERT INTO tallies (library, worker, job, started, container, metric, labels, value) VALUES
  ('house/films', 'enrich', 'films-scan-1', 1772299000, 'nfo', 'attempts', 'fact=overview,result=found', 3),
  ('house/films', 'enrich', 'films-scan-1', 1772299000, 'nfo', 'request_seconds', 'provider=tmdb', 1.25),
  ('house/films', 'enrich', 'films-scan-1', 1772299000, 'art', 'bytes', '', 12345678901),
  ('house/films', 'enrich', 'films-scan-0', 1772200000, 'nfo', 'attempts', 'broken,fact=credits', 0.1),
  ('house/films', 'enrich', 'films-old', 1772100000, 'nfo', 'attempts', 'fact=credits,result=error', 7),
  ('house/films', 'scan', 'films-scan-1', 1772299000, 'scan', 'files', '', 6);

-- house/shows has a walk that goes on. Two of its episodes are in one file.
INSERT INTO series (library, id, path, title, released, nfo_facts) VALUES
  ('house/shows', 'series:tvdb:800001', 'The Lighthouse', 'The Lighthouse', '1999-01-01', ',overview,'),
  ('house/shows', 'series:path:unknown', 'Unknown', 'Unknown', '', '');
INSERT INTO episodes (library, id, path, series, season, episode, nfo_facts) VALUES
  ('house/shows', 'episode:series:tvdb:800001:s01e01', 'The Lighthouse/Season 1/e1.mkv', 'series:tvdb:800001', 1, 1, ''),
  ('house/shows', 'episode:series:tvdb:800001:s01e02', 'The Lighthouse/Season 1/e2.mkv', 'series:tvdb:800001', 1, 2, ',rating.imdb,'),
  ('house/shows', 'episode:series:tvdb:800001:s01e03', 'The Lighthouse/Season 1/e3e4.mkv', 'series:tvdb:800001', 1, 3, ''),
  ('house/shows', 'episode:series:tvdb:800001:s01e04', 'The Lighthouse/Season 1/e3e4.mkv', 'series:tvdb:800001', 1, 4, ''),
  ('house/shows', 'episode:series:path:unknown:s01e01', 'Unknown/Season 1/e1.mkv', 'series:path:unknown', 1, 1, '');
INSERT INTO files (library, path, type, role, present, modified, probed, duration_ms) VALUES
  ('house/shows', 'The Lighthouse/Season 1/e1.mkv', 'video', 'primary', 1, 100, 100, 1500000),
  ('house/shows', 'The Lighthouse/Season 1/e2.mkv', 'video', 'primary', 1, 100, 100, 1500000);
INSERT INTO file_items (library, path, item) VALUES
  ('house/shows', 'The Lighthouse/Season 1/e1.mkv', 'episode:series:tvdb:800001:s01e01'),
  ('house/shows', 'The Lighthouse/Season 1/e2.mkv', 'episode:series:tvdb:800001:s01e02');
INSERT INTO attempts (library, item, concern, at, result) VALUES
  ('house/shows', 'The Lighthouse/Season 1/e1.mkv', 'titles', 1772100000, 'found'),
  ('house/shows', 'The Lighthouse/Season 1/e2.mkv', 'titles', 1772100000, 'found');
INSERT INTO marks (library, path, ordinal, kind, start_ms, source) VALUES
  ('house/shows', 'The Lighthouse/Season 1/e1.mkv', 0, 'credits', 1400000, 'introdb'),
  ('house/shows', 'The Lighthouse/Season 1/e2.mkv', 0, 'credits', 1410000, 'introdb');
INSERT INTO runs (library, worker, job, started, finished) VALUES ('house/shows', 'scan', 'shows-scan-2', 1772301000, 1772299100);

-- house/epics has a franchise, and no run.
INSERT INTO franchises (library, id, path, title) VALUES ('house/epics', 'franchise:epics', 'Epics', 'Epics');

-- A library without a namespace, which no topic can name.
INSERT INTO movies (library, id) VALUES ('films', 'movie:tmdb:1');
