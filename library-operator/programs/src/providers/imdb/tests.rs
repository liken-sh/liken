use std::collections::VecDeque;
use std::fs::{self, File};
use std::io::{Cursor, Write};
use std::path::Path;
use std::time::UNIX_EPOCH;

use flate2::Compression;
use flate2::write::GzEncoder;
use rustix::fs::{FlockOperation, flock};
use serde::Deserialize;
use tempfile::TempDir;

use super::*;
use crate::catalog::days;
use crate::log::Lines;

#[derive(Deserialize)]
struct Recorded {
    name: String,
    /// In base64.
    file: String,
    first: Option<Vec<String>>,
    failed: bool,
}

fn from_base64(text: &str) -> Vec<u8> {
    let (mut bytes, mut held, mut bits) = (Vec::new(), 0u32, 0);
    for character in text.bytes() {
        let value = match character {
            b'A'..=b'Z' => character - b'A',
            b'a'..=b'z' => character - b'a' + 26,
            b'0'..=b'9' => character - b'0' + 52,
            b'+' => 62,
            b'/' => 63,
            _ => continue,
        };
        held = held << 6 | u32::from(value);
        bits += 6;
        if bits >= 8 {
            bits -= 8;
            bytes.push((held >> bits) as u8);
        }
    }
    bytes
}

#[test]
fn a_file_is_complete_or_an_error() {
    let recorded: Vec<Recorded> =
        serde_json::from_str(include_str!("../../../testdata/imdb/files.json")).unwrap();
    for one in recorded {
        let mut first = Vec::new();
        let file = from_base64(&one.file);
        let read = unpacked(Cursor::new(file), &mut |row| {
            first.push(row.text(0).into_owned())
        });
        assert_eq!(read.is_err(), one.failed, "{}", one.name);
        if !one.failed {
            assert_eq!(first, one.first.unwrap_or_default(), "{}", one.name);
        }
    }
}

const TAG: &str = "\"one\"";
const CHANGED: &str = "Sat, 02 Jan 2027 05:10:11 GMT";

fn packed(text: &str) -> Vec<u8> {
    let mut file = GzEncoder::new(Vec::new(), Compression::default());
    file.write_all(text.as_bytes()).unwrap();
    file.finish().unwrap()
}

/// An answer of IMDb with its tag.
fn whole(tag: &str, text: &str) -> Response {
    let body = packed(text);
    let header = |name: &str, value: String| (name.to_owned(), value);
    let headers = vec![
        header("etag", tag.to_owned()),
        header("last-modified", CHANGED.to_owned()),
        header("content-length", body.len().to_string()),
    ];
    Response {
        status: 200,
        headers,
        body: Box::new(Cursor::new(body)),
    }
}

fn status(status: u16) -> Response {
    Response {
        status,
        headers: Vec::new(),
        body: Box::new(Cursor::new(Vec::new())),
    }
}

/// IMDb with a list of answers, and a cache in a temporary directory.
struct Server {
    datasets: Datasets,
    cache: TempDir,
    clock: Clock,
    lines: Lines,
    /// The path of each request, and the tag that it had.
    asked: Arc<Mutex<Vec<String>>>,
    _end: crate::ending::EndNow,
}

fn server(cached: bool, answers: Vec<Response>) -> Server {
    let (ending, end) = Ending::by_hand().unwrap();
    let clock = Clock::by_hand(UNIX_EPOCH + Duration::from_secs(1_800_000_000));
    let (log, lines) = Log::in_memory();
    let asked = Arc::new(Mutex::new(Vec::new()));
    let (answers, requests) = (Mutex::new(VecDeque::from(answers)), asked.clone());
    let transport = move |request: &Request| {
        assert!(request.long_body);
        let path = request.address.strip_prefix("http://imdb.test").unwrap();
        let tag = request
            .headers
            .iter()
            .find(|(name, _)| *name == "if-none-match");
        requests
            .lock()
            .unwrap()
            .push(format!("{path} {}", tag.map_or("", |(_, tag)| tag)));
        answers
            .lock()
            .unwrap()
            .pop_front()
            .ok_or("no answer is left".to_owned())
    };
    let access = Access {
        transport: Arc::new(transport),
        clock: clock.clone(),
        ending,
        counted: Arc::new(|_| ()),
    };
    let cache = tempfile::tempdir().unwrap();
    let directory = if cached {
        cache.path().to_str().unwrap()
    } else {
        ""
    };
    let datasets = Datasets::new(
        &access,
        "http://imdb.test/",
        directory,
        Volume::new("library-nfo"),
        log,
    );
    Server {
        datasets,
        cache,
        clock,
        lines,
        asked,
        _end: end,
    }
}

const TEXT: &str = "tconst\trating\ntt1\t7.5\ntt2\t\\N\n";

impl Server {
    fn read(&self) -> Result<(Vec<String>, Option<i64>), String> {
        let mut rows = Vec::new();
        let changed = self.datasets.read(TITLE_RATINGS, &mut |row| {
            rows.push(row.text(0).into_owned())
        })?;
        Ok((rows, changed.map(days::seconds)))
    }

    fn files(&self) -> Vec<String> {
        let Ok(files) = fs::read_dir(self.cache.path().join(TITLE_RATINGS)) else {
            return Vec::new();
        };
        let mut names: Vec<String> = files
            .map(|file| file.unwrap().file_name().into_string().unwrap())
            .collect();
        names.sort();
        names
    }

    fn record(&self) -> String {
        fs::read_to_string(self.cache.path().join("title.ratings/current.json")).unwrap()
    }
}

/// The name of the copy with the tag `"one"`, as an earlier release made it too.
fn copy_of(tag: &str) -> String {
    format!(
        "{}.tsv.gz",
        &crate::opaque::hexadecimal(&<sha2::Sha256 as sha2::Digest>::digest(tag))[..16]
    )
}

const TIME: Option<i64> = Some(1_798_866_611);

fn rows(names: &[&str]) -> Result<(Vec<String>, Option<i64>), String> {
    Ok((names.iter().map(ToString::to_string).collect(), TIME))
}

#[test]
fn without_a_cache_every_read_is_a_request() {
    let server = server(false, vec![whole(TAG, TEXT), whole(TAG, TEXT)]);
    assert_eq!(server.read(), rows(&["tt1", "tt2"]));
    assert_eq!(server.read(), rows(&["tt1", "tt2"]));
    assert_eq!(
        *server.asked.lock().unwrap(),
        ["/title.ratings.tsv.gz ", "/title.ratings.tsv.gz "]
    );
    assert_eq!(server.clock.waited(), [BLOCK.pace]);
    assert!(server.files().is_empty());
}

#[test]
fn a_copy_is_read_again_until_imdb_has_another_file() {
    let server = server(
        true,
        vec![
            whole(TAG, TEXT),
            status(304),
            whole("\"two\"", "tconst\ntt3\n"),
        ],
    );
    assert_eq!(server.read(), rows(&["tt1", "tt2"]));
    assert_eq!(server.files(), [copy_of(TAG), "current.json".to_owned()]);
    let size = packed(TEXT).len();
    assert_eq!(
        server.record(),
        format!(
            "{{\"etag\":\"\\\"one\\\"\",\"lastModified\":\"2027-01-02T05:10:11Z\",\"size\":{size},\
             \"downloaded\":\"2027-01-15T08:00:00Z\"}}"
        )
    );
    assert_eq!(server.read(), rows(&["tt1", "tt2"]));
    assert_eq!(
        server.lines.take(),
        [
            "library.liken.sh: IMDb answered 304 for title.ratings, so this run reads the cached copy"
        ]
    );
    assert_eq!(server.read(), rows(&["tt3"]));
    assert_eq!(server.files(), {
        let mut files = vec![copy_of("\"two\""), "current.json".to_owned()];
        files.sort();
        files
    });
    let asked = [
        "/title.ratings.tsv.gz ",
        "/title.ratings.tsv.gz \"one\"",
        "/title.ratings.tsv.gz \"one\"",
    ];
    assert_eq!(*server.asked.lock().unwrap(), asked);
}

#[test]
fn a_record_that_cannot_be_used_asks_for_the_whole_file() {
    for record in [
        "",
        "{}",
        "{\"etag\":\"\\\"gone\\\"\",\"lastModified\":\"2027-01-02T05:10:11Z\"}",
    ] {
        let server = server(true, vec![whole(TAG, TEXT)]);
        fs::create_dir(server.cache.path().join(TITLE_RATINGS)).unwrap();
        fs::write(
            server.cache.path().join("title.ratings/current.json"),
            record,
        )
        .unwrap();
        assert_eq!(server.read(), rows(&["tt1", "tt2"]));
        assert_eq!(*server.asked.lock().unwrap(), ["/title.ratings.tsv.gz "]);
    }
}

#[test]
fn a_file_that_is_cut_short_leaves_the_copy() {
    let mut short = whole("\"two\"", TEXT);
    short.headers[2].1 = "999999".to_owned();
    let size = packed(TEXT).len();
    let mut cut = packed(TEXT);
    cut.truncate(size - 4);
    let cut = Response {
        body: Box::new(Cursor::new(cut)),
        ..whole("\"two\"", TEXT)
    };
    let server = server(true, vec![whole(TAG, TEXT), short, cut, status(503)]);
    server.read().unwrap();
    let files = server.files();
    let too_short =
        format!("reading title.ratings: IMDb sent {size} of the 999999 bytes of title.ratings");
    assert_eq!(server.read(), Err(too_short));
    assert!(server.read().is_err());
    let refused = "reading title.ratings: IMDb answered 503 for title.ratings";
    assert_eq!(server.read(), Err(refused.to_owned()));
    assert_eq!(server.files(), files);
    assert!(server.record().contains("one"));
}

#[test]
fn a_cache_that_is_not_mounted_costs_the_cache_and_not_the_read() {
    let server = server(true, vec![whole(TAG, TEXT)]);
    let gone = server.cache.path().join("gone");
    let datasets = Datasets {
        cache: Some(gone.clone()),
        ..server.datasets
    };
    let server = Server { datasets, ..server };
    assert_eq!(server.read(), rows(&["tt1", "tt2"]));
    let lines = server.lines.take();
    assert!(lines[0].starts_with("library.liken.sh: could not use the cache of title.ratings, so this run reads it from IMDb: "));
    assert!(!gone.exists());
}

#[test]
fn one_job_at_a_time_uses_the_copy_of_a_file() {
    let server = server(true, vec![whole(TAG, TEXT)]);
    let directory = server.cache.path().join(TITLE_RATINGS);
    fs::create_dir(&directory).unwrap();
    let other = File::open(&directory).unwrap();
    flock(&other, FlockOperation::LockExclusive).unwrap();
    // The other Job never ends, so this one reads the file without the cache.
    assert_eq!(server.read(), rows(&["tt1", "tt2"]));
    assert!(server.clock.running() > Duration::from_secs(30 * 60));
    assert!(server.files().is_empty());
    assert!(server.lines.take()[0].contains("could not use the cache"));
}

#[test]
fn a_read_ends_with_the_container() {
    let (ending, end) = Ending::by_hand().unwrap();
    drop(end);
    let server = server(false, Vec::new());
    let datasets = Datasets {
        ending,
        ..server.datasets
    };
    let read = datasets.rows_of(Cursor::new(packed(TEXT)), &mut |_| ());
    assert_eq!(read, Err("the container was told to stop".to_owned()));
    assert!(!Path::new("title.ratings").exists());
}
