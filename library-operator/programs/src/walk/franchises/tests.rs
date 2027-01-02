use std::collections::BTreeMap;
use std::io::{Cursor, Read};
use std::sync::Mutex;
use std::time::{Duration, UNIX_EPOCH};

use serde::Deserialize;
use serde_json::Value as Json;
use volume::Volume;

use super::*;
use crate::clock::Clock;
use crate::http::{Request, Response};
use crate::log::Log;

/// What the Go program made of a file.
#[derive(Deserialize)]
#[serde(default, rename_all = "camelCase")]
#[derive(Default)]
struct Case {
    file: String,
    held: bool,
    title: String,
    sort_key: String,
    slug: String,
    body: String,
    members: Vec<String>,
    runs: Vec<String>,
    art: Vec<String>,
}

fn write(at: &Path, name: &str, text: &[u8]) {
    let file = at.join(name);
    std::fs::create_dir_all(file.parent().unwrap()).unwrap();
    std::fs::write(file, text).unwrap();
}

/// A number with a point and one without are the same.
fn plain(json: &Json) -> String {
    match json {
        Json::Number(number) => number.as_f64().unwrap().to_string(),
        Json::Array(list) => format!("{:?}", list.iter().map(plain).collect::<Vec<_>>()),
        Json::Object(map) => {
            let map = map.iter().map(|(name, value)| (name, plain(value)));
            format!("{:?}", map.collect::<BTreeMap<_, _>>())
        }
        other => other.to_string(),
    }
}

fn plain_text(text: &str) -> String {
    plain(&serde_json::from_str(text).unwrap())
}

#[test]
fn a_file_gives_the_recorded_rows() {
    let cases: Vec<Case> =
        serde_json::from_str(include_str!("../../../testdata/franchises/files.json")).unwrap();
    assert!(cases.iter().any(|case| case.held) && cases.iter().any(|case| !case.held));
    // The YAML reader of the Go program knew only version 1.1, and refused a file that names 1.2.
    for case in cases
        .into_iter()
        .filter(|case| !case.file.starts_with("%YAML 1.2"))
    {
        let (repository, art) = (tempfile::tempdir().unwrap(), tempfile::tempdir().unwrap());
        let text = case.file.replace('\u{e000}', "\u{1}");
        let mut bytes = text.into_bytes();
        for byte in bytes.iter_mut().filter(|byte| **byte == 1) {
            // The record has this letter for a byte that is no UTF-8.
            *byte = 0xff;
        }
        write(repository.path(), "Example Saga/franchise.yaml", &bytes);
        let found = read(repository.path(), art.path());
        assert!(found.unread.is_empty());
        assert_eq!(
            found.franchises.len(),
            usize::from(case.held),
            "{}",
            case.file
        );
        assert_eq!(found.unidentified.is_empty(), case.held);
        let members: Vec<String> = found
            .members
            .iter()
            .map(|member| {
                format!(
                    "{} {} {} {:?} {:?} {} {} {} {} {}",
                    member.position,
                    member.kind,
                    member.alias,
                    member.title,
                    member.released,
                    member.release_year,
                    i64::from(member.timed),
                    member.time_from,
                    member.time_to,
                    member.universes
                )
            })
            .collect();
        let recorded: Vec<String> = case
            .members
            .iter()
            .map(|member| plain_member(member))
            .collect();
        assert_eq!(members, recorded, "{}", case.file);
        let runs = found.runs.iter();
        let runs: Vec<String> = runs
            .map(|run| format!("{} {} {}", run.position, run.season, run.episode))
            .collect();
        assert_eq!(runs, case.runs, "{}", case.file);
        let Some(row) = found.franchises.first() else {
            continue;
        };
        let header = &row.header;
        assert_eq!(
            (&header.title, &header.sort_key, &header.slug),
            (&case.title, &case.sort_key, &case.slug)
        );
        assert_eq!(
            (
                header.id.as_str(),
                header.path.as_str(),
                header.kind.as_str()
            ),
            ("franchise:name:example-saga", "Example Saga", "franchises")
        );
        let body = crate::catalog::items::json(&row.body);
        // The Go program wrote no body where a number of an era was infinite.
        if case.body.is_empty() {
            assert!([".inf", ".nan"].iter().any(|name| case.file.contains(name)));
            assert!(body.contains("\"eras\":["), "{body}");
        } else {
            assert_eq!(plain_text(&body), plain_text(&case.body), "{}", case.file);
        }
        assert!(header.art.is_empty() && header.arts.is_empty());
        let parsed = Franchise::parse(&bytes).unwrap();
        let links = art::links(&parsed).into_iter();
        let links: Vec<String> = links.map(|(name, link)| format!("{name} {link}")).collect();
        assert_eq!(links, case.art);
    }
}

/// The recorded rows have the texts as Go quotes them, and `<`, `>` and `&` of a list escaped.
fn plain_member(member: &str) -> String {
    let hidden = [("\\u003c", "<"), ("\\u003e", ">"), ("\\u0026", "&")];
    hidden
        .iter()
        .fold(member.to_owned(), |text, (from, to)| text.replace(from, to))
}

#[test]
fn a_folder_without_a_file_and_one_that_is_hidden_are_none() {
    let (repository, art) = (tempfile::tempdir().unwrap(), tempfile::tempdir().unwrap());
    let file = b"name: Kestrel\norder:\n  - movie: tmdb:1101\n";
    write(repository.path(), ".git/franchise.yaml", file);
    write(repository.path(), "docs/index.md", b"");
    write(repository.path(), "Kestrel/franchise.yaml", file);
    for name in ["fanart.jpg", "poster.png", "folder.jpg", "notes.txt"] {
        write(art.path(), &format!("Kestrel/{name}"), b"x");
    }
    let found = read(repository.path(), art.path());
    assert_eq!((found.franchises.len(), found.members.len()), (1, 1));
    assert!(found.unidentified.is_empty() && found.unread.is_empty());
    let header = &found.franchises[0].header;
    assert_eq!(header.art, "Kestrel/poster.png");
    assert_eq!(header.arts, ["Kestrel/poster.png", "Kestrel/fanart.jpg"]);
}

#[test]
fn what_can_not_be_read_is_told_and_not_taken_for_gone() {
    let (repository, art) = (tempfile::tempdir().unwrap(), tempfile::tempdir().unwrap());
    let gone = repository.path().join("gone");
    assert_eq!(read(&gone, art.path()).unread[0].0, gone);

    std::fs::create_dir_all(repository.path().join("Kestrel/franchise.yaml")).unwrap();
    let file = b"name: Merlin\norder:\n  - movie: tmdb:1101\n";
    write(repository.path(), "Merlin/franchise.yaml", file);
    write(art.path(), "Merlin", b"no folder");
    let found = read(repository.path(), art.path());
    let unread: Vec<_> = found.unread.iter().map(|(path, _)| path.clone()).collect();
    assert_eq!(
        unread,
        [
            repository.path().join("Kestrel/franchise.yaml"),
            art.path().join("Merlin")
        ]
    );
    assert_eq!(found.franchises.len(), 1);
}

/// One fetch of the Go program.
#[derive(Deserialize)]
struct Fetched {
    file: String,
    files: Option<BTreeMap<String, String>>,
    answers: Option<BTreeMap<String, [String; 3]>>,
    requests: Option<Vec<String>>,
    after: BTreeMap<String, String>,
    log: Option<Vec<String>>,
    wrote: usize,
}

fn files(at: &Path, below: &str) -> BTreeMap<String, String> {
    let mut all = BTreeMap::new();
    for entry in std::fs::read_dir(at.join(below)).unwrap() {
        let name = entry.unwrap().file_name().into_string().unwrap();
        let path = if below.is_empty() {
            name
        } else {
            format!("{below}/{name}")
        };
        if at.join(&path).is_dir() {
            all.extend(files(at, &path));
        } else {
            all.insert(
                path.clone(),
                std::fs::read_to_string(at.join(&path)).unwrap(),
            );
        }
    }
    all
}

#[test]
fn a_fetch_asks_and_writes_as_recorded() {
    let cases: BTreeMap<String, Fetched> =
        serde_json::from_str(include_str!("../../../testdata/franchises/art.json")).unwrap();
    for (name, case) in cases {
        let (repository, art) = (tempfile::tempdir().unwrap(), tempfile::tempdir().unwrap());
        write(
            repository.path(),
            "Kestrel/franchise.yaml",
            case.file.as_bytes(),
        );
        for (path, text) in case.files.unwrap_or_default() {
            write(art.path(), &format!("Kestrel/{path}"), text.as_bytes());
        }
        let (asked, answers) = (Mutex::new(Vec::new()), case.answers.unwrap_or_default());
        // It goes on to another address as the client does.
        let transport = |request: &Request| {
            let mut path = request
                .address
                .strip_prefix("https://art.test")
                .unwrap()
                .to_owned();
            loop {
                asked
                    .lock()
                    .unwrap()
                    .push((path.clone(), request.headers.clone()));
                let [status, kind, body] = &answers[path.split('?').next().unwrap()];
                match status.split_once(' ') {
                    Some((_, location)) => path = location.to_owned(),
                    None => {
                        return Ok(Response {
                            status: status.parse().unwrap(),
                            headers: vec![("content-type".to_owned(), kind.clone())],
                            body: Box::new(Cursor::new(body.clone())),
                        });
                    }
                }
            }
        };
        let (log, lines) = Log::in_memory();
        let clock = Clock::by_hand(UNIX_EPOCH + Duration::from_secs(946_684_800));
        let wrote = fetch_art(
            repository.path(),
            art.path(),
            &Volume::new("scan-1"),
            &transport,
            &clock,
            &log,
        );
        assert_eq!(wrote, case.wrote, "{name}");
        assert_eq!(files(art.path(), ""), case.after, "{name}");
        let asked: Vec<String> = asked
            .into_inner()
            .unwrap()
            .iter()
            .map(|(path, headers)| format!("GET {path} HTTP/1.1, {}", headers[0].1))
            .collect();
        let recorded: Vec<String> = case
            .requests
            .unwrap_or_default()
            .iter()
            .map(|request| {
                let lines: Vec<&str> = request.lines().collect();
                format!(
                    "{}, {}",
                    lines[0],
                    lines[2].strip_prefix("User-Agent: ").unwrap()
                )
            })
            .collect();
        assert_eq!(asked, recorded, "{name}");
        // The reasons are in other words.
        let start = |line: &str| {
            let line = line.strip_prefix("library.liken.sh: ").unwrap_or(line);
            line.split(": ")
                .next()
                .unwrap()
                .split(" answered ")
                .next()
                .unwrap()
                .to_owned()
        };
        let told: Vec<String> = lines.take().iter().map(|line| start(line)).collect();
        let recorded: Vec<String> = case
            .log
            .unwrap_or_default()
            .iter()
            .map(|line| start(line))
            .collect();
        assert_eq!(told.len(), recorded.len(), "{name}: {told:?} {recorded:?}");
    }
}

#[test]
fn a_fetch_that_fails_leaves_the_others() {
    let (repository, art) = (tempfile::tempdir().unwrap(), tempfile::tempdir().unwrap());
    let file = "art:\n  poster: https://art.test/p\n  logo: https://art.test/l\norder:\n  - movie: tmdb:1101\n";
    for name in ["Kestrel", "Merlin"] {
        write(
            repository.path(),
            &format!("{name}/franchise.yaml"),
            format!("name: {name}\n{file}").as_bytes(),
        );
    }
    write(art.path(), "Kestrel", b"no folder");
    write(art.path(), "Merlin/poster.jpg/a", b"no file");
    let transport = |request: &Request| {
        if request.address.ends_with("/l") {
            return Ok(Response {
                status: 200,
                headers: vec![("content-type".to_owned(), "image/jpeg".to_owned())],
                body: Box::new(std::io::repeat(1).take(u64::try_from(21 << 20).unwrap())),
            });
        }
        Ok(Response {
            status: 200,
            headers: vec![("content-type".to_owned(), "image/jpeg".to_owned())],
            body: Box::new(Cursor::new("x")),
        })
    };
    let (log, lines) = Log::in_memory();
    let clock = Clock::of_the_machine();
    let volume = Volume::new("scan-1");
    assert_eq!(
        fetch_art(
            repository.path(),
            art.path(),
            &volume,
            &transport,
            &clock,
            &log
        ),
        0
    );
    assert_eq!(lines.take().len(), 3);
    let gone = repository.path().join("gone");
    assert_eq!(
        fetch_art(&gone, art.path(), &volume, &transport, &clock, &log),
        0
    );
    assert!(lines.take()[0].contains("could not read the checkout for its art"));
}
