use sqlite_clienttest::Database;

use super::*;
use crate::ending::{EndNow, Ending};

const SCHEMA: &str = include_str!("../../../../testdata/databases/catalog.sql");

const LIBRARY: &str = "house/series";
const FIRST: &str = "Show/Show - S01E01.mkv";
const SECOND: &str = "Show/Show - S01E02.mkv";

/// A series with two episodes of 3000 seconds, and two films of 6000 seconds whose last face is at
/// 5600 seconds. One film is drawn.
const ROWS: &str = "
INSERT INTO episodes (library, id, path, series, season) VALUES
  ('house/series', 'e1', 'Show/Show - S01E01.mkv', 's1', 1), ('house/series', 'e2', 'Show/Show - S01E02.mkv', 's1', 1);
INSERT INTO movies (library, id, path) VALUES ('house/series', 'm1', 'Film'), ('house/series', 'm2', 'Drawn');
INSERT INTO genres (library, item, rank, genre) VALUES
  ('house/series', 'm1', 0, 'Thriller'), ('house/series', 'm2', 0, 'Family'), ('house/series', 'm2', 1, 'Animation');
INSERT INTO files (library, path, type, role, present, duration_ms, faceless_tail_ms) VALUES
  ('house/series', 'Show/Show - S01E01.mkv', 'video', 'primary', 1, 3000000, 0),
  ('house/series', 'Show/Show - S01E02.mkv', 'video', 'primary', 1, 3000000, 0),
  ('house/series', 'Film/Film.mkv', 'video', 'primary', 1, 6000000, 5600000),
  ('house/series', 'Drawn/Drawn.mkv', 'video', 'primary', 1, 6000000, 5600000);
INSERT INTO file_items (library, path, item) VALUES
  ('house/series', 'Show/Show - S01E01.mkv', 'e1'), ('house/series', 'Show/Show - S01E02.mkv', 'e2'),
  ('house/series', 'Film/Film.mkv', 'm1'), ('house/series', 'Drawn/Drawn.mkv', 'm2')";

struct Library {
    catalog: Catalog,
    _database: Database,
    _end: EndNow,
}

impl Library {
    fn new() -> Self {
        let database = Database::new(SCHEMA);
        let (ending, end) = Ending::by_hand().unwrap();
        let library = Self {
            catalog: Catalog::open(database.dir(), None, &ending).unwrap(),
            _database: database,
            _end: end,
        };
        library.change(ROWS);
        library
    }

    fn change(&self, statements: &str) {
        for statement in statements.split(';') {
            self.catalog
                .apply(&[Statement::new(statement.to_owned(), cells![])])
                .unwrap();
        }
    }

    /// The marks of a file after one run, as `ordinal start end source`.
    fn derived(&self, path: &str) -> Vec<String> {
        derive(&self.catalog, LIBRARY, &["en".to_owned()]).unwrap();
        let query = "SELECT ordinal || ' ' || IFNULL(start_ms, '') || ' ' || IFNULL(end_ms, '') || ' ' || source
                     FROM marks WHERE library = ? AND path = ? ORDER BY ordinal";
        self.catalog
            .column(query, &[LIBRARY.to_owned().into(), path.to_owned().into()])
            .unwrap()
    }
}

#[test]
fn an_estimate_follows_its_clues() {
    let library = Library::new();
    library.change("UPDATE files SET credits_chapter_ms = 2900000 WHERE path LIKE '%E01.mkv'");
    assert_eq!(library.derived(FIRST), ["-1 2900000  estimate"]);
    assert_eq!(library.derived(SECOND), ["-1 2900000  estimate"]);

    library.change(
        "INSERT INTO marks (library, path, ordinal, kind, start_ms, end_ms, source) VALUES
           ('house/series', 'Show/Show - S01E01.mkv', 0, 'credits', 2850000, 2990000, 'theintrodb'),
           ('house/series', 'Show/Show - S01E02.mkv', 0, 'preview', 2950000, NULL, 'theintrodb')",
    );
    assert_eq!(
        library.derived(FIRST),
        [
            "-1 2900000 2990000 estimate",
            "0 2850000 2990000 theintrodb"
        ]
    );
    assert_eq!(
        library.derived(SECOND),
        ["-1 2950000  estimate", "0 2950000  theintrodb"]
    );

    library.change("DELETE FROM marks WHERE ordinal = 0; UPDATE files SET credits_chapter_ms = 0");
    assert!(library.derived(FIRST).is_empty());
    assert!(library.derived(SECOND).is_empty());
}

#[test]
fn a_run_that_changes_nothing_writes_nothing() {
    let library = Library::new();
    derive(&library.catalog, LIBRARY, &[]).unwrap();
    let edits = || {
        library
            .catalog
            .count("SELECT total_changes()", &[])
            .unwrap()
    };
    let held = (library.derived("Film/Film.mkv"), edits());

    assert_eq!((library.derived("Film/Film.mkv"), edits()), held);
}

#[test]
fn the_place_from_the_titles_model_is_a_clue_and_stays() {
    let library = Library::new();
    library.change(
        "INSERT INTO marks (library, path, ordinal, kind, start_ms, source, confidence) VALUES
           ('house/series', 'Film/Film.mkv', -3, 'credits-placement', 5500000, 'titles', 0.9)",
    );

    assert_eq!(
        library.derived("Film/Film.mkv"),
        ["-3 5500000  titles", "-1 5500000  titles"]
    );
}

#[test]
fn only_a_film_with_actors_takes_the_end_without_a_face() {
    let library = Library::new();

    assert_eq!(library.derived("Film/Film.mkv"), ["-1 5690000  faces"]);
    assert!(library.derived("Drawn/Drawn.mkv").is_empty());
}

#[test]
fn the_subtitles_of_the_household_come_first_and_then_those_with_every_line() {
    let library = Library::new();
    let add = |name: &str, language: &str, role: &str, last: i64| {
        library.change(&format!(
            "INSERT INTO files (library, path, type, role, language, present, dialogue) VALUES
               ('{LIBRARY}', '{name}', 'subtitle', '{role}', '{language}', 1, '{{\"first\":1000,\"last\":{last}}}');
             INSERT INTO file_items (library, path, item) VALUES ('{LIBRARY}', '{name}', 'e2')"
        ));
        library.derived(SECOND)
    };

    assert_eq!(
        add("b.de.srt", "de", "full", 2_700_000),
        ["-1 2700000  estimate"]
    );
    assert_eq!(
        add("b.en.sdh.srt", "en", "sdh", 2_710_000),
        ["-1 2710000  estimate"]
    );
    assert_eq!(
        add("b.en.srt", "en", "full", 2_720_000),
        ["-1 2720000  estimate"]
    );
    assert_eq!(
        add("a.en.srt", "en", "full", 2_730_000),
        ["-1 2730000  estimate"]
    );
    assert_eq!(
        add("a.en.forced.srt", "en", "forced", 2_740_000),
        ["-1 2730000  estimate"]
    );
}

#[test]
fn a_name_that_is_not_utf_8_is_left_out() {
    let library = Library::new();
    library.change(
        "INSERT INTO files (library, path, type, role, present, duration_ms, faceless_tail_ms) VALUES
           ('house/series', CAST(X'46E92E6D6B76' AS TEXT), 'video', 'primary', 1, 6000000, 5600000);
         INSERT INTO file_items (library, path, item) VALUES
           ('house/series', CAST(X'46E92E6D6B76' AS TEXT), 'm1');
         INSERT INTO marks (library, path, ordinal, kind, start_ms, source) VALUES
           ('house/series', CAST(X'46E92E6D6B76' AS TEXT), -1, 'credits', 5690000, 'faces')",
    );

    assert_eq!(library.derived("Film/Film.mkv"), ["-1 5690000  faces"]);
}
