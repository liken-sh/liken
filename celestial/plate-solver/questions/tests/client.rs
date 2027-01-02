//! Asks servers that give one fixed response, and reads the answers that the
//! real server gave.

use std::time::Duration;

use plate_solver_questions::client::{Client, Failure};
use plate_solver_questions::{ready, solve, stars};
use serde_json::Value;
use tempfile::TempDir;
use tokio::io::{AsyncReadExt, AsyncWriteExt};
use tokio::net::UnixListener;
use tokio::runtime::Builder;

fn run<T>(future: impl Future<Output = T>) -> T {
    // A question that hangs fails the test and doesn't hang it.
    let limited = async { tokio::time::timeout(Duration::from_secs(30), future).await };
    let runtime = Builder::new_current_thread().enable_all().build().unwrap();
    runtime.block_on(limited).expect("the test took 30 seconds")
}

/// Asks a server that reads a request and gives a response, and returns what
/// the client made of the response. Without a response, nothing listens.
fn asked<T>(response: Option<&str>, ask: impl AsyncFnOnce(Client) -> T) -> T {
    let directory = TempDir::new().unwrap();
    let socket = directory.path().join("plate-solver.sock");
    run(async {
        let client = Client::new(&socket);
        let Some(response) = response else {
            return ask(client).await;
        };
        let listener = UnixListener::bind(&socket).unwrap();
        let serve = async {
            let (mut connection, _) = listener.accept().await.unwrap();
            let _ = connection.read(&mut [0; 4096]).await.unwrap();
            let _ = connection.write_all(response.as_bytes()).await;
        };
        tokio::join!(ask(client), serve).0
    })
}

fn response(status: &str, body: &str) -> String {
    let length = body.len();
    format!("HTTP/1.1 {status}\r\nContent-Length: {length}\r\n\r\n{body}")
}

fn question() -> solve::Question {
    solve::Question {
        width: 800,
        height: 600,
        stars: Vec::new(),
        ra_degrees: 120.3,
        dec_degrees: 91.0,
        radius_degrees: 0.5,
        scale_low: 1.8,
        scale_high: 2.2,
        time: "2026-12-22T03:00:00Z".into(),
    }
}

async fn solve(client: Client) -> Result<solve::Answer, Failure> {
    client.solve(&question()).await
}

async fn stars(client: Client) -> Result<stars::Answer, Failure> {
    let frame = "a.fits".into();
    client.stars(&stars::Question { frame }).await
}

async fn ready(client: Client) -> Result<ready::Answer, Failure> {
    client.ready().await
}

/// Why a question had no answer that can come later.
fn no_answer<T: std::fmt::Debug>(result: Result<T, Failure>) -> String {
    match result {
        Err(Failure::NoAnswer { why, .. }) => why,
        other => panic!("{other:?}, want no answer"),
    }
}

#[test]
fn a_server_that_does_not_answer_can_answer_later() {
    let cases = [
        (None, "connecting to "),
        (Some(response("200 OK", "nope")), "reading the answer: "),
        (
            Some("HTTP/1.1 200 OK\r\nContent-Length: 400\r\n\r\n{".into()),
            "error reading a body from connection",
        ),
        (Some(String::new()), "connection closed"),
        (
            Some(response("500 Internal Server Error", "killed\n")),
            "500 Internal Server Error: killed",
        ),
        (
            Some(response("408 Request Timeout", "too slow\n")),
            "408 Request Timeout: too slow",
        ),
        (
            Some(response("409 Conflict", "the file ends\n")),
            "the frame is not complete: the file ends",
        ),
        (
            Some(response("200 OK", &" ".repeat((1 << 20) + 1))),
            "length limit exceeded",
        ),
    ];
    for (response, want) in cases {
        let why = no_answer(asked(response.as_deref(), solve));
        assert!(why.starts_with(want), "{why:?}, want {want:?}");
    }
}

/// An answer without a field is not an answer with a zero in the field.
#[test]
fn an_answer_needs_every_field() {
    let solution = r#"{"solved": true, "raDegrees": 1, "decDegrees": 2, "scale": 1, "rotationDegrees": 0, "parity": "positive", "matched": 20}"#;
    for (answer, field) in [
        ("{}", "solved"),
        (solution, "logOdds"),
        (r#"{"solved": false, "limitReached": false}"#, "reason"),
        (r#"{"solved": false, "reason": "no match"}"#, "limitReached"),
    ] {
        let why = no_answer(asked(Some(&response("200 OK", answer)), solve));
        assert!(why.contains(&format!("missing field `{field}`")), "{why}");
    }
    for (answer, field) in [
        (
            r#"{"width": 9, "height": 9, "found": 1, "stars": [{"x": 1, "y": 2}], "medianFWHM": null}"#,
            "flux",
        ),
        (
            r#"{"width": 9, "height": 9, "found": 0, "stars": []}"#,
            "medianFWHM",
        ),
    ] {
        let why = no_answer(asked(Some(&response("200 OK", answer)), stars));
        assert!(why.contains(&format!("missing field `{field}`")), "{why}");
    }
    for (answer, field) in [
        (r#"{"frames": true}"#, "catalog"),
        (
            r#"{"frames": true, "catalog": {"release": "DR4"}}"#,
            "epoch",
        ),
    ] {
        let why = no_answer(asked(Some(&response("200 OK", answer)), ready));
        assert!(why.contains(&format!("missing field `{field}`")), "{why}");
    }
}

/// A program that finds a solution points a mount with it.
#[test]
fn an_unsolved_answer_has_no_solution() {
    let answer = r#"{"solved": false, "reason": "no match", "limitReached": false, "raDegrees": 1, "decDegrees": 2}"#;
    let want = solve::Answer::Unsolved(solve::Unsolved {
        reason: "no match".into(),
        limit_reached: false,
    });
    assert_eq!(asked(Some(&response("200 OK", answer)), solve), Ok(want));
}

#[test]
fn a_refusal_names_the_question_and_the_field() {
    let refusal = response("400 Bad Request", "decDegrees: 91 is not from -90 to 90\n");
    let refused = asked(Some(&refusal), solve).unwrap_err();
    assert!(matches!(refused, Failure::Refused { .. }));
    assert_eq!(
        refused.to_string(),
        "plate-solver refused the question solve: decDegrees: 91 is not from -90 to 90"
    );
}

/// The end of the connection is what ends a search in the server.
#[test]
fn a_question_that_is_dropped_closes_its_connection() {
    let directory = TempDir::new().unwrap();
    let socket = directory.path().join("plate-solver.sock");
    run(async {
        let listener = UnixListener::bind(&socket).unwrap();
        let asked = tokio::spawn(solve(Client::new(&socket)));
        let (mut connection, _) = listener.accept().await.unwrap();
        let _ = connection.read(&mut [0; 4096]).await.unwrap();
        asked.abort();
        let mut rest = Vec::new();
        connection.read_to_end(&mut rest).await.unwrap();
    });
}

/// The files have answers of the real server, which `make answers` writes.
#[test]
fn the_client_reads_each_answer_of_the_server() {
    let answer = |file: &str| {
        let file: Value = serde_json::from_str(file).unwrap();
        file["answer"].clone()
    };
    let given = answer(include_str!("../../tests/answers/solve.json"));
    let read = asked(Some(&response("200 OK", &given.to_string())), solve).unwrap();
    assert!(matches!(read, solve::Answer::Solved(_)));
    assert_eq!(serde_json::to_value(read).unwrap(), given);
    let given = answer(include_str!("../../tests/answers/stars.json"));
    let read = asked(Some(&response("200 OK", &given.to_string())), stars).unwrap();
    assert_eq!(serde_json::to_value(read).unwrap(), given);
    let given = answer(include_str!("../../tests/answers/ready.json"));
    let read = asked(Some(&response("200 OK", &given.to_string())), ready).unwrap();
    assert_eq!(serde_json::to_value(read).unwrap(), given);
}
