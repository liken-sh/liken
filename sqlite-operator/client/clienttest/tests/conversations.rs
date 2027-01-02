//! The fake gives the lines that the fake of Go programs gave in the same
//! conversations.

use std::io::{BufRead, BufReader, Read, Write};
use std::os::unix::net::UnixStream;
use std::time::Duration;

use serde::Deserialize;
use sqlite_clienttest::Agent;

#[derive(Deserialize)]
struct Recording {
    conversations: Vec<Conversation>,
}

#[derive(Deserialize)]
struct Conversation {
    name: String,
    steps: Vec<Step>,
}

#[derive(Deserialize)]
struct Step {
    r#do: String,
    #[serde(default)]
    line: String,
    #[serde(default)]
    n: i64,
    #[serde(default)]
    table: String,
    #[serde(default)]
    key: Vec<String>,
    hears: Vec<String>,
}

fn run(agent: &Agent, mut program: &UnixStream, step: &Step) {
    let key: Vec<&str> = step.key.iter().map(String::as_str).collect();
    match step.r#do.as_str() {
        "send" => program
            .write_all(format!("{}\n", step.line).as_bytes())
            .unwrap(),
        "commit" => agent.commit(step.n),
        "overwrite" => agent.overwrite(step.n, &step.table, &key),
        "doubt" => agent.doubt(&step.table, &key),
        "settle" => agent.settle(),
        "changeSite" => agent.change_site(),
        "hold" => agent.hold(),
        "release" => agent.release(),
        other => panic!("there is no step {other:?}"),
    }
}

#[test]
fn the_lines_are_those_of_the_go_fake() {
    let recording: Recording =
        serde_json::from_str(include_str!("../testdata/conversations.json")).unwrap();
    for Conversation { name, steps } in recording.conversations {
        let dir = tempfile::tempdir().unwrap();
        let socket = dir.path().join("notify.sock");
        let agent = Agent::alone(&socket);
        let program = UnixStream::connect(&socket).unwrap();
        program
            .set_read_timeout(Some(Duration::from_secs(20)))
            .unwrap();
        agent.until_connected(1);
        let mut lines = BufReader::new(&program);
        for step in &steps {
            let opens = agent.open();
            run(&agent, &program, step);
            if step.r#do == "send" && step.hears.is_empty() {
                agent.until_open(opens + 1);
            }
            for expected in &step.hears {
                let mut line = String::new();
                lines.read_line(&mut line).unwrap();
                assert_eq!(line.trim_end(), expected, "{name}, {}", step.r#do);
            }
        }
        agent.stop();
        let mut rest = String::new();
        lines.read_to_string(&mut rest).unwrap();
        assert_eq!(rest, "", "{name}");
    }
}

#[test]
fn a_line_that_is_no_json_ends_the_connection() {
    let dir = tempfile::tempdir().unwrap();
    let socket = dir.path().join("notify.sock");
    let _agent = Agent::alone(&socket);
    let mut program = UnixStream::connect(&socket).unwrap();
    program.write_all(b"hello\n").unwrap();

    let mut heard = String::new();
    program.read_to_string(&mut heard).unwrap();

    assert!(heard.contains("InvalidRequest"), "{heard}");
}
