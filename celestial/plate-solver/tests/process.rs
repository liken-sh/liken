//! Runs the program, as the kubelet does, and talks to it over its socket.

use std::io::{BufRead, BufReader, Read, Write};
use std::os::unix::net::{UnixListener, UnixStream};
use std::path::{Path, PathBuf};
use std::process::{Child, Command, Output, Stdio};
use std::thread;
use std::time::{Duration, Instant};

use tempfile::TempDir;

mod field;

use field::CAMERA;
use field::frame::Frame;

/// A server on a socket in a directory of its own.
struct Server {
    process: Child,
    socket: PathBuf,
}

fn plate_solver(socket: &Path) -> Command {
    let mut command = Command::new(env!("CARGO_BIN_EXE_plate-solver"));
    command.arg("--socket").arg(socket).stderr(Stdio::piped());
    command
}

/// Starts a server with frames and a catalog, and returns once it says that
/// it listens.
fn start(directory: &TempDir) -> Server {
    let catalog = directory.path().join("catalog.bin");
    if !catalog.exists() {
        field::write_catalog(&catalog, &field::sky(1));
        Frame::new(200, 150).write(&directory.path().join("empty.fits"), 16);
        std::fs::write(directory.path().join("partial.fits"), "SIMPLE").unwrap();
    }
    let (frames, catalog) = (directory.path().to_str(), catalog.to_str());
    start_with(
        directory,
        &["--frames", frames.unwrap(), "--catalog", catalog.unwrap()],
    )
}

fn start_with(directory: &TempDir, arguments: &[&str]) -> Server {
    let socket = directory.path().join("plate-solver.sock");
    let mut process = plate_solver(&socket).args(arguments).spawn().unwrap();
    let mut line = String::new();
    let log = process.stderr.as_mut().unwrap();
    BufReader::new(log).read_line(&mut line).unwrap();
    assert!(
        line.starts_with("plate-solver: listening on "),
        "the first line is {line:?}"
    );
    Server { process, socket }
}

impl Server {
    fn connect(&self) -> UnixStream {
        let connection = UnixStream::connect(&self.socket).unwrap();
        // A server that hangs fails the test and doesn't hang it.
        let limit = Some(Duration::from_secs(60));
        connection.set_read_timeout(limit).unwrap();
        connection
    }

    /// Sends a request and returns the whole response.
    fn ask(&self, method: &str, path: &str, question: &str) -> String {
        let mut connection = self.connect();
        connection
            .write_all(head(method, path, question.len(), "").as_bytes())
            .unwrap();
        connection.write_all(question.as_bytes()).unwrap();
        rest(connection)
    }

    fn signal(&self, signal: &str) {
        let process = self.process.id().to_string();
        let status = Command::new("kill")
            .args([signal, &process])
            .status()
            .unwrap();
        assert!(status.success());
    }
}

// A clean stop writes the coverage of the process, and a kill loses it. The
// kill is for a server that doesn't stop, so that a test never leaves one.
impl Drop for Server {
    fn drop(&mut self) {
        if !matches!(self.process.try_wait(), Ok(None)) {
            return;
        }
        let process = self.process.id().to_string();
        let _ = Command::new("kill").args(["-TERM", &process]).status();
        let deadline = Instant::now() + Duration::from_secs(20);
        while matches!(self.process.try_wait(), Ok(None)) && Instant::now() < deadline {
            thread::sleep(Duration::from_millis(10));
        }
        let _ = self.process.kill();
        let _ = self.process.wait();
    }
}

fn head(method: &str, path: &str, length: usize, more: &str) -> String {
    let close = "Host: plate-solver\r\nConnection: close";
    format!("{method} {path} HTTP/1.1\r\n{close}\r\nContent-Length: {length}\r\n{more}\r\n")
}

fn rest(mut connection: UnixStream) -> String {
    let mut response = String::new();
    connection.read_to_string(&mut response).unwrap();
    response
}

fn stderr(output: Output) -> String {
    String::from_utf8(output.stderr).unwrap()
}

const EMPTY: &str = r#"{"frame": "empty.fits"}"#;

/// A search that takes far longer than a test: the stars match nothing, and
/// the area around the hint is thousands of times the area of the frame.
fn endless() -> String {
    let mut question = CAMERA.question(CAMERA.stars(&field::sky(9)));
    (question.scale_low, question.scale_high) = (0.1, 0.1);
    question.radius_degrees = 10.0;
    serde_json::to_string(&question).unwrap()
}

#[test]
fn each_request_has_its_status() {
    let directory = TempDir::new().unwrap();
    let server = start(&directory);
    let solve = serde_json::to_string(&CAMERA.question(CAMERA.stars(&field::sky(1)))).unwrap();
    let long = " ".repeat((1 << 20) + 1);
    let cases = [
        (
            "GET",
            "/ready",
            "",
            "200 OK",
            "{\"frames\":true,\"catalog\":{\"release\":\"DR4\",\"epoch\":2017.5,\"limitingMagnitude\":16.0,\"stars\":12000}}",
        ),
        ("POST", "/stars", EMPTY, "200 OK", "\"found\":0,"),
        ("POST", "/solve", &solve, "200 OK", "\"solved\":true"),
        (
            "POST",
            "/stars",
            r#"{"frame": "partial.fits"}"#,
            "409 Conflict",
            "frame: \"partial.fits\": the file ends before its FITS header does\n",
        ),
        (
            "POST",
            "/stars",
            "{}",
            "400 Bad Request",
            "the question: missing field `frame`",
        ),
        (
            "POST",
            "/solve",
            "{\"blind\": 1}",
            "400 Bad Request",
            "the question: unknown field `blind`",
        ),
        (
            "POST",
            "/blind",
            "{}",
            "404 Not Found",
            "there is no such question",
        ),
        (
            "GET",
            "/solve",
            "",
            "405 Method Not Allowed",
            "/solve takes POST, and this was a GET\n",
        ),
        ("POST", "/ready", "", "405 Method Not Allowed", "allow: GET"),
        (
            "POST",
            "/solve",
            &long,
            "413 Payload Too Large",
            "at most 1048576 bytes",
        ),
    ];
    for (method, path, question, status, want) in cases {
        let response = server.ask(method, path, question);
        assert!(
            response.starts_with(&format!("HTTP/1.1 {status}")),
            "{method} {path}: {response}"
        );
        assert!(response.contains(want), "{method} {path}: {response}");
    }
}

#[test]
fn a_server_without_a_source_refuses_its_question() {
    let directory = TempDir::new().unwrap();
    let server = start_with(&directory, &[]);
    assert!(
        server
            .ask("GET", "/ready", "")
            .ends_with("{\"frames\":false,\"catalog\":null}")
    );
    let stars = server.ask("POST", "/stars", EMPTY);
    assert!(stars.contains("400 Bad Request"), "{stars}");
    assert!(
        stars.ends_with("the server runs without --frames, so it reads no frame\n"),
        "{stars}"
    );
    let solve = server.ask("POST", "/solve", "{}");
    assert!(
        solve.ends_with("the server runs without --catalog, so it solves nothing\n"),
        "{solve}"
    );
}

#[test]
fn a_catalog_that_does_not_open_ends_the_server_at_its_start() {
    let directory = TempDir::new().unwrap();
    let mut server = plate_solver(&directory.path().join("plate-solver.sock"));
    let output = server.args(["--catalog", "/missing.bin"]).output().unwrap();
    assert!(!output.status.success());
    let error = stderr(output);
    assert!(
        error.starts_with("plate-solver: opening the catalog /missing.bin: "),
        "{error}"
    );
}

/// Whether a process has not ended.
fn runs(process: &str) -> bool {
    let state = std::fs::read_to_string(format!("/proc/{process}/stat")).unwrap_or_default();
    !state.is_empty() && !state.contains(") Z ")
}

/// The processes of a server that answer questions. One that has ended is
/// still a child of the server, in the state Z, until the server reads its
/// status.
fn working(server: &Server) -> Vec<String> {
    let id = server.process.id();
    let children = std::fs::read_to_string(format!("/proc/{id}/task/{id}/children")).unwrap();
    children
        .split_whitespace()
        .filter(|child| runs(child))
        .map(str::to_string)
        .collect()
}

/// Waits until a server has this many processes that answer.
fn wait_for(server: &Server, processes: usize) {
    let started = Instant::now();
    while working(server).len() != processes {
        let waited = started.elapsed();
        assert!(
            waited < Duration::from_secs(60),
            "the server has {} processes, want {processes}",
            working(server).len()
        );
        thread::sleep(Duration::from_millis(10));
    }
}

#[test]
fn a_client_that_goes_away_ends_its_search_and_gives_up_its_turn() {
    let directory = TempDir::new().unwrap();
    let server = start(&directory);
    let ask = |question: &str| {
        let mut connection = server.connect();
        let head = head("POST", "/solve", question.len(), "");
        connection.write_all(head.as_bytes()).unwrap();
        connection.write_all(question.as_bytes()).unwrap();
        connection
    };
    let question = endless();
    let first = ask(&question);
    wait_for(&server, 1);
    let waiting = ask(&question);
    drop(waiting);
    drop(first);
    // Neither search holds up this one, which gets the next turn.
    let stars = server.ask("POST", "/stars", EMPTY);
    assert!(stars.starts_with("HTTP/1.1 200 OK"), "{stars}");
    wait_for(&server, 0);
}

#[test]
fn a_question_ends_at_the_limit() {
    let directory = TempDir::new().unwrap();
    let mut server = start(&directory);
    server.process.kill().unwrap();
    server.process.wait().unwrap();
    let catalog = directory.path().join("catalog.bin");
    let server = start_with(
        &directory,
        &["--limit", "1", "--catalog", catalog.to_str().unwrap()],
    );
    let answer = server.ask("POST", "/solve", &endless());
    assert!(answer.starts_with("HTTP/1.1 200 OK"), "{answer}");
    assert!(
        answer
            .ends_with("{\"limitReached\":true,\"reason\":\"no match within the limit of 1 seconds\",\"solved\":false}"),
        "{answer}"
    );
    wait_for(&server, 0);
}

#[test]
fn a_frame_that_takes_too_long_is_a_failure_of_the_server() {
    let directory = TempDir::new().unwrap();
    // The file has a hole in place of its data, so it takes no space.
    let cards = [
        ("BITPIX", "-64"),
        ("NAXIS", "2"),
        ("NAXIS1", "16384"),
        ("NAXIS2", "16384"),
    ];
    let frame = directory.path().join("huge.fits");
    std::fs::write(&frame, field::frame::header(&cards)).unwrap();
    let file = std::fs::OpenOptions::new()
        .write(true)
        .open(&frame)
        .unwrap();
    file.set_len(2880 + 8 * 16384 * 16384).unwrap();
    let frames = directory.path().to_str().unwrap();
    let server = start_with(&directory, &["--limit", "1", "--frames", frames]);
    let answer = server.ask("POST", "/stars", r#"{"frame": "huge.fits"}"#);
    assert!(
        answer.starts_with("HTTP/1.1 504 Gateway Timeout"),
        "{answer}"
    );
    assert!(
        answer.ends_with("the answer took longer than the limit of 1 seconds\n"),
        "{answer}"
    );
}

#[test]
fn a_process_that_crashes_ends_one_question() {
    let directory = TempDir::new().unwrap();
    let server = start(&directory);
    let mut asking = server.connect();
    let question = endless();
    let head = head("POST", "/solve", question.len(), "");
    asking.write_all(head.as_bytes()).unwrap();
    asking.write_all(question.as_bytes()).unwrap();
    wait_for(&server, 1);
    let killed = Command::new("kill")
        .arg("-ABRT")
        .args(working(&server))
        .status()
        .unwrap();
    assert!(killed.success());
    let answer = rest(asking);
    assert!(
        answer.starts_with("HTTP/1.1 500 Internal Server Error"),
        "{answer}"
    );
    assert!(
        answer.contains("running a process: it ended with signal: 6"),
        "{answer}"
    );
    assert!(
        server
            .ask("POST", "/stars", EMPTY)
            .starts_with("HTTP/1.1 200 OK")
    );
}

#[test]
fn a_stop_finishes_the_answer_in_progress() {
    let directory = TempDir::new().unwrap();
    let mut server = start(&directory);
    let mut asking = server.connect();
    let expect = "Expect: 100-continue\r\n";
    asking
        .write_all(head("POST", "/stars", EMPTY.len(), expect).as_bytes())
        .unwrap();
    // The server asks for the rest of the question once it reads it, so the
    // question is in progress from here on.
    let mut interim = [0; "HTTP/1.1 100 Continue\r\n\r\n".len()];
    asking.read_exact(&mut interim).unwrap();
    server.signal("-TERM");
    asking.write_all(EMPTY.as_bytes()).unwrap();
    let response = rest(asking);
    assert!(response.starts_with("HTTP/1.1 200 OK"), "{response}");
    assert!(server.process.wait().unwrap().success());
}

/// The kubelet can start the next server before the last one has ended.
#[test]
fn a_server_that_stops_leaves_the_socket_of_the_next_one() {
    let directory = TempDir::new().unwrap();
    let mut first = start(&directory);
    let mut asking = first.connect();
    let question = endless();
    let head = head("POST", "/solve", question.len(), "");
    asking.write_all(head.as_bytes()).unwrap();
    asking.write_all(question.as_bytes()).unwrap();
    wait_for(&first, 1);
    first.signal("-TERM");
    // It stops listening at once, and still has an answer in progress.
    while UnixStream::connect(&first.socket).is_ok() {
        thread::sleep(Duration::from_millis(10));
    }
    let next = start(&directory);
    drop(asking);
    assert!(first.process.wait().unwrap().success());
    assert!(next.ask("GET", "/ready", "").contains("200 OK"));
}

#[test]
fn a_client_that_sends_half_a_question_is_cut_off() {
    let directory = TempDir::new().unwrap();
    let server = start_with(&directory, &[]);
    let limit = Some(Duration::from_secs(20));
    let mut half = server.connect();
    half.set_read_timeout(limit).unwrap();
    half.write_all(head("POST", "/solve", 100, "").as_bytes())
        .unwrap();
    half.write_all(b"{").unwrap();
    let mut silent = server.connect();
    silent.set_read_timeout(limit).unwrap();
    let response = rest(half);
    assert!(
        response.starts_with("HTTP/1.1 408 Request Timeout"),
        "{response}"
    );
    assert_eq!(silent.read(&mut [0; 1]).unwrap(), 0);
}

/// A refusal ends up in a log and in a condition.
#[test]
fn a_refusal_repeats_the_start_of_a_long_value() {
    let directory = TempDir::new().unwrap();
    let server = start(&directory);
    let long = "x".repeat(100_000);
    let mut question = CAMERA.question(Vec::new());
    question.time.clone_from(&long);
    let time = serde_json::to_string(&question).unwrap();
    for (path, question) in [
        ("/stars", format!("{{\"frame\": \"{long}\"}}")),
        ("/stars", format!("{{\"{long}\": 1}}")),
        ("/solve", format!("{{\"width\": \"{long}\"}}")),
        ("/solve", time),
    ] {
        let response = server.ask("POST", path, &question);
        assert!(response.starts_with("HTTP/1.1 400"), "{response}");
        let (_, why) = response.split_once("\r\n\r\n").unwrap();
        assert!(
            why.contains("xxx") && why.len() < 400,
            "{} bytes",
            why.len()
        );
    }
    let path = format!("/{}", "x".repeat(5000));
    let response = server.ask("GET", &path, "");
    assert!(response.len() < 400, "{} bytes", response.len());
}

/// Nothing else ends a search whose server was killed.
#[test]
fn a_search_ends_with_its_server() {
    let directory = TempDir::new().unwrap();
    let mut server = start(&directory);
    let mut asking = server.connect();
    let question = endless();
    let head = head("POST", "/solve", question.len(), "");
    asking.write_all(head.as_bytes()).unwrap();
    asking.write_all(question.as_bytes()).unwrap();
    wait_for(&server, 1);
    let search = working(&server).remove(0);
    // The search has read its question once it uses the processor.
    thread::sleep(Duration::from_millis(500));
    server.process.kill().unwrap();
    server.process.wait().unwrap();
    let deadline = Instant::now() + Duration::from_secs(10);
    while runs(&search) && Instant::now() < deadline {
        thread::sleep(Duration::from_millis(10));
    }
    let left = runs(&search);
    let _ = Command::new("kill").args(["-KILL", &search]).output();
    assert!(!left, "the search still runs");
}

/// A server can be killed before its new process asks the kernel to end
/// with it. The process then has another parent, and nothing limits it.
#[test]
fn a_process_whose_server_is_gone_answers_nothing() {
    let another = std::process::id() + 1;
    for (server, answers) in [(std::process::id(), true), (another, false)] {
        let output = Command::new(env!("CARGO_BIN_EXE_plate-solver"))
            .args(["answer", "solve", "--server", &server.to_string()])
            .stdin(Stdio::null())
            .output()
            .unwrap();
        assert_eq!(output.status.success(), answers, "{output:?}");
        assert_eq!(!output.stdout.is_empty(), answers, "{output:?}");
    }
}

#[test]
fn a_server_replaces_the_socket_of_one_that_was_killed() {
    let directory = TempDir::new().unwrap();
    let mut killed = start(&directory);
    killed.process.kill().unwrap();
    killed.process.wait().unwrap();
    assert!(killed.socket.exists());
    let server = start(&directory);
    assert!(server.ask("GET", "/ready", "").contains("200 OK"));
}

#[test]
fn a_server_leaves_what_is_not_a_stale_socket() {
    let directory = TempDir::new().unwrap();
    let file = directory.path().join("notes");
    std::fs::write(&file, "keep").unwrap();
    let live = directory.path().join("live.sock");
    let _listener = UnixListener::bind(&live).unwrap();
    let missing = directory.path().join("missing/plate-solver.sock");
    let cases = [
        (&file, "the file is not a socket"),
        (&live, "another server listens on the socket"),
        (&missing, "No such file or directory"),
    ];
    for (path, want) in cases {
        let output = plate_solver(path).output().unwrap();
        assert!(!output.status.success());
        let error = stderr(output);
        assert!(
            error.contains(want) && error.contains(path.to_str().unwrap()),
            "{error}"
        );
    }
    assert_eq!(std::fs::read_to_string(&file).unwrap(), "keep");
}

#[test]
fn ready_exits_with_the_state_of_the_server() {
    let directory = TempDir::new().unwrap();
    let socket = directory.path().join("plate-solver.sock");
    let ready = || plate_solver(&socket).arg("ready").output().unwrap();
    assert!(!ready().status.success());
    let server = start(&directory);
    assert!(ready().status.success());
    drop(server);
    let unready = UnixListener::bind(directory.path().join("other.sock")).unwrap();
    let answering = thread::spawn(move || {
        let (mut client, _) = unready.accept().unwrap();
        let _ = client.read(&mut [0; 1024]);
        client
            .write_all(b"HTTP/1.1 503 Service Unavailable\r\n\r\n")
            .unwrap();
    });
    let output = plate_solver(&directory.path().join("other.sock"))
        .arg("ready")
        .output()
        .unwrap();
    answering.join().unwrap();
    assert!(!output.status.success());
    assert!(stderr(output).contains("the server answered \"HTTP/1.1 503 Service Unavailable\""));
}

#[test]
fn a_wrong_argument_gets_the_usage() {
    let run = |arguments: &[&str]| {
        let command = &mut Command::new(env!("CARGO_BIN_EXE_plate-solver"));
        command.args(arguments).output().unwrap()
    };
    assert!(run(&["--help"]).status.success());
    for (arguments, want) in [
        (
            ["--port"],
            "unknown argument \"--port\"\nusage: plate-solver",
        ),
        (["--socket"], "--socket needs a path"),
        (["--limit"], "--limit needs a number of seconds"),
        (["answer"], "answer needs a question"),
    ] {
        let output = run(&arguments);
        assert!(!output.status.success());
        assert!(stderr(output).contains(want));
    }
}
