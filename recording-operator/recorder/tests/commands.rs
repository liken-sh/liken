//! The program as the kubelet runs it: its arguments, signals, exit
//! status, and termination message.

use std::fs::{self, File};
use std::io::{BufRead, BufReader, Write};
use std::net::{TcpListener, TcpStream};
use std::os::unix::net::UnixStream;
use std::path::{Path, PathBuf};
use std::process::{Command, ExitStatus, Stdio};

use recorder::lock::Lock;
use recorder::report::Report;
use rustix::fs::{CWD, FileType, Mode, mknodat};
use rustix::process::{Pid, Signal, kill_process};
use tempfile::TempDir;

const UID: &str = "6f1c8a52-3f0e-4c5b-9a57-0d5b8f0c7e21";

struct Pod {
    root: TempDir,
}

impl Pod {
    fn new() -> Self {
        let root = tempfile::tempdir().unwrap();
        fs::create_dir_all(root.path().join("outbox").join(UID)).unwrap();
        fs::create_dir(root.path().join("archive")).unwrap();
        Self { root }
    }

    fn path(&self, name: &str) -> PathBuf {
        self.root.path().join(name)
    }

    fn command(&self, command: &str, session: &Path) -> Command {
        let mut recorder = Command::new(env!("CARGO_BIN_EXE_recorder"));
        recorder
            .args([command, "--port=0", "--session"])
            .arg(session)
            .arg("--outbox")
            .arg(self.path("outbox"))
            .arg("--archive")
            .arg(self.path("archive"))
            .arg("--report")
            .arg(self.path("report"))
            .env("PIPEWIRE_NODE", "mixer")
            .stderr(Stdio::piped());
        recorder
    }

    /// The exit status and the termination message.
    fn run(&self, command: &str, session: &Path) -> (ExitStatus, String) {
        let output = self.command(command, session).output().unwrap();
        let message = fs::read_to_string(self.path("report")).unwrap();
        (output.status, message)
    }
}

fn example() -> PathBuf {
    Path::new(env!("CARGO_MANIFEST_DIR")).join("testdata/session.json")
}

#[test]
fn an_archive_run_leaves_its_report_in_the_termination_message() {
    let (status, message) = Pod::new().run("archive", &example());
    let report: Report = serde_json::from_str(&message).unwrap();
    assert_eq!((status.code(), report.failed), (Some(0), vec![]));
}

#[test]
fn a_discarded_session_leaves_the_outbox_and_a_report() {
    let pod = Pod::new();
    let (status, message) = pod.run("discard", &example());
    let example = include_str!("../testdata/report-discard.json");
    assert_eq!(
        (status.code(), message.as_str()),
        (Some(0), example.trim_end())
    );
    assert!(!pod.path("outbox").join(UID).exists());
}

#[test]
fn a_wrong_session_file_ends_every_command_with_status_2_and_the_reason() {
    let pod = Pod::new();
    let session = pod.path("session.json");
    fs::write(&session, "{}").unwrap();
    for command in ["record", "archive", "discard"] {
        let (status, message) = pod.run(command, &session);
        assert_eq!(status.code(), Some(2), "from {command}");
        assert!(message.contains("missing field `uid`"), "got {message:?}");
    }
}

#[test]
fn a_recorder_waits_for_a_locked_session_and_ends_well_when_it_is_stopped() {
    let pod = Pod::new();
    let _held = Lock::try_acquire(&pod.path("outbox").join(UID)).unwrap();
    let mut recorder = pod.command("record", &example()).spawn().unwrap();
    let mut log = BufReader::new(recorder.stderr.take().unwrap()).lines();
    let line = log.next().unwrap().unwrap();
    assert!(
        line.starts_with("recorder: Another process has "),
        "got {line:?}"
    );

    kill_process(Pid::from_child(&recorder), Signal::TERM).unwrap();
    assert_eq!(recorder.wait().unwrap().code(), Some(0));
    assert!(!pod.path("outbox").join(UID).join("kick.wav").exists());
}

#[test]
fn a_recorder_of_a_song_waits_for_its_session_and_then_for_its_node() {
    let pod = Pod::new();
    let example = Path::new(env!("CARGO_MANIFEST_DIR")).join("testdata/session-play-along.json");
    // The PipeWire client doesn't start without this file, and the package
    // of its library doesn't have it.
    fs::write(pod.path("client.conf"), "context.properties = {}\n").unwrap();
    let mut recorder = pod
        .command("record", &example)
        .env("PIPEWIRE_CONFIG_DIR", pod.path(""))
        .env("PIPEWIRE_REMOTE", pod.path("no-pipewire"))
        .spawn()
        .unwrap();
    let mut log = BufReader::new(recorder.stderr.take().unwrap()).lines();
    let waiting = format!("recorder: Waiting for the first audio of the session {UID}");
    assert_eq!(log.next().unwrap().unwrap(), waiting);

    let gaps = include_str!("../testdata/gaps.jsonl");
    fs::write(pod.path("outbox").join(UID).join("gaps.jsonl"), gaps).unwrap();
    wait_for(&mut log, "PipeWire isn't available");
    kill_process(Pid::from_child(&recorder), Signal::TERM).unwrap();
    assert_eq!(recorder.wait().unwrap().code(), Some(0));
    let unchanged = fs::read_to_string(pod.path("outbox").join(UID).join("gaps.jsonl")).unwrap();
    assert_eq!(unchanged, gaps);
}

/// A FIFO in place of a MIDI device, open at the end that plays.
fn cable(path: &Path) -> File {
    mknodat(CWD, path, FileType::Fifo, Mode::from_raw_mode(0o600), 0).unwrap();
    // Opening a FIFO for both directions doesn't wait for a reader.
    let mut both = File::options();
    both.read(true).write(true).open(path).unwrap()
}

/// Reads the program's log up to a line with this text.
fn wait_for(log: &mut impl Iterator<Item = std::io::Result<String>>, text: &str) {
    let found = log.map(Result::unwrap).find(|line| line.contains(text));
    assert!(found.is_some(), "the log never had {text:?}");
}

#[test]
fn a_recorder_saves_notes_while_it_waits_for_audio() {
    let pod = Pod::new();
    let mut keys = cable(&pod.path("keys"));
    let session = Path::new(env!("CARGO_MANIFEST_DIR")).join("testdata/session-instruments.json");
    let mut recorder = pod
        .command("record", &session)
        .env("PIPEWIRE_REMOTE", pod.path("no-pipewire"))
        .env("MIDI_DEVICE_KEYS", pod.path("keys"))
        .env_remove("MIDI_DEVICE_PANEL")
        .spawn()
        .unwrap();
    let mut log = BufReader::new(recorder.stderr.take().unwrap()).lines();
    wait_for(
        &mut log,
        "synth: The port panel: MIDI_DEVICE_PANEL is not set",
    );
    keys.write_all(&[0x90, 60, 100]).unwrap();
    kill_process(Pid::from_child(&recorder), Signal::TERM).unwrap();
    assert_eq!(recorder.wait().unwrap().code(), Some(0));
    let notes = pod.path("outbox").join(UID).join("notes.jsonl");
    let notes = fs::read_to_string(notes).unwrap();
    assert!(
        notes.starts_with("{\"run\":{\"frame\":0}}\n"),
        "got {notes}"
    );
    assert!(
        notes.ends_with("\"port\":\"synth/keys\",\"bytes\":\"903c64\"}}\n"),
        "got {notes}"
    );
}

#[test]
fn a_listener_serves_the_notes_of_its_ports_until_it_is_stopped() {
    let pod = Pod::new();
    let mut keys = cable(&pod.path("keys"));
    let free = TcpListener::bind(("127.0.0.1", 0)).unwrap();
    let port = free.local_addr().unwrap().port();
    drop(free);
    let mut listener = Command::new(env!("CARGO_BIN_EXE_recorder"))
        .args(["listen", &format!("--port={port}")])
        .env("LISTEN_PORTS", "keys=MIDI_DEVICE_KEYS")
        .env("MIDI_DEVICE_KEYS", pod.path("keys"))
        .stderr(Stdio::piped())
        .spawn()
        .unwrap();
    let mut log = BufReader::new(listener.stderr.take().unwrap()).lines();
    wait_for(&mut log, "keys: listening");
    let mut client = TcpStream::connect(("127.0.0.1", port)).unwrap();
    client.write_all(b"GET /notes HTTP/1.1\r\n\r\n").unwrap();
    keys.write_all(&[0x90, 60, 100]).unwrap();
    let mut lines = BufReader::new(client).lines().map(Result::unwrap);
    assert!(lines.any(|line| line.contains("\"notes\":[[60,100,")));
    kill_process(Pid::from_child(&listener), Signal::TERM).unwrap();
    assert_eq!(listener.wait().unwrap().code(), Some(0));
    assert_eq!(lines.last().unwrap(), "");
}

#[test]
fn a_listener_without_a_claim_ends_with_status_2_and_the_reason() {
    let pod = Pod::new();
    let mut listener = pod.command("listen", &example());
    let output = listener
        .env("LISTEN_PORTS", "keys=NO_CLAIM_SETS_THIS")
        .output()
        .unwrap();
    assert_eq!(output.status.code(), Some(2));
    let message = fs::read_to_string(pod.path("report")).unwrap();
    assert!(
        message.contains("NO_CLAIM_SETS_THIS is not set"),
        "got {message:?}"
    );
}

#[test]
fn a_conductor_starts_for_its_client_and_ends_with_the_reason() {
    let pod = Pod::new();
    let _cable = cable(&pod.path("clock"));
    fs::write(pod.path("client.conf"), "context.properties = {}\n").unwrap();
    let mut conductor = Command::new(env!("CARGO_BIN_EXE_recorder"))
        .args(["conduct", "--socket"])
        .arg(pod.path("clock.sock"))
        .env("PIPEWIRE_NODE", "mixer")
        .env("MIDI_DEVICE_CLOCK", pod.path("clock"))
        .env("PIPEWIRE_CONFIG_DIR", pod.path(""))
        .env("PIPEWIRE_REMOTE", pod.path("no-pipewire"))
        .stderr(Stdio::piped())
        .spawn()
        .unwrap();
    let mut log = BufReader::new(conductor.stderr.take().unwrap()).lines();
    wait_for(&mut log, "PipeWire isn't available");
    let mut client = UnixStream::connect(pod.path("clock.sock")).unwrap();
    let mut states = BufReader::new(client.try_clone().unwrap()).lines();
    assert_eq!(states.next().unwrap().unwrap(), r#"{"state":"stopped"}"#);
    let start = r#"{"do":"start","run":"r1","beatsPerMinute":96,"beats":4,"unit":4}"#;
    writeln!(client, "{start}").unwrap();
    let starting = r#"{"state":"starting","run":"r1"}"#;
    assert_eq!(states.next().unwrap().unwrap(), starting);
    kill_process(Pid::from_child(&conductor), Signal::TERM).unwrap();
    assert_eq!(conductor.wait().unwrap().code(), Some(0));
    let last = states.map(Result::unwrap).last().unwrap();
    assert!(last.contains(r#""reason":"Ending""#), "got {last}");
}

#[test]
fn a_conductor_without_a_claim_ends_with_status_2() {
    let output = Command::new(env!("CARGO_BIN_EXE_recorder"))
        .arg("conduct")
        .env_remove("PIPEWIRE_NODE")
        .output()
        .unwrap();
    assert_eq!(output.status.code(), Some(2));
    let log = String::from_utf8(output.stderr).unwrap();
    assert!(log.contains("PIPEWIRE_NODE is not set"), "got {log}");
}
