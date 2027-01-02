//! Runs the built program.

use std::io::{BufRead, BufReader, Read, Write};
use std::net::TcpStream;
use std::process::{Child, Command, Output, Stdio};

use rustix::process::{Pid, Signal, kill_process};

fn frames(arguments: &[&str]) -> Command {
    let mut command = Command::new(env!("CARGO_BIN_EXE_frames"));
    command.args(arguments).stderr(Stdio::piped());
    command
}

/// Starts the program on a free port, and returns the port that it logs.
fn start(arguments: &[&str]) -> (Child, String) {
    let mut program = frames(arguments).args(["--port", "0"]).spawn().unwrap();
    let mut line = String::new();
    let mut log = BufReader::new(program.stderr.take().unwrap());
    log.read_line(&mut line).unwrap();
    let port = line.trim().strip_prefix("frames: listening on port ");
    (program, port.expect(&line).to_string())
}

fn get(port: &str, path: &str) -> String {
    let mut stream = TcpStream::connect(format!("127.0.0.1:{port}")).unwrap();
    let request = format!("GET {path} HTTP/1.1\r\nHost: pod\r\nConnection: close\r\n\r\n");
    stream.write_all(request.as_bytes()).unwrap();
    let mut answer = String::new();
    stream.read_to_string(&mut answer).unwrap();
    answer
}

#[test]
fn each_program_serves_until_sigterm() {
    let outbox = tempfile::tempdir().unwrap();
    let directory = outbox.path().to_str().unwrap();
    let socket = "/nonexistent/plate-solver.sock";
    let cases = [
        (
            vec!["outbox", "--outbox", directory, "--plate-solver", socket],
            "/outbox",
            "HTTP/1.1 200 OK",
        ),
        (
            vec!["solver", "--plate-solver", socket],
            "/catalog",
            "HTTP/1.1 503 Service Unavailable",
        ),
    ];
    for (arguments, path, want) in cases {
        let (mut program, port) = start(&arguments);
        let answer = get(&port, path);
        assert!(answer.starts_with(want), "{answer}");
        // This connection is open and idle when the program ends.
        let _idle = TcpStream::connect(format!("127.0.0.1:{port}")).unwrap();
        kill_process(Pid::from_child(&program), Signal::TERM).unwrap();
        assert_eq!(program.wait().unwrap().code(), Some(0));
    }
}

#[test]
fn a_wrong_argument_says_what_is_wrong() {
    let cases: [(&[&str], &str); 7] = [
        (&[], "\"\" is not outbox or solver"),
        (&["promote"], "\"promote\" is not outbox or solver"),
        (&["solver"], "--plate-solver is missing"),
        (
            &["solver", "--plate-solver"],
            "--plate-solver needs a value",
        ),
        (
            &["solver", "--outbox", "/o"],
            "unknown argument \"--outbox\"",
        ),
        (
            &["outbox", "--frames", "/o"],
            "unknown argument \"--frames\"",
        ),
        (&["outbox", "--port", "http"], "invalid digit"),
    ];
    for (arguments, want) in cases {
        let Output { status, stderr, .. } = frames(arguments).output().unwrap();
        assert_eq!(status.code(), Some(1), "{arguments:?}");
        let text = String::from_utf8(stderr).unwrap();
        assert!(text.contains(want), "{arguments:?}: {text}");
    }
    let help = frames(&["--help"]).output().unwrap();
    assert!(help.status.success() && help.stdout.starts_with(b"usage: frames outbox"));
}
