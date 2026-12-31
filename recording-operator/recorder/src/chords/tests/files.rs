//! The chords of files, as the recorder leaves them.

use std::f64::consts::TAU;
use std::path::{Path, PathBuf};
use std::sync::Arc;
use std::{fs, io};

use tempfile::TempDir;

use crate::bug::{self, tests::in_a_process};
use crate::chords::job::{Flags, Report, run};
use crate::chords::model;
use crate::chords::program::Chords;
use crate::chords::take::{NoAnswer, Question, TakeAnswer};
use crate::chords::track::Stretch;
use crate::report::{MOST_BYTES, Reason};

const UID: &str = "6f1c8a52-3f0e-4c5b-9a57-0d5b8f0c7e21";
const DIRECTORY: &str = "practice-room/2026-12-21-1915";

/// The directory of a session, in an archive or in an outbox.
struct Session {
    root: TempDir,
    directory: PathBuf,
    rate: u32,
    frames: u32,
}

impl Session {
    fn new(directory: &str, rate: u32, seconds: u32) -> Self {
        let root = tempfile::tempdir().unwrap();
        let session = Self {
            directory: root.path().join(directory),
            root,
            rate,
            frames: rate * seconds,
        };
        fs::create_dir_all(&session.directory).unwrap();
        session.write(
            "session.yaml",
            format!(
                "recording: tuesday-practice\nuid: {UID}\nsampleRate: {rate}\nframes: {}\n",
                session.frames
            ),
        );
        session
    }

    fn archived(rate: u32, seconds: u32) -> Self {
        Self::new(DIRECTORY, rate, seconds)
    }

    fn path(&self, name: &str) -> PathBuf {
        self.directory.join(name)
    }

    fn write(&self, name: &str, body: impl AsRef<[u8]>) {
        fs::write(self.path(name), body).unwrap();
    }

    /// Writes a file as `wav.rs` does.
    fn track(&self, name: &str, sound: impl Fn(f64) -> f64) -> &Self {
        let size = 3 * self.frames;
        let word = |value: u32| value.to_le_bytes();
        let mut body = [
            &b"RIFF"[..],
            &word(72 + size),
            b"WAVEJUNK",
            &word(28),
            &[0; 28],
            b"fmt ",
            &word(16),
            &[1, 0, 1, 0],
            &word(self.rate),
            &word(3 * self.rate),
            &[3, 0, 24, 0],
            b"data",
            &word(size),
        ]
        .concat();
        for frame in 0..self.frames {
            let value = sound(f64::from(frame) / f64::from(self.rate));
            let sample = (value * 8_388_607.0).round() as i32;
            body.extend_from_slice(&sample.to_le_bytes()[..3]);
        }
        self.write(&format!("{name}.wav"), body);
        self
    }

    fn flags(&self, more: &str) -> Flags {
        let root = self.root.path().display();
        let line = format!("--archive {root} --directory {DIRECTORY} --uid {UID} {more}");
        let words: Vec<String> = line.split_whitespace().map(str::to_owned).collect();
        Flags::parse(&words).unwrap()
    }

    fn find(&self, more: &str) -> Report {
        run(&self.flags(more), |line| println!("{line}"))
    }

    fn chords(&self) -> String {
        fs::read_to_string(self.path("chords.yaml")).unwrap()
    }
}

/// Plays G, D, Em, and C below middle C, some seconds each, with a bass and a kick. It's as quiet
/// as a phone at a third of its volume.
fn piano(length: f64) -> impl Fn(f64) -> f64 {
    move |seconds| {
        let chords = [[55, 59, 50], [50, 54, 57], [52, 55, 59], [48, 52, 55]];
        let chord = (seconds / length) as usize % 4;
        let strike = seconds % length % 0.75;
        let tone = |note: i32, partials: i32, fall: f64| -> f64 {
            let hertz = 440.0 * f64::powf(2.0, f64::from(note - 69) / 12.0);
            let partial = |n: i32| 0.5_f64.powi(n) * (TAU * f64::from(n) * hertz * seconds).sin();
            (1..=partials).map(partial).sum::<f64>() * (-fall * strike).exp()
        };
        let hand: f64 = chords[chord].iter().map(|note| tone(*note, 6, 2.0)).sum();
        let kick = seconds % 1.0;
        let kick = 2.0 * (-15.0 * kick).exp() * (TAU * 50.0 * kick).sin();
        0.005 * (1.5 * tone([31, 38, 40, 36][chord], 4, 1.0) + hand + kick)
    }
}

/// The program before this one wrote the file of the example, for the same sound.
#[test]
fn the_chords_of_a_session() {
    let session = Session::archived(16000, 60);
    // Two songs, and the second one has other times.
    let song = |seconds: f64| match seconds {
        ..25.0 => piano(4.0)(seconds),
        33.0..53.0 => piano(4.0)(seconds - 33.0),
        _ => 0.0,
    };
    session.track("left", |seconds| 0.7 * song(seconds));
    session.track("right", |seconds| 1.3 * song(seconds));
    session.track("silent", |_| 0.0);
    let report = session.find("--input piano=left,right --input singer=silent");
    assert_eq!((report.exit_status(), &report.failed[..]), (0, &[][..]));
    assert_eq!(
        session.chords(),
        include_str!("../../../testdata/chords-of-a-session.yaml")
    );
}

/// More chords than an ear keeps, and a file that ends in the middle of one.
#[test]
fn a_long_session_loses_no_chord() {
    let session = Session::archived(8000, 300);
    // Its sines take longer than the ear, so it repeats eight chords.
    let play = piano(1.0);
    let bars: Vec<f64> = (0..64000).map(|at| play(f64::from(at) / 8000.0)).collect();
    session.track("piano", |seconds| {
        bars[(seconds * 8000.0).round() as usize % 64000]
    });
    assert_eq!(session.find("--input piano=piano").exit_status(), 0);
    let text = session.chords();
    let number = |line: &str, name: &str| -> u32 {
        let rest = line.split_once(name).unwrap().1;
        rest.split(',').next().unwrap().parse().unwrap()
    };
    let chords: Vec<(u32, u32)> = text
        .lines()
        .filter(|line| line.contains("{offset"))
        .map(|line| {
            (
                number(line, "offsetFrames: "),
                number(line, "lengthFrames: "),
            )
        })
        .collect();
    assert!((285..=305).contains(&chords.len()), "{}", chords.len());
    let follows = chords.windows(2).all(|two| two[0].0 + two[0].1 <= two[1].0);
    assert!(follows, "{text}");
    let last = chords.last().unwrap();
    assert!(
        (298 * 8000..=300 * 8000).contains(&(last.0 + last.1)),
        "{last:?}"
    );
}

type Spoil = fn(&Session);

#[test]
fn what_keeps_the_chords_from_the_archive() {
    let cases: [(&str, Spoil, u8, Reason, &str, &str); 9] = [
        (
            "no session.yaml",
            |session| fs::remove_file(session.path("session.yaml")).unwrap(),
            3,
            Reason::Missing,
            "session.yaml",
            "the archive has no practice-room/2026-12-21-1915/session.yaml",
        ),
        (
            "no directory",
            |session| fs::remove_dir_all(&session.directory).unwrap(),
            3,
            Reason::Missing,
            "session.yaml",
            "the archive has no practice-room",
        ),
        (
            "another session",
            |session| session.write("session.yaml", "uid: other\nsampleRate: 16000\nframes: 1\n"),
            3,
            Reason::NameConflict,
            "session.yaml",
            "belongs to the Recording with uid other",
        ),
        (
            "a session without a rate",
            |session| session.write("session.yaml", format!("uid: {UID}\n")),
            3,
            Reason::NameConflict,
            "session.yaml",
            "doesn't have the sample rate",
        ),
        (
            "no track",
            |session| fs::remove_file(session.path("piano.wav")).unwrap(),
            3,
            Reason::Missing,
            "piano.wav",
            "the archive has no piano.wav",
        ),
        (
            "a track that is too short",
            |session| {
                let file = fs::OpenOptions::new()
                    .write(true)
                    .open(session.path("piano.wav"));
                file.unwrap().set_len(4000).unwrap();
            },
            3,
            Reason::NameConflict,
            "piano.wav",
            "it has 1306 frames, and the stretch is from 0 to 32000",
        ),
        (
            "a track that is no WAVE file",
            |session| session.write("piano.wav", "a note about the piano"),
            3,
            Reason::NameConflict,
            "piano.wav",
            "isn't the track that session.yaml describes",
        ),
        (
            "a file of somebody else",
            |session| session.write("chords.yaml", "G D Em C\n"),
            3,
            Reason::NameConflict,
            "chords.yaml",
            "already has a different file",
        ),
        (
            "a file that nobody can write",
            |session| fs::create_dir(session.path(".chords.yaml.partial")).unwrap(),
            1,
            Reason::CopyFailed,
            "chords.yaml",
            "writing chords.yaml",
        ),
    ];
    for (name, spoil, status, reason, file, says) in cases {
        let session = Session::archived(16000, 2);
        session.track("piano", piano(2.0));
        spoil(&session);
        let report = session.find("--input piano=piano");
        let failure = &report.failed[0];
        assert_eq!(report.exit_status(), status, "{name}: {report:?}");
        assert_eq!(failure.reason, reason, "{name}");
        assert_eq!(failure.file.as_deref(), Some(file), "{name}");
        assert!(failure.message.contains(says), "{name}: {failure:?}");
    }
}

/// A pod that starts again after the file was finished has nothing to do, and keeps what a person
/// changed in it.
#[test]
fn a_file_that_is_finished_stays() {
    let session = Session::archived(16000, 5);
    session.track("piano", piano(2.0));
    let first = session.find("--input piano=piano");
    let corrected = session.chords().replacen("chord: G", "chord: G7", 1);
    assert!(corrected.contains("G7"));
    session.write("chords.yaml", &corrected);
    fs::remove_file(session.path("piano.wav")).unwrap();
    let second = session.find("--input piano=piano");
    assert_eq!((second.exit_status(), &second.model), (0, &first.model));
    assert_eq!(session.chords(), corrected);
}

/// The chords come all the same with a model that nobody can read, as on the screen.
#[test]
fn a_model_that_the_file_cannot_have() {
    let session = Session::archived(16000, 1);
    session.track("piano", |_| 0.0);
    let report = session.find("--input piano=piano --model testdata/no-model");
    assert_eq!(report.exit_status(), 0);
    assert!(!report.model.is_empty() && report.model_failure.is_some());
}

#[test]
fn a_wrong_command_line_of_the_job() {
    let good = format!("--directory {DIRECTORY} --uid u");
    for more in [
        "",
        "--input piano",
        "--input piano=",
        "--input =piano",
        "--input piano=../piano",
        "--input piano=Piano",
        "--input piano=piano more",
        "--input piano=piano --directory ../other",
        "--input piano=piano --directory a/../../b",
        "--input piano=piano --directory /archive",
        "--input piano=piano --directory=",
        "--input piano=piano --uid=",
    ] {
        let line = format!("{good} {more}");
        let words: Vec<String> = line.split_whitespace().map(str::to_owned).collect();
        assert!(Flags::parse(&words).is_err(), "{line}");
    }
}

/// The operator's tests write the same arguments.
#[test]
fn the_arguments_of_the_job() {
    let file = include_str!("../../../testdata/name-chords-arguments.json");
    let arguments: Vec<String> = serde_json::from_str(file).unwrap();
    assert_eq!(arguments[0], "name-chords");
    let flags = Flags::parse(&arguments[1..]).unwrap();
    assert_eq!(flags.archive, Path::new("/archive"));
    assert_eq!((&flags.directory[..], &flags.uid[..]), (DIRECTORY, UID));
    assert_eq!(flags.model.as_deref(), Some(Path::new("/model")));
    let names: Vec<&str> = flags.inputs.iter().map(|input| &input.name[..]).collect();
    assert_eq!(names, ["piano", "vocal"]);
    assert_eq!(flags.inputs[0].tracks, ["piano-left", "piano-right"]);
}

/// The operator's tests read the same examples.
#[test]
fn the_examples_of_a_report() {
    for example in include_str!("../../../testdata/name-chords-report.jsonl").lines() {
        let report: Report = serde_json::from_str(example).unwrap();
        assert_eq!(report.to_termination_message(), example);
    }
}

/// The kubelet keeps 4096 bytes of the report.
#[test]
fn a_long_report_is_cut() {
    let long = "ä".repeat(5000);
    let report = Report {
        model: "own-1".into(),
        model_failure: Some(long.clone()),
        failed: vec![crate::report::Failure {
            file: Some("piano.wav".into()),
            reason: Reason::Missing,
            message: long,
        }],
    };
    let line = report.to_termination_message();
    let back: Report = serde_json::from_str(&line).unwrap();
    assert!(line.len() <= MOST_BYTES, "{} bytes", line.len());
    assert!(back.failed[0].message.ends_with("ä..."));
    assert_eq!(back.failed[0].reason, Reason::Missing);
}

/// Asks about a take in this outbox.
fn ask(outbox: &Path, query: &str) -> Result<TakeAnswer, NoAnswer> {
    let pairs = query.split('&').map(|pair| pair.split_once('=').unwrap());
    let query: Vec<_> = pairs.map(|(a, b)| (a.to_owned(), b.to_owned())).collect();
    let bad = |message| NoAnswer {
        status: "400 Bad Request",
        message,
    };
    let question = Question::read(&query).map_err(bad)?;
    question.answer(outbox, &model::load(None).0, || true)
}

/// A take that nobody can hear must not end the chords of the live view.
#[test]
fn a_bug_in_a_take_ends_only_its_question() {
    let test = "chords::tests::files::a_bug_in_a_take_ends_only_its_question";
    if let Some(output) = in_a_process(test) {
        let says = String::from_utf8_lossy(&output.stderr);
        assert!(output.status.success(), "{says}");
        assert!(says.contains("on purpose"), "{says}");
        return;
    }
    bug::ends_the_process();
    let session = Session::new(UID, 8000, 2);
    session.track("guitar", |_| 0.0);
    let outbox = Some(session.root.path().to_owned());
    let open = || Err(io::ErrorKind::NotFound.into());
    let chords = Chords::new(Vec::new(), None, outbox, Arc::new(open));
    let question = Question {
        uid: UID.into(),
        stretch: Stretch {
            tracks: vec!["guitar".into()],
            rate: 8000,
            from: 0,
            frames: 16_000,
        },
        grid: None,
    };
    let answer = chords.of_take(&question, || panic!("on purpose"));
    assert_eq!(answer.unwrap_err().status, "500 Internal Server Error");
    assert!(chords.of_take(&question, || true).is_ok());
}

/// The operator's test sends this question.
#[test]
fn the_question_of_the_operator() {
    let query = include_str!("../../../testdata/take-question.txt").trim();
    let pairs = query.split('&').map(|pair| pair.split_once('=').unwrap());
    let query: Vec<_> = pairs.map(|(a, b)| (a.to_owned(), b.to_owned())).collect();
    let question = Question::read(&query).unwrap();
    assert_eq!(question.uid, UID);
    let stretch = &question.stretch;
    assert_eq!(stretch.tracks, ["guitar"]);
    assert_eq!(
        (stretch.rate, stretch.from, stretch.frames),
        (48000, 960_000, 480_000)
    );
    let grid = question.grid.unwrap();
    assert_eq!(
        (grid.first, grid.length, grid.meter),
        (960_000, 30_000.0, 4)
    );
}

/// The take begins with the second chord of the files, and has six. A beat has 8240 frames, and
/// doesn't fall on the tenths of a second that an ear knows.
#[test]
fn a_take_in_the_outbox() {
    let session = Session::new(UID, 16000, 30);
    session.track("left", piano(4.12));
    session.track("right", piano(4.12));
    let take =
        format!("recording={UID}&track=left&track=right&rate=16000&from=65920&frames=395520");
    for (grid, near) in [("", 4800), ("&beat=0&beatFrames=8240&beats=4", 0)] {
        let answer = ask(session.root.path(), &format!("{take}{grid}")).unwrap();
        let mut names = Vec::new();
        for chord in &answer.chords {
            let Some(name) = &chord.name else { continue };
            let beat = (chord.from as f64 / 8240.0).round() as i64;
            names.push(format!("{name}@{beat}"));
            let off = (chord.from - beat * 8240).abs();
            assert!(off <= near, "{chord:?} is {off} frames from a beat");
            assert!(chord.from >= 65920 && chord.from + chord.frames <= 65920 + 395_520);
        }
        assert_eq!(names, ["D@8", "Em@16", "C@24", "G@32", "D@40", "Em@48"]);
    }
}

/// A take is a part of files that the recorder still writes. The header then says less than the
/// file has.
#[test]
fn a_take_of_files_that_still_grow() {
    let session = Session::new(UID, 16000, 10);
    session.track("left", piano(2.0));
    let query = format!("recording={UID}&track=left&rate=16000&from=16000&frames=128000");
    let whole = ask(session.root.path(), &query).unwrap();
    let mut body = fs::read(session.path("left.wav")).unwrap();
    body[76..80].copy_from_slice(&48000_u32.to_le_bytes());
    body.extend([1, 2]); // A frame that is half written.
    session.write("left.wav", body);
    assert_eq!(ask(session.root.path(), &query).unwrap(), whole);
    assert!(whole.chords.len() >= 3, "{whole:?}");
}

#[test]
fn what_the_chord_finder_cannot_hear() {
    let session = Session::new(UID, 16000, 2);
    session.track("left", piano(2.0));
    let outbox = session.root.path();
    let elsewhere = tempfile::tempdir().unwrap();
    fs::write(elsewhere.path().join("secret.wav"), "RIFF").unwrap();
    let link = std::os::unix::fs::symlink::<PathBuf, PathBuf>;
    link(
        elsewhere.path().join("secret.wav"),
        session.path("link.wav"),
    )
    .unwrap();
    link(elsewhere.path().into(), outbox.join("elsewhere")).unwrap();
    let mode = rustix::fs::Mode::from_raw_mode(0o644);
    let pipe = session.path("pipe.wav");
    rustix::fs::mknodat(rustix::fs::CWD, &pipe, rustix::fs::FileType::Fifo, mode, 0).unwrap();
    fs::create_dir(session.path("directory.wav")).unwrap();
    let good = format!("recording={UID}&track=left&rate=16000&from=0&frames=16000");
    assert!(ask(outbox, &good).is_ok());
    for (old, new, status, says) in [
        (UID, "0000", "404", "0000"),
        ("left", "banjo", "404", "banjo.wav"),
        ("16000", "48000", "404", "left.wav"),
        ("frames=16000", "frames=99000", "503", "doesn't have all"),
        (UID, "..", "400", "recording"),
        ("left", "../left", "400", "track"),
        ("left", "link", "503", "link.wav: it leads out"),
        (UID, "elsewhere", "503", "elsewhere: it leads out"),
        ("left", "pipe", "404", "pipe.wav"),
        ("left", "directory", "404", "directory.wav"),
        ("track=left&", "", "400", "track"),
        ("&frames=16000", "", "400", "frames"),
        ("rate=16000", "rate=9", "400", "rate"),
        ("from=0", "from=-1", "400", "from"),
        ("from=0", "from=0&beats=4", "400", "beatFrames"),
        (
            "from=0",
            "from=0&beat=0&beats=4&beatFrames=NaN",
            "400",
            "beatFrames",
        ),
    ] {
        let refused = ask(outbox, &good.replacen(old, new, 1)).unwrap_err();
        assert!(refused.status.starts_with(status), "{new}: {refused:?}");
        assert!(refused.message.contains(says), "{new}: {refused:?}");
    }
    let refused = ask(&outbox.join("none"), &good).unwrap_err();
    assert!(
        refused.message.starts_with("opening the outbox"),
        "{refused:?}"
    );
}
