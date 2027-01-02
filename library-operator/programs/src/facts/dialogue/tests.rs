use std::fs;
use std::os::unix::fs::{PermissionsExt, symlink};
use std::time::Duration;

use serde::Deserialize;
use volume::ledger::{Attempt, Dialogue};
use volume::{Kind, Ledger, Time, read_ledger};

use super::answer::note_texts;
use super::*;
use crate::catalog::table::Statement;
use crate::facts::testing::Rig;
use crate::recorded;

/// The result of a read, as the Go program has it.
#[derive(Deserialize)]
struct Recorded {
    before: String,
    now: String,
    texts: String,
    asked: Vec<String>,
    unread: Option<Vec<String>>,
    missed: String,
    failed: String,
    slow: bool,
    ledger: String,
    dropped: Vec<String>,
}

#[test]
fn the_ledger_after_a_read_is_the_recorded_one() {
    recorded::each("dialogue/ledgers.jsonl", |case: Recorded| {
        let ledger = |text: &str| Ledger::parse(text.as_bytes(), NAME).unwrap();
        let entry = "film.mkv";
        let before = ledger(&case.before);
        // 2027-01-02T03:04:05Z
        let began = Time::from_unix(1_798_859_045);
        let video = Video {
            entry: entry.to_owned(),
            last: before.attempt_at(entry).cloned().unwrap_or_default(),
            held: before
                .dialogue
                .into_iter()
                .filter(|held| held.path == entry)
                .collect(),
            started: Some(began),
            ..Video::default()
        };
        let mut answer = Answer::to(&case.asked);
        answer.unread = case.unread.unwrap_or_default();
        answer.texts = ledger(&case.texts).dialogue;
        answer.missed = Some(case.missed).filter(|missed| !missed.is_empty());
        let failed = match case.failed {
            _ if case.slow => Some(Failed::TooSlow),
            why if why.is_empty() => None,
            why => Some(Failed::Other(why)),
        };

        let mut now = ledger(&case.now);
        let dropped = note_texts(&mut now, &video, &answer.texts, failed.is_none());
        now.note_attempt(answer.attempt(&video, failed.as_ref(), began).1);

        assert_eq!(now.to_yaml(), case.ledger);
        assert_eq!(dropped, case.dropped);
    });
}

const FILM: &str = "A Film (1999)/A Film (1999).mkv";
const FOLDER: &str = "A Film (1999)";
const TEXT: &str = "A Film (1999)/.liken/dialogue/A Film (1999).mkv.en.srt";

/// A film with a track in English and one in Spanish.
const NAMED: &[u8] = include_bytes!("../../../testdata/dialogue/named.mkv");
/// A film whose one track names no language.
const UNNAMED: &[u8] = include_bytes!("../../../testdata/dialogue/unnamed.mkv");

fn film(video: &[u8]) -> Rig {
    let rig = Rig::new(Kind::Movies);
    add(&rig, FILM, video);
    rig
}

fn add(rig: &Rig, path: &str, video: &[u8]) {
    fs::write(rig.write(path, ""), video).unwrap();
    change(
        rig,
        &format!(
            "INSERT INTO files (library, path, type, role, present) VALUES ('house/films', '{path}', 'video', 'primary', 1)"
        ),
    );
    change(
        rig,
        &format!(
            "INSERT INTO streams (library, path, kind, codec) VALUES ('house/films', '{path}', 'subtitle', 'subrip')"
        ),
    );
}

/// Adds a subtitle file beside the film, as the walk does.
fn beside(rig: &Rig, text: &str) {
    rig.write("A Film (1999)/A Film (1999).en.srt", text);
    change(
        rig,
        &format!(
            "INSERT INTO dialogue (library, path, language, text, source) VALUES
             ('house/films', '{FILM}', 'en', 'A Film (1999)/A Film (1999).en.srt', 'sidecar')"
        ),
    );
}

fn change(rig: &Rig, sql: &str) {
    rig.work()
        .catalog
        .apply(&[Statement::new(sql.to_owned(), Vec::new())])
        .unwrap();
}

fn read(rig: &Rig, languages: &[&str]) -> Result<(), String> {
    read_within(rig, languages, LONGEST)
}

fn read_within(rig: &Rig, languages: &[&str], longest: Duration) -> Result<(), String> {
    let languages: Vec<String> = languages
        .iter()
        .map(|language| (*language).to_owned())
        .collect();
    Pass {
        work: &rig.work(),
        languages: languages_of(&languages),
        longest,
    }
    .run()
}

fn ledger(rig: &Rig) -> Ledger {
    read_ledger(&rig.root().join(FOLDER), NAME).unwrap()
}

/// The texts of the ledger, as `language source lines`.
fn texts(rig: &Rig) -> Vec<String> {
    let text = |text: Dialogue| format!("{} {} {}", text.language, text.source, text.lines);
    ledger(rig).dialogue.into_iter().map(text).collect()
}

fn attempt(rig: &Rig) -> Attempt {
    ledger(rig).attempts.remove(0)
}

#[test]
fn a_track_becomes_a_text_file() {
    let rig = film(NAMED);

    read(&rig, &["eng"]).unwrap();

    let want = "1\n00:00:01,000 --> 00:00:02,000\nThe tide is out.\n\n2\n00:00:02,000 --> 00:00:03,000\nThen we walk.\n\n";
    assert_eq!(rig.read(TEXT), want);
    assert_eq!(texts(&rig), ["en track 2"]);
    let attempt = attempt(&rig);
    assert_eq!(
        (
            attempt.result.as_str(),
            attempt.reason.as_str(),
            attempt.languages
        ),
        ("found", "", vec!["en".to_owned()])
    );
    assert!(
        rig.lines()
            .iter()
            .any(|line| line.contains("read the dialogue of 1 videos and found text for 1"))
    );
}

#[test]
fn a_text_beside_the_video_comes_first() {
    let rig = film(NAMED);
    beside(&rig, "1\n00:00:01,000 --> 00:00:02,000\nFrom the file.\n");

    read(&rig, &["en", "es"]).unwrap();

    assert_eq!(texts(&rig), ["en sidecar 1", "es track 1"]);
    assert!(!rig.has(TEXT));
}

#[test]
fn a_track_without_a_language_is_the_text_of_a_video_with_no_other() {
    let rig = film(UNNAMED);

    read(&rig, &["en"]).unwrap();

    assert_eq!(texts(&rig), [" track 1"]);
    assert!(rig.has("A Film (1999)/.liken/dialogue/A Film (1999).mkv.und.srt"));
}

#[test]
fn a_video_without_a_text_has_the_reason() {
    for (video, reason) in [(NAMED, "no text track in fr"), (b"no video".as_slice(), "")] {
        let rig = film(video);

        read(&rig, &["fr"]).unwrap();

        let attempt = attempt(&rig);
        assert_eq!(
            (attempt.result.as_str(), attempt.languages),
            ("nothing", vec!["fr".to_owned()])
        );
        assert!(
            attempt.reason.contains(reason) && !attempt.reason.is_empty(),
            "{}",
            attempt.reason
        );
        assert!(texts(&rig).is_empty());
    }
}

/// A text that an earlier run wrote answers for the video, which nobody opens again.
#[test]
fn a_text_on_the_volume_is_not_read_from_the_video_again() {
    let rig = film(NAMED);
    read(&rig, &["en"]).unwrap();
    let at = ledger(&rig).dialogue[0].at;
    fs::set_permissions(rig.root().join(FILM), fs::Permissions::from_mode(0o000)).unwrap();
    rig.clock.pass(Duration::from_secs(60));

    change(&rig, "DELETE FROM attempts");
    read(&rig, &["en"]).unwrap();

    assert_eq!(attempt(&rig).result, "found");
    assert_eq!(ledger(&rig).dialogue[0].at, at);
}

#[test]
fn a_refresh_reads_the_video_again() {
    let rig = film(NAMED);
    read(&rig, &["en"]).unwrap();
    let at = ledger(&rig).dialogue[0].at;
    rig.clock.pass(Duration::from_secs(7200));

    // An hour after the first read.
    let rig = rig.with(
        "LIBRARY_REFRESH",
        r#"{"refresh":{"dialogue":"2026-12-01T13:00:00Z"}}"#,
    );
    read(&rig, &["en"]).unwrap();

    assert!(ledger(&rig).dialogue[0].at > at);
}

#[test]
fn a_cluster_keeps_the_texts_of_another_one() {
    let rig = film(NAMED);
    read(&rig, &["es"]).unwrap();

    change(&rig, "DELETE FROM attempts");
    read(&rig, &["en"]).unwrap();

    assert_eq!(texts(&rig), ["es track 1", "en track 2"]);
    assert_eq!(attempt(&rig).languages, ["en", "es"]);
}

#[test]
fn a_read_that_takes_too_long_is_an_error_once() {
    let rig = film(NAMED);

    read_within(&rig, &["en"], Duration::ZERO).unwrap();

    let first = attempt(&rig);
    assert_eq!((first.result.as_str(), first.languages.len()), ("error", 0));
    assert!(
        first
            .reason
            .starts_with("the volume did not give the whole text")
    );

    change(&rig, "DELETE FROM attempts");
    read_within(&rig, &["en"], Duration::ZERO).unwrap();

    let second = attempt(&rig);
    assert_eq!(
        (second.result.as_str(), second.languages),
        ("nothing", vec!["en".to_owned()])
    );
}

#[test]
fn the_end_of_the_container_takes_the_attempt_back() {
    let mut rig = film(NAMED);
    let work = rig.work();
    let pass = Pass {
        work: &work,
        languages: vec!["en".to_owned()],
        longest: LONGEST,
    };
    let mut video = Video::at(&work, FILM).ok().unwrap();
    pass.start(&mut video).ok().unwrap();
    assert_eq!(
        attempt(&rig).reason,
        "the last read of this video did not finish"
    );
    assert_eq!(rig.results(NAME), [format!("{FILM} error")]);
    drop(rig.end.take());

    pass.withdraw(&video);

    assert!(ledger(&rig).attempts.is_empty());
    assert!(rig.results(NAME).is_empty());
}

#[test]
fn a_folder_that_takes_no_write_waits_for_a_day() {
    let rig = film(NAMED);
    add(&rig, "B Film (2000)/B Film (2000).mkv", NAMED);
    symlink("/nowhere", rig.root().join(FOLDER).join(".liken")).unwrap();

    read(&rig, &["en"]).unwrap();

    assert_eq!(rig.results(NAME)[0], format!("{FILM} error"));
    assert!(rig.has("B Film (2000)/.liken/dialogue/B Film (2000).mkv.en.srt"));
    assert!(
        rig.lines()
            .iter()
            .any(|line| line.contains("the folder takes no write"))
    );
}

#[test]
fn a_film_that_left_is_not_brought_back() {
    let rig = film(NAMED);
    fs::remove_dir_all(rig.root().join(FOLDER)).unwrap();

    read(&rig, &["en"]).unwrap();

    assert!(!rig.has(FOLDER));
    assert_eq!(rig.results(NAME), [format!("{FILM} error")]);
}

/// Another film takes the path while the fact reads the first one.
#[test]
fn a_video_that_was_replaced_gives_no_text() {
    let rig = film(NAMED);
    let work = rig.work();
    let pass = Pass {
        work: &work,
        languages: vec!["en".to_owned()],
        longest: LONGEST,
    };
    let mut video = Video::at(&work, FILM).ok().unwrap();
    pass.start(&mut video).ok().unwrap();
    let mut answer = Answer::to(&pass.languages);
    pass.extract(
        &video,
        &pass.languages,
        &mut answer,
        &Limit::of(&work.ending, LONGEST),
    )
    .unwrap();
    assert!(rig.has(TEXT));
    let other = rig.write("A Film (1999)/other", "another film");
    fs::rename(other, rig.root().join(FILM)).unwrap();

    let left = pass.finish(&video, answer, None).unwrap_err();

    assert!(matches!(left, Left::Video(why) if why.contains("another file took the path")));
    assert!(!rig.has(TEXT));
    assert!(ledger(&rig).attempts.is_empty() && texts(&rig).is_empty());
}

#[test]
fn a_language_counts_once_in_its_shortest_code() {
    let languages =
        |tags: &[&str]| languages_of(&tags.iter().map(|tag| (*tag).to_owned()).collect::<Vec<_>>());

    assert_eq!(languages(&["eng", "en-US", "fra", "und"]), ["en", "fr"]);
    assert_eq!(languages(&["und"]), ["en"]);
}
