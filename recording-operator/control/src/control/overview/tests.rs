use std::cell::Cell;
use std::io::{Read, Write};
use std::iter::once;

use http_body_util::BodyExt;
use serde_json::{Value, from_str, from_value, json};

use super::without_pads::pass;
use super::*;
use crate::control::served::tests::programs;

/// How the screen reads the history. It refuses a whole number with a point.
#[path = "../../../../screen/src/overview.rs"]
mod screen;

const HISTORY: &str = include_str!("../../../../recorder/testdata/overview.json");

/// Asks for the history of a session with a marker, and returns the status and the document.
async fn overview(recorder: &str, answer: String, pads: Option<PadWiring>) -> (u16, String) {
    let shown: Recording = from_value(json!({
        "metadata": {"name": "practice-now"},
        "spec": {"markers": [
            {"time": "2026-12-22T00:15:14Z", "label": "the slow one"},
            {"time": "2026-12-22T00:15:01Z", "label": "before the first sound"},
        ]},
        "status": {"startedAt": "2026-12-22T00:15:02Z", "recorderAddress": recorder},
    }))
    .unwrap();
    let overview = Overview::new(programs(answer.leak()));
    overview.show(Some(&shown), None, pads);
    let answer = overview.answer().await;
    let status = answer.status().as_u16();
    let body = answer.into_body().collect().await.unwrap().to_bytes();
    (status, String::from_utf8(body.into()).unwrap())
}

fn found(document: &str) -> String {
    format!("HTTP/1.1 200 OK\r\nConnection: close\r\n\r\n{document}")
}

fn with_the_session(mut history: Value) -> Value {
    history["session"] = "practice-now".into();
    history["markers"] = json!([
        {"seconds": 12, "label": "the slow one"},
        {"seconds": 0, "label": "before the first sound"},
    ]);
    history
}

#[tokio::test(start_paused = true)]
async fn the_history_has_the_session_and_its_markers() {
    for history in [HISTORY, "{}"] {
        let (status, document) = overview("10.0.0.9:8080", found(history), None).await;
        let want = with_the_session(from_str(history).unwrap());
        assert_eq!(status, 200);
        assert_eq!(from_str::<Value>(&document).unwrap(), want);
    }
}

/// The recorder can have no notes yet, which it writes as null.
#[tokio::test(start_paused = true)]
async fn the_history_has_no_pads() {
    let pads = PadWiring {
        channel: 10,
        plays: vec!["synth".into()],
        codes: [(36, 57)].into(),
        ..PadWiring::default()
    };
    let (_, document) = overview("10.0.0.9:8080", found(HISTORY), Some(pads.clone())).await;
    let mut want = with_the_session(from_str(HISTORY).unwrap());
    let channels = want["instruments"][0]["channels"].as_array_mut().unwrap();
    assert_eq!(channels.remove(1)["channel"], 10);
    let got: Value = from_str(&document).unwrap();
    assert!(got == want, "{got}");

    let drawn: screen::Overview = from_str(&document).unwrap();
    assert_eq!(drawn.session, "practice-now");
    assert!(!drawn.tracks[0].peaks.is_empty());
    assert!(!drawn.instruments[0].channels[0].seconds.is_empty());

    let empty = r#"{"instruments": null}"#;
    let (status, document) = overview("10.0.0.9:8080", found(empty), Some(pads)).await;
    let want = with_the_session(json!({"instruments": []}));
    assert_eq!(status, 200);
    assert_eq!(from_str::<Value>(&document).unwrap(), want);
}

#[tokio::test(start_paused = true)]
async fn only_the_notes_of_the_pads_leave_the_history() {
    let pads = PadWiring {
        channel: 10,
        plays: vec!["synth".into()],
        codes: [(40, 57)].into(),
        ..PadWiring::default()
    };
    let past = r#"{"tracks": [], "instruments": [
        {"name": "synth", "channels": [
            {"channel": 10, "seconds": [[1, [[40, 20]]], [2, [[40, 20], [41, 30]]], [3, [[40, 9]]]]},
            {"channel": 1, "seconds": [[1, [[40, 20]]]]},
            {"channel": 2, "seconds": null}]},
        {"name": "other", "channels": [
            {"channel": 10, "seconds": [[1, [[40, 20]]]]}, {"channel": 2, "seconds": []}]},
        {"name": "synth", "channels": [{"channel": 10, "seconds": [[1, [[40, 20]]]]}]},
        {"name": "quiet", "channels": null}
    ], "gaps": [[1, 1]]}"#;
    let want = json!({"tracks": [], "instruments": [
        {"name": "synth", "channels": [
            {"channel": 10, "seconds": [[2, [[41, 30]]]]},
            {"channel": 1, "seconds": [[1, [[40, 20]]]]}]},
        {"name": "other", "channels": [
            {"channel": 10, "seconds": [[1, [[40, 20]]]]}, {"channel": 2, "seconds": []}]},
        {"name": "synth", "channels": []},
        {"name": "quiet", "channels": []},
    ], "gaps": [[1, 1]]});
    let (_, document) = overview("10.0.0.9:8080", found(past), Some(pads)).await;
    let got: Value = from_str(&document).unwrap();
    assert_eq!(got, with_the_session(want));
}

const HOURS: usize = 12;
const TRACKS: usize = 8;

/// Returns the parts of the recorder's document for a session of twelve hours, with two notes in
/// each second, and one pad.
fn long_history() -> impl Iterator<Item = String> {
    let count = HOURS * 3600;
    let levels = "-12.5,".repeat(count - 1) + "-12.5";
    let track = format!(r#"{{"name":"a","peaks":[{levels}],"means":[{levels}]}}"#);
    let tracks = (0..TRACKS).map(move |index| ["", ","][index.min(1)].to_owned() + &track);
    let notes = (1..count).map(|second| format!(",[{second},[[60,500],[64,250]]]"));
    let synth =
        r#"],"instruments":[{"name":"synth","channels":[{"channel":10,"seconds":[[0,[[36,9]]]"#;
    once(r#"{"tracks":["#.to_owned())
        .chain(tracks)
        .chain(once(synth.to_owned()))
        .chain(notes)
        .chain(once("]}]}]}".to_owned()))
}

/// A document that comes in parts, and how much of it was read and is not written yet.
struct Passing<'a, Parts> {
    parts: Parts,
    part: std::io::Cursor<String>,
    held: &'a Cell<usize>,
    most: &'a Cell<usize>,
}

impl<Parts: Iterator<Item = String>> Read for Passing<'_, Parts> {
    fn read(&mut self, buffer: &mut [u8]) -> std::io::Result<usize> {
        let mut read = self.part.read(buffer)?;
        if read == 0 {
            self.part = std::io::Cursor::new(self.parts.next().unwrap_or_default());
            read = self.part.read(buffer)?;
        }
        self.held.update(|held| held + read);
        self.most.set(self.most.get().max(self.held.get()));
        Ok(read)
    }
}

struct Written<'a>(&'a Cell<usize>);

impl Write for Written<'_> {
    fn write(&mut self, bytes: &[u8]) -> std::io::Result<usize> {
        self.0.update(|held| held.saturating_sub(bytes.len()));
        Ok(bytes.len())
    }

    fn flush(&mut self) -> std::io::Result<()> {
        Ok(())
    }
}

/// The container has 128 MiB for everything, and the screen can ask again while the last answer
/// is still on its way. Only one track at a time is in memory as a whole.
#[test]
fn a_long_history_is_never_in_memory_as_a_whole() {
    let pads = PadWiring {
        channel: 10,
        plays: vec!["synth".into()],
        codes: [(36, 57)].into(),
        ..PadWiring::default()
    };
    let (held, most) = (Cell::new(0), Cell::new(0));
    let document = Passing {
        parts: long_history(),
        part: std::io::Cursor::default(),
        held: &held,
        most: &most,
    };
    pass(document, &mut Written(&held), "{}", &pads).unwrap();
    let whole: usize = long_history().map(|part| part.len()).sum();
    let one_track = whole / TRACKS;
    assert!(
        most.get() < one_track,
        "{} bytes of {whole} at once",
        most.get()
    );
}

#[tokio::test(start_paused = true)]
async fn a_session_without_a_history() {
    let missing = "HTTP/1.1 404 Not Found\r\nConnection: close\r\n\r\nno such page\n";
    for (recorder, answer, status) in [
        ("", found(HISTORY), 503),
        // A recorder of an earlier release.
        ("10.0.0.9:8080", missing.into(), 404),
        ("10.0.0.9:8080", found("[]"), 404),
        // It hangs up without an answer.
        ("10.0.0.9:8080", String::new(), 503),
    ] {
        let got = overview(recorder, answer, None).await;
        assert_eq!(got.0, status, "{}", got.1);
    }
}
