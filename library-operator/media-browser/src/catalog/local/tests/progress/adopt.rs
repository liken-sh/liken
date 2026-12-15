// A copy of the plays read on one source and adopted by another over the
// same pair of files, the way the reader thread hands a touch's read to the
// browser's source. The copy is taken only while the adopting source's
// files stand where they stood when it asked.

use super::*;

// The show with two episodes held, one play of the first by the room, and
// two sources over the same files: the browser's and the reader's.
fn two_sources(dir: &TempDir) -> (PathBuf, LocalCatalog, LocalCatalog) {
    let catalog = fixture(dir);
    let store = progress_fixture(dir);
    a_show(&catalog);
    insert_episode(&catalog, SHOWS, "episode:1:1", SHOW, 1, 1);
    insert_episode(&catalog, SHOWS, "episode:1:2", SHOW, 1, 2);
    show_play(&store, "s01e01", (660, 1320, 10), (1, 1));
    let browser = source_over(&catalog, store.clone());
    let reader = source_over(&catalog, store.clone());
    (store, browser, reader)
}

fn share(source: &mut dyn Source) -> Option<f32> {
    let people = names(&["first"]);
    source
        .series_reach(&people)
        .get(&(SHOWS.to_string(), SHOW.to_string()))
        .and_then(|reach| reach.shared(&people))
}

fn finish_the_first_episode(store: &Path) {
    Connection::open(store)
        .unwrap()
        .execute("UPDATE plays SET position = 1320 WHERE play = 's01e01'", ())
        .unwrap();
}

#[test]
fn a_copy_read_after_the_ask_is_adopted_and_answers_the_next_read() {
    let dir = TempDir::new().unwrap();
    let (store, mut browser, mut reader) = two_sources(&dir);
    assert_eq!(share(&mut browser), Some(0.25));
    finish_the_first_episode(&store);

    let at = browser.versions().unwrap();
    let copy = reader.read_plays(&names(&["first"])).unwrap();

    assert!(browser.adopt_plays(copy, at));
    assert_eq!(share(&mut browser), Some(0.5));
}

// A write between the ask and the landing can be any play, of anyone in
// any room, so the copy may miss it and is refused.
#[test]
fn a_write_for_someone_else_after_the_ask_refuses_the_copy() {
    let dir = TempDir::new().unwrap();
    let (store, mut browser, mut reader) = two_sources(&dir);
    let at = browser.versions().unwrap();
    let copy = reader.read_plays(&names(&["first"])).unwrap();

    insert_play(
        &store,
        "other",
        &[SHOW_ALIAS],
        &["someone-else"],
        (5, 1320, 30),
        (1, 2),
    );

    assert!(!browser.adopt_plays(copy, at));
}

// A read that fails answers no copy, so the browser never adopts the
// answer of an earlier read as current.
#[test]
fn a_failed_read_answers_no_copy() {
    let dir = TempDir::new().unwrap();
    let (store, _, mut reader) = two_sources(&dir);
    assert!(reader.read_plays(&names(&["first"])).is_some());

    Connection::open(&store)
        .unwrap()
        .execute_batch("DROP TABLE play_people")
        .unwrap();

    assert!(reader.read_plays(&names(&["first"])).is_none());
}
