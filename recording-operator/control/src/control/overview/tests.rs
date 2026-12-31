use http_body_util::BodyExt;
use serde_json::{Value, from_str, from_value, json};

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
