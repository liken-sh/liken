//! One object by its name.

use crate::{after, seconds, song, songs};
use recording::{Object, Song};
use std::sync::{Arc, Mutex};
use studio_control::cluster::{Watch, watch_one};
use studio_control::fake_api::{End, FakeApi};

type Delivered = Arc<Mutex<Vec<Option<String>>>>;

/// Follows the song `a`, and collects its recorder at each delivery.
fn follow(api: &FakeApi) -> (Watch<Song>, Delivered) {
    let delivered = Delivered::default();
    let list = Arc::clone(&delivered);
    let watch = watch_one::<Song>(
        &api.cluster(),
        "music",
        "a",
        move |song| {
            list.lock()
                .unwrap()
                .push(song.map(|song| song.spec.recorder.clone()))
        },
        |_| (),
    );
    (watch, delivered)
}

fn some(recorder: &str) -> Option<String> {
    Some(recorder.to_string())
}

#[tokio::test(start_paused = true)]
async fn each_version_comes_once() {
    let api = songs();
    let (_watch, delivered) = follow(&api);
    after(seconds(2)).await;
    api.edit::<Song>("music", "b", |song| {
        song["spec"]["recorder"] = "of b".into()
    });
    api.edit::<Song>("music", "a", |song| song["spec"]["recorder"] = "new".into());
    after(seconds(2)).await;
    api.compact();
    api.end_watches(End::Closed);
    after(seconds(2)).await;
    api.delete::<Song>("music", "a");
    after(seconds(2)).await;
    assert_eq!(
        *delivered.lock().unwrap(),
        [some("practice"), some("new"), None]
    );
    let asked = api.asked();
    assert!(
        asked
            .iter()
            .all(|asked| asked.path == Song::collection("music")
                && asked.parameter("fieldSelector") == Some("metadata.name%3Da"))
    );
}

#[tokio::test(start_paused = true)]
async fn an_object_that_does_not_exist_is_delivered_as_none() {
    let api = songs();
    api.delete::<Song>("music", "a");
    let (_watch, delivered) = follow(&api);
    after(seconds(2)).await;
    assert_eq!(*delivered.lock().unwrap(), [None]);
    api.put::<Song>(song("a"));
    after(seconds(2)).await;
    assert_eq!(*delivered.lock().unwrap(), [None, some("practice")]);
}

#[tokio::test(start_paused = true)]
async fn the_last_version_stays_while_nobody_can_read_the_next() {
    let api = songs();
    let (_watch, delivered) = follow(&api);
    after(seconds(2)).await;
    api.edit::<Song>("music", "a", |song| {
        song["spec"]["sampleRate"] = "fast".into()
    });
    after(seconds(2)).await;
    assert_eq!(*delivered.lock().unwrap(), [some("practice")]);
}
