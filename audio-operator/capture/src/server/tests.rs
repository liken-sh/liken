//! What the server answers, from the request to the last byte, with a stand-in for PipeWire and
//! shell scripts in place of flac and opusenc.

use super::*;
use crate::graph::Found;
use crate::recorder::{Fault, Recording};
use http_body_util::{BodyExt, Full};
use rustix::event::{PollFd, PollFlags, Timespec, poll};
use serde::Deserialize;
use serde_json::Value;
use std::fs;
use std::os::unix::fs::PermissionsExt;
use std::path::Path;
use std::sync::atomic::{AtomicUsize, Ordering};
use std::time::Duration;
use tempfile::TempDir;
use tokio::time::timeout;

const FILES: &str = concat!(env!("CARGO_MANIFEST_DIR"), "/../testdata/capture");

/// A file of ../testdata/capture/answers. The tests of audio-api read the same files.
#[derive(Deserialize)]
struct Case {
    pipewire: String,
    encoder: String,
    #[serde(default)]
    during: Vec<String>,
    server: Option<Exchange>,
    #[serde(default)]
    metrics: Vec<String>,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct Exchange {
    method: String,
    path: String,
    request: Option<Value>,
    status: u16,
    content_type: String,
    body: Option<Value>,
    bytes: Option<String>,
    #[serde(default)]
    zeros: usize,
    #[serde(default)]
    truncated: bool,
}

/// A node of ../testdata/capture/nodes.json.
#[derive(Clone, Deserialize)]
struct Endpoint {
    name: String,
    direction: Direction,
    rate: u32,
    channels: u32,
}

/// A graph with the nodes of the file, which are silent.
struct Graph {
    nodes: Vec<Endpoint>,
    /// How PipeWire is, as in the files.
    is: &'static str,
    /// The recordings that run.
    running: Arc<AtomicUsize>,
}

/// The samples of a block, which is how often PipeWire runs a graph.
const BLOCK: u32 = 1024;

impl Recorder for Graph {
    fn run(&self, job: Job) -> Result<(), Fault> {
        if self.is == "down" {
            let why = "the PipeWire graph cannot be read: can't connect: Host is down";
            return Err(Fault::Unavailable(why.to_string()));
        }
        let is_it = |node: &&Endpoint| node.name == job.node && node.direction == job.direction;
        let Some(node) = self.nodes.iter().find(is_it) else {
            let (direction, name) = (job.direction.name(), &job.node);
            let why = format!("PipeWire has no {direction} node named {name}");
            return Err(Fault::NoSuchNode(why));
        };
        let found = Found {
            id: 40,
            rate: node.rate,
            channels: node.channels,
        };
        let Some(recording) = (job.takes)(found) else {
            return Ok(());
        };
        self.running.fetch_add(1, Ordering::SeqCst);
        let ended = self.record(found, recording);
        self.running.fetch_sub(1, Ordering::SeqCst);
        ended
    }
}

impl Graph {
    fn record(&self, found: Found, recording: Recording) -> Result<(), Fault> {
        let Recording {
            stream,
            linked,
            mut samples,
        } = recording;
        assert!(stream.starts_with("audio-capture-"), "{stream}");
        samples.starts(&found);
        if self.is == "unlinked" {
            let why = "PipeWire made no link to the node <id> within 3s";
            return Err(Fault::WrongTarget(why.to_string()));
        }
        linked();
        let block = vec![0; BLOCK as usize * found.frame()];
        let pause =
            Timespec::try_from(Duration::from_secs(1) * BLOCK / found.rate).expect("a time");
        loop {
            let mut waits = [PollFd::from_borrowed_fd(samples.gone(), PollFlags::IN)];
            if poll(&mut waits, Some(&pause)).expect("a poll") > 0 {
                return Ok(());
            }
            if self.is == "stopping" {
                return Err(Fault::Unavailable("PipeWire went away".to_string()));
            }
            if !samples.push(&block) {
                return Ok(());
            }
        }
    }
}

struct Running {
    server: Arc<Server>,
    recordings: Arc<AtomicUsize>,
    _folder: TempDir,
}

/// A server on a PipeWire that `is` like this, with a script as both encoders.
fn server(is: &'static str, encoder: &str) -> Running {
    let folder = tempfile::tempdir().expect("a folder");
    let mut settings = Settings::read(|_| None);
    settings.stdbuf = "".into();
    settings.path = folder.path().display().to_string();
    if !encoder.is_empty() {
        for name in ["flac", "opusenc"] {
            let path = folder.path().join(name);
            fs::write(&path, format!("#!/bin/sh\n{encoder}\n")).expect("writing");
            fs::set_permissions(&path, fs::Permissions::from_mode(0o755)).expect("writing");
        }
        settings.path += ":/usr/bin:/bin";
    }
    let nodes = fs::read(format!("{FILES}/nodes.json")).expect("reading the nodes");
    let recordings = Arc::new(AtomicUsize::new(0));
    let graph = Graph {
        nodes: serde_json::from_slice(&nodes).expect("the nodes"),
        is,
        running: recordings.clone(),
    };
    Running {
        server: Server::new(settings, graph),
        recordings,
        _folder: folder,
    }
}

impl Running {
    async fn ask(&self, method: &str, path: &str, body: impl Into<Bytes>) -> Response<Body> {
        let request = http::Request::builder().method(method).uri(path);
        let request = request.body(Full::new(body.into())).expect("a request");
        self.server.clone().answer(request).await
    }

    /// The series that the files have: those that are not 0 and don't depend on the clock.
    fn series(&self) -> Vec<String> {
        let scrape = self.server.metrics.scrape(false, "dev");
        let counted = scrape.lines().filter(|line| {
            let named = line.starts_with("audio_capture_") || line.starts_with("audio_captures_");
            named && !line.starts_with("audio_capture_seconds") && !line.ends_with(" 0")
        });
        let mut series: Vec<String> = counted.map(str::to_string).collect();
        series.sort();
        series
    }

    /// Waits until each place is free and nothing records.
    async fn is_free_again(&self) {
        let free = async {
            while self.server.places.available_permits() < self.server.settings.taps
                || self.recordings.load(Ordering::SeqCst) > 0
            {
                tokio::time::sleep(Duration::from_millis(1)).await;
            }
        };
        timeout(Duration::from_secs(10), free)
            .await
            .expect("the tap still runs");
    }
}

/// Reads a body to its end, and says whether it broke off.
async fn read_all(mut body: Body) -> (Vec<u8>, bool) {
    let mut read = Vec::new();
    while let Some(frame) = body.frame().await {
        match frame {
            Ok(frame) => read.extend_from_slice(&frame.into_data().unwrap_or_default()),
            Err(_) => return (read, true),
        }
    }
    (read, false)
}

#[tokio::test]
async fn each_answer_is_the_one_of_its_file() {
    let mut read = 0;
    for file in fs::read_dir(format!("{FILES}/answers")).expect("the folder") {
        let path = file.expect("a file").path();
        let case: Case =
            serde_json::from_slice(&fs::read(&path).expect("reading")).expect("a case");
        if case.server.is_some() {
            check(&path, case).await;
            read += 1;
        }
    }
    assert!(read > 0);
}

async fn check(path: &Path, case: Case) {
    let name = path.display();
    let want = case.server.expect("an exchange");
    let is = ["running", "unlinked", "down"];
    let is = is.into_iter().find(|is| *is == case.pipewire);
    let running = server(is.expect("a PipeWire"), &case.encoder);
    let mut others = Vec::new();
    for _ in &case.during {
        others.push(running.ask("POST", "/capture", WAV).await);
    }

    let body = want.request.map(|request| request.to_string());
    let response = running
        .ask(&want.method, &want.path, body.unwrap_or_default())
        .await;

    assert_eq!(response.status(), want.status, "{name}");
    assert_eq!(
        response.headers()[CONTENT_TYPE],
        want.content_type,
        "{name}"
    );
    let (got, broke_off) = read_all(response.into_body()).await;
    assert_eq!(broke_off, want.truncated, "{name}");
    match want.body {
        Some(document) => {
            let got: Value = serde_json::from_slice(&got).expect("a document");
            assert_eq!(got, document, "{name}");
        }
        None => {
            let end = got.iter().rposition(|byte| *byte != 0);
            let (head, zeros) = got.split_at(end.map_or(0, |last| last + 1));
            assert_eq!(base64(head), want.bytes.unwrap_or_default(), "{name}");
            assert_eq!(zeros.len(), want.zeros, "{name}");
        }
    }
    assert_eq!(running.series(), case.metrics, "{name}");
}

fn base64(bytes: &[u8]) -> String {
    const LETTERS: &[u8; 64] = b"ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";
    let mut text = String::new();
    for three in bytes.chunks(3) {
        let bits = three
            .iter()
            .fold(0, |bits, byte| bits << 8 | u32::from(*byte));
        let bits = bits << (8 * (3 - three.len()));
        for place in 0..4 {
            match place <= three.len() {
                true => text.push(char::from(
                    LETTERS[(bits >> (18 - 6 * place) & 63) as usize],
                )),
                false => text.push('='),
            }
        }
    }
    text
}

const WAV: &str = r#"{"node":"desk-dac","direction":"sink","format":"wav","beginSeconds":0}"#;
const FLAC: &str = r#"{"node":"desk-dac","direction":"sink","format":"flac","beginSeconds":0}"#;

/// Whether a process runs. The kernel keeps an entry for a dead one until its parent reads its
/// status, so no entry means that nothing is left.
fn runs(process: &str) -> bool {
    Path::new("/proc").join(process.trim()).exists()
}

/// An encoder that ends only when somebody kills it.
const STUCK: &str = "echo $$\nexec sleep 1000";

#[tokio::test]
async fn a_client_that_leaves_ends_the_encoder_and_the_recording() {
    // The stand-in writes its number, and then reads nothing until somebody kills it. So the task
    // with the samples waits for the full pipe.
    let running = server("running", STUCK);
    let response = running.ask("POST", "/capture", FLAC).await;
    let mut body = response.into_body();
    let first = body.frame().await.expect("a piece").expect("a piece");
    let process = first.into_data().expect("data").to_vec();
    let process = String::from_utf8(process).expect("text");
    assert!(runs(&process), "the stand-in has the number {process}");

    drop(body);

    running.is_free_again().await;
    assert!(!runs(&process), "the encoder still runs");
    let bytes = process.len();
    let sent = format!(r#"audio_capture_bytes_total{{aspect="audio",format="flac"}} {bytes}"#);
    assert_eq!(running.series(), [sent]);
}

#[tokio::test]
async fn a_client_that_leaves_a_wav_ends_the_recording() {
    let running = server("running", "");
    let response = running.ask("POST", "/capture", WAV).await;
    let mut body = response.into_body();
    body.frame().await.expect("a piece").expect("a piece");
    drop(body);
    running.is_free_again().await;
}

#[tokio::test]
async fn a_client_that_leaves_before_the_begin_ends_the_recording() {
    let running = server("running", STUCK);
    for format in ["wav", "flac"] {
        let later = format!(
            r#"{{"node":"desk-dac","direction":"sink","format":"{format}","beginSeconds":60}}"#
        );
        let response = running.ask("POST", "/capture", later).await;
        assert_eq!(response.status(), StatusCode::OK);
        drop(response);
        running.is_free_again().await;
    }
}

#[tokio::test]
async fn a_client_that_leaves_before_the_answer_leaves_no_recording() {
    let running = server("running", STUCK);
    let later = r#"{"node":"desk-dac","direction":"sink","format":"flac","beginSeconds":60}"#;
    let asked = running.ask("POST", "/capture", later);
    // One look at the future starts the tap, and then the client goes away.
    tokio::select! {
        biased;
        _ = asked => panic!("the answer came at once"),
        () = std::future::ready(()) => {}
    }
    running.is_free_again().await;
}

#[tokio::test]
async fn a_pipewire_that_stops_breaks_the_body_off() {
    for (format, encoder) in [("wav", ""), ("flac", "cat")] {
        let running = server("stopping", encoder);
        let request = format!(
            r#"{{"node":"desk-dac","direction":"sink","format":"{format}","beginSeconds":0}}"#
        );
        let response = running.ask("POST", "/capture", request).await;
        assert_eq!(response.status(), StatusCode::OK);
        let (_, broke_off) = read_all(response.into_body()).await;
        assert!(broke_off, "{format}");
        let failed = r#"audio_capture_failures_total{reason="encoder"} 1"#.to_string();
        assert!(running.series().contains(&failed), "{format}");
        running.is_free_again().await;
    }
}

#[tokio::test]
async fn a_request_that_is_too_long_is_refused() {
    let running = server("down", "");
    let body = vec![b' '; REQUEST_LIMIT + 1];
    let response = running.ask("POST", "/capture", body).await;
    assert_eq!(response.status(), StatusCode::BAD_REQUEST);
}

#[tokio::test]
async fn another_route_is_not_found() {
    let running = server("running", "");
    for (method, path) in [
        ("GET", "/"),
        ("GET", "/capture"),
        ("POST", "/nodes/sink/desk-dac"),
        ("GET", "/nodes/monitor/desk-dac"),
        ("GET", "/nodes/sink/"),
        ("GET", "/nodes/sink/%zz"),
        ("GET", "/nodes/sink/%2"),
    ] {
        let response = running.ask(method, path, "").await;
        assert_eq!(response.status(), StatusCode::NOT_FOUND, "{method} {path}");
        let (body, _) = read_all(response.into_body()).await;
        let body: Value = serde_json::from_slice(&body).expect("a document");
        assert_eq!(body["reason"], "NotFound", "{method} {path}");
    }
}

#[test]
fn a_name_arrives_as_it_is_in_pipewire() {
    let name = |path| node(path).map(|(_, name)| name);
    assert_eq!(name("/nodes/sink/a%20b%2Fc"), Some("a b/c".to_string()));
    assert_eq!(name("/nodes/source/d%C3%A9sk"), Some("désk".to_string()));
}
