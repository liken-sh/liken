//! Answers that begin and don't go on, which the fake API server doesn't have.

use crate::{after, seconds};
use bytes::Bytes;
use futures::stream;
use http::{Request, Response};
use http_body_util::StreamBody;
use hyper::body::Frame;
use kube::client::Body;
use recording::Song;
use serde_json::{Value, json};
use std::io::Error;
use std::sync::{Arc, Mutex};
use std::time::Duration;
use studio_control::cluster::{Cluster, Options, Selection, Watch};
use tower::service_fn;

/// What an answer has, the time until it comes, and whether the body ends then.
#[derive(Clone)]
struct Answer {
    after: Duration,
    text: String,
    ends: bool,
}

/// An answer that begins at once and stays open.
fn open(text: impl Into<String>) -> Answer {
    Answer {
        after: Duration::ZERO,
        text: text.into(),
        ends: false,
    }
}

fn whole(recorder: &str) -> Answer {
    Answer {
        ends: true,
        ..open(list(recorder).to_string())
    }
}

/// Answers the requests in their order, and the last one again and again.
fn scripted(answers: Vec<Answer>) -> Cluster {
    let asked = Arc::new(Mutex::new(0));
    Cluster::over(service_fn(move |_: Request<Body>| {
        let mut asked = asked.lock().unwrap();
        let answer = answers[(*asked).min(answers.len() - 1)].clone();
        *asked += 1;
        let body = stream::unfold(
            (Some(answer.text.clone()), answer),
            |(text, answer)| async {
                let Some(text) = text else {
                    return match answer.ends {
                        true => None,
                        false => std::future::pending().await,
                    };
                };
                after(answer.after).await;
                let frame = Frame::data(Bytes::from(text));
                Some((Ok::<_, Error>(frame), (None, answer)))
            },
        );
        async { Ok::<_, Error>(Response::new(StreamBody::new(Box::pin(body)))) }
    }))
}

fn list(recorder: &str) -> Value {
    json!({"kind": "SongList", "apiVersion": "v1", "metadata": {"resourceVersion": "5"},
           "items": [{"metadata": {"namespace": "music", "name": "a", "resourceVersion": "1"},
                      "spec": {"recorder": recorder, "sampleRate": 48000}}]})
}

#[tokio::test(start_paused = true)]
async fn a_list_that_stops_in_the_middle_is_a_failed_one() {
    let gone =
        json!({"type": "ERROR", "object": {"kind": "Status", "code": 410, "message": "too old"}});
    let half = list("half").to_string()[..60].to_string();
    let log = Arc::new(Mutex::new(Vec::new()));
    let lines = Arc::clone(&log);
    let watch = Watch::<Song>::start(
        &scripted(vec![
            whole("old"),
            Answer {
                after: seconds(10),
                ..open(format!("{gone}\n"))
            },
            open(half),
            whole("new"),
            open(""),
        ]),
        Selection::namespace("music"),
        Options::default(),
        || (),
        move |line| lines.lock().unwrap().push(line),
    );
    let recorder = || watch.objects()[0].spec.recorder.clone();
    after(seconds(9)).await;
    assert!(watch.synced());
    assert_eq!(recorder(), "old");
    after(seconds(5)).await;
    assert!(!watch.synced(), "the list doesn't come");
    after(seconds(30)).await;
    assert!(watch.synced());
    assert_eq!(recorder(), "new");
    let log = log.lock().unwrap();
    assert!(log.len() == 1 && log[0].contains("GET "), "{log:?}");
}
