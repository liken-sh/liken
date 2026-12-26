use std::fs;
use std::path::PathBuf;

use tempfile::TempDir;

use super::*;
use crate::beside::Saved;
use crate::levels::Levels;
use crate::midi::device::Device;
use crate::midi::device::tests::Cable;
use crate::midi::ports::tests::FRAMED;
use crate::session::tests::WITH_INSTRUMENTS;
use crate::state::{Reason, State};

const SECOND: u64 = 1_000_000_000;

/// A session's directory, and a cable for each port of its synthesizer.
struct Rig {
    directory: TempDir,
    session: Session,
    keys: Cable,
    panel: Cable,
    board: Board,
}

impl Rig {
    fn new() -> Self {
        let directory = tempfile::tempdir().unwrap();
        let mut session = Session::parse(WITH_INSTRUMENTS).unwrap();
        let [keys, panel] = ["keys", "panel"].map(|name| Cable::new(directory.path(), name));
        for (port, cable) in session.instruments[0].ports.iter_mut().zip([&keys, &panel]) {
            port.device = cable.path.to_str().unwrap().into();
        }
        fs::create_dir(directory.path().join("session")).unwrap();
        Self {
            directory,
            session,
            keys,
            panel,
            board: Board::new(State::not_capturing(Reason::Connecting, "Waiting")),
        }
    }

    fn session_directory(&self) -> PathBuf {
        self.directory.path().join("session")
    }

    /// Starts a recorder whose files have this many frames already.
    fn recorder(&self, frames: u64) -> Recorder {
        let wake = Wake::new().unwrap();
        let beside = Beside::new(4, Levels::new(4), wake.clone());
        beside.begin(frames, Some(48_000), &[]);
        let instruments = self.session.instruments.iter();
        let names = instruments.map(|i| i.name.clone()).collect();
        let overview = Arc::new(Mutex::new(overview::Notes::new(names)));
        let keeper = Keeper::new(
            &self.session_directory(),
            &self.session.instruments,
            Arc::clone(&overview),
            beside.clone(),
            self.board.clone(),
            FRAMED,
        );
        Recorder {
            keeper,
            beside,
            overview,
        }
    }

    fn lines(&self) -> Vec<Line> {
        let mut lines = Vec::new();
        let path = self.session_directory().join(notes::FILE_NAME);
        journal::read(&path, |line| lines.push(line)).unwrap();
        lines
    }

    fn state(&self) -> InstrumentState {
        self.board.current().notes.unwrap()["synth"].clone()
    }
}

struct Recorder {
    keeper: Keeper,
    beside: Beside,
    overview: Overview,
}

impl Recorder {
    /// A tenth of a second of audio that ends at this time and frame.
    fn audio_until(&self, at: u64, frame: u64) {
        self.beside.saved(Saved {
            anchor: Anchor {
                at,
                frame,
                sample_rate: 48_000,
            },
            frames: 4800,
            samples: &[0.5; 4 * 4800],
        });
    }

    fn seconds(&self) -> Vec<(u32, Vec<(u8, u16)>)> {
        lock(&self.overview).copy(0, 1)
    }
}

fn note(at: u64, bytes: &str) -> Line {
    Line::Message {
        at,
        port: "synth/keys".into(),
        bytes: bytes.into(),
    }
}

#[test]
fn the_log_has_the_notes_and_the_anchors_of_each_run() {
    let mut rig = Rig::new();
    rig.keys.play(SECOND / 2, &[0x90, 60, 100]);
    let mut first = rig.recorder(0);
    first.audio_until(SECOND, 4800);
    assert!(first.keeper.turn());
    rig.keys.play(SECOND + 5, &[0x80, 60, 0]);
    rig.panel.play(SECOND + 6, &[0xF0, 1, 0xF7]);
    assert!(first.keeper.turn());
    drop(first);
    let panel = Line::Message {
        at: SECOND + 6,
        port: "synth/panel".into(),
        bytes: "f001f7".into(),
    };
    let anchor = |at, frame| Line::Anchor { at, frame };
    let mut want = vec![
        Line::Run { frame: 0 },
        note(SECOND / 2, "903c64"),
        anchor(SECOND, 4800),
        note(SECOND + 5, "803c00"),
        panel,
    ];
    assert_eq!(rig.lines(), want);
    assert_eq!((rig.state().capturing, rig.state().count), (true, 1));

    // The machine started again, and the first recorder was killed.
    let mut second = rig.recorder(9600);
    rig.keys.play(7, &[0x90, 62, 100]);
    assert!(second.keeper.turn());
    second.audio_until(SECOND / 10, 14_400);
    second.beside.close();
    assert!(!second.keeper.turn());
    want.extend([
        Line::Run { frame: 9600 },
        note(7, "903e64"),
        anchor(SECOND / 10, 14_400),
    ]);
    assert_eq!(rig.lines(), want);
    assert_eq!(rig.state().count, 2);
}

#[test]
fn a_port_that_leaves_is_in_the_state_and_in_the_log() {
    let mut rig = Rig::new();
    let mut recorder = rig.recorder(0);
    assert!(recorder.keeper.turn());
    assert!(rig.state().capturing);
    rig.keys.player = None;
    recorder.keeper.midi.wait(&Wake::new().unwrap(), None);
    recorder.keeper.turn();
    let state = rig.state();
    assert_eq!(
        (state.capturing, state.reason),
        (false, Some(NotesReason::PortFailed))
    );
    assert!(
        state
            .message
            .unwrap()
            .starts_with("The port keys: reading ")
    );
    assert_eq!(state.lost, 1);
    assert!(matches!(&rig.lines()[1], Line::Lost { port, .. } if port == "synth/keys"));
}

#[test]
fn a_port_without_a_claim_leaves_the_others_running() {
    let mut rig = Rig::new();
    rig.session.instruments[0].ports[0].device = String::new();
    rig.panel.play(1, &[0x90, 60, 100]);
    let mut recorder = rig.recorder(0);
    recorder.keeper.turn();
    let state = rig.state();
    assert_eq!(
        (state.capturing, state.reason, state.count),
        (false, Some(NotesReason::PortMissing), 1)
    );
}

#[test]
fn a_kernel_without_times_is_a_warning() {
    let rig = Rig::new();
    let mut recorder = rig.recorder(0);
    let devices = Devices {
        open: Device::open,
        ..FRAMED
    };
    let sources = vec![devices.source("keys", rig.keys.path.to_str().unwrap())];
    recorder.keeper.midi = Ports::new(sources, devices);
    recorder.keeper.turn();
    let state = rig.state();
    assert!(state.capturing);
    assert!(
        state
            .message
            .unwrap()
            .starts_with("The kernel gives no times")
    );
}

#[test]
fn notes_wait_for_an_outbox_that_refuses_them() {
    let mut rig = Rig::new();
    fs::remove_dir(rig.session_directory()).unwrap();
    let mut recorder = rig.recorder(0);
    rig.keys.play(1, &[0x90, 60, 100]);
    assert!(recorder.keeper.turn());
    assert_eq!(rig.state().reason, Some(NotesReason::OutboxFailed));
    fs::create_dir(rig.session_directory()).unwrap();
    assert!(recorder.keeper.turn());
    assert!(rig.state().capturing);
    assert_eq!(rig.lines(), [Line::Run { frame: 0 }, note(1, "903c64")]);
}

#[test]
fn notes_that_find_no_space_are_a_loss_that_the_log_has_later() {
    let mut rig = Rig::new();
    fs::remove_dir(rig.session_directory()).unwrap();
    let mut recorder = rig.recorder(0);
    // The run and one more line fit.
    recorder.keeper.log.limit(100);
    for at in 1..=3 {
        rig.keys.play(at, &[0x90, 60, 100]);
    }
    recorder.keeper.turn();
    assert_eq!(rig.state().lost, 1);
    fs::create_dir(rig.session_directory()).unwrap();
    recorder.keeper.turn();
    recorder.keeper.turn();
    let lost = Line::Lost {
        at: 2,
        port: "synth/keys".into(),
    };
    assert_eq!(
        rig.lines(),
        [Line::Run { frame: 0 }, note(1, "903c64"), lost]
    );
}

#[test]
fn the_overview_places_the_notes_and_survives_a_restart() {
    let mut rig = Rig::new();
    // This key goes down before there is any audio.
    rig.keys.play(SECOND, &[0x90, 60, 100]);
    let mut first = rig.recorder(0);
    assert!(first.keeper.turn());
    assert_eq!(first.seconds(), []);
    // The frame 48000 is at 2 seconds of the kernel's clock.
    first.audio_until(2 * SECOND, 48_000);
    first.keeper.turn();
    assert_eq!(first.seconds(), [(0, vec![(60, 1000)])]);
    rig.keys.play(2 * SECOND + SECOND / 4, &[0xB0, 123, 0]);
    first.keeper.turn();
    first.audio_until(4 * SECOND, 3 * 48_000);
    first.keeper.turn();
    let want = [(0, vec![(60, 1000)]), (1, vec![(60, 250)])];
    assert_eq!(first.seconds(), want);
    drop(first);

    let second = rig.recorder(3 * 48_000);
    assert_eq!(second.seconds(), want);
    assert_eq!(lock(second.beside.tracks()).seconds(), 3);
}

#[test]
fn a_session_without_instruments_has_no_notes_and_keeps_its_overview() {
    let mut rig = Rig::new();
    rig.session.instruments.clear();
    announce(&rig.board, &rig.session.instruments);
    let mut recorder = rig.recorder(0);
    recorder.audio_until(SECOND, 4800);
    recorder.keeper.turn();
    assert_eq!(rig.board.current().notes, None);
    let names: Vec<_> = fs::read_dir(rig.session_directory())
        .unwrap()
        .map(|entry| entry.unwrap().file_name())
        .collect();
    assert_eq!(names, [overview::FILE_NAME]);
}

#[test]
fn a_recorder_without_ports_ends_the_run_before_it() {
    let mut rig = Rig::new();
    rig.keys.play(1, &[0x90, 60, 100]);
    rig.recorder(0).keeper.turn();
    rig.session.instruments.clear();
    rig.recorder(9600).keeper.turn();
    assert_eq!(rig.lines().last(), Some(&Line::Run { frame: 9600 }));
}

#[test]
fn the_thread_saves_the_last_notes_and_ends() {
    let mut rig = Rig::new();
    announce(&rig.board, &rig.session.instruments);
    assert_eq!(rig.state().reason, Some(NotesReason::Starting));
    let wake = Wake::new().unwrap();
    let beside = Beside::new(4, Levels::new(4), wake.clone());
    beside.begin(0, None, &[]);
    let overview = Arc::new(Mutex::new(overview::Notes::new(vec!["synth".into()])));
    let handle = Handle::start(
        &rig.session_directory(),
        &rig.session,
        overview,
        beside,
        wake,
        rig.board.clone(),
        FRAMED,
    );
    rig.keys.play(1, &[0x90, 60, 100]);
    handle.finish(Duration::from_secs(10));
    assert_eq!(rig.lines(), [Line::Run { frame: 0 }, note(1, "903c64")]);
}

#[test]
fn many_messages_without_audio_lose_no_note() {
    let mut rig = Rig::new();
    let mut recorder = rig.recorder(0);
    recorder.audio_until(SECOND, 4800);
    recorder.keeper.turn();
    // An expression pedal moves for 90 seconds while the interface is away.
    for tick in 1..=900 {
        let moves = [0xB0, 11, 80].repeat(100);
        rig.keys.play(SECOND + tick * SECOND / 10, &moves);
        recorder.keeper.turn();
    }
    let frames = 91 * 48_000 + 4800;
    rig.keys.play(92 * SECOND - SECOND / 20, &[0x90, 60, 100]);
    recorder.audio_until(92 * SECOND, frames);
    recorder.beside.close();
    recorder.keeper.turn();
    assert_eq!((rig.state().count, rig.state().lost), (1, 0));
    let lines = rig.lines();
    let messages = lines
        .iter()
        .filter(|line| matches!(line, Line::Message { .. }));
    assert_eq!(messages.count(), 90_001);
}

#[test]
fn a_keyboard_that_plays_two_instruments_is_open_once_and_heard_by_both() {
    let mut rig = Rig::new();
    let mut second = rig.session.instruments[0].clone();
    second.name = "sampler".into();
    second.ports.truncate(1);
    second.ports[0].name = "pads".into();
    rig.session.instruments.push(second);
    let mut recorder = rig.recorder(0);
    // Two readers of one cable would each get a part of the messages.
    for at in 0..20 {
        rig.keys.play(SECOND + at, &[0x90, 40 + at as u8, 100]);
        recorder.keeper.turn();
    }
    recorder.audio_until(2 * SECOND, 48_000);
    recorder.keeper.turn();
    let states = rig.board.current().notes.unwrap();
    assert_eq!(
        [&states["synth"], &states["sampler"]].map(|s| s.count),
        [20; 2]
    );
    let overview = lock(&recorder.overview);
    assert_eq!(overview.copy(0, 1), overview.copy(1, 1));
    assert_eq!(overview.copy(1, 1)[0].1.len(), 20);
    let lines = rig.lines();
    for port in ["synth/keys", "sampler/pads"] {
        let count = lines
            .iter()
            .filter(|line| matches!(line, Line::Message { port: of, .. } if of == port))
            .count();
        assert_eq!(count, 20, "of {port}");
    }
    let log = rig.session_directory().join(notes::FILE_NAME);
    for instrument in &rig.session.instruments {
        let score = notes::score::write(&log, instrument, 48_000, 48_000, &mut io::sink());
        assert_eq!(score.unwrap().count, 20, "of {}", instrument.name);
    }
}
