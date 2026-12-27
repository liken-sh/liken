use std::collections::HashMap;
use std::sync::{Arc, mpsc};
use std::time::Duration;

use image::{Rgb, RgbImage};
use tempfile::TempDir;

use super::super::Shape;
use super::*;

const DEADLINE: Duration = Duration::from_secs(10);

fn store(source: &TempDir, cache: Option<PathBuf>) -> (Store, mpsc::Receiver<()>) {
    store_with_budget(source, cache, None)
}

fn store_with_budget(
    source: &TempDir,
    cache: Option<PathBuf>,
    budget: Option<usize>,
) -> (Store, mpsc::Receiver<()>) {
    let roots = HashMap::from([("movies".to_owned(), source.path().to_path_buf())]);
    let (sender, receiver) = mpsc::channel();
    let waker: Waker = Arc::new(move || {
        let _ = sender.send(());
    });
    (
        Store::initialize(roots, 1 << 20, waker, 1, cache, budget),
        receiver,
    )
}

fn request(store: &mut Store, receiver: &mpsc::Receiver<()>, art: &str) {
    assert!(store.scaled("movies", art, 16, 24, Fit::Cover).is_none());
    receiver.recv_timeout(DEADLINE).unwrap();
}

fn write_source(dir: &TempDir) {
    RgbImage::from_pixel(32, 48, Rgb([30, 80, 140]))
        .save(dir.path().join("poster.jpg"))
        .unwrap();
}

#[test]
fn a_source_decode_counts_once_and_a_memory_hit_does_not_count() {
    let source = TempDir::new().unwrap();
    write_source(&source);
    let (mut store, receiver) = store(&source, None);
    request(&mut store, &receiver, "poster.jpg");
    assert_eq!(
        store.counts(),
        ArtCounts {
            from_cache: 0,
            from_source: 1,
        }
    );
    assert!(
        store
            .scaled("movies", "poster.jpg", 16, 24, Fit::Cover)
            .is_some()
    );
    assert_eq!(store.counts().from_source, 1);
}

#[test]
fn a_failed_source_read_counts_as_source_io() {
    let source = TempDir::new().unwrap();
    let (mut store, receiver) = store(&source, None);
    request(&mut store, &receiver, "missing.jpg");
    assert_eq!(
        store.counts(),
        ArtCounts {
            from_cache: 0,
            from_source: 1,
        }
    );
    assert!(
        store
            .scaled("movies", "missing.jpg", 16, 24, Fit::Cover)
            .is_none()
    );
    assert_eq!(store.counts().from_source, 1);
}

#[test]
fn a_budget_the_run_states_bounds_what_the_disk_cache_keeps() {
    let source = TempDir::new().unwrap();
    let cache = TempDir::new().unwrap();
    write_source(&source);
    let (mut first, receiver) =
        store_with_budget(&source, Some(cache.path().to_path_buf()), Some(1));
    request(&mut first, &receiver, "poster.jpg");
    drop(first);

    let (mut second, receiver) = store(&source, Some(cache.path().to_path_buf()));
    request(&mut second, &receiver, "poster.jpg");
    assert_eq!(
        second.counts(),
        ArtCounts {
            from_cache: 0,
            from_source: 1,
        }
    );
}

#[test]
fn a_restart_uses_the_last_known_art_only_when_the_source_is_missing() {
    let source = TempDir::new().unwrap();
    let cache = TempDir::new().unwrap();
    write_source(&source);
    let (mut first, receiver) = store(&source, Some(cache.path().to_path_buf()));
    request(&mut first, &receiver, "poster.jpg");
    assert_eq!(first.counts().from_source, 1);
    drop(first);
    std::fs::remove_file(source.path().join("poster.jpg")).unwrap();

    let (mut second, receiver) = store(&source, Some(cache.path().to_path_buf()));
    request(&mut second, &receiver, "poster.jpg");
    assert_eq!(
        second.counts(),
        ArtCounts {
            from_cache: 1,
            from_source: 0,
        }
    );
    assert!(
        second
            .scaled("movies", "poster.jpg", 16, 24, Fit::Cover)
            .is_some()
    );
}

#[test]
fn everything_that_reads_a_large_source_takes_the_page_lane() {
    let cases = [
        (Fit::Cover, 270, 405, false),
        (Fit::Contain, 560, 100, false),
        (Fit::Cover, 1920, 1080, true),
        (Fit::Frame(3), 32, 18, true),
        (Fit::Ground(Shape::Film), 1920, 1080, true),
        (Fit::Ground(Shape::Card), 1728, 432, true),
    ];
    for (fit, width, height, page) in cases {
        assert_eq!(takes_the_page_lane(fit, width, height), page, "{fit:?}");
    }
}

// One worker, held by a poster while a page asks for its ground and then for
// four portraits. The ground lands next, before any portrait.
#[test]
fn the_ground_of_a_page_lands_before_its_portraits() {
    let source = TempDir::new().unwrap();
    write_source(&source);
    let roots = HashMap::from([("movies".to_owned(), source.path().to_path_buf())]);
    let (landed, landings) = mpsc::channel();
    let (go, gate) = mpsc::channel::<()>();
    let gate = std::sync::Mutex::new(gate);
    let waker: Waker = Arc::new(move || {
        let _ = landed.send(());
        let _ = gate.lock().unwrap().recv_timeout(DEADLINE);
    });
    let mut store = Store::with_workers(roots, 1 << 20, waker, 1);
    let ground = Fit::Ground(Shape::Film);
    let mut ask = |width, fit, turn| store.look("movies", "poster.jpg", width, 24, fit, turn);

    ask(8, Fit::Cover, Turn::InTurn);
    landings.recv_timeout(DEADLINE).unwrap();
    ask(64, ground, Turn::First);
    for width in 16..20 {
        ask(width, Fit::Cover, Turn::InTurn);
    }
    go.send(()).unwrap();
    landings.recv_timeout(DEADLINE).unwrap();

    let shown = ask(64, ground, Turn::First);
    let portrait = ask(19, Fit::Cover, Turn::InTurn);
    for _ in 0..8 {
        let _ = go.send(());
    }
    assert!(matches!(shown, Look::Ready(_)));
    assert!(matches!(portrait, Look::Waiting));
}

// The names of the files the disk cache holds, from the top of its volume.
fn stored(cache: &std::path::Path) -> Vec<PathBuf> {
    std::fs::read_dir(cache)
        .unwrap()
        .map(|entry| entry.unwrap().path())
        .flat_map(|path| match path.is_dir() {
            true => stored(&path),
            false => vec![path],
        })
        .collect()
}

// The waker runs on the worker, between the decode and the store.
#[test]
fn a_page_can_be_drawn_before_it_is_stored() {
    let source = TempDir::new().unwrap();
    let cache = TempDir::new().unwrap();
    write_source(&source);
    let (sender, receiver) = mpsc::channel();
    let volume = cache.path().to_path_buf();
    let waker: Waker = Arc::new(move || {
        let _ = sender.send(stored(&volume).len());
    });
    let roots = HashMap::from([("movies".to_owned(), source.path().to_path_buf())]);
    let volume = Some(cache.path().to_path_buf());
    let mut store = Store::initialize(roots, 1 << 20, waker, 1, volume, None);

    let fit = Fit::Ground(Shape::Film);
    assert!(store.scaled("movies", "poster.jpg", 96, 54, fit).is_none());
    assert_eq!(receiver.recv_timeout(DEADLINE).unwrap(), 0);
    assert!(store.scaled("movies", "poster.jpg", 96, 54, fit).is_some());
    drop(store);
    assert_eq!(stored(cache.path()).len(), 1);
}

// A key of a library the store has no root for makes the worker panic. No
// screen can ask for one, so the test puts it in the queue by hand.
#[test]
fn a_panic_in_one_page_is_a_failure_and_the_next_page_still_lands() {
    let source = TempDir::new().unwrap();
    write_source(&source);
    let (mut store, receiver) = store(&source, None);
    let fit = Fit::Ground(Shape::Film);
    let key = Key {
        library: "absent".to_owned(),
        art: "poster.jpg".to_owned(),
        width: 96,
        height: 54,
        fit,
    };
    let (lock, signal) = &*store.shared;
    lock.lock()
        .unwrap()
        .queue
        .request(key.clone(), true, Turn::First);
    signal.notify_one();
    receiver.recv_timeout(DEADLINE).unwrap();
    assert!(matches!(
        lock.lock().unwrap().cache.get(&key),
        Some(Decoded::Failed)
    ));

    assert!(store.scaled("movies", "poster.jpg", 96, 54, fit).is_none());
    receiver.recv_timeout(DEADLINE).unwrap();
    assert!(store.scaled("movies", "poster.jpg", 96, 54, fit).is_some());
}
