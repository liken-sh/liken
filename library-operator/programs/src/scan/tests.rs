use std::fs;
use std::time::{Duration, UNIX_EPOCH};

use serde_json::{Value, json};

use super::*;
use crate::clock::Clock;
use crate::environment::Environment;
use crate::log::Lines;
use crate::walk::tests::Volume as Held;

/// The Job of a library, with the volume of the other containers.
struct Job {
    held: Held,
    phases: tempfile::TempDir,
    program: Program,
    lines: Lines,
}

const WALKED_BEFORE: [(&str, &str); 2] = [
    (WALKED_BEFORE_VARIABLE, "true"),
    (NOTE_VIDEOS_VARIABLE, "true"),
];

impl Job {
    fn new() -> Self {
        let held = Held::new();
        let (log, lines) = Log::in_memory();
        Self {
            program: Program {
                environment: Environment::from(WALKED_BEFORE),
                log,
                ending: held.ending.clone(),
                clock: Clock::by_hand(UNIX_EPOCH + Duration::from_secs(1_700_000_000)),
            },
            held,
            phases: tempfile::tempdir().unwrap(),
            lines,
        }
    }

    fn phase(&self, library: &str, asked: &[&str]) -> Result<(), String> {
        let scan = Scan {
            program: &self.program,
            log: self.program.log.clone(),
            catalog: self.held.catalog.clone(),
            folders: self.held.folders(library),
            art: self.held.folders(library).root,
            asked: asked.iter().map(|&folder| folder.to_owned()).collect(),
        };
        scan.phase(&Board::new(self.phases.path())).unwrap()
    }

    fn note(&self, name: &str) -> Option<String> {
        fs::read_to_string(self.phases.path().join(name)).ok()
    }

    /// The worker, the failure, and the count of removed rows of each run.
    fn runs(&self) -> Vec<Value> {
        let runs = self.held.rows("runs").into_iter();
        runs.map(|run| json!([run["worker"], run["failure"], run["removed"]]))
            .collect()
    }
}

#[test]
fn the_first_walk_says_nothing_of_what_was_there_before() {
    let job = Job::new();

    job.phase("shows", &[]).unwrap();

    assert_eq!(job.runs(), [json!(["scan", "", 0])]);
    for note in [notes::VIDEOS, notes::SCOPE, notes::ORPHANS] {
        assert_eq!(job.note(note), None, "{note}");
    }
}

#[test]
fn a_later_walk_notes_the_videos_of_before_and_what_they_left_behind() {
    let job = Job::new();
    job.phase("shows", &[]).unwrap();
    let show = job.held.folders("shows").root.join("The Harbour Hours");
    let tiles = show.join("Season 04/The Harbour Hours S04E09.trickplay/320 - 10x10");
    fs::create_dir_all(&tiles).unwrap();
    fs::write(tiles.join("0.jpg"), "t").unwrap();
    fs::remove_file(show.join("Season 04/The Harbour Hours S04E01.mkv")).unwrap();

    job.phase("shows", &[]).unwrap();

    let videos = job.note(notes::VIDEOS).unwrap();
    assert!(videos.contains("S04E01.mkv"), "{videos}");
    assert_eq!(job.note(notes::SCOPE).as_deref(), Some(notes::FULL));
    let left = job.note(notes::ORPHANS).unwrap();
    assert!(left.contains("S04E09.trickplay"), "{left}");
    let [run] = &job.runs()[..] else {
        panic!("one worker has one row");
    };
    assert!(run[2].as_i64().unwrap() > 0);
}

#[test]
fn a_job_of_some_folders_reads_only_those() {
    let job = Job::new();
    job.phase("shows", &[]).unwrap();

    job.phase("films", &["Survey III"]).unwrap();
    assert_eq!(job.held.rows("movies").len(), 1);
    // The films had no walk before.
    assert_eq!(job.note(notes::SCOPE), None);

    job.phase("shows", &["/elsewhere/The Harbour Hours/Season 04"])
        .unwrap();
    assert_eq!(job.note(notes::SCOPE).as_deref(), Some(notes::FOLDERS));
    assert!(job.note(notes::ROWS).unwrap().contains("S04E01.mkv"));
    assert_eq!(job.note(notes::ORPHANS), None);

    job.phase("shows", &["Not There"]).unwrap();
    assert_eq!(job.note(notes::SCOPE).as_deref(), Some(notes::FULL));
    assert!(
        job.lines
            .take()
            .join("\n")
            .contains("walking the whole root")
    );
}

#[test]
fn a_walk_that_failed_is_in_the_row_of_its_run() {
    let job = Job::new();

    // The ledger of one film is broken.
    let why = "the walk did not read the whole volume";
    assert_eq!(job.phase("films", &[]), Err(why.to_owned()));
    assert_eq!(job.runs(), [json!(["scan", why, 0])]);

    let both = job.phase("films", &["No Ledger (2005)", "Survey III"]);
    let why = both.unwrap_err();
    assert!(why.starts_with("could not rescan path:"), "{why}");
    assert!(job.runs().contains(&json!(["rescan", why, 0])));
    let movies = job.held.rows("movies");
    assert!(movies.iter().any(|movie| movie["path"] == "Survey III"));
}

/// The mode as its container starts it, on a library that is not there.
fn container(last: (&str, &str)) -> (Result<(), String>, Board, tempfile::TempDir) {
    let (held, phases) = (Held::new(), tempfile::tempdir().unwrap());
    let marks = held.root.path().join("marks");
    let environment = [
        ("LIBRARY_NAMESPACE", "house"),
        ("LIBRARY_NAME", "films"),
        ("LIBRARY_KIND", "movies"),
        ("LIBRARY_ROOT", "/no-such-folder"),
        (
            "LIBRARY_CATALOG_DATABASE",
            held.database.dir().to_str().unwrap(),
        ),
        ("LIBRARY_WALK_MARKS", marks.to_str().unwrap()),
        (PHASES_VARIABLE, phases.path().to_str().unwrap()),
        last,
    ];
    let program = Program {
        environment: Environment::from(environment),
        log: Log::in_memory().0,
        ending: held.ending.clone(),
        clock: Clock::of_the_machine(),
    };
    (run(&program), Board::new(phases.path()), phases)
}

#[test]
fn a_failed_walk_lets_the_other_phases_go_on() {
    let (ended, board, _phases) = container(("LIBRARY_IGNORE", "[]"));
    assert_eq!(ended, Ok(()));
    let end = board.ended(SCAN_PHASE).unwrap();
    assert_eq!(
        end.failure.as_deref(),
        Some("the walk did not read the whole volume")
    );
}

#[test]
fn a_list_that_cannot_be_read_fails_the_phase_and_not_the_container() {
    let (ended, board, _phases) = container(("LIBRARY_SUBGENRES", "{"));
    assert_eq!(ended, Ok(()));
    assert!(board.ended(SCAN_PHASE).unwrap().failure.is_some());
}

#[test]
fn a_container_without_a_catalog_fails() {
    let (ended, board, _phases) = container(("LIBRARY_CATALOG_DATABASE", ""));
    assert!(ended.unwrap_err().starts_with("the scan job failed: "));
    assert!(board.ended(SCAN_PHASE).unwrap().failure.is_some());
}

#[test]
fn a_repository_of_franchises_has_its_rows() {
    let job = Job::new();
    let root = job.held.root.path().join("volume/franchises");
    for name in ["Kestrel Saga", "Merlin Saga"] {
        fs::create_dir_all(root.join(name)).unwrap();
        let file = format!("{{name: {name}, order: [{{movie: tmdb:1}}]}}\n");
        fs::write(root.join(name).join("franchise.yaml"), file).unwrap();
    }

    job.phase("franchises", &[]).unwrap();
    assert_eq!(job.held.rows("franchises").len(), 2);

    fs::remove_dir_all(root.join("Merlin Saga")).unwrap();
    job.phase("franchises", &[]).unwrap();
    assert_eq!(job.held.rows("franchises").len(), 1);

    // A file that can't be read keeps every row.
    let file = root.join("Kestrel Saga/franchise.yaml");
    fs::remove_file(&file).unwrap();
    fs::create_dir(&file).unwrap();
    assert!(job.phase("franchises", &[]).is_err());
    assert_eq!(job.held.rows("franchises").len(), 1);
}
