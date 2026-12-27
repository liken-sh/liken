//! The memory of an archive run. The kernel counts it for a whole process, so
//! this test has a process of its own.

use std::fs;
use std::io::{BufWriter, Write};
use std::path::Path;

use recorder::archive;
use recorder::gaps::Start;
use recorder::outbox::Outbox;
use recorder::session::Session;
use recorder::volume::Disk;

const SESSION: &[u8] = include_bytes!("../testdata/session-instruments.json");
const RATE: u32 = 48_000;

/// The bytes of one system exclusive message, such as a dump of the patches.
const DUMP_BYTES: usize = 32 * 1024;

/// Archives a session of a second with this many dumps on each of its two
/// ports, and returns the size of the MIDI file.
fn archive_with_dumps(dumps: u64) -> u64 {
    let root = tempfile::tempdir().unwrap();
    let session = Session::parse(SESSION).unwrap();
    let [outbox, archived] = ["outbox", "archive"].map(|name| root.path().join(name));
    let source = outbox.join(&session.uid);
    fs::create_dir_all(&source).unwrap();
    fs::create_dir(&archived).unwrap();
    let names: Vec<String> = session.tracks.iter().map(|t| t.file_name()).collect();
    let started_at = "2026-12-22T00:15:02.12Z".parse().unwrap();
    let mut files = Outbox::open(Disk, &source, &names).unwrap();
    files
        .start(Start {
            started_at,
            sample_rate: RATE,
            clock: None,
        })
        .unwrap();
    let block = vec![vec![1; 3]; names.len()];
    files.write(RATE.into(), 1, &block).unwrap();
    files.sync(started_at).unwrap();
    drop(files);
    write_log(&source.join("notes.jsonl"), dumps).unwrap();
    let report = archive::run(&session, &outbox, &archived);
    assert!(report.complete, "{report:?}");
    let file = archived.join(&session.directory).join("synth.mid");
    fs::metadata(file).unwrap().len()
}

fn write_log(path: &Path, dumps: u64) -> std::io::Result<()> {
    let mut log = BufWriter::new(fs::File::create(path)?);
    let dump = format!("f0{}f7", "41".repeat(DUMP_BYTES - 2));
    writeln!(log, r#"{{"run":{{"frame":0}}}}"#)?;
    writeln!(log, r#"{{"anchor":{{"at":1000000000,"frame":0}}}}"#)?;
    for at in (1_000_000_000..).take(dumps as usize) {
        for port in ["keys", "panel"] {
            writeln!(
                log,
                r#"{{"message":{{"at":{at},"port":"synth/{port}","bytes":"{dump}"}}}}"#
            )?;
        }
    }
    log.flush()
}

/// The most memory that this process ever had, in KiB.
fn peak() -> u64 {
    let status = fs::read_to_string("/proc/self/status").unwrap();
    let line = status.lines().find(|l| l.starts_with("VmHWM:")).unwrap();
    line.split_whitespace().nth(1).unwrap().parse().unwrap()
}

#[test]
fn a_long_performance_takes_no_more_memory_than_a_short_one() {
    archive_with_dumps(1);
    let before = peak();
    let bytes = archive_with_dumps(200);
    let grown = (peak() - before) * 1024;
    assert!(bytes > 13_000_000, "the file has only {bytes} bytes");
    assert!(
        grown < bytes / 2,
        "a file of {bytes} bytes took {grown} more bytes of memory"
    );
}
