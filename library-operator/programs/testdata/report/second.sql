-- A minute later the walk of house/shows has ended, with one episode more, and a fact of house/films
-- has worked. The counts of house/films are the same.
INSERT INTO episodes (library, id, path, series, season, episode) VALUES
  ('house/shows', 'episode:series:tvdb:800001:s01e05', 'The Lighthouse/Season 1/e5.mkv', 'series:tvdb:800001', 1, 5);
UPDATE runs SET finished = 1772366450 WHERE library = 'house/shows';
DELETE FROM runs WHERE library = 'house/films' AND worker = 'rescan';
UPDATE movies SET nfo_facts = ',overview,tagline,' WHERE id = 'movie:tmdb:1002';
