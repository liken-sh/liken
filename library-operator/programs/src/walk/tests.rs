use std::collections::BTreeMap;
use std::fs::{self, File};
use std::time::{Duration, UNIX_EPOCH};

use serde::Deserialize;
use serde_json::{Map, Value};
use sqlite_client::rusqlite::types::{Value as Cell, ValueRef};
use sqlite_clienttest::Database;

use super::*;
use crate::catalog::Catalog;
use crate::catalog::table::Statement;
use crate::ending::{EndNow, Ending};
use crate::log::Log;

const SCHEMA: &str = include_str!("../../../testdata/databases/catalog.sql");

/// The files of two libraries, and an empty catalog.
pub(crate) struct Volume {
    pub(crate) root: tempfile::TempDir,
    pub(crate) database: Database,
    pub(crate) catalog: Catalog,
    pub(crate) ending: Ending,
    _end: EndNow,
}

/// Gives everything in a folder, and the folder itself, one modified time. The time of some
/// thumbnails is that of their folder.
fn set_times(path: &Path) {
    if path.is_dir() {
        for entry in fs::read_dir(path).unwrap() {
            set_times(&entry.unwrap().path());
        }
    }
    let modified = UNIX_EPOCH + Duration::from_secs(1_700_000_000);
    File::open(path).unwrap().set_modified(modified).unwrap();
}

impl Volume {
    pub(crate) fn new() -> Self {
        let root = tempfile::tempdir().unwrap();
        let text = include_str!("../../testdata/walk/volume.txtar");
        for file in text.trim_start_matches("-- ").split("\n-- ") {
            let (path, content) = file.split_once(" --\n").unwrap();
            let path = root.path().join("volume").join(path);
            fs::create_dir_all(path.parent().unwrap()).unwrap();
            fs::write(&path, format!("{}\n", content.trim_end_matches('\n'))).unwrap();
        }
        set_times(&root.path().join("volume"));
        let database = Database::new(SCHEMA);
        let (ending, end) = Ending::by_hand().unwrap();
        let marks = root.path().join("marks");
        let catalog = Catalog::open(database.dir(), Some(&marks), &ending).unwrap();
        Self {
            root,
            database,
            catalog,
            ending,
            _end: end,
        }
    }

    pub(crate) fn folders(&self, library: &str) -> Folders {
        let subgenre = |theme: &str, name: &str| Subgenre {
            theme: theme.to_owned(),
            name: name.to_owned(),
            ..Subgenre::default()
        };
        Folders {
            root: self.root.path().join("volume").join(library),
            library: format!("house/{library}"),
            kind: match library {
                "shows" => Kind::Series,
                "franchises" => Kind::Franchises,
                _ => Kind::Movies,
            },
            ignore: BTreeSet::from(["Extras".to_owned()]),
            dialogue_languages: vec!["en".to_owned(), "de".to_owned()],
            subgenres: vec![
                Subgenre {
                    keywords: vec!["heist".to_owned()],
                    ..subgenre("heist", "Heists")
                },
                Subgenre {
                    max_minutes: 40,
                    ..subgenre("short", "Short Films")
                },
                Subgenre {
                    picture: "BlackAndWhite".to_owned(),
                    ..subgenre("black-and-white", "Black and White")
                },
            ],
            sweeps: false,
            now: SystemTime::now(),
        }
    }

    /// Reads one title again, and says how many rows it wrote and how many left.
    fn rescan(&self, library: &str, folder: &str) -> Result<Rescanned, String> {
        let folders = self.folders(library);
        let path = folders.root.join(folder);
        rescan(&self.catalog, &folders, &path, &Log::in_memory().0)
    }

    /// Every row of a table, in one order. A column with JSON has to be the recorded text and not only
    /// its value, because a walk writes each row that differs.
    pub(crate) fn rows(&self, table: &str) -> Vec<Value> {
        let rows = self.catalog.read(|connection| {
            let mut select = connection.prepare(&format!("SELECT * FROM {table}"))?;
            let names: Vec<String> = select.column_names().map(str::to_owned).collect();
            let rows = select.query_map([], |row| {
                let cell = |at| -> sqlite_client::rusqlite::Result<Value> {
                    Ok(match row.get_ref(at)? {
                        ValueRef::Null => Value::Null,
                        // The change time of a file is that of the test.
                        ValueRef::Integer(1_750_000_001..) => "now".into(),
                        ValueRef::Integer(number) => number.into(),
                        ValueRef::Real(number) => number.into(),
                        ValueRef::Text(text) | ValueRef::Blob(text) => {
                            String::from_utf8_lossy(text).into()
                        }
                    })
                };
                let cells = names
                    .iter()
                    .enumerate()
                    .map(|(at, name)| Ok((name.clone(), cell(at)?)));
                cells
                    .collect::<sqlite_client::rusqlite::Result<Map<String, Value>>>()
                    .map(Value::Object)
            })?;
            Ok(rows.collect::<Result<Vec<Value>, _>>()?)
        });
        in_order(rows.unwrap())
    }
}

fn in_order(mut rows: Vec<Value>) -> Vec<Value> {
    for row in &mut rows {
        // The size of a folder is that of its entry in the filesystem of the test.
        if row["type"] == "trickplay" {
            row["size_bytes"] = "of a folder".into();
        }
    }
    rows.sort_by_cached_key(Value::to_string);
    rows
}

#[derive(Deserialize)]
struct Recorded {
    titles: Vec<Title>,
    rows: Map<String, Value>,
}

#[derive(Deserialize)]
struct Title {
    library: String,
    folder: String,
    written: usize,
    removed: usize,
    failed: bool,
}

fn recorded() -> Recorded {
    serde_json::from_str(include_str!("../../testdata/walk/rows.json")).unwrap()
}

/// A volume with each title and each person read once.
fn read() -> Volume {
    let volume = Volume::new();
    for title in recorded().titles {
        let _ = volume.rescan(&title.library, &title.folder);
    }
    let films = volume.folders("films");
    let shared = films.people_ledger();
    shared.write(&volume.catalog, "house/films", 1).unwrap();
    for person in [
        "or/oren-tally-imdb-nm9000031",
        "or/oren-tally-tmdb-31",
        "ne/nell-quist-imdb-nm9000001",
    ] {
        let rows = films.contributor(&films.root.join(".contributors").join(person));
        rows.write(&volume.catalog, "house/films", 1).unwrap();
    }
    volume
}

/// The rows that only one of two lists has, each on a line.
fn differences(table: &str, wanted: &[Value], found: &[Value]) -> Vec<String> {
    let only_in = |list: &[Value], other: &[Value], verb: &str| {
        let rows = list.iter().filter(|row| !other.contains(row));
        rows.map(|row| format!("{table} {verb} {row}"))
            .collect::<Vec<String>>()
    };
    [
        only_in(wanted, found, "lacks"),
        only_in(found, wanted, "has"),
    ]
    .concat()
}

#[test]
fn every_title_has_the_recorded_rows() {
    let volume = read();
    let rows = recorded().rows.into_iter();
    let different: Vec<String> = rows
        .flat_map(|(table, rows)| {
            let wanted = in_order(rows.as_array().unwrap().clone());
            differences(&table, &wanted, &volume.rows(&table))
        })
        .collect();
    assert!(different.is_empty(), "{}", different.join("\n"));
}

#[test]
fn a_rescan_says_what_it_did() {
    let volume = Volume::new();
    for title in recorded().titles {
        let done = volume.rescan(&title.library, &title.folder);
        let wanted = Rescanned {
            written: title.written,
            removed: title.removed,
        };
        assert_eq!(
            done.ok(),
            (!title.failed).then_some(wanted),
            "{}",
            title.folder
        );
    }
}

#[test]
fn a_folder_that_is_gone_loses_its_rows_and_its_set() {
    let volume = read();
    let (survey, third) = ("The Long Survey (1982)", "Survey III");
    for folder in [survey, third] {
        fs::remove_dir_all(volume.folders("films").root.join(folder)).unwrap();
        assert!(volume.rescan("films", folder).unwrap().removed > 0);
    }

    assert_eq!(volume.rows("sets"), Vec::<Value>::new());
    for table in ["movies", "files"] {
        let left = volume.rows(table);
        let is_of_them = |row: &&Value| {
            row["path"]
                .as_str()
                .is_some_and(|path| path.starts_with(survey) || path.starts_with(third))
        };
        assert_eq!(left.iter().find(is_of_them), None);
        assert!(!left.is_empty());
    }
}

#[test]
fn a_folder_that_cannot_be_read_keeps_its_rows() {
    let volume = read();
    let before = volume.rows("movies");
    let ledger = volume
        .folders("films")
        .root
        .join("Survey III/.liken/probe.yaml");
    // A folder in the place of the ledger can be listed and not read, also for root.
    fs::create_dir_all(&ledger).unwrap();

    assert!(volume.rescan("films", "Survey III").is_err());

    assert_eq!(volume.rows("movies"), before);
}

#[test]
fn a_walk_finds_what_a_read_of_each_title_finds() {
    let (read, walked) = (read(), Volume::new());
    // This file makes the walk of the films one that could not read everything.
    let films = walked.folders("films");
    fs::remove_dir_all(films.root.join("No Ledger (2005)")).unwrap();
    for folders in [films, walked.folders("shows")] {
        full(
            &walked.catalog,
            &folders,
            &walked.ending,
            &Log::in_memory().0,
        )
        .unwrap();
    }

    let different: Vec<String> = recorded()
        .rows
        .keys()
        .flat_map(|table| differences(table, &read.rows(table), &walked.rows(table)))
        .collect();
    assert!(different.is_empty(), "{}", different.join("\n"));
}

#[test]
fn a_walk_deletes_what_is_gone_from_the_volume() {
    let volume = read();
    let shows = volume.folders("shows");
    fs::remove_dir_all(shows.root.join("Unknown Show")).unwrap();
    let (log, lines) = Log::in_memory();

    let walked = full(&volume.catalog, &shows, &volume.ending, &log).unwrap();

    assert!(walked.removed.unwrap() > 0);
    assert_eq!(volume.rows("series").len(), 1);
    assert!(!volume.rows("movies").is_empty());
    let lines = lines.take().join("\n");
    assert!(
        lines.contains("walk complete: 1 titles from 1 folders, 0 unidentified"),
        "{lines}"
    );
}

#[test]
fn a_walk_of_a_volume_that_cannot_be_read_deletes_nothing() {
    let volume = read();
    let before = volume.rows("movies");
    let films = volume.folders("films");
    fs::remove_dir_all(films.root.join("Survey III")).unwrap();

    let gone = || {
        let after = volume.rows("movies");
        before.iter().filter(|row| !after.contains(row)).count()
    };

    // The ledger of one film is broken.
    let walk = || full(&volume.catalog, &films, &volume.ending, &Log::in_memory().0).map(drop);
    assert!(walk().is_err());
    assert_eq!(gone(), 0);

    fs::remove_dir_all(&films.root).unwrap();
    assert!(walk().is_err());
    assert_eq!(gone(), 0);

    // A share that is not mounted is an empty folder.
    fs::create_dir(&films.root).unwrap();
    assert!(walk().is_err());
    assert_eq!(gone(), 0);
}

#[test]
fn a_walk_names_the_ledger_that_it_cannot_read() {
    let volume = Volume::new();
    let (log, lines) = Log::in_memory();
    let walked = full(
        &volume.catalog,
        &volume.folders("films"),
        &volume.ending,
        &log,
    );
    assert!(walked.is_err());
    let lines = lines.take().join("\n");
    assert!(
        lines.contains(": .liken/probe.yaml has an error in line"),
        "{lines}"
    );
    assert!(!lines.contains("No Ledger"), "{lines}");
}

#[test]
fn a_rescan_names_the_ledger_that_it_cannot_read() {
    let volume = Volume::new();
    let films = volume.folders("films");
    let (log, lines) = Log::in_memory();
    let film = films.root.join("No Ledger (2005)");
    rescan(&volume.catalog, &films, &film, &log).unwrap_err();
    let lines = lines.take().join("\n");
    assert!(
        lines.contains(": .liken/probe.yaml has an error in line"),
        "{lines}"
    );
}

/// A row as the statement that writes it.
fn insert(table: &str, row: &Map<String, Value>) -> Statement {
    let cells = row.iter().map(|(column, cell)| match cell {
        Value::Null => Cell::Null,
        Value::Number(number) => number.as_i64().map_or_else(
            || Cell::Real(number.as_f64().unwrap_or_default()),
            Cell::Integer,
        ),
        // The size of a folder and the change time of a file are those of the test.
        Value::String(_) if column == "size_bytes" => Cell::Integer(0),
        Value::String(text) if text == "now" => Cell::Integer(1_750_000_001),
        other => Cell::Text(other.as_str().unwrap_or_default().to_owned()),
    });
    let columns: Vec<&str> = row.keys().map(String::as_str).collect();
    let places = vec!["?"; columns.len()].join(", ");
    let columns = columns.join(", ");
    Statement::new(
        format!("INSERT INTO {table} ({columns}) VALUES ({places})"),
        cells.collect(),
    )
}

/// The catalog has rows that no walk makes, such as the estimates of the credits and the places that a
/// model found. Another program would have to find them again.
#[test]
fn a_walk_after_a_finished_job_changes_no_row() {
    let volume = Volume::new();
    let films = volume.folders("films");
    fs::remove_dir_all(films.root.join("No Ledger (2005)")).unwrap();
    let finished: BTreeMap<String, Vec<Map<String, Value>>> =
        serde_json::from_str(include_str!("../../testdata/walk/finished.json")).unwrap();
    let rows = finished
        .iter()
        .flat_map(|(table, rows)| rows.iter().map(|row| insert(table, row)));
    volume.catalog.apply(&rows.collect::<Vec<_>>()).unwrap();

    for library in ["films", "shows"] {
        let mut folders = volume.folders(library);
        folders.subgenres.clear();
        let log = Log::in_memory().0;
        full(&volume.catalog, &folders, &volume.ending, &log).unwrap();
    }

    let different: Vec<String> = finished
        .into_iter()
        .flat_map(|(table, rows)| {
            let wanted = in_order(rows.into_iter().map(Value::Object).collect());
            differences(&table, &wanted, &volume.rows(&table))
        })
        .collect();
    assert!(different.is_empty(), "{}", different.join("\n"));
}

/// A title can leave the volume, or get another name, after the walk listed the folder that it is in.
#[test]
fn a_series_that_left_during_the_walk_keeps_its_rows() {
    let volume = Volume::new();
    let gone = |library: &str| {
        let folders = volume.folders(library);
        let folder = pool::Folder {
            path: folders.root.join("Gone"),
            depth: 1,
        };
        folders.read_tree(&folder).0
    };
    assert!(gone("films").is_none());
    assert!(gone("shows").unwrap().read_error);
}

#[test]
fn a_second_read_changes_no_row() {
    let volume = read();
    let changes = || {
        volume
            .catalog
            .count("SELECT seq FROM liken_state", &[])
            .unwrap()
    };
    let before = changes();

    for title in recorded().titles {
        let _ = volume.rescan(&title.library, &title.folder);
    }

    assert_eq!(changes(), before);
}

#[test]
fn the_environment_names_the_library() {
    let environment = Environment::from([
        ("LIBRARY_NAMESPACE", "house"),
        ("LIBRARY_NAME", "films"),
        ("LIBRARY_KIND", "movies"),
        ("LIBRARY_ROOT", "/media/../films/"),
        ("LIBRARY_IGNORE", r#"["Extras"]"#),
        ("LIBRARY_DIALOGUE_LANGUAGES", "en,de"),
    ]);

    let folders = Folders::of_the_container(&environment).unwrap();

    assert_eq!(
        (folders.library.as_str(), folders.kind),
        ("house/films", Kind::Movies)
    );
    assert_eq!(folders.root, Path::new(LIBRARY_MOUNT).join("media/films"));
    assert!(folders.skips("Extras") && folders.skips(".liken") && !folders.skips("Films"));
    assert_eq!(folders.dialogue_languages, ["en", "de"]);
    assert!(Folders::of_the_container(&Environment::from([("LIBRARY_KIND", "songs")])).is_err());
}

#[test]
fn a_job_names_its_folders() {
    let asked = |variables: [(&str, &str); 2]| asked_folders(&Environment::from(variables));
    assert_eq!(asked([("SCAN_PATHS", ""), ("SCAN_PATH", "a")]), ["a"]);
    assert_eq!(
        asked([("SCAN_PATHS", r#"["b","c"]"#), ("SCAN_PATH", "a")]),
        ["b", "c"]
    );
    for everything in ["", "[", "[]"] {
        let none: Vec<String> = asked([("SCAN_PATHS", everything), ("SCAN_PATH", "")]);
        assert!(none.is_empty(), "{everything}");
    }
}

#[test]
fn a_path_of_a_media_server_is_found_on_the_volume() {
    let volume = Volume::new();
    let films = volume.folders("films").root;
    for (path, found) in [
        ("Survey III", Some("Survey III")),
        (" Survey III/a.avi ", Some("Survey III/a.avi")),
        ("/data/films/Survey III/a.avi", Some("Survey III/a.avi")),
        ("/data/../Survey III", Some("Survey III")),
        ("Broken/../Survey III", Some("Survey III")),
        ("../shows", None),
        ("Not There (1999)", None),
        ("/data/Not There (1999)", None),
        ("", None),
    ] {
        let wanted = found.map(|found| films.join(found));
        assert_eq!(on_the_volume(&films, path), wanted, "{path:?}");
    }
}

#[test]
fn a_fact_learns_the_videos_of_a_series() {
    let volume = Volume::new();
    let shows = volume.folders("shows");
    let series = shows.root.join("The Harbour Hours");

    let files = series::episode_files(&series, &shows).unwrap();

    let mut names: Vec<String> = files
        .iter()
        .map(|file| shows.relative(&file.folder.join(&file.name)))
        .collect();
    names.sort();
    let of_the_show = |name: &str| format!("The Harbour Hours/{name}.mkv");
    assert_eq!(
        names,
        [
            "Season 01/Part 1",
            "Season 01/The Harbour Hours S01E01",
            "Season 01/The Harbour Hours S01E02-E03",
            "Season 04/The Harbour Hours S04E01",
            "Season 2/The Harbour Hours 2x01",
            "Specials/The Harbour Hours S00E01",
            "The Harbour Hours S03E01",
        ]
        .map(of_the_show)
    );
}

#[test]
fn the_attempts_of_recent_deaths_have_the_time_of_the_question() {
    let volume = Volume::new();
    let attempts = volume.folders("films").recent_deaths().unwrap();
    let found: Vec<(&str, i64, &str)> = attempts
        .iter()
        .map(|row| (row.item.as_str(), row.at, row.result.as_str()))
        .collect();
    let asked = 1_700_092_800;
    assert!(
        found.contains(&(".contributors/or/oren-tally-imdb-nm9000031", asked, "found")),
        "{found:?}"
    );
}

#[test]
fn a_video_among_the_extras_is_no_feature() {
    let role = |path: &str| classes::class_at(Kind::Movies, Path::new(path)).role;
    assert_eq!(role("/a/A Film (1999)/A Film (1999).mkv"), "primary");
    assert_eq!(role("/a/A Film (1999)/Featurettes/Making.mkv"), "extra");
    assert_eq!(role("/a/A Film (1999)/trailers/One.mkv"), "trailer");
}
