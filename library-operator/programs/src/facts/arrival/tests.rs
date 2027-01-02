use std::os::unix::fs::{MetadataExt, PermissionsExt};

use volume::names::Kind;
use volume::read_ledger;

use super::*;
use crate::facts::testing::Rig;

const ONE: &str = "One (2001)/One (2001).mkv";
const TWO: &str = "Two (2002)/Two (2002).mkv";

/// A library with two films that have no arrival.
fn rig() -> Rig {
    let rig = Rig::new(Kind::Movies);
    rig.write(ONE, "video");
    rig.write(TWO, "video");
    rig.walk();
    rig
}

fn stamp_all(rig: &Rig) {
    rig.run(RUNS, "arrival").unwrap();
}

fn changed(rig: &Rig, path: &str) -> String {
    std::fs::metadata(rig.root().join(path))
        .unwrap()
        .ctime()
        .to_string()
}

fn arrived(rig: &Rig, path: &str) -> String {
    rig.column(&format!("SELECT arrived FROM files WHERE path = '{path}'"))
        .remove(0)
}

#[test]
fn every_video_gets_the_time_of_its_last_change() {
    let rig = rig();
    stamp_all(&rig);
    for (folder, path) in [("One (2001)", ONE), ("Two (2002)", TWO)] {
        let ledger = read_ledger(&rig.root().join(folder), "arrival").unwrap();
        assert_eq!(ledger.files[0].path, format!("{folder}.mkv"));
        assert_eq!(ledger.files[0].at.unix().to_string(), changed(&rig, path));
        assert_eq!(arrived(&rig, path), changed(&rig, path));
        let added = rig.column(&format!("SELECT added FROM movies WHERE path = '{folder}'"));
        assert_eq!(added, [changed(&rig, path)]);
    }
    assert_eq!(
        rig.results("arrival"),
        [format!("{ONE} found"), format!("{TWO} found")]
    );
    let lines = rig.lines().join("\n");
    assert!(lines.contains("stamped 2 of the 2 files"), "{lines}");
}

#[test]
fn a_second_run_writes_nothing() {
    let rig = rig();
    stamp_all(&rig);
    let ledger = rig.root().join("One (2001)/.liken/arrival.yaml");
    let before = (
        std::fs::read(&ledger).unwrap(),
        std::fs::metadata(&ledger).unwrap().ino(),
    );
    stamp_all(&rig);
    let after = (
        std::fs::read(&ledger).unwrap(),
        std::fs::metadata(&ledger).unwrap().ino(),
    );
    assert_eq!(after, before);
}

#[test]
fn the_first_time_stays() {
    let rig = rig();
    rig.write(
        "One (2001)/.liken/arrival.yaml",
        "files:\n  - path: One (2001).mkv\n    at: 2001-02-03T04:05:06Z\n",
    );
    stamp_all(&rig);
    let ledger = read_ledger(&rig.root().join("One (2001)"), "arrival").unwrap();
    assert_eq!(
        (ledger.files.len(), ledger.files[0].at.unix()),
        (1, 981_173_106)
    );
    assert_eq!(ledger.attempts[0].result, result::FOUND);
    assert_eq!(arrived(&rig, ONE), "981173106");
}

#[test]
fn an_episode_has_its_time_in_the_ledger_of_its_season_and_the_series_follows() {
    let rig = Rig::new(Kind::Series);
    let episode = "A Show (2005)/Season 01/A Show - S01E01.mkv";
    rig.write(episode, "video");
    rig.walk();
    stamp_all(&rig);
    assert!(rig.has("A Show (2005)/Season 01/.liken/arrival.yaml"));
    assert_eq!(arrived(&rig, episode), changed(&rig, episode));
    for table in ["episodes", "series"] {
        assert_eq!(
            rig.column(&format!("SELECT added FROM {table}")),
            [changed(&rig, episode)],
            "{table}"
        );
    }
}

#[test]
fn a_folder_that_takes_no_write_is_an_error_and_the_next_one_is_stamped() {
    let rig = rig();
    let sealed = rig.root().join("One (2001)");
    std::fs::set_permissions(&sealed, std::fs::Permissions::from_mode(0o555)).unwrap();
    // Root writes into every folder.
    if std::fs::write(sealed.join("probe"), "").is_ok() {
        std::fs::remove_file(sealed.join("probe")).unwrap();
        return;
    }
    stamp_all(&rig);
    std::fs::set_permissions(&sealed, std::fs::Permissions::from_mode(0o755)).unwrap();
    assert!(!rig.has("One (2001)/.liken/arrival.yaml"));
    assert_eq!(
        rig.results("arrival"),
        [format!("{ONE} error"), format!("{TWO} found")]
    );
    let lines = rig.lines().join("\n");
    assert!(
        lines.contains("could not write the arrival ledger"),
        "{lines}"
    );
}

#[test]
fn a_job_stamps_only_its_folders() {
    let rig = rig().with("SCAN_PATHS", "[\"Two (2002)\"]");
    stamp_all(&rig);
    assert!(!rig.has("One (2001)/.liken"));
    assert!(rig.has("Two (2002)/.liken/arrival.yaml"));
}

#[test]
fn a_name_that_is_not_utf_8_is_left_out() {
    let rig = rig();
    let name = "INSERT INTO files (library, path, type, present) \
         VALUES ('house/films', CAST(X'46E92E6D6B76' AS TEXT), 'video', 1)";
    rig.database.connect().execute(name, []).unwrap();
    stamp_all(&rig);
    assert_eq!(
        rig.results("arrival"),
        [format!("{ONE} found"), format!("{TWO} found")]
    );
}
