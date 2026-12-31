use super::*;
use crate::gaps::{Cause, Gap, Start};
use crate::session::Marker;
use crate::session::tests::{EXAMPLE, OF_A_BACKING_TRACK};
use crate::wav::reader;
use std::collections::BTreeMap;
use std::os::unix::fs::FileExt;
use std::panic::{AssertUnwindSafe, catch_unwind};
use tempfile::TempDir;

const RATE: u32 = 48_000;
const FRAMES: u64 = 1000;

/// A finished session in the outbox, and an empty archive.
pub struct Fixture {
    root: TempDir,
    pub session: Session,
}

/// The time of the last frame, by a clock that is 700 ppm slower than the
/// sound card.
const ENDED_AT: &str = "2026-12-22T00:15:02.162678458Z";

impl Fixture {
    fn new() -> Self {
        let mut session = Session::parse(EXAMPLE).unwrap();
        session.markers.push(marker("last note", ENDED_AT));
        Self::of(session)
    }

    pub fn of(session: Session) -> Self {
        let fixture = Self {
            root: tempfile::tempdir().unwrap(),
            session,
        };
        fs::create_dir(fixture.archive()).unwrap();
        fs::create_dir_all(fixture.source()).unwrap();
        let names: Vec<String> = fixture.tracks();
        let mut outbox = Outbox::open(Disk, &fixture.source(), &names).unwrap();
        let started_at = "2026-12-22T00:15:02.12Z".parse().unwrap();
        outbox
            .start(Start {
                started_at,
                sample_rate: RATE,
                clock: None,
            })
            .unwrap();
        let tracks: Vec<Vec<u8>> = (0..names.len())
            .map(|track| vec![track as u8 + 1; FRAMES as usize * 3])
            .collect();
        let gap = Gap {
            offset: FRAMES,
            frames: 50,
            cause: Cause::SignalLost,
            exact: false,
        };
        outbox.write(0, FRAMES, &tracks).unwrap();
        outbox.log_gaps(&[gap]).unwrap();
        outbox.write(FRAMES + 50, FRAMES, &tracks).unwrap();
        outbox.sync(ENDED_AT.parse().unwrap()).unwrap();
        fixture
    }

    fn outbox(&self) -> PathBuf {
        self.root.path().join("outbox")
    }

    pub fn source(&self) -> PathBuf {
        self.outbox().join(&self.session.uid)
    }

    pub fn archive(&self) -> PathBuf {
        self.root.path().join("archive")
    }

    pub fn target(&self) -> PathBuf {
        self.archive().join(&self.session.directory)
    }

    /// What session.yaml says.
    pub fn summary(&self) -> serde_yaml_ng::Value {
        let yaml = fs::read(self.target().join("session.yaml")).unwrap();
        serde_yaml_ng::from_slice(&yaml).unwrap()
    }

    /// The end of the audio, and the frame of the marker with this label.
    fn end_and_frame_of(&self, label: &str) -> (Option<String>, Option<u64>) {
        let summary = self.summary();
        let markers = summary["markers"].as_sequence().unwrap();
        let marker = markers.iter().find(|m| m["label"] == label).unwrap();
        (
            summary
                .get("endedAt")
                .and_then(|time| Some(time.as_str()?.to_owned())),
            marker.get("offsetFrames").and_then(|frame| frame.as_u64()),
        )
    }

    fn tracks(&self) -> Vec<String> {
        self.session.tracks.iter().map(|t| t.file_name()).collect()
    }

    pub fn run(&self) -> Report {
        run(&self.session, &self.outbox(), &self.archive())
    }

    /// Runs the archive, and stops it at a step as a crash would. Returns
    /// whether the run got that far.
    pub fn crash_at(&self, step: usize, naming: Naming) -> bool {
        let mut steps = 0;
        let mut archiver = Archiver {
            session: &self.session,
            source: self.source(),
            root: self.archive(),
            target: self.target(),
            naming,
            pause: &mut || panic!("nothing has the lock"),
            step: &mut || {
                steps += 1;
                assert_ne!(steps, step, "the crash that this test wants");
            },
            report: Report::default(),
        };
        catch_unwind(AssertUnwindSafe(|| archiver.run())).is_err()
    }
}

pub fn marker(label: &str, time: &str) -> Marker {
    Marker {
        time: time.parse().unwrap(),
        label: label.into(),
    }
}

/// The names and contents of a directory's files.
pub fn files(directory: &Path) -> BTreeMap<String, Vec<u8>> {
    let Ok(entries) = fs::read_dir(directory) else {
        return BTreeMap::new();
    };
    entries
        .map(|entry| {
            let entry = entry.unwrap();
            let name = entry.file_name().into_string().unwrap();
            (name, fs::read(entry.path()).unwrap())
        })
        .collect()
}

#[test]
fn a_session_moves_to_the_archive_and_leaves_the_outbox() {
    let fixture = Fixture::new();
    let report = fixture.run();
    assert_eq!((report.failed.len(), report.complete), (0, true));
    assert_eq!(
        (report.frames, report.gaps, report.gap_frames),
        (2050, 1, 50)
    );
    let mut want = fixture.tracks();
    want.push("session.yaml".into());
    assert_eq!(report.archived, want);
    want.sort();
    assert_eq!(
        files(&fixture.target()).into_keys().collect::<Vec<_>>(),
        want
    );
    assert!(!fixture.source().exists());
    let kick = reader::samples(&fixture.target().join("kick.wav"));
    assert_eq!(
        (kick.len(), kick[0], kick[1000], kick[1050]),
        (2050, 0x01_0101, 0, 0x01_0101)
    );
}

#[test]
fn a_crash_between_any_two_steps_never_loses_a_track_and_the_next_run_finishes() {
    let expected = Fixture::new();
    expected.run();
    let expected = files(&expected.target());

    for naming in [Naming::Rename, Naming::Link] {
        let mut step = 1;
        loop {
            let fixture = Fixture::new();
            if !fixture.crash_at(step, naming) {
                break;
            }
            let (local, archived) = (files(&fixture.source()), files(&fixture.target()));
            for track in fixture.tracks() {
                let copies = [&local, &archived].map(|files| files.get(&track));
                assert!(
                    copies.contains(&Some(&expected[&track])),
                    "{track} has no whole copy after step {step} by {naming:?}"
                );
            }
            let report = fixture.run();
            assert_eq!(report.failed, [], "after step {step} by {naming:?}");
            assert_eq!(
                files(&fixture.target()),
                expected,
                "after step {step} by {naming:?}"
            );
            assert!(!fixture.source().exists());
            step += 1;
        }
        // Each of the 4 tracks has at least 5 steps of its own.
        assert!(step > 20, "only {step} steps by {naming:?}");
    }
}

#[test]
fn an_archived_file_with_the_same_contents_counts_as_done() {
    let fixture = Fixture::new();
    fixture.crash_at(1, Naming::Rename);
    fs::create_dir_all(fixture.target()).unwrap();
    // The first run repairs the headers, so this copies a repaired file.
    let vocal = fixture.source().join("vocal.wav");
    Outbox::open(Disk, &fixture.source(), &fixture.tracks())
        .unwrap()
        .pad()
        .unwrap();
    fs::copy(&vocal, fixture.target().join("vocal.wav")).unwrap();
    assert_eq!(fixture.run().failed, []);
    assert!(!vocal.exists());
}

#[test]
fn an_archived_file_with_other_contents_is_kept_and_so_is_the_local_one() {
    let fixture = Fixture::new();
    fs::create_dir_all(fixture.target()).unwrap();
    fs::write(fixture.target().join("vocal.wav"), "another take").unwrap();
    let report = fixture.run();
    let failed: Vec<_> = report
        .failed
        .iter()
        .map(|f| (f.file.as_deref(), f.reason))
        .collect();
    assert_eq!(failed, [(Some("vocal.wav"), Reason::NameConflict)]);
    assert_eq!((report.exit_status(), report.complete), (3, false));
    assert_eq!(files(&fixture.target())["vocal.wav"], b"another take");
    assert!(fixture.source().join("vocal.wav").exists());
    // The other tracks don't wait for a person.
    assert!(!fixture.source().join("kick.wav").exists());

    fs::remove_file(fixture.target().join("vocal.wav")).unwrap();
    let report = fixture.run();
    assert_eq!(
        (report.failed.len(), report.frames, report.gaps),
        (0, 2050, 1)
    );
}

#[test]
fn the_directory_of_another_session_gets_no_files() {
    let fixture = Fixture::new();
    let mut other = Session::parse(EXAMPLE).unwrap();
    other.uid = "0b8f6d0e-1111-2222-3333-444455556666".into();
    let audio = Audio {
        started_at: "2026-12-22T00:15:00Z".parse().unwrap(),
        ended_at: None,
        sample_rate: RATE,
        frames: 1,
        gaps: Vec::new(),
    };
    fs::create_dir_all(fixture.target()).unwrap();
    let yaml = summary::write(
        &other,
        &audio,
        &Sums::new(),
        &NotesSums::new(),
        None,
        Alignment::None,
    )
    .unwrap();
    fs::write(fixture.target().join("session.yaml"), &yaml).unwrap();
    let report = fixture.run();
    assert_eq!(report.failed[0].reason, Reason::NameConflict);
    assert_eq!(
        files(&fixture.target()),
        BTreeMap::from([("session.yaml".into(), yaml)])
    );
    assert!(fixture.source().join("kick.wav").exists());
}

#[test]
fn new_markers_change_the_summary_alone() {
    let mut fixture = Fixture::new();
    fixture.run();
    let before = files(&fixture.target());
    fixture.session.markers = vec![Marker {
        time: "2026-12-22T00:15:02.13Z".parse().unwrap(),
        label: "count-in".into(),
    }];
    let report = fixture.run();
    assert_eq!(
        (report.failed.len(), report.frames, report.gap_frames),
        (0, 2050, 50)
    );
    let mut after = files(&fixture.target());
    let yaml = String::from_utf8(
        after
            .insert("session.yaml".into(), before["session.yaml"].clone())
            .unwrap(),
    );
    let yaml: serde_yaml_ng::Value = serde_yaml_ng::from_str(&yaml.unwrap()).unwrap();
    assert_eq!(yaml["markers"][0]["offsetFrames"], 480);
    assert_eq!(yaml["gaps"][0]["offsetFrames"], 1000);
    assert_eq!(after, before);
    assert!(!fixture.source().exists());
}

#[test]
fn a_marker_keeps_its_offset_when_another_one_is_added() {
    let mut fixture = Fixture::new();
    // The second run finds no outbox.
    for count in 1..=2 {
        fixture.run();
        assert_eq!(
            fixture.end_and_frame_of("last note"),
            (Some(ENDED_AT.into()), Some(2050)),
            "after run {count}"
        );
        fixture
            .session
            .markers
            .push(marker("count-in", "2026-12-22T00:15:02.13Z"));
    }
}

#[test]
fn a_session_that_a_crash_ended_counts_the_audio_after_the_last_saved_position() {
    let fixture = Fixture::new();
    let end = "2026-12-22T00:15:02.141859687Z".parse().unwrap();
    Outbox::open(Disk, &fixture.source(), &fixture.tracks())
        .unwrap()
        .save_position(1050, end)
        .unwrap();
    fixture.run();
    // The 1000 frames after the position take 20.833333 ms.
    assert_eq!(
        fixture.end_and_frame_of("last note"),
        (Some("2026-12-22T00:15:02.16269302Z".into()), Some(2049))
    );
}

#[test]
fn audio_that_a_power_loss_replaced_with_silence_is_a_gap_in_the_summary() {
    let fixture = Fixture::new();
    for name in fixture.tracks() {
        let file = fs::File::options()
            .write(true)
            .open(fixture.source().join(name))
            .unwrap();
        file.set_len(crate::wav::file_bytes(4050)).unwrap();
    }
    fixture.run();
    let summary = fixture.summary();
    let gap = &summary["gaps"][1];
    assert_eq!(gap["offsetFrames"], 2050);
    assert_eq!(gap["lengthFrames"], 2000);
    assert_eq!(gap["cause"], "recorderStopped");
    assert_eq!(gap["exact"], true);
}

/// Takes the end of the audio out of session.yaml, as an earlier release
/// wrote it.
fn forget_the_end(fixture: &Fixture) {
    let path = fixture.target().join("session.yaml");
    let yaml = fs::read_to_string(&path).unwrap();
    let kept: Vec<&str> = yaml
        .lines()
        .filter(|line| !line.starts_with("endedAt:"))
        .collect();
    fs::write(&path, kept.join("\n")).unwrap();
}

#[test]
fn a_summary_without_the_end_of_the_audio_keeps_its_markers_at_the_nominal_rate() {
    let finished = Fixture::new();
    finished.run();
    // An unknown file keeps the position in the outbox after the first run.
    let unfinished = Fixture::new();
    fs::write(unfinished.source().join("bass.wav"), "audio").unwrap();
    unfinished.run();
    assert!(unfinished.source().join("position.json").exists());
    let found = [finished, unfinished].map(|fixture| {
        forget_the_end(&fixture);
        fixture.run();
        fixture.end_and_frame_of("last note")
    });
    assert_eq!(found, [(None, Some(2048)), (None, Some(2048))]);
}

#[test]
fn an_outbox_without_a_position_leaves_the_end_of_the_audio_out() {
    let fixture = Fixture::new();
    fs::remove_file(fixture.source().join("position.json")).unwrap();
    fixture.run();
    assert_eq!(fixture.end_and_frame_of("last note"), (None, Some(2048)));
}

#[test]
fn a_session_without_any_audio_is_complete_and_has_no_files() {
    let fixture = Fixture::new();
    fs::remove_dir_all(fixture.source()).unwrap();
    // What a recorder that never got any audio leaves.
    fs::create_dir(fixture.source()).unwrap();
    drop(Outbox::open(Disk, &fixture.source(), &fixture.tracks()).unwrap());
    assert!(fixture.source().join("gaps.jsonl").exists());
    let report = fixture.run();
    assert_eq!(
        format!("{}\n", report.to_termination_message()),
        include_str!("../../testdata/report-empty.json")
    );
    assert_eq!(report.exit_status(), 0);
    assert!(!fixture.target().exists() && !fixture.source().exists());
}

#[test]
fn a_track_that_is_nowhere_and_a_file_that_is_no_track_are_reported() {
    let fixture = Fixture::new();
    fs::remove_file(fixture.source().join("kick.wav")).unwrap();
    fs::write(fixture.source().join("bass.wav"), "audio").unwrap();
    let report = fixture.run();
    let failed: Vec<_> = report
        .failed
        .iter()
        .map(|f| (f.file.as_deref(), f.reason))
        .collect();
    assert_eq!(
        failed,
        [
            (Some("kick.wav"), Reason::Missing),
            (Some("bass.wav"), Reason::UnknownFile)
        ]
    );
    assert_eq!(report.exit_status(), 3);
    assert!(fixture.source().join("bass.wav").exists());
}

#[test]
fn a_copy_that_the_archive_damaged_is_never_named_and_the_local_file_stays() {
    let fixture = Fixture::new();
    let partial = fixture.target().join(".kick.wav.partial");
    let mut archiver = Archiver {
        session: &fixture.session,
        source: fixture.source(),
        root: fixture.archive(),
        target: fixture.target(),
        naming: Naming::Rename,
        pause: &mut || (),
        // The file exists only between its copy and its rename.
        step: &mut || {
            let _ = fs::OpenOptions::new()
                .write(true)
                .open(&partial)
                .and_then(|file| file.write_all_at(b"x", 500));
        },
        report: Report::default(),
    };
    archiver.run();
    let failed: Vec<_> = archiver.report.failed.iter().map(|f| f.reason).collect();
    assert_eq!(failed, [Reason::VerifyFailed]);
    assert!(fixture.source().join("kick.wav").exists());
    assert!(!partial.exists() && !fixture.target().join("kick.wav").exists());
}

#[test]
fn an_archive_that_refuses_files_keeps_the_local_ones() {
    let fixture = Fixture::new();
    // A file where the directory should be.
    fs::write(fixture.archive().join("practice-room"), "").unwrap();
    let report = fixture.run();
    assert_eq!(report.failed[0].reason, Reason::CopyFailed);
    assert_eq!(report.exit_status(), 1);
    assert_eq!(files(&fixture.source()).len(), 4 + 3);
}

#[test]
fn the_archive_waits_for_a_recorder_that_is_finishing() {
    let fixture = Fixture::new();
    let mut held = Lock::try_acquire(&fixture.source()).unwrap();
    let mut archiver = Archiver {
        session: &fixture.session,
        source: fixture.source(),
        root: fixture.archive(),
        target: fixture.target(),
        naming: Naming::Rename,
        pause: &mut || held = None,
        step: &mut || (),
        report: Report::default(),
    };
    archiver.run();
    assert_eq!(archiver.report.failed, []);
}

#[test]
fn the_archive_refuses_a_session_that_stays_locked() {
    let fixture = Fixture::new();
    let _held = Lock::try_acquire(&fixture.source()).unwrap();
    let before = files(&fixture.source());
    let mut archiver = Archiver {
        session: &fixture.session,
        source: fixture.source(),
        root: fixture.archive(),
        target: fixture.target(),
        naming: Naming::Rename,
        pause: &mut || (),
        step: &mut || (),
        report: Report::default(),
    };
    archiver.run();
    assert_eq!(archiver.report.failed[0].reason, Reason::OutboxLocked);
    assert_eq!(archiver.report.exit_status(), 1);
    assert_eq!(files(&fixture.source()), before);
    assert!(!fixture.target().exists());
}

#[test]
fn a_session_that_is_not_in_the_outbox_is_missing_and_is_not_made_there() {
    let fixture = Fixture::new();
    fs::remove_dir_all(fixture.source()).unwrap();
    let report = fixture.run();
    let failed: Vec<_> = report.failed.iter().map(|f| f.reason).collect();
    assert_eq!((failed, report.exit_status()), (vec![Reason::Missing], 3));
    assert!(!fixture.source().exists() && !fixture.target().exists());
}

#[test]
fn an_archive_whose_volume_is_not_there_gets_no_files() {
    let fixture = Fixture::new();
    fs::remove_dir(fixture.archive()).unwrap();
    assert_eq!(fixture.run().failed[0].reason, Reason::CopyFailed);
    assert!(!fixture.archive().exists());
    assert!(fixture.source().join("kick.wav").exists());
}

#[test]
fn a_damaged_summary_does_not_replace_the_gap_log() {
    let fixture = Fixture::new();
    let partial = fixture.target().join(".session.yaml.partial");
    let mut archiver = Archiver {
        session: &fixture.session,
        source: fixture.source(),
        root: fixture.archive(),
        target: fixture.target(),
        naming: Naming::Rename,
        pause: &mut || (),
        step: &mut || {
            let _ = fs::OpenOptions::new()
                .write(true)
                .truncate(true)
                .open(&partial);
        },
        report: Report::default(),
    };
    archiver.run();
    let failed: Vec<_> = archiver.report.failed.iter().map(|f| f.reason).collect();
    assert_eq!(failed, [Reason::VerifyFailed]);
    assert!(!fixture.target().join("session.yaml").exists());
    assert!(fixture.source().join("gaps.jsonl").exists());
}

#[test]
fn a_link_that_the_server_already_made_is_a_success() {
    let fixture = Fixture::new();
    let partial = fixture.target().join(".kick.wav.partial");
    let target = fixture.target().join("kick.wav");
    let mut steps = 0;
    let mut archiver = Archiver {
        session: &fixture.session,
        source: fixture.source(),
        root: fixture.archive(),
        target: fixture.target(),
        naming: Naming::Link,
        pause: &mut || (),
        // The fourth step is between the check of the copy and its link.
        step: &mut || {
            steps += 1;
            if steps == 4 {
                fs::hard_link(&partial, &target).unwrap();
            }
        },
        report: Report::default(),
    };
    archiver.run();
    assert_eq!(archiver.report.failed, []);
    let mut want = fixture.tracks();
    want.push("session.yaml".into());
    want.sort();
    assert_eq!(
        files(&fixture.target()).into_keys().collect::<Vec<_>>(),
        want
    );
}

#[test]
fn a_report_that_is_too_long_still_says_that_everything_is_archived() {
    let mut session: serde_json::Value = serde_json::from_slice(EXAMPLE).unwrap();
    session["tracks"] = (1..=128)
        .map(|channel| serde_json::json!({"name": format!("{channel:063}"), "channel": channel}))
        .collect();
    session["groups"] = serde_json::json!([]);
    let fixture = Fixture::of(Session::parse(session.to_string().as_bytes()).unwrap());
    // The second run finds nothing in the outbox.
    for _ in 0..2 {
        let report = fixture.run();
        assert_eq!(report.archived.len(), 129);
        let message = report.to_termination_message();
        assert!(message.len() <= crate::report::MOST_BYTES);
        let read: Report = serde_json::from_str(&message).unwrap();
        assert!(read.shortened && read.archived.len() < 129);
        let kept = |report: Report| Report {
            archived: Vec::new(),
            shortened: false,
            ..report
        };
        assert!(read.complete && read.started_at.is_some());
        assert_eq!(kept(read), kept(report));
    }
}

#[test]
fn an_archived_track_that_changed_after_its_local_copy_went_is_not_complete() {
    let fixture = Fixture::new();
    fixture.run();
    let kick = fixture.target().join("kick.wav");
    let whole = fs::read(&kick).unwrap();
    let mut other_header = whole.clone();
    other_header[0] = b'X';
    for damaged in [whole[..whole.len() - 3].to_vec(), Vec::new(), other_header] {
        fs::write(&kick, &damaged).unwrap();
        let report = fixture.run();
        let failed: Vec<_> = report
            .failed
            .iter()
            .map(|f| (f.file.as_deref(), f.reason))
            .collect();
        assert_eq!(failed, [(Some("kick.wav"), Reason::NameConflict)]);
        assert!(!report.complete);
        assert_eq!(fs::read(&kick).unwrap(), damaged);
    }
    fs::write(&kick, whole).unwrap();
    assert!(fixture.run().complete);
}

#[test]
fn a_link_to_the_directory_of_another_session_archives_nothing() {
    let fixture = Fixture::new();
    let other = fixture.outbox().join("another-session");
    fs::rename(fixture.source(), &other).unwrap();
    std::os::unix::fs::symlink("another-session", fixture.source()).unwrap();
    let before = files(&other);
    assert_eq!(fixture.run().failed[0].reason, Reason::OutboxFailed);
    assert_eq!(files(&other), before);
    assert!(!fixture.target().exists());
}

/// The size and the hash that session.yaml gives for each track.
fn recorded(fixture: &Fixture) -> Vec<(String, Option<u64>, Option<String>)> {
    let yaml = fs::read(fixture.target().join("session.yaml")).unwrap();
    let yaml: serde_yaml_ng::Value = serde_yaml_ng::from_slice(&yaml).unwrap();
    let tracks = yaml["tracks"].as_sequence().unwrap();
    tracks
        .iter()
        .map(|track| {
            (
                track["file"].as_str().unwrap().to_owned(),
                track.get("bytes").and_then(|bytes| bytes.as_u64()),
                track
                    .get("sha256")
                    .and_then(|hash| Some(hash.as_str()?.to_owned())),
            )
        })
        .collect()
}

#[test]
fn the_summary_keeps_the_hash_of_what_was_recorded_and_not_of_a_changed_file() {
    let fixture = Fixture::new();
    let conflict = fixture.target().join("vocal.wav");
    fs::create_dir_all(fixture.target()).unwrap();
    fs::write(&conflict, "another take").unwrap();
    // This run archives three tracks, and leaves one in the outbox.
    fixture.run();
    let want = |name: &str| {
        let bytes = fs::read(fixture.target().join(name)).unwrap();
        let hash = copy::to_hex(&copy::hash_bytes(&bytes));
        (name.to_owned(), Some(bytes.len() as u64), Some(hash))
    };
    let first: Vec<_> = fixture.tracks()[..3]
        .iter()
        .map(|name| want(name))
        .collect();
    assert_eq!(recorded(&fixture)[..3], first);
    assert_eq!(recorded(&fixture)[3], ("vocal.wav".into(), None, None));

    let kick = fixture.target().join("kick.wav");
    let mut changed = fs::read(&kick).unwrap();
    changed[200] ^= 1;
    fs::write(&kick, changed).unwrap();
    fs::remove_file(&conflict).unwrap();
    // The second run archives the last track, and the third one finds no
    // outbox.
    for _ in 0..2 {
        fixture.run();
        assert_eq!(recorded(&fixture)[..3], first);
        assert_eq!(recorded(&fixture)[3], want("vocal.wav"));
        assert!(!fixture.source().exists());
    }
}

/// The recording of a song that a session played along to, and that session
/// in the same outbox and archive.
fn a_song_beside_its_session() -> (Fixture, Session) {
    let session = Fixture::new();
    let backing = Session::parse(OF_A_BACKING_TRACK).unwrap();
    let directory = session.outbox().join(&backing.uid);
    fs::create_dir(&directory).unwrap();
    let names: Vec<String> = backing.tracks.iter().map(|t| t.file_name()).collect();
    let mut outbox = Outbox::open(Disk, &directory, &names).unwrap();
    let start = Outbox::open(Disk, &session.source(), &session.tracks())
        .unwrap()
        .log()
        .start()
        .unwrap();
    outbox.start(start).unwrap();
    let audio = vec![vec![7; FRAMES as usize * 3]; names.len()];
    outbox.write(0, FRAMES, &audio).unwrap();
    outbox.sync(ENDED_AT.parse().unwrap()).unwrap();
    (session, backing)
}

#[test]
fn a_song_goes_to_a_directory_of_its_session_and_neither_disturbs_the_other() {
    let (session, backing) = a_song_beside_its_session();
    assert!(session.run().complete);
    let summary_of_the_session = || fs::read(session.target().join("session.yaml")).unwrap();
    let before = summary_of_the_session();
    let report = run(&backing, &session.outbox(), &session.archive());
    assert_eq!((report.complete, report.failed), (true, vec![]));

    let target = session.archive().join(&backing.directory);
    assert_eq!(files(&target).len(), backing.tracks.len() + 1);
    let yaml = fs::read(target.join("session.yaml")).unwrap();
    let summary: serde_yaml_ng::Value = serde_yaml_ng::from_slice(&yaml).unwrap();
    assert_eq!(summary["alignedTo"]["uid"], session.session.uid.as_str());
    // The session has a gap whose length is an estimate.
    assert_eq!(summary["alignedTo"]["exact"], false);
    assert_eq!(fs::read_dir(session.outbox()).unwrap().count(), 0);

    // A new marker runs the archive of the session again.
    assert!(session.run().complete);
    assert_eq!(summary_of_the_session(), before);
    assert_eq!(files(&target).len(), backing.tracks.len() + 1);
}

#[test]
fn a_song_whose_session_is_not_in_the_archive_lines_up_only_roughly() {
    let (session, backing) = a_song_beside_its_session();
    let report = run(&backing, &session.outbox(), &session.archive());
    assert!(report.complete);
    let target = session.archive().join(&backing.directory);
    let yaml = fs::read_to_string(target.join("session.yaml")).unwrap();
    assert!(yaml.contains("exact: false"), "{yaml}");
}

#[test]
fn the_archive_keeps_the_overview_and_no_copy_of_it_can_fail_a_session() {
    let example = include_bytes!("../../testdata/overview.jsonl");
    for blocked in [false, true] {
        let session = Fixture::new();
        fs::write(session.source().join(overview::FILE_NAME), example).unwrap();
        let partial = format!(".{}.partial", overview::FILE_NAME);
        if blocked {
            // Nobody can write a file where a directory is.
            fs::create_dir_all(session.target().join(partial)).unwrap();
        }
        let report = session.run();
        assert_eq!((report.complete, report.failed), (true, vec![]));
        assert!(!session.source().exists());
        let kept = fs::read(session.target().join(overview::FILE_NAME)).ok();
        assert_eq!(kept, (!blocked).then(|| example.to_vec()));
    }
}

/// A file of the operator that names chords. It comes after the session is in the archive.
fn chords_of(uid: &str) -> String {
    let example = include_str!("../../testdata/chords.yaml");
    let own = Session::parse(EXAMPLE).unwrap().uid;
    assert!(example.contains(&format!("\nuid: {own}\n")), "{own}");
    example.replace(&own, uid)
}

#[test]
fn the_summary_lists_the_file_of_the_chords_once_the_archive_has_it() {
    let session = Fixture::new();
    assert!(session.run().complete);
    let before = files(&session.target());
    assert!(session.summary().get("chords").is_none());

    // A person can correct a name in the file, so each run hashes what is there.
    let first = chords_of(&session.session.uid);
    for chords in [first.clone(), first.replace("C/G", "C")] {
        fs::write(session.target().join("chords.yaml"), &chords).unwrap();
        let report = session.run();
        assert_eq!((report.complete, report.failed), (true, vec![]));
        assert!(report.archived.contains(&"chords.yaml".to_owned()));
        let listed = &session.summary()["chords"];
        assert_eq!(listed["file"], "chords.yaml");
        assert_eq!(listed["bytes"], chords.len());
        let sha256 = copy::to_hex(&copy::hash_bytes(chords.as_bytes()));
        assert_eq!(listed["sha256"], sha256.as_str());

        let mut after = files(&session.target());
        assert_eq!(after.remove("chords.yaml").unwrap(), chords.as_bytes());
        after.remove("session.yaml");
        assert!(after.iter().all(|(name, body)| before[name] == *body));
    }
}

#[test]
fn no_fault_of_the_chords_fails_a_session() {
    for (blocked, body) in [
        (false, chords_of("another")),
        (false, "G D Em C\n".into()),
        (true, String::new()),
    ] {
        let session = Fixture::new();
        let path = session.target().join("chords.yaml");
        fs::create_dir_all(session.target()).unwrap();
        if blocked {
            fs::create_dir(&path).unwrap();
        } else {
            fs::write(&path, &body).unwrap();
        }
        let report = session.run();
        assert_eq!((report.complete, report.failed), (true, vec![]));
        assert!(!report.archived.contains(&"chords.yaml".to_owned()));
        assert!(session.summary().get("chords").is_none());
        assert!(blocked || fs::read_to_string(&path).unwrap() == body);
    }
}
