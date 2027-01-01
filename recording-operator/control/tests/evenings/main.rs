//! Plays recorded evenings of a studio to control: what the API server had, what the programs
//! and the mixers answered, and which keys somebody pressed. The recording is of the control in
//! Go, together with the operator. This one has to write the same objects at the same time, and
//! show the same lines (`testdata/README.md`).

mod judge;
mod operator;
mod room;
mod tape;

use std::fs::{File, read_to_string};
use std::io::{BufReader, Read};
use std::path::Path;
use std::sync::Mutex;
use std::thread::{available_parallelism, scope};

use flate2::read::GzDecoder;

/// Plays evenings beside each other, and returns the names of those that differ. `next` has
/// the name and the lines of one.
fn play(next: impl Iterator<Item = (String, String)> + Send) -> Vec<String> {
    let (next, differ) = (Mutex::new(next), Mutex::new(vec![]));
    let work = || {
        loop {
            let Some((name, lines)) = next.lock().unwrap().next() else {
                return;
            };
            let faults = room::play(&tape::read(&lines));
            if !faults.is_empty() {
                println!("== {name}\n{}", faults.join("\n"));
                differ.lock().unwrap().push(name);
            }
        }
    };
    scope(|all| {
        for _ in 0..available_parallelism().unwrap().get() {
            all.spawn(work);
        }
    });
    let mut differ = differ.into_inner().unwrap();
    differ.sort();
    differ
}

/// Returns the name and the lines of each evening in the repository.
fn evenings() -> Vec<(String, String)> {
    let packed = File::open("testdata/evenings.jsonl.gz").unwrap();
    let mut lines = String::new();
    GzDecoder::new(BufReader::new(packed))
        .read_to_string(&mut lines)
        .unwrap();
    lines
        .split("{\"evening\": \"")
        .skip(1)
        .map(|evening| evening.split_once("\"}\n").unwrap())
        .map(|(name, lines)| (name.to_owned(), lines.to_owned()))
        .collect()
}

/// At its end somebody teaches a loop, which was another thing in Go. The tests of the operator
/// still have its writes (`operator.rs`).
const TEACHES_AS_IN_GO: &str = "TestRecordEvenings__a-loop-1";

#[test]
fn control_does_what_it_did() {
    let mut evenings = evenings();
    evenings.retain(|(name, _)| name != TEACHES_AS_IN_GO);
    assert_eq!(play(evenings.into_iter()), Vec::<String>::new());
}

/// Plays every evening of a folder, for more evenings than the repository has:
/// `EVENINGS=<folder> EVENING=<part of a name> cargo test --test evenings -- --ignored`.
#[test]
#[ignore = "needs a folder"]
fn every_evening_of_a_folder() {
    let folder = std::env::var("EVENINGS").expect("EVENINGS names a folder");
    let part = std::env::var("EVENING").unwrap_or_default();
    let mut files: Vec<_> = Path::new(&folder)
        .read_dir()
        .unwrap()
        .map(|entry| entry.unwrap().path())
        .filter(|path| path.to_string_lossy().contains(&part))
        .collect();
    files.sort();
    let count = files.len();
    let evenings = files.iter().map(|path| {
        let name = path.file_stem().unwrap().to_string_lossy();
        (name.into_owned(), read_to_string(path).unwrap())
    });
    let differ = play(evenings);
    println!("{} of {count} evenings differ", differ.len());
    assert_eq!(differ, Vec::<String>::new());
}
