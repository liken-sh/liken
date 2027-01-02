use serde_json::json;
use sqlite_clienttest::Database;

use super::*;
use crate::ending::{EndNow, Ending};

const SCHEMA: &str = include_str!("../../../testdata/databases/catalog.sql");
const LIBRARY: &str = "house/films";

/// Three films, of which the last has no row that says what it is.
const ROWS_OF_THREE: &str = r#"
INSERT INTO files (library, path, type, role, size_bytes, modified, dialogue) VALUES
  ('house/films', 'Kestrel (1984)/a.mkv', 'video', 'primary', 10, 100, '{"b": 1.5, "a": [2]}'),
  ('house/films', 'Kestrel (1984)/b.jpg', 'image', 'poster', 11, 101, ''),
  ('house/films', 'Kestrel (1984) Extras/c.mkv', 'video', 'primary', 12, 102, 'no json'),
  ('house/films', 'Merlin/d.mkv', 'video', 'primary', 13, 103, ''),
  ('other/films', 'Merlin/e.mkv', 'video', 'primary', 14, 104, '');
INSERT INTO file_items (library, path, item) VALUES
  ('house/films', 'Kestrel (1984)/a.mkv', 'movie:tmdb:2'),
  ('house/films', 'Kestrel (1984)/a.mkv', 'movie:tmdb:1'),
  ('house/films', 'Kestrel (1984) Extras/c.mkv', 'movie:tmdb:3');
INSERT INTO streams (library, path, ordinal, kind) VALUES
  ('house/films', 'Kestrel (1984)/a.mkv', 1, 'audio'),
  ('house/films', 'Kestrel (1984)/a.mkv', 0, 'video');
"#;

struct Notes {
    database: Database,
    folder: tempfile::TempDir,
    catalog: Catalog,
    board: Board,
    _end: EndNow,
}

fn notes() -> Notes {
    let database = Database::new(SCHEMA);
    database.connect().execute_batch(ROWS_OF_THREE).unwrap();
    let folder = tempfile::tempdir().unwrap();
    let (ending, end) = Ending::by_hand().unwrap();
    Notes {
        catalog: Catalog::open(database.dir(), None, &ending).unwrap(),
        _end: end,
        board: Board::new(folder.path()),
        database,
        folder,
    }
}

#[test]
fn a_walk_of_the_whole_library_notes_the_videos_alone() {
    let notes = notes();
    write_videos(&notes.board, &notes.catalog, LIBRARY, &[]).unwrap();
    let written = std::fs::read_to_string(notes.folder.path().join(VIDEOS)).unwrap();
    assert_eq!(
        written,
        r#"{"Kestrel (1984) Extras/c.mkv":{"size":12,"modified":102,"items":["movie:tmdb:3"]},"Kestrel (1984)/a.mkv":{"size":10,"modified":100,"items":["movie:tmdb:1","movie:tmdb:2"]},"Merlin/d.mkv":{"size":13,"modified":103}}"#
    );
    assert!(read::<Json>(&notes.board, ROWS).unwrap().is_none());
    let back: BTreeMap<String, Video> = read(&notes.board, VIDEOS).unwrap().unwrap();
    assert_eq!(back, videos(&notes.catalog, LIBRARY).unwrap());
}

#[test]
fn a_video_with_a_name_that_is_not_text_is_left_out() {
    let notes = notes();
    let before = videos(&notes.catalog, LIBRARY).unwrap();
    let bad = "INSERT INTO files (library, path, type) \
         VALUES ('house/films', CAST(x'436166E92E6D6B76' AS TEXT), 'video')";
    notes.database.connect().execute_batch(bad).unwrap();
    assert_eq!(videos(&notes.catalog, LIBRARY).unwrap(), before);
}

#[test]
fn a_rescan_notes_the_rows_of_the_videos_in_its_folders() {
    let notes = notes();
    let folders = ["Kestrel (1984)".to_owned(), "Gone".to_owned()];
    write_videos(&notes.board, &notes.catalog, LIBRARY, &folders).unwrap();
    let rows: BTreeMap<String, FileRows> = read(&notes.board, ROWS).unwrap().unwrap();
    assert_eq!(rows.keys().collect::<Vec<_>>(), ["Kestrel (1984)/a.mkv"]);
    let film = &rows["Kestrel (1984)/a.mkv"];
    assert_eq!(film.row["dialogue"], json!({"b": 1.5, "a": [2]}));
    let streams: Vec<_> = film
        .streams
        .iter()
        .flatten()
        .map(|stream| &stream["kind"])
        .collect();
    assert_eq!(streams, ["video", "audio"]);
    assert_eq!(film.marks.as_deref(), Some(&[][..]));
}

#[test]
fn the_rows_of_a_file_hold_their_json_as_what_it_is() {
    let notes = notes();
    let of = |path: &str| {
        let read = |connection: &Connection| rows_of_a_file(connection, LIBRARY, path);
        notes.catalog.read(read).unwrap()
    };
    let broken = of("Kestrel (1984) Extras/c.mkv").unwrap();
    assert_eq!(broken.row["dialogue"], json!("no json"));
    assert_eq!(of("Merlin/e.mkv"), None);
}

#[test]
fn what_the_walk_found_to_remove_is_relative_to_the_root() {
    let notes = notes();
    let (log, lines) = Log::in_memory();
    let root = Path::new("/library");
    write_partials(&notes.board, root, &[], &log);
    write_orphans(&notes.board, root, &[], &[], &log);
    write_scope(&notes.board, false, &log);
    assert_eq!(std::fs::read_dir(notes.folder.path()).unwrap().count(), 1);

    let orphan = Orphan {
        title: "Merlin".to_owned(),
        entry: "d.trickplay".to_owned(),
        kind: OrphanKind::named("tiles").unwrap(),
    };
    write_partials(
        &notes.board,
        root,
        &["/library/Merlin/.liken/a".into()],
        &log,
    );
    write_orphans(
        &notes.board,
        root,
        &[orphan],
        &["/library/Merlin/b".into()],
        &log,
    );
    write_scope(&notes.board, true, &log);
    let text = |name| std::fs::read_to_string(notes.folder.path().join(name)).unwrap();
    assert_eq!(text(PARTIALS), r#"["Merlin/.liken/a"]"#);
    assert_eq!(
        text(ORPHANS),
        r#"{"outputs":[{"title":"Merlin","entry":"d.trickplay","kind":"tiles"}],"temporaries":["Merlin/b"]}"#
    );
    assert_eq!(text(SCOPE), FULL);
    let left: Left = read(&notes.board, ORPHANS).unwrap().unwrap();
    assert!(
        left.outputs
            .into_iter()
            .all(|output| output.orphan().is_some())
    );
    let unknown = Output {
        kind: "other".to_owned(),
        ..Output::default()
    };
    assert!(unknown.orphan().is_none());
    assert!(lines.take().is_empty());
}

#[test]
fn a_volume_that_is_gone_is_told() {
    let mut notes = notes();
    notes.board = Board::new(notes.folder.path().join("gone"));
    let (log, lines) = Log::in_memory();
    let root = Path::new("/library");
    write_partials(&notes.board, root, &["/library/a".into()], &log);
    write_orphans(&notes.board, root, &[], &["/library/a".into()], &log);
    write_scope(&notes.board, true, &log);
    assert_eq!(lines.take().len(), 3);
    assert!(write_videos(&notes.board, &notes.catalog, LIBRARY, &[]).is_err());
}

#[test]
fn a_note_that_is_cut_off_is_an_error() {
    let notes = notes();
    std::fs::write(notes.folder.path().join(VIDEOS), "{").unwrap();
    let error = read::<Json>(&notes.board, VIDEOS).unwrap_err();
    assert!(
        error.starts_with("reading the note videos-before.json: "),
        "{error}"
    );
}
