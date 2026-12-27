//! The program as the kubelet runs it: its arguments, its signals, and its
//! exit status. The model is missing, so nothing here needs PipeWire.

use std::io::{BufRead, BufReader, Read, Write};
use std::net::{TcpListener, TcpStream};
use std::process::{Child, Command, Stdio};

use rustix::process::{Pid, Signal, kill_process};

const FLAGS: [&str; 4] = ["run", "--source-node=mixer", "--in=1", "--return=1,2"];

fn splitter(arguments: &[&str]) -> Command {
    let mut splitter = Command::new(env!("CARGO_BIN_EXE_splitter"));
    splitter
        .args(arguments)
        .env("PIPEWIRE_NODE", "mixer-return")
        .stderr(Stdio::piped())
        .stdout(Stdio::piped());
    splitter
}

/// A splitter whose model directory is empty, with a port that was free a
/// moment ago.
fn without_a_model() -> (Child, u16) {
    let listener = TcpListener::bind("[::]:0").unwrap();
    let port = listener.local_addr().unwrap().port();
    drop(listener);
    let port_flag = format!("--port={port}");
    let mut arguments = FLAGS.to_vec();
    arguments.extend(["--model=/nonexistent", &port_flag]);
    let mut child = splitter(&arguments).spawn().unwrap();
    // It reads the model after it listens.
    let mut line = String::new();
    BufReader::new(child.stderr.take().unwrap())
        .read_line(&mut line)
        .unwrap();
    assert!(line.contains("reading /nonexistent/model.json"), "{line}");
    (child, port)
}

#[test]
fn without_a_model_it_says_so_until_it_is_stopped() {
    let (mut child, port) = without_a_model();
    let mut state = TcpStream::connect(("127.0.0.1", port)).unwrap();
    write!(state, "GET /state HTTP/1.1\r\n\r\n").unwrap();
    let mut lines = BufReader::new(state).lines().map(Result::unwrap);
    let line = lines.find(|line| line.starts_with('{')).unwrap();
    assert!(
        line.contains("\"state\":\"failed\",\"message\":\"reading /nonexistent/model.json: No")
    );
    assert!(line.contains("\"model\":null,\"parts\":[]"));

    let mut put = TcpStream::connect(("127.0.0.1", port)).unwrap();
    write!(put, "PUT /without HTTP/1.1\r\nContent-Length: 2\r\n\r\n[]").unwrap();
    let mut answer = String::new();
    put.read_to_string(&mut answer).unwrap();
    assert!(answer.starts_with("HTTP/1.1 503 "), "{answer}");

    kill_process(Pid::from_child(&child), Signal::TERM).unwrap();
    assert!(child.wait().unwrap().success());
    // The stream ends with its last chunk.
    assert_eq!(lines.filter(|line| !line.is_empty()).last().unwrap(), "0");
}

#[test]
fn a_wrong_command_line_or_environment_is_status_two() {
    for (mut command, want) in [
        (splitter(&["walk"]), "got command \"walk\", want run"),
        (splitter(&["run"]), "--source-node is required"),
        (splitter(&FLAGS), "PIPEWIRE_NODE is not set"),
    ] {
        if want.starts_with("PIPEWIRE_NODE") {
            command.env_remove("PIPEWIRE_NODE");
        }
        let output = command.output().unwrap();
        let error = String::from_utf8(output.stderr).unwrap();
        assert_eq!(output.status.code(), Some(2), "{error}");
        assert!(error.contains(want), "{error}");
    }
}

#[test]
fn help_goes_to_standard_output() {
    let output = splitter(&["--help"]).output().unwrap();
    assert!(output.status.success());
    assert!(output.stdout.starts_with(b"Splits a song"));
}
