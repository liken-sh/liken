//! Runs the program, as the kubelet does, and talks to it over its socket.

use std::io::{BufRead, BufReader, Read, Write};
use std::os::unix::net::{UnixListener, UnixStream};
use std::path::{Path, PathBuf};
use std::process::{Child, Command, Output, Stdio};
use std::thread;
use std::time::{Duration, Instant};

use tempfile::TempDir;

/// A server on a socket in a directory of its own.
struct Server {
    process: Child,
    socket: PathBuf,
}

fn sky(socket: &Path) -> Command {
    let mut command = Command::new(env!("CARGO_BIN_EXE_sky"));
    command.arg("--socket").arg(socket).stderr(Stdio::piped());
    command
}

/// Starts a server, and returns once it says that it listens.
fn start(directory: &TempDir) -> Server {
    let socket = directory.path().join("sky.sock");
    let command = sky(&socket);
    launch(command, socket)
}

fn launch(mut command: Command, socket: PathBuf) -> Server {
    let mut process = command.spawn().unwrap();
    let mut line = String::new();
    let log = process.stderr.as_mut().unwrap();
    BufReader::new(log).read_line(&mut line).unwrap();
    assert!(
        line.starts_with("sky: listening on "),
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
        if matches!(self.process.try_wait(), Ok(None)) {
            self.signal("-TERM");
        }
        let deadline = Instant::now() + Duration::from_secs(20);
        while matches!(self.process.try_wait(), Ok(None)) && Instant::now() < deadline {
            thread::sleep(Duration::from_millis(10));
        }
        let _ = self.process.kill();
        let _ = self.process.wait();
    }
}

fn head(method: &str, path: &str, length: usize, more: &str) -> String {
    let close = "Host: sky\r\nConnection: close";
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

const POSITION: &str = r#"{"time": "2026-12-22T03:00:00Z", "raDegrees": 83.8, "decDegrees": -5.4,
    "site": {"latitudeDegrees": 43.9317, "longitudeDegrees": 5.7133}}"#;

#[test]
fn each_request_has_its_status() {
    let directory = TempDir::new().unwrap();
    let server = start(&directory);
    let long = " ".repeat((1 << 20) + 1);
    let cases = [
        ("GET", "/ready", "", "200 OK", "ready\n"),
        (
            "POST",
            "/position",
            POSITION,
            "200 OK",
            "\"altitudeDegrees\":",
        ),
        (
            "POST",
            "/position",
            "{}",
            "400 Bad Request",
            "time: null is not an RFC 3339 time\n",
        ),
        (
            "POST",
            "/tide",
            "{}",
            "404 Not Found",
            "there is no such question",
        ),
        (
            "GET",
            "/night",
            "",
            "405 Method Not Allowed",
            "/night takes POST, and this was a GET\n",
        ),
        ("POST", "/ready", "", "405 Method Not Allowed", "allow: GET"),
        (
            "POST",
            "/night",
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
fn questions_at_once_get_the_same_answer() {
    let directory = TempDir::new().unwrap();
    let server = start(&directory);
    // A client that sent half of its question holds up nobody.
    let mut slow = server.connect();
    slow.write_all(head("POST", "/position", POSITION.len(), "").as_bytes())
        .unwrap();
    let body = |response: String| response.split_once("\r\n\r\n").unwrap().1.to_string();
    let want = body(server.ask("POST", "/position", POSITION));
    thread::scope(|scope| {
        let ask = || body(server.ask("POST", "/position", POSITION));
        let asked: Vec<_> = (0..16).map(|_| scope.spawn(ask)).collect();
        for answer in asked {
            assert_eq!(answer.join().unwrap(), want);
        }
    });
    slow.write_all(POSITION.as_bytes()).unwrap();
    assert_eq!(body(rest(slow)), want);
}

#[test]
fn a_stop_finishes_the_answer_in_progress() {
    let directory = TempDir::new().unwrap();
    let mut server = start(&directory);
    let mut asking = server.connect();
    let expect = "Expect: 100-continue\r\n";
    asking
        .write_all(head("POST", "/position", POSITION.len(), expect).as_bytes())
        .unwrap();
    // The server asks for the rest of the question once it reads it, so the
    // question is in progress from here on.
    let mut interim = [0; "HTTP/1.1 100 Continue\r\n\r\n".len()];
    asking.read_exact(&mut interim).unwrap();
    server.signal("-TERM");
    asking.write_all(POSITION.as_bytes()).unwrap();
    let response = rest(asking);
    assert!(response.starts_with("HTTP/1.1 200 OK"), "{response}");
    assert!(server.process.wait().unwrap().success());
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
    let missing = directory.path().join("missing/sky.sock");
    let cases = [
        (&file, "the file is not a socket"),
        (&live, "another server listens on the socket"),
        (&missing, "No such file or directory"),
    ];
    for (path, want) in cases {
        let output = sky(path).output().unwrap();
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
    let socket = directory.path().join("sky.sock");
    let ready = || sky(&socket).arg("ready").output().unwrap();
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
    let output = sky(&directory.path().join("other.sock"))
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
        let command = &mut Command::new(env!("CARGO_BIN_EXE_sky"));
        command.args(arguments).output().unwrap()
    };
    assert!(run(&["--help"]).status.success());
    for (arguments, want) in [
        (["--port"], "unknown argument \"--port\"\nusage: sky"),
        (["--socket"], "--socket needs a path"),
    ] {
        let output = run(&arguments);
        assert!(!output.status.success());
        assert!(stderr(output).contains(want));
    }
}

// A pod can start the next server while the last one finishes an answer.
// The last one stopped listening, so the next one takes the path.
#[test]
fn a_server_that_stops_leaves_the_socket_of_the_next_one() {
    let directory = TempDir::new().unwrap();
    let mut last = start(&directory);
    let mut asking = last.connect();
    asking
        .write_all(
            head(
                "POST",
                "/position",
                POSITION.len(),
                "Expect: 100-continue\r\n",
            )
            .as_bytes(),
        )
        .unwrap();
    asking
        .read_exact(&mut [0; "HTTP/1.1 100 Continue\r\n\r\n".len()])
        .unwrap();
    last.signal("-TERM");
    while UnixStream::connect(&last.socket).is_ok() {
        thread::sleep(Duration::from_millis(5));
    }
    let next = start(&directory);
    asking.write_all(POSITION.as_bytes()).unwrap();
    assert!(rest(asking).starts_with("HTTP/1.1 200 OK"));
    assert!(last.process.wait().unwrap().success());
    assert!(next.ask("GET", "/ready", "").contains("200 OK"));
}

// A client that never sends the rest of its question holds neither its
// connection nor the end of the process.
#[test]
fn a_question_that_never_ends_is_given_up() {
    let directory = TempDir::new().unwrap();
    let mut server = start(&directory);
    let mut half = server.connect();
    half.write_all(
        head(
            "POST",
            "/position",
            POSITION.len(),
            "Expect: 100-continue\r\n",
        )
        .as_bytes(),
    )
    .unwrap();
    half.read_exact(&mut [0; "HTTP/1.1 100 Continue\r\n\r\n".len()])
        .unwrap();
    server.signal("-TERM");
    let response = rest(half);
    assert!(
        response.starts_with("HTTP/1.1 408 Request Timeout"),
        "{response}"
    );
    assert!(server.process.wait().unwrap().success());
    let mut log = String::new();
    server
        .process
        .stderr
        .take()
        .unwrap()
        .read_to_string(&mut log)
        .unwrap();
    assert_eq!(log, "", "the server gave up on its connections");
}

// The largest question takes seconds. A machine or a container with one CPU
// still answers a small one in the meantime.
#[test]
fn a_slow_question_does_not_hold_up_a_quick_one() {
    let directory = TempDir::new().unwrap();
    let socket = directory.path().join("sky.sock");
    let mut one_cpu = Command::new("taskset");
    one_cpu.args([
        "--cpu-list",
        &first_cpu(),
        env!("CARGO_BIN_EXE_sky"),
        "--socket",
    ]);
    one_cpu.arg(&socket).stderr(Stdio::piped());
    let server = launch(one_cpu, socket);
    let positions = vec![r#"{"raDegrees": 80, "decDegrees": 10}"#; 1000].join(",");
    let slow = POSITION.replace(
        r#""raDegrees": 83.8, "decDegrees": -5.4"#,
        &format!(r#""spanHours": 48, "positions": [{positions}]"#),
    );
    let mut waiting = server.connect();
    waiting
        .write_all(head("POST", "/rise", slow.len(), "").as_bytes())
        .unwrap();
    waiting.write_all(slow.as_bytes()).unwrap();
    // The first quick question can come before the slow one is computed.
    for _ in 0..3 {
        assert!(
            server
                .ask("POST", "/position", POSITION)
                .starts_with("HTTP/1.1 200 OK")
        );
    }
    waiting.set_nonblocking(true).unwrap();
    let unanswered = waiting.read(&mut [0; 1]).unwrap_err();
    assert_eq!(unanswered.kind(), std::io::ErrorKind::WouldBlock);
}

/// A CPU that this process can run on.
fn first_cpu() -> String {
    let status = std::fs::read_to_string("/proc/self/status").unwrap();
    let allowed = status
        .lines()
        .find_map(|line| line.strip_prefix("Cpus_allowed_list:"))
        .unwrap();
    allowed.trim().split([',', '-']).next().unwrap().to_string()
}
