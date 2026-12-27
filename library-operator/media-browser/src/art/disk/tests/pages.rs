// Composed pages and posters in one cache. A page at 4K is as large as
// hundreds of posters, so each kind has a part of the budget of its own.

use std::fs::{self, File, FileTimes};
use std::path::{Path, PathBuf};
use std::time::{Duration, UNIX_EPOCH};

use tempfile::TempDir;

use super::super::*;
use super::{entry, key, resolve, write_rgb};
use crate::art::{Fit, Shape};

const PAGE: Fit = Fit::Ground(Shape::Film);
const POSTER: Fit = Fit::Cover;

// A budget of 400 bytes is 100 for the pages and 300 for the rest.
const BUDGET: usize = 400;

fn made(name: &str) -> Key {
    let fit = match name.starts_with("page") {
        true => PAGE,
        false => POSTER,
    };
    key(name, 64, 36, fit)
}

// The file's time, in seconds from an old date, so the order is exact.
fn age(path: &Path, second: u64) {
    let time = UNIX_EPOCH + Duration::from_secs(second);
    File::options()
        .write(true)
        .open(path)
        .unwrap()
        .set_times(FileTimes::new().set_modified(time))
        .unwrap();
}

struct Shelf {
    dir: TempDir,
}

impl Shelf {
    // A cache directory with these entries in it, written in this order.
    fn holding(entries: &[(&str, usize)]) -> Self {
        let shelf = Self {
            dir: TempDir::new().unwrap(),
        };
        for (second, (name, bytes)) in (1..).zip(entries) {
            let path = shelf.entry(name);
            fs::create_dir_all(path.parent().unwrap()).unwrap();
            fs::write(&path, vec![0; *bytes]).unwrap();
            age(&path, second);
        }
        shelf
    }

    fn root(&self) -> PathBuf {
        self.dir.path().join("cache")
    }

    fn entry(&self, name: &str) -> PathBuf {
        entry(&self.root(), &made(name))
    }

    fn open(&self) -> DiskCache {
        DiskCache::with_budget(self.root(), BUDGET)
    }

    fn write(&self, cache: &DiskCache, name: &str, bytes: usize) {
        let state = cache.state.as_ref().unwrap();
        state.publish(&made(name), &vec![0; bytes]).unwrap();
    }

    fn keeps<'a>(&self, names: &[&'a str]) -> Vec<&'a str> {
        let kept = names.iter().filter(|name| self.entry(name).exists());
        kept.copied().collect()
    }
}

#[test]
fn a_page_over_the_share_removes_the_oldest_page_and_no_poster() {
    let shelf = Shelf::holding(&[
        ("a.jpg", 100),
        ("b.jpg", 100),
        ("c.jpg", 100),
        ("page-a", 50),
        ("page-b", 50),
    ]);
    shelf.write(&shelf.open(), "page-c", 50);
    assert_eq!(
        shelf.keeps(&["a.jpg", "b.jpg", "c.jpg", "page-a", "page-b", "page-c"]),
        ["a.jpg", "b.jpg", "c.jpg", "page-b", "page-c"]
    );
}

#[test]
fn a_poster_over_the_rest_removes_the_oldest_poster_and_no_page() {
    let shelf = Shelf::holding(&[
        ("page-a", 50),
        ("page-b", 50),
        ("a.jpg", 100),
        ("b.jpg", 100),
        ("c.jpg", 100),
    ]);
    shelf.write(&shelf.open(), "d.jpg", 100);
    assert_eq!(
        shelf.keeps(&["page-a", "page-b", "a.jpg", "b.jpg", "c.jpg", "d.jpg"]),
        ["page-a", "page-b", "b.jpg", "c.jpg", "d.jpg"]
    );
}

#[test]
fn a_restart_still_knows_the_pages_from_the_posters() {
    let shelf = Shelf::holding(&[
        ("a.jpg", 100),
        ("page-a", 50),
        ("b.jpg", 100),
        ("page-b", 50),
        ("c.jpg", 100),
        ("page-c", 50),
    ]);
    shelf.open();
    assert_eq!(
        shelf.keeps(&["a.jpg", "b.jpg", "c.jpg", "page-a", "page-b", "page-c"]),
        ["a.jpg", "b.jpg", "c.jpg", "page-b", "page-c"]
    );
}

// An older release named every entry by the hex of its key alone.
#[test]
fn a_poster_an_older_release_stored_is_still_a_hit() {
    let shelf = Shelf::holding(&[]);
    let source = shelf.dir.path().join("a.jpg");
    write_rgb(&source, 64, 36, [30, 80, 140]);
    let key = made("a.jpg");
    let stamp = source_stamp(&source).unwrap().unwrap();
    let art = crate::art::decode::decode_art(&source, 64, 36, POSTER).unwrap();
    let hex: String = key
        .digest()
        .unwrap()
        .iter()
        .map(|byte| format!("{byte:02x}"))
        .collect();
    let shard = shelf.root().join("v1").join(&hex[..2]);
    fs::create_dir_all(&shard).unwrap();
    fs::write(
        shard.join(&hex[2..]),
        format::encode(&key, stamp, &art).unwrap(),
    )
    .unwrap();

    let cache = DiskCache::new(shelf.root());
    assert!(matches!(resolve(&cache, &key, &source), Result::Cache(_)));
}

// A person who comes back to a title has its page again, however long ago it
// was composed.
#[test]
fn the_page_read_longest_ago_leaves_before_the_one_written_longest_ago() {
    let shelf = Shelf::holding(&[]);
    let names = ["page-a", "page-b", "page-c"];
    for name in names {
        write_rgb(
            &shelf.dir.path().join(name).with_extension("png"),
            64,
            36,
            [30, 80, 140],
        );
    }
    let ask = |cache: &DiskCache, name: &str| {
        let source = shelf.dir.path().join(name).with_extension("png");
        resolve(cache, &made(name), &source)
    };
    let first = DiskCache::new(shelf.root());
    ask(&first, "page-a");
    ask(&first, "page-b");
    age(&shelf.entry("page-a"), 1);
    age(&shelf.entry("page-b"), 2);
    let page = shelf.entry("page-a").metadata().unwrap().len() as usize;

    // The read and the write are in two runs, so the mark outlives a restart.
    let room = || DiskCache::with_budget(shelf.root(), page * 2 * 4 + 8);
    assert!(matches!(ask(&room(), "page-a"), Result::Cache(_)));
    ask(&room(), "page-c");

    assert_eq!(shelf.keeps(&names), ["page-a", "page-c"]);
}
