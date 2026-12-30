use std::os::unix::fs::symlink;
use std::path::Path;

use crate::archive::tests::{Fixture, files, marker};
use crate::copy::Naming;
use crate::notes::score::tests::reader;
use crate::report::{Reason, Report};
use crate::session::Session;
use crate::session::tests::{OF_SEQUENCERS, WITH_INSTRUMENTS};

/// A note at the frame 480, which is held until the audio ends.
const LOG: &str = r#"{"run":{"frame":0}}
{"message":{"at":1010000000,"port":"synth/keys","bytes":"903c64"}}
{"anchor":{"at":1020000000,"frame":960}}
"#;

/// A finished session with a synthesizer, in the outbox.
fn fixture() -> Fixture {
    let fixture = Fixture::of(Session::parse(WITH_INSTRUMENTS).unwrap());
    write_log(&fixture, LOG);
    std::fs::write(fixture.source().join("overview.jsonl"), "{}\n").unwrap();
    fixture
}

fn write_log(fixture: &Fixture, log: &str) {
    std::fs::write(fixture.source().join("notes.jsonl"), log).unwrap();
}

/// The instrument's entry in the report: the count, the reason, and whether
/// there is a message.
fn notes(report: &Report) -> (u64, Option<Reason>, bool) {
    let notes = &report.notes[0];
    (notes.count, notes.reason, notes.message.is_some())
}

fn hash_of(path: &Path) -> String {
    crate::copy::to_hex(&crate::copy::hash_file(path).unwrap())
}

#[test]
fn the_notes_become_a_midi_file_beside_the_tracks() {
    let fixture = fixture();
    let report = fixture.run();
    assert_eq!((report.complete, notes(&report)), (true, (1, None, false)));
    assert!(report.archived.contains(&"synth.mid".to_owned()));
    let path = fixture.target().join("synth.mid");
    let track = reader::read(&std::fs::read(&path).unwrap()).remove(1);
    assert_eq!(
        track.messages,
        [(480, vec![0x90, 60, 100]), (2050, vec![0x80, 60, 64])]
    );
    let synth = fixture.summary()["instruments"][0].clone();
    assert_eq!(
        (&synth["file"], &synth["notes"]),
        (&"synth.mid".into(), &1.into())
    );
    assert_eq!(synth["sha256"], hash_of(&path));
    assert!(!fixture.source().exists());
}

#[test]
fn a_crash_between_any_two_steps_never_loses_the_notes() {
    let expected = fixture();
    expected.run();
    let expected = files(&expected.target());
    for naming in [Naming::Rename, Naming::Link] {
        let mut step = 1;
        loop {
            let fixture = fixture();
            if !fixture.crash_at(step, naming) {
                break;
            }
            let has_log = files(&fixture.source()).contains_key("notes.jsonl");
            let archived = files(&fixture.target());
            assert!(
                has_log || archived.get("synth.mid") == expected.get("synth.mid"),
                "no notes after step {step} by {naming:?}"
            );
            let report = fixture.run();
            assert_eq!(
                (report.complete, notes(&report).0),
                (true, 1),
                "after step {step} by {naming:?}: {report:?}"
            );
            assert_eq!(
                files(&fixture.target()),
                expected,
                "after step {step} by {naming:?}"
            );
            assert!(!fixture.source().exists());
            step += 1;
        }
        // The file has at least 5 steps of its own, like each track.
        assert!(step > 25, "only {step} steps by {naming:?}");
    }
}

#[test]
fn a_later_run_keeps_the_file_and_changes_the_markers() {
    let mut fixture = fixture();
    fixture.run();
    let before = files(&fixture.target());
    fixture
        .session
        .markers
        .push(marker("count-in", "2026-12-22T00:15:02.13Z"));
    let report = fixture.run();
    assert_eq!((report.complete, notes(&report)), (true, (1, None, false)));
    let after = files(&fixture.target());
    assert_eq!(after["synth.mid"], before["synth.mid"]);
    assert_ne!(after["session.yaml"], before["session.yaml"]);
    assert_eq!(fixture.summary()["instruments"][0]["notes"], 1);
}

#[test]
fn notes_that_no_run_can_get_back_leave_the_session_complete() {
    let broken = |change: &dyn Fn(&Fixture)| {
        let fixture = fixture();
        change(&fixture);
        let report = fixture.run();
        assert!(report.complete && report.failed.is_empty(), "{report:?}");
        assert!(!fixture.source().exists());
        assert!(fixture.target().join("kick.wav").exists());
        notes(&report)
    };
    let missing = (0, Some(Reason::Missing), true);
    let log = |fixture: &Fixture| fixture.source().join("notes.jsonl");
    let no_log = broken(&|fixture| std::fs::remove_file(log(fixture)).unwrap());
    assert_eq!(no_log, missing);
    let no_file = broken(&|fixture| {
        fixture.run();
        std::fs::remove_file(fixture.target().join("synth.mid")).unwrap();
    });
    assert_eq!(no_file, missing);
    let changed = broken(&|fixture| {
        fixture.run();
        std::fs::write(fixture.target().join("synth.mid"), "edited").unwrap();
    });
    assert_eq!(changed, (0, Some(Reason::NameConflict), true));
}

#[test]
fn an_archive_that_refuses_the_file_gets_it_from_a_later_run() {
    let fixture = fixture();
    // A directory in the way of the copy is one way to fail a write.
    let partial = fixture.target().join(".synth.mid.partial");
    std::fs::create_dir_all(&partial).unwrap();
    let report = fixture.run();
    assert_eq!((report.complete, report.exit_status()), (false, 1));
    assert_eq!(report.failed[0].file.as_deref(), Some("synth.mid"));
    assert_eq!(notes(&report), (0, Some(Reason::CopyFailed), false));
    // The audio is in the archive, and only the log waits.
    assert!(fixture.target().join("kick.wav").exists());
    assert!(!fixture.source().join("kick.wav").exists());
    assert_eq!(files(&fixture.source())["notes.jsonl"], LOG.as_bytes());

    std::fs::remove_dir(&partial).unwrap();
    let report = fixture.run();
    assert_eq!((report.complete, notes(&report)), (true, (1, None, false)));
    assert_eq!(fixture.summary()["instruments"][0]["file"], "synth.mid");
    assert!(!fixture.source().exists());
}

#[test]
fn a_foreign_file_with_the_name_is_never_replaced() {
    let fixture = fixture();
    std::fs::create_dir_all(fixture.target()).unwrap();
    std::fs::write(fixture.target().join("synth.mid"), "another take").unwrap();
    let report = fixture.run();
    assert_eq!((report.complete, report.exit_status()), (false, 3));
    assert_eq!(files(&fixture.target())["synth.mid"], b"another take");
    assert!(fixture.source().join("notes.jsonl").exists());
}

#[test]
fn a_log_of_notes_in_a_session_without_instruments_is_not_deleted() {
    let mut fixture = fixture();
    fixture.session.instruments.clear();
    let report = fixture.run();
    assert_eq!(report.failed[0].reason, Reason::UnknownFile);
    assert!(fixture.source().join("notes.jsonl").exists());
    assert!(report.notes.is_empty());
}

#[test]
fn a_log_that_the_outbox_cannot_read_waits_for_a_later_run() {
    // Reading the first byte of this file fails with EIO, and a directory
    // fails with EISDIR.
    for fault in ["/proc/self/mem", "/proc/self"] {
        let fixture = fixture();
        let log = fixture.source().join("notes.jsonl");
        std::fs::remove_file(&log).unwrap();
        symlink(fault, &log).unwrap();
        let report = fixture.run();
        assert_eq!((report.complete, report.exit_status()), (false, 1));
        let failure = &report.failed[0];
        assert_eq!(
            (failure.file.as_deref(), failure.reason),
            (Some("notes.jsonl"), Reason::OutboxFailed)
        );
        assert_eq!(notes(&report), (0, Some(Reason::OutboxFailed), true));
        assert!(fixture.target().join("kick.wav").exists());
        assert!(!fixture.target().join("synth.mid").exists());
        assert!(log.is_symlink(), "the log is gone after {fault}");

        std::fs::remove_file(&log).unwrap();
        write_log(&fixture, LOG);
        let report = fixture.run();
        assert_eq!((report.complete, notes(&report)), (true, (1, None, false)));
        assert_eq!(fixture.summary()["instruments"][0]["file"], "synth.mid");
        assert!(!fixture.source().exists());
    }
}

/// The log with a line of zeros, one with a wrong message, and one that was
/// cut short.
fn broken_log() -> String {
    let wrong = r#"{"message":{"at":1,"port":"synth/keys","bytes":"9x"}}"#;
    format!("\0\0\n{wrong}\n{LOG}{{\"mess")
}

#[test]
fn a_log_with_broken_lines_goes_to_the_archive_beside_the_midi_file() {
    let whole = fixture();
    whole.run();
    assert!(!files(&whole.target()).contains_key("notes.jsonl"));

    let fixture = fixture();
    write_log(&fixture, &broken_log());
    let report = fixture.run();
    assert_eq!((report.complete, notes(&report)), (true, (1, None, true)));
    assert_eq!(report.notes[0].lost, 3);
    assert!(report.archived.contains(&"notes.jsonl".to_owned()));
    let archived = files(&fixture.target());
    assert_eq!(archived["notes.jsonl"], broken_log().as_bytes());
    assert_eq!(archived["synth.mid"], files(&whole.target())["synth.mid"]);
    assert_eq!(fixture.summary()["instruments"][0]["lost"], 3);
    assert!(!fixture.source().exists());
}

#[test]
fn a_crash_never_loses_a_log_with_broken_lines() {
    let mut step = 1;
    loop {
        let fixture = fixture();
        write_log(&fixture, &broken_log());
        if !fixture.crash_at(step, Naming::Rename) {
            break;
        }
        let kept = [fixture.source(), fixture.target()].iter().any(|at| {
            files(at)
                .get("notes.jsonl")
                .is_some_and(|log| log == broken_log().as_bytes())
        });
        assert!(kept, "no log after step {step}");
        let report = fixture.run();
        assert!(report.complete, "after step {step}: {report:?}");
        assert_eq!(
            files(&fixture.target())["notes.jsonl"],
            broken_log().as_bytes()
        );
        step += 1;
    }
    assert!(step > 30, "only {step} steps");
}

#[test]
fn a_broken_log_that_the_archive_refuses_stays_in_the_outbox() {
    let fixture = fixture();
    write_log(&fixture, &broken_log());
    let partial = fixture.target().join(".notes.jsonl.partial");
    std::fs::create_dir_all(&partial).unwrap();
    let report = fixture.run();
    assert_eq!((report.complete, report.exit_status()), (false, 1));
    assert_eq!(report.failed[0].file.as_deref(), Some("notes.jsonl"));
    assert!(fixture.source().join("notes.jsonl").exists());

    std::fs::remove_dir(&partial).unwrap();
    let report = fixture.run();
    assert_eq!((report.complete, notes(&report)), (true, (1, None, true)));
    assert_eq!(
        files(&fixture.target())["notes.jsonl"],
        broken_log().as_bytes()
    );
}

#[test]
fn a_log_that_no_midi_file_can_hold_goes_to_the_archive() {
    let fixture = fixture();
    let rate = |rate: u32| format!("\"sampleRate\":{rate}");
    let gaps = fixture.source().join("gaps.jsonl");
    let log = std::fs::read_to_string(&gaps).unwrap();
    let start: serde_json::Value = serde_json::from_str(log.lines().next().unwrap()).unwrap();
    let was = start["start"]["sampleRate"].as_u64().unwrap() as u32;
    // The format has no division for this rate.
    std::fs::write(&gaps, log.replace(&rate(was), &rate(44_101))).unwrap();
    let report = fixture.run();
    assert!(report.complete, "{report:?}");
    assert_eq!(notes(&report), (0, Some(Reason::CopyFailed), true));
    assert_eq!(files(&fixture.target())["notes.jsonl"], LOG.as_bytes());
}

#[test]
fn a_session_without_tracks_archives_the_notes_of_each_sequencer() {
    let fixture = Fixture::of(Session::parse(OF_SEQUENCERS).unwrap());
    write_log(&fixture, &LOG.replace("synth/keys", "drums/notes"));
    let report = fixture.run();
    assert!(report.complete && report.failed.is_empty(), "{report:?}");
    let counts: Vec<_> = report.notes.iter().map(|each| each.count).collect();
    assert_eq!(counts, [0, 1]);
    assert!(report.started_at.is_some());
    let archived: Vec<_> = files(&fixture.target()).into_keys().collect();
    assert_eq!(archived, ["click.mid", "drums.mid", "session.yaml"]);
    assert_eq!(fixture.summary()["frames"], 2050);
    assert!(!fixture.source().exists());
}
