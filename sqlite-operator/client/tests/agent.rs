//! The client against an agent that is away, that restarts, and that sends
//! lines in pieces.

use std::io::{BufRead, BufReader, Read, Write};
use std::os::unix::net::UnixListener;
use std::path::PathBuf;
use std::thread;
use std::time::Duration;

use sqlite_client::{Agent, Cause, Cursor, Ended, Stop, Until, Written};
use tempfile::TempDir;

const WRITTEN: Written = Written {
    site: 5_077_331_094_372_291_473,
    from: 41,
    through: 42,
};

fn soon() -> Until {
    Stop::new().unwrap().within(Duration::from_secs(20))
}

fn socket() -> (TempDir, PathBuf) {
    let dir = tempfile::tempdir().unwrap();
    let path = dir.path().join("notify.sock");
    (dir, path)
}

// An agent that gives each connection the next of these answers, and then ends
// it. It returns the requests.
fn answers(
    path: &PathBuf,
    lines: &'static [&'static [&'static str]],
) -> thread::JoinHandle<Vec<String>> {
    let listener = UnixListener::bind(path).unwrap();
    thread::spawn(move || {
        let one = |pieces: &&[&str]| {
            let (stream, _) = listener.accept().unwrap();
            let mut request = String::new();
            BufReader::new(&stream).read_line(&mut request).unwrap();
            for piece in *pieces {
                (&stream).write_all(piece.as_bytes()).unwrap();
                thread::sleep(Duration::from_millis(2));
            }
            request
        };
        lines.iter().map(one).collect()
    })
}

fn recorded(name: &str) -> String {
    let file = include_str!("../clienttest/testdata/conversations.json");
    let recording: serde_json::Value = serde_json::from_str(file).unwrap();
    recording[name].as_str().unwrap().to_owned()
}

#[test]
fn the_requests_are_those_of_the_go_client() {
    let (_dir, path) = socket();
    let agent = answers(
        &path,
        &[
            &["{\"durable\":42,\"overwritten\":[]}\n"],
            &["{\"caughtUp\":true}\n"],
        ],
    );

    Agent::new(&path).wait(WRITTEN, &soon()).unwrap();
    Agent::new(&path).catch_up(&soon()).unwrap();

    assert_eq!(
        agent.join().unwrap(),
        [recorded("wait"), recorded("catchUp")]
    );
}

#[test]
fn a_request_goes_to_the_next_agent_after_a_restart() {
    let (_dir, path) = socket();
    let agent = answers(
        &path,
        &[
            &["{\"changed\":42,\"site\":\"1\"}\n"],
            &[
                "{\"changed\":42,\"site\":\"1\"}\n{\"dura",
                "ble\":42,\"overwritten\":[{\"table\":\"plays\",\"key\":[\"film-1\"]}],\"unnamed\":2}\n",
            ],
        ],
    );

    let doubts = Agent::new(&path).wait(WRITTEN, &soon()).unwrap();

    assert_eq!(
        (doubts.rows.len(), doubts.unnamed, doubts.replaced),
        (1, 2, false)
    );
    let requests = agent.join().unwrap();
    assert_eq!(requests[0], requests[1]);
}

#[test]
fn a_call_waits_for_an_agent_that_is_away() {
    let (_dir, path) = socket();
    let asked = Agent::new(&path);
    thread::scope(|scope| {
        let waiting = scope.spawn(|| asked.catch_up(&soon()));
        thread::sleep(Duration::from_millis(60));
        let agent = answers(&path, &[&["{\"caughtUp\":true}\n"]]);
        waiting.join().unwrap().unwrap();
        agent.join().unwrap();
    });
}

#[test]
fn the_error_says_that_the_agent_was_away() {
    let (_dir, path) = socket();
    let until = soon().within(Duration::from_millis(20));

    let error = Agent::new(&path).catch_up(&until).unwrap_err();

    assert_eq!(error.ended(), Some(Ended::Deadline));
    let text = error.to_string();
    assert!(
        text.starts_with(
            "catching up with the other nodes: no answer came in time, and the agent was away: "
        ),
        "{text}"
    );
}

#[test]
fn the_lines_of_an_agent_that_end_a_call() {
    let cases: [(&[&[&str]], &str); 3] = [
        (
            &[&[
                "{\"error\":{\"reason\":\"TooManyClients\",\"message\":\"The copy has 256 connections already\"}}\n",
            ]],
            "waiting for the edits 41 to 42 of the site 5077331094372291473: \
             the agent answered TooManyClients: The copy has 256 connections already",
        ),
        (
            &[&["hello\n"]],
            "waiting for the edits 41 to 42 of the site 5077331094372291473: \
             reading the line \"hello\\n\" of the agent: expected value at line 1 column 1",
        ),
        (
            &[&[
                "{\"id\":\"\",\"new\":true}\n{\"error\":{\"reason\":\"SiteChanged\",\"message\":\"another\",\"through\":42}}\n",
            ]],
            "waiting for the edits 41 to 42 of the site 5077331094372291473: the agent answered SiteChanged: another",
        ),
    ];
    for (lines, text) in cases {
        let (_dir, path) = socket();
        let agent = answers(&path, lines);
        let error = Agent::new(&path).wait(WRITTEN, &soon()).unwrap_err();
        assert_eq!(error.to_string(), text);
        agent.join().unwrap();
    }
}

#[test]
fn a_path_that_is_too_long_fails_at_once() {
    let error = Agent::new("/tmp/".to_owned() + &"a".repeat(120))
        .catch_up(&soon())
        .unwrap_err();
    assert!(matches!(error.cause(), Cause::Io(_)), "{error}");
}

#[test]
fn a_slow_program_hears_only_of_the_latest_change() {
    let (_dir, path) = socket();
    let listener = UnixListener::bind(&path).unwrap();
    let agent = thread::spawn(move || {
        let (mut stream, _) = listener.accept().unwrap();
        stream
            .write_all(b"{\"changed\":1,\"site\":\"7\"}\n{\"changed\":2,\"site\":\"7\"}\n{\"caughtUp\":true}\n")
            .unwrap();
        // It stays until the program leaves.
        let _ = stream.read(&mut [0]);
    });
    let mut follow = Agent::new(&path).follow();

    assert_eq!(follow.next(&soon()).unwrap(), Cursor { site: 7, seq: 2 });
    drop(follow);
    agent.join().unwrap();
}

#[test]
fn a_site_that_is_no_number_is_an_error() {
    let (_dir, path) = socket();
    let listener = UnixListener::bind(&path).unwrap();
    let agent = thread::spawn(move || {
        let (mut stream, _) = listener.accept().unwrap();
        stream
            .write_all(b"{\"changed\":1,\"site\":\"x\"}\n")
            .unwrap();
    });

    let error = Agent::new(&path).follow().next(&soon()).unwrap_err();

    assert!(matches!(error.cause(), Cause::Line(_)), "{error}");
    agent.join().unwrap();
}
