//! The program media-player, with a script in the place of mpv.

use std::ffi::OsStr;
use std::fs;
use std::os::unix::fs::PermissionsExt;
use std::os::unix::process::ExitStatusExt;
use std::path::Path;
use std::process::{Command, Output, Stdio};

use tempfile::TempDir;

/// A folder with a script named mpv.
fn mpv(script: &str) -> TempDir {
    let folder = TempDir::new().unwrap();
    let path = folder.path().join("mpv");
    fs::write(&path, format!("#!/bin/sh\n{script}\n")).unwrap();
    fs::set_permissions(&path, fs::Permissions::from_mode(0o755)).unwrap();
    folder
}

/// The program, which finds this mpv before any other.
fn player(mpv: &Path) -> Command {
    let mut command = Command::new(env!("CARGO_BIN_EXE_media-player"));
    command.env("PATH", format!("{}:/usr/bin:/bin", mpv.display()));
    command
}

fn text(bytes: Vec<u8>) -> String {
    String::from_utf8(bytes).unwrap()
}

#[test]
fn mpv_has_the_arguments_the_environment_and_the_process() {
    let mpv = mpv(r#"echo "$$"; echo "$TZ"; printf '%s\n' "$@""#);
    let child = player(mpv.path())
        .args(["/media/0/a film.mkv"])
        .env("MEDIA_PLAY_START", "0:10:00")
        .env("TZ", "Europe/Paris")
        .stdout(Stdio::piped())
        .spawn()
        .unwrap();
    let id = child.id();
    let output = text(child.wait_with_output().unwrap().stdout);
    let lines: Vec<&str> = output.lines().collect();
    assert_eq!(
        lines[..3],
        [&id.to_string(), "Europe/Paris", "--vo=dmabuf-wayland"]
    );
    assert_eq!(
        lines[lines.len() - 3..],
        ["--start=0:10:00", "--", "/media/0/a film.mkv"]
    );
}

/// An exec keeps each signal that the process ignores or blocks, and Rust's runtime ignores
/// SIGPIPE, in this test too. So mpv has to have the signals of this test without that one.
#[test]
fn mpv_ignores_and_blocks_no_signal_of_the_program() {
    const SIGPIPE: u64 = 1 << 12;
    let mpv = mpv(r#"exec cat "/proc/$$/status""#);
    let status = text(player(mpv.path()).output().unwrap().stdout);
    let own = fs::read_to_string("/proc/self/status").unwrap();
    assert_eq!(signals(&own, "SigIgn:") & SIGPIPE, SIGPIPE);
    assert_eq!(
        signals(&status, "SigIgn:"),
        signals(&own, "SigIgn:") & !SIGPIPE
    );
    assert_eq!(signals(&status, "SigBlk:"), signals(&own, "SigBlk:"));
    assert_eq!(signals(&status, "SigCgt:"), 0);
}

/// One set of signals in the status of a process, with one bit for each signal.
fn signals(status: &str, set: &str) -> u64 {
    let bits = status.lines().find_map(|line| line.strip_prefix(set));
    u64::from_str_radix(bits.unwrap().trim(), 16).unwrap()
}

#[test]
fn the_exit_code_is_the_one_of_mpv() {
    let mpv = mpv("exit 7");
    let status = player(mpv.path()).status().unwrap();
    assert_eq!(status.code(), Some(7));
}

fn problem(output: Output) -> String {
    assert_eq!(output.status.code(), Some(1));
    text(output.stderr)
}

#[test]
fn a_run_that_cannot_start_says_why() {
    let album = r#"[{"type":"music","hint":"album"}]"#;
    let empty = TempDir::new().unwrap();
    let missing = player(empty.path())
        .env("PATH", empty.path())
        .output()
        .unwrap();
    assert!(problem(missing).starts_with("player: starting mpv: "));

    let output = player(empty.path())
        .env("MEDIA_PRESENTATIONS", album)
        .arg("/missing album")
        .output()
        .unwrap();
    assert!(problem(output).contains(r#"reading the album "/missing album""#));
}

/// The album is a named pipe that nobody writes to, so the program waits while it reads the
/// tags. As PID 1, it would ignore a signal that it has no handler for.
#[test]
fn sigterm_ends_the_program_while_it_reads_an_album() {
    let album = TempDir::new().unwrap();
    let track = album.path().join("01.mp3");
    run("mkfifo", [&track]);
    let mut child = player(album.path())
        .env(
            "MEDIA_PRESENTATIONS",
            r#"[{"type":"music","hint":"album"}]"#,
        )
        .arg(album.path())
        .spawn()
        .unwrap();
    // To open the other end waits until the program reads the file.
    let _held = fs::OpenOptions::new().write(true).open(&track).unwrap();
    run("kill", ["-TERM", &child.id().to_string()]);
    let status = child.wait().unwrap();
    assert_eq!((status.code(), status.signal()), (Some(143), None));
}

fn run<Argument: AsRef<OsStr>, const N: usize>(program: &str, arguments: [Argument; N]) {
    assert!(
        Command::new(program)
            .args(arguments)
            .status()
            .unwrap()
            .success()
    );
}
