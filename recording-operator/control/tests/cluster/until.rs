//! The requests of one key press, which end together.

use crate::{seconds, songs};
use recording::Song;
use serde_json::json;
use studio_control::cluster::{Cluster, Failure};
use studio_control::fake_api::Reply;
use tokio::time::Instant;

#[tokio::test(start_paused = true)]
async fn no_request_waits_past_the_end() {
    let api = songs();
    api.answer(|_| Reply::Never);
    let began = Instant::now();
    let press = api.cluster().until(began + seconds(3));
    press.get::<Song>("music", "a").await.unwrap_err();
    assert_eq!(began.elapsed(), seconds(3));
}

async fn change(press: &Cluster) -> Failure {
    let title = json!({"spec": {"title": "Harbor"}});
    let sent = press.patch::<Song>("music", "a", &title, "keys").await;
    sent.unwrap_err()
}

/// A key acts at once or never, so an API server that is busy until the end gets nothing
/// after it.
#[tokio::test(start_paused = true)]
async fn a_429_isnt_sent_again_after_the_end() {
    let api = songs();
    api.answer(|_| Reply::refused(429));
    let began = Instant::now();
    let press = api.cluster().until(began + seconds(3));
    let failure = change(&press).await;
    assert_eq!((failure.status(), began.elapsed()), (429, seconds(3)));
    assert_eq!(api.asked().len(), 3);

    change(&press).await;
    assert_eq!(api.asked().len(), 3);
}
