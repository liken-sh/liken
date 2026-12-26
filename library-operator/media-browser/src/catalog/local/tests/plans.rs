use rusqlite::Connection;

use super::super::{
    alike, anniversaries, details, files, held, item, library_plan, people, place, play, progress,
    series, studios, subtitles, themes,
};
use super::SCHEMA;
use super::progress::PROGRESS_SCHEMA;
use crate::catalog::Sort;

fn shipped_schema() -> Connection {
    let connection = Connection::open_in_memory().unwrap();
    connection
        .execute_batch(&std::fs::read_to_string(SCHEMA).unwrap())
        .unwrap();
    connection
}

// Preparing the production read against the shipped schema checks both
// the index name and the columns. Removing that index then proves the read
// requires it, rather than leaving SQLite free to select another one.
fn requires_index(index: &str, read: impl Fn(&Connection) -> rusqlite::Result<()>) {
    requires_index_in(shipped_schema(), index, read);
}

fn requires_index_in(
    connection: Connection,
    index: &str,
    read: impl Fn(&Connection) -> rusqlite::Result<()>,
) {
    connection
        .execute(
            "INSERT INTO sets (library, id, title) VALUES ('test/films', 'set:1', 'A Set')",
            [],
        )
        .unwrap();
    read(&connection).unwrap();
    connection
        .execute_batch(&format!("DROP INDEX {index}"))
        .unwrap();
    assert!(read(&connection).is_err());
}

#[test]
fn the_alias_read_requires_the_shipped_path_index() {
    requires_index("contributor_aliases_library_path", |connection| {
        people::entries(connection, "test/films", "someone").map(|_| ())
    });
}

#[test]
fn the_art_read_requires_the_shipped_item_index() {
    requires_index("file_items_library_item", |connection| {
        item::art(connection, "test/films", "movie:1").map(|_| ())
    });
}

// The foot's read runs on every move across the wall. Without the item
// index SQLite walks every file of the library in path order to find the
// few of one episode.
#[test]
fn the_files_read_requires_the_shipped_item_index() {
    requires_index("file_items_library_item", |connection| {
        files::files(connection, "test/films", "movie:1").map(|_| ())
    });
}

// A press on an episode reads its place in its file, through the item
// index for the same reason the art read takes it.
#[test]
fn the_place_read_requires_the_shipped_item_index() {
    requires_index("file_items_library_item", |connection| {
        place::place(connection, "test/shows", "series:1", (1, 2)).map(|_| ())
    });
}

// The shipped schema with the progress store's schema attached beside it,
// the way the source opens the two files.
fn with_progress(dir: &tempfile::TempDir) -> Connection {
    let path = dir.path().join("progress.db");
    Connection::open(&path)
        .unwrap()
        .execute_batch(&std::fs::read_to_string(PROGRESS_SCHEMA).unwrap())
        .unwrap();
    let connection = shipped_schema();
    connection
        .execute("ATTACH DATABASE ?1 AS progress", [path.to_string_lossy()])
        .unwrap();
    connection
}

// Every progress read carries the credits of each play's main file, one
// lookup for each play. Without the item index each lookup walks every file
// of the library, and a series with a play on each of 150 episodes, which
// one Pick up here writes, takes seconds to read.
fn progress_requires_index(read: impl Fn(&Connection, &[String]) -> rusqlite::Result<()>) {
    let dir = tempfile::tempdir().unwrap();
    let people = ["someone".to_string()];
    requires_index_in(
        with_progress(&dir),
        "file_items_library_item",
        |connection| read(connection, &people),
    );
}

#[test]
fn the_progress_read_requires_the_shipped_item_index() {
    progress_requires_index(|connection, people| progress::seen(connection, people).map(|_| ()));
}

// Every screen that draws a poster reads the progress, so the read finds
// the audience's plays through `play_people_person` and each play's rows
// by their keys, and never walks a whole table of the store.
#[test]
fn the_progress_read_walks_no_table_of_the_store() {
    let dir = tempfile::tempdir().unwrap();
    let connection = with_progress(&dir);
    let people = ["someone".to_string(), "another".to_string()];

    let plan = progress::plan(&connection, &people).unwrap();
    eprintln!("PLAN {plan:#?}");

    let walks: Vec<&String> = plan
        .iter()
        .filter(|line| line.starts_with("SCAN") && !line.contains("CONSTANT ROW"))
        .collect();
    assert!(
        walks
            .iter()
            .all(|line| line.contains(" named") || line.contains(" works")),
        "{plan:#?}"
    );
}

// The split of an episode play reads every episode of its main file. The
// read finds them by the file's own key and each episode by its id, so a
// double costs two lookups more than a file of one episode.
#[test]
fn the_progress_read_finds_a_files_episodes_by_their_keys() {
    let dir = tempfile::tempdir().unwrap();
    let connection = with_progress(&dir);

    let plan = progress::plan(&connection, &["someone".to_string()]).unwrap();

    for wanted in [
        "SEARCH mate USING INDEX sqlite_autoindex_file_items_1 (library=? AND path=?)",
        "SEARCH mates USING INDEX sqlite_autoindex_episodes_1 (library=? AND id=?)",
    ] {
        assert!(plan.iter().any(|line| line == wanted), "{plan:#?}");
    }
}

// The continue-watching row lists the episodes of every series the
// audience has a thread in, and the series page lists them on every open,
// so the read finds one series' episodes through the index that holds them
// in aired order and never sorts them itself.
#[test]
fn the_episodes_read_searches_the_shipped_aired_order_index() {
    let plan = series::episodes_plan(&shipped_schema()).unwrap();

    assert!(
        plan.iter().any(|line| line.starts_with("SEARCH episodes")
            && line.contains("episodes_library_series_season_episode")),
        "{plan:#?}"
    );
    assert!(
        plan.iter()
            .all(|line| !line.starts_with("SCAN") && !line.contains("TEMP B-TREE")),
        "{plan:#?}"
    );
}

// Every series poster's share needs the episodes the catalog holds of the
// series, and the read after every write takes them for each series the
// plays name. So each one is a search of the aired-order index, which
// holds both numbers, and never a walk of the episodes table, which holds
// every episode of every series library.
#[test]
fn the_held_episodes_read_searches_the_shipped_aired_order_index() {
    let plan = held::plan(&shipped_schema()).unwrap();

    assert!(
        plan.iter().all(|line| line
            == "SEARCH episodes USING COVERING INDEX \
                episodes_library_series_season_episode (library=? AND series=?)"),
        "{plan:#?}"
    );
}

#[test]
fn the_held_episodes_read_requires_the_shipped_aired_order_index() {
    let series = [("test/shows".to_string(), "series:1".to_string())].into();
    requires_index("episodes_library_series_season_episode", |connection| {
        held::held(connection, &series).map(|_| ())
    });
}

// The More like this read runs once on every movie page that opens, so
// it finds the film's people by its own key, their other credits through
// the contributor index, and each candidate's row and leading genre by
// their keys. It walks no table: the only scans are of the read's own
// intermediate results.
#[test]
fn the_alike_read_walks_no_table() {
    let connection = shipped_schema();
    let plan = alike::plan(&connection).unwrap();
    let walks: Vec<&String> = plan
        .iter()
        .filter(|line| line.starts_with("SCAN"))
        .collect();
    assert!(
        walks
            .iter()
            .all(|line| ["SCAN seeds", "SCAN shared", "SCAN (subquery"]
                .iter()
                .any(|own| line.starts_with(own))),
        "{plan:#?}"
    );
    // Searched by the library alone, this index is a walk of every credit
    // the library holds.
    assert!(
        plan.iter().any(|line| line.starts_with(
            "SEARCH other USING INDEX credits_library_contributor_item \
             (library=? AND contributor=?)"
        )),
        "{plan:#?}"
    );
}

#[test]
fn the_alike_read_requires_the_shipped_contributor_index() {
    requires_index("credits_library_contributor_item", |connection| {
        alike::films(connection, "test/films", "movie:1").map(|_| ())
    });
}

// The anniversaries read runs on every read of the home page, so each run
// of days is a range of the release index. The one walk is of that index,
// for the libraries it holds.
#[test]
fn the_anniversaries_read_searches_the_shipped_release_index() {
    let plan = anniversaries::plan(&shipped_schema()).unwrap();
    assert!(
        plan.iter().any(|line| line.starts_with(
            "SEARCH movies USING INDEX movies_library_released \
             (library=? AND released>? AND released<?)"
        )),
        "{plan:#?}"
    );
    assert!(
        plan.iter()
            .filter(|line| line.starts_with("SCAN movies"))
            .all(|line| line.contains("COVERING INDEX")),
        "{plan:#?}"
    );
}

// A season's strips and the posters of the subgenres are read on every read of
// the home page. The process puts the answer in order, so the reads only have
// to find the rows. The posters are numbered in a subquery, which SQLite then
// scans.
#[test]
fn the_reads_of_a_theme_search_the_shipped_index() {
    let plan = themes::plans(&shipped_schema()).unwrap();
    assert!(
        plan.iter()
            .all(|line| !line.starts_with("SCAN") || line.contains("subquery")),
        "{plan:#?}"
    );
    let searches = plan
        .iter()
        .filter(|line| line.contains("USING INDEX themes_library_theme_score"));
    assert_eq!(searches.count(), 3, "{plan:#?}");
}

// The studios read runs once on every title page that opens, and no
// index holds a title's studios, so it walks each item table. It walks
// each one once: the outer loop is the table, and the names the page
// asked for are the inner loop over each title's studios. With the names
// outside, SQLite walks the table again for every name.
#[test]
fn the_studios_read_walks_each_item_table_once() {
    let connection = shipped_schema();
    let plan = studios::plan(&connection).unwrap();
    let walks: Vec<&str> = plan
        .iter()
        .filter_map(|line| line.strip_prefix("SCAN "))
        .map(|line| line.split(' ').next().unwrap_or_default())
        .collect();
    assert_eq!(
        walks,
        [
            "movies",
            "studio",
            "json_each",
            "series",
            "studio",
            "json_each"
        ],
        "{plan:#?}"
    );
}

#[test]
fn the_set_read_requires_the_shipped_members_index() {
    requires_index("movies_library_set_id", |connection| {
        details::set(connection, "test/films", "set:1").map(|_| ())
    });
}

// A library's wall in each order reads each item table through that order's
// own index, and SQLite sorts at most the ties. The rating orders put a
// title with no rating last, and `ORDER BY rating IS NULL, rating` would
// say the same and sort the whole library.
#[test]
fn a_library_wall_reads_every_order_off_its_own_index() {
    let connection = shipped_schema();
    for (sort, index) in [
        (Sort::Title, "library_sort_key"),
        (Sort::Newest, "library_released"),
        (Sort::Oldest, "library_released"),
        (Sort::Highest, "library_rating"),
        (Sort::Lowest, "library_rating"),
    ] {
        let plan = library_plan(&connection, sort).unwrap();

        for table in ["movies", "series"] {
            let search = format!("SEARCH {table} USING INDEX {table}_{index} (library=?)");
            assert!(plan.contains(&search), "{sort:?}: {plan:#?}");
        }
        assert!(
            !plan
                .iter()
                .any(|line| line == "USE TEMP B-TREE FOR ORDER BY"),
            "{sort:?}: {plan:#?}"
        );
    }
}

#[test]
fn the_people_pool_has_a_covering_credit_index() {
    let connection = shipped_schema();
    let mut statement = connection
        .prepare("PRAGMA index_info(credits_library_contributor_item)")
        .unwrap();
    let columns: Vec<String> = statement
        .query_map([], |row| row.get(2))
        .unwrap()
        .collect::<rusqlite::Result<_>>()
        .unwrap();

    assert_eq!(columns, ["library", "contributor", "item"]);
}

// A page reads these when it opens, and a press on Play reads them again.
// A step that searches by the library alone walks every row the library
// holds in that table.
#[test]
fn the_play_reads_walk_no_library() {
    let connection = shipped_schema();
    let mut plans = play::plans(&connection).unwrap();
    plans.push(place::plan(&connection).unwrap());
    plans.push(subtitles::plan(&connection).unwrap());
    for plan in plans {
        assert!(
            !plan.iter().any(|line| line.ends_with("(library=?)")
                || line.contains("(library=? AND path>?)")
                || line.starts_with("SCAN")),
            "{plan:#?}"
        );
    }
}
