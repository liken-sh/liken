//! The program as the kubelet runs it: its arguments, signals, exit
//! status, and termination message.

use std::fs;
use std::io::{BufRead, BufReader};
use std::path::{Path, PathBuf};
use std::process::{Command, ExitStatus, Stdio};

use recorder::lock::Lock;
use recorder::report::Report;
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
