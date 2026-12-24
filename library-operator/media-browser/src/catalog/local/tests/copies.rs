// The counts of this screen's two copies, from the totals the browser hands
// over to the answer it takes.

use std::sync::Mutex;
use std::sync::mpsc::channel;
use std::time::Duration;

use super::progress::PROGRESS_SCHEMA;
use super::*;
use crate::catalog::copy::{Rows, Store};

const PATIENCE: Duration = Duration::from_secs(5);

// The share that one count of this store answers, for a store of one row
// against these totals.
fn share(source: &mut LocalCatalog, store: Store, totals: Rows) -> Option<f64> {
    let (sender, woken) = channel();
    let sender = Mutex::new(sender);
    source.wake_by(Arc::new(move || {
        let _ = sender.lock().unwrap().send(());
    }));
    source.expect(store, Some(totals));
    woken
        .recv_timeout(PATIENCE)
        .expect("the count wakes the loop");
    let counted = source.counted();
    assert!(source.counted().is_empty(), "a count is answered once");
    let [(of, compared)] = counted.as_slice() else {
        panic!("one store was counted, and {} answered", counted.len());
    };
    assert_eq!(*of, store);
    compared.share()
}

#[test]
fn each_store_is_counted_in_its_own_file() {
    let dir = TempDir::new().unwrap();
    let catalog = fixture(&dir);
    insert_movie(
        &catalog,
        "default/films",
        "movie:tmdb:7001",
        "The Lantern",
        "lantern",
    );
    let progress = dir.path().join("progress.db");
    let schema = fs::read_to_string(PROGRESS_SCHEMA).unwrap();
    let connection = Connection::open(&progress).unwrap();
    connection.execute_batch(&schema).unwrap();
    connection
        .execute("INSERT INTO plays (play) VALUES ('one')", [])
        .unwrap();
    let mut source = LocalCatalog::new(&catalog, NO_AGENT).with_progress(progress, NO_AGENT);
    source.yield_to_film(false);

    let films = Rows::from([("movies".into(), 4)]);
    let plays = Rows::from([("plays".into(), 2)]);

    assert_eq!(share(&mut source, Store::Catalog, films), Some(0.25));
    assert_eq!(share(&mut source, Store::Progress, plays), Some(0.5));
}

// A run with no progress store, and a store whose totals were never known,
// start no thread.
#[test]
fn a_store_with_nothing_to_count_starts_no_thread() {
    let dir = TempDir::new().unwrap();
    let mut source = LocalCatalog::new(fixture(&dir), NO_AGENT);

    source.expect(Store::Catalog, None);
    source.expect(Store::Progress, Some(Rows::from([("plays".into(), 2)])));

    assert!(source.counters.is_empty());
}
