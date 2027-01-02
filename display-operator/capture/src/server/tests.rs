//! What the server answers, from the request to the last byte, with a compositor that the test
//! has and a shell script in place of ffmpeg.

use super::*;
use crate::compositor::fake::{Fake, Script};
use http_body_util::{BodyExt, Full};
use serde::Deserialize;
use serde_json::Value;
use std::fs;
use std::os::unix::fs::PermissionsExt;
use std::path::Path;
use std::time::Duration;
use tokio::time::timeout;

/// A file of ../testdata/capture/answers. The tests of display-api read the same files.
#[derive(Deserialize)]
struct Case {
    compositor: Option<Script>,
    encoder: String,
    during: Option<String>,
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
    truncated: bool,
}

/// A server on a compositor with a script, and a script as ffmpeg.
fn server(script: Option<Script>, encoder: &str) -> (Arc<Server>, Fake) {
    let fake = Fake::start(script);
    let ffmpeg = fake.folder().join("ffmpeg");
    if !encoder.is_empty() {
        fs::write(&ffmpeg, format!("#!/bin/sh\n{encoder}\n")).expect("writing");
        fs::set_permissions(&ffmpeg, fs::Permissions::from_mode(0o755)).expect("writing");
    }
    let mut settings = Settings::read(|_| None);
    settings.socket = fake.socket();
    settings.conversion = Some(crate::conversion::Graph::Vaapi);
    settings.ffmpeg = match encoder {
        "" => "/nonexistent/ffmpeg".into(),
        _ => ffmpeg,
    };
    (Server::new(settings), fake)
}

async fn ask(server: &Arc<Server>, method: &str, path: &str, body: Vec<u8>) -> Response<Body> {
    let request = http::Request::builder().method(method).uri(path);
    let request = request
        .body(Full::new(Bytes::from(body)))
        .expect("a request");
    server.clone().answer(request).await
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

/// The series that the files have: those that are not 0 and don't depend on the clock.
fn series(server: &Server) -> Vec<String> {
    let scrape = server.metrics.scrape(true, None, "dev");
    let counted = scrape.lines().filter(|line| {
        let named = line.starts_with("display_capture_") || line.starts_with("display_captures_");
        let timed = line.starts_with("display_capture_seconds")
            || line.starts_with("display_capture_frames") && !line.contains("image/");
        named && !timed && !line.ends_with(" 0")
    });
    let mut series: Vec<String> = counted.map(str::to_string).collect();
    series.sort();
    series
}

#[tokio::test]
async fn each_answer_is_the_one_of_its_file() {
    let folder = concat!(env!("CARGO_MANIFEST_DIR"), "/../testdata/capture/answers");
    let mut read = 0;
    for file in fs::read_dir(folder).expect("the folder") {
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
    let (server, fake) = server(case.compositor, &case.encoder);
    // The file has the public URL of the capture that runs at the same time.
    let running = match &case.during {
        None => None,
        Some(url) => {
            let ends = if url.contains("t=,50") {
                r#","endSeconds":50"#
            } else {
                ""
            };
            let clip = format!(
                r#"{{"connector":"HDMI-A-1","format":"mp4","beginSeconds":0,"framerate":15{ends}}}"#
            );
            Some(ask(&server, "POST", "/capture", clip.into_bytes()).await)
        }
    };

    let body = want.request.map(|request| request.to_string().into_bytes());
    let response = ask(&server, &want.method, &want.path, body.unwrap_or_default()).await;

    assert_eq!(response.status(), want.status, "{name}");
    assert_eq!(
        response.headers()[CONTENT_TYPE],
        want.content_type,
        "{name}"
    );
    let (got, broke_off) = read_all(response.into_body()).await;
    assert_eq!(broke_off, want.truncated, "{name}");
    match want.body {
        Some(mut document) => {
            let got = String::from_utf8(got).expect("text");
            let got = got.replace(fake.socket().to_str().expect("text"), "<socket>");
            let mut got: Value = serde_json::from_str(&got).expect("a document");
            // The end of the other capture depends on the clock.
            let until = [&mut got, &mut document].map(|it| it["untilUnixSeconds"].take().is_u64());
            assert_eq!(until[0], until[1], "{name}");
            assert_eq!(got, document, "{name}");
        }
        None => assert_eq!(base64(&got), want.bytes.unwrap_or_default(), "{name}"),
    }
    assert_eq!(series(&server), case.metrics, "{name}");
    drop(running);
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

const CLIP: &str = r#"{"connector":"HDMI-A-1","format":"mp4","beginSeconds":0,"framerate":30}"#;

fn screen() -> Option<Script> {
    let script = r#"{"connector":"HDMI-A-1","scale":1,"width":8,"height":4,"refreshMillihertz":60000,"fourcc":"XR24"}"#;
    Some(serde_json::from_str(script).expect("a script"))
}

/// Waits until the server has no capture, and then starts another one, which proves that its
/// place is free.
async fn is_free_again(server: &Arc<Server>) {
    let free = async {
        while server.slots.take("HDMI-A-1", None).is_err() {
            tokio::task::yield_now().await;
        }
    };
    timeout(Duration::from_secs(10), free)
        .await
        .expect("the capture still has its place");
}

/// Whether a process runs. The kernel keeps an entry for a dead one until its parent reads its
/// status, so no entry means that nothing is left.
fn runs(process: &str) -> bool {
    Path::new("/proc").join(process.trim()).exists()
}

/// An ffmpeg that ends only when somebody kills it.
const STUCK: &str = "echo $$\nexec sleep 1000";

#[tokio::test]
async fn a_client_that_leaves_ends_ffmpeg() {
    // The stand-in writes its number, and then reads nothing until somebody kills it. So the
    // thread with the frames waits for the full pipe.
    let (server, _fake) = server(screen(), STUCK);
    let response = ask(&server, "POST", "/capture", CLIP.into()).await;
    let mut body = response.into_body();
    let first = body
        .frame()
        .await
        .expect("a piece")
        .expect("a piece")
        .into_data();
    let process = String::from_utf8(first.expect("data").to_vec()).expect("text");
    assert!(runs(&process), "the stand-in has the number {process}");

    drop(body);

    is_free_again(&server).await;
    assert!(!runs(&process), "ffmpeg still runs");
    assert_eq!(
        series(&server),
        [
            format!(
                r#"display_capture_bytes_total{{aspect="screen",format="video/mp4"}} {}"#,
                process.len()
            ),
            "display_capture_ready 1".to_string(),
        ]
    );
}

#[tokio::test]
async fn a_client_that_leaves_before_the_begin_ends_ffmpeg() {
    let (server, _fake) = server(screen(), STUCK);
    let later = r#"{"connector":"HDMI-A-1","format":"png","beginSeconds":60}"#;
    let response = ask(&server, "POST", "/capture", later.into()).await;
    assert_eq!(response.status(), StatusCode::OK);
    drop(response);
    is_free_again(&server).await;
}

#[tokio::test]
async fn a_client_that_leaves_before_the_answer_leaves_no_capture() {
    let (server, _fake) = server(screen(), STUCK);
    let asked = ask(&server, "POST", "/capture", CLIP.into());
    // One look at the future starts the capture, and then the client goes away.
    tokio::select! {
        biased;
        _ = asked => panic!("the answer came at once"),
        () = std::future::ready(()) => {}
    }
    is_free_again(&server).await;
}

#[tokio::test]
async fn a_request_that_is_too_long_is_refused() {
    let (server, _fake) = server(None, "");
    let response = ask(&server, "POST", "/capture", vec![b' '; REQUEST_LIMIT + 1]).await;
    assert_eq!(response.status(), StatusCode::BAD_REQUEST);
}

#[tokio::test]
async fn another_route_is_not_found() {
    let (server, _fake) = server(None, "");
    for (method, path) in [("GET", "/"), ("GET", "/capture"), ("POST", "/screens/DP-1")] {
        let response = ask(&server, method, path, Vec::new()).await;
        assert_eq!(response.status(), StatusCode::NOT_FOUND, "{method} {path}");
    }
}

/// An ffmpeg that notes its number, and writes until somebody kills it.
const ENDLESS: &str = "echo $$ >> $0.processes\nwhile echo more; do sleep 0.01; done";

/// An ffmpeg that notes its number, and ends at the end of its input, as the real one does.
const COPIES: &str = "echo $$ >> $0.processes\nexec cat";

/// A server that is in the middle of a stream, and has a place for one more capture.
async fn with_a_stream(encoder: &str) -> (Arc<Server>, Fake, Body) {
    let (mut server, fake) = server(screen(), encoder);
    Arc::get_mut(&mut server).expect("the server").slots = Slots::new(2);
    let stream =
        r#"{"connector":"HDMI-A-1","format":"mjpeg","beginSeconds":0,"framerate":30,"quality":85}"#;
    let mut body = ask(&server, "POST", "/capture", stream.into())
        .await
        .into_body();
    goes_on(&mut body).await;
    (server, fake, body)
}

/// Reads a few more pieces of a capture.
async fn goes_on(body: &mut Body) {
    for _ in 0..5 {
        let piece = timeout(Duration::from_secs(10), body.frame()).await;
        piece.expect("a piece").expect("a piece").expect("a piece");
    }
}

/// Waits until only the stream is left, with its place and its ffmpeg.
async fn only_the_stream_is_left(server: &Arc<Server>, fake: &Fake) {
    is_free_again(server).await;
    let processes = fs::read_to_string(fake.folder().join("ffmpeg.processes"));
    let processes = processes.expect("the numbers");
    let processes: Vec<&str> = processes.lines().collect();
    assert!(runs(processes[0]), "the stream has no ffmpeg any more");
    let ended = async {
        while processes.get(1).is_some_and(|process| runs(process)) {
            tokio::time::sleep(Duration::from_millis(1)).await;
        }
    };
    let ended = timeout(Duration::from_secs(10), ended).await;
    ended.expect("the other ffmpeg still runs");
}

#[tokio::test]
async fn a_panic_in_the_task_of_a_capture_ends_that_capture_alone() {
    let (server, fake, mut stream) = with_a_stream(ENDLESS).await;
    server.metrics.overflow();

    let response = ask(&server, "POST", "/capture", CLIP.into()).await;

    let (_, broke_off) = read_all(response.into_body()).await;
    assert!(broke_off, "the body ended as if it were whole");
    only_the_stream_is_left(&server, &fake).await;
    goes_on(&mut stream).await;
}

#[tokio::test]
async fn a_panic_in_the_thread_of_a_capture_ends_that_capture_alone() {
    let (server, fake, mut stream) = with_a_stream(COPIES).await;
    let response = ask(&server, "POST", "/capture", CLIP.into()).await;
    server.metrics.overflow_frames(crate::request::Format::Mp4);

    let (_, broke_off) = read_all(response.into_body()).await;

    assert!(broke_off, "the body ended as if it were whole");
    only_the_stream_is_left(&server, &fake).await;
    goes_on(&mut stream).await;
    let active = r#"display_captures_active{aspect="screen"} 1"#.to_string();
    assert!(series(&server).contains(&active), "{:?}", series(&server));
}
