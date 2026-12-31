//! Single requests.

use crate::{after, seconds, song, songs};
use http::Method;
use recording::{Object, Song};
use serde_json::json;
use std::time::Duration;
use studio_control::cluster::{Cluster, Failure};
use studio_control::fake_api::{FakeApi, Reply};
use tokio::time::{Instant, timeout};
use tower::service_fn;

async fn patch(api: &FakeApi, patch: serde_json::Value) -> Result<Song, Failure> {
    api.cluster()
        .patch("music", "a", &patch, "studio-keys")
        .await
}

/// How a test uses the fake API server.
#[tokio::test(start_paused = true)]
async fn a_program_reads_what_the_test_put() {
    let api = FakeApi::new();
    api.define::<Song>();
    api.put::<Song>(json!({"metadata": {"namespace": "music", "name": "a-song"},
                           "spec": {"recorder": "practice", "sampleRate": 48000}}));

    let song: Song = api.cluster().get("music", "a-song").await.unwrap();
    assert_eq!(song.metadata.generation, 1);
}

#[tokio::test(start_paused = true)]
async fn a_patch_changes_the_named_fields_for_its_manager() {
    let api = songs();
    let spec = json!({"spec": {"recorder": "other"}, "status": {"ignored": true}});
    let song = patch(&api, spec).await.unwrap();
    assert_eq!(
        (song.spec.recorder.as_str(), song.spec.sample_rate),
        ("other", 48000)
    );
    assert_eq!(song.metadata.generation, 2);
    let write = api.writes().pop().unwrap();
    assert_eq!(write.parameter("fieldManager"), Some("studio-keys"));
    assert!(api.get::<Song>("music", "a").unwrap()["status"].is_null());

    let status = json!({"spec": {"recorder": "ignored"}, "status": {"conditions": []}});
    let song: Song = api
        .cluster()
        .patch_status("music", "a", &status, "m")
        .await
        .unwrap();
    assert_eq!(
        (song.spec.recorder.as_str(), song.metadata.generation),
        ("other", 2)
    );
    assert!(api.get::<Song>("music", "a").unwrap()["status"].is_object());
}

#[tokio::test(start_paused = true)]
async fn a_patch_of_another_version_or_object_is_a_conflict() {
    let api = songs();
    let read: Song = api.cluster().get("music", "a").await.unwrap();
    patch(&api, json!({"spec": {"recorder": "first"}}))
        .await
        .unwrap();
    let old = json!({"metadata": {"resourceVersion": read.metadata.resource_version}, "spec": {"recorder": "second"}});
    assert!(patch(&api, old).await.unwrap_err().conflict());
    let uid = json!({"metadata": {"uid": "another"}, "spec": {"recorder": "second"}});
    assert!(patch(&api, uid).await.unwrap_err().conflict());
    let same = json!({"metadata": {"uid": read.metadata.uid}, "spec": {"recorder": "third"}});
    assert_eq!(patch(&api, same).await.unwrap().spec.recorder, "third");
}

#[tokio::test(start_paused = true)]
async fn a_create_needs_a_free_name() {
    let api = songs();
    let song: Song = serde_json::from_value(song("c")).unwrap();
    let made = api
        .cluster()
        .create("music", &song, "studio-keys")
        .await
        .unwrap();
    assert!(!made.metadata.uid.is_empty());
    let again = api
        .cluster()
        .create("music", &song, "studio-keys")
        .await
        .unwrap_err();
    assert!(again.conflict() && again.refused());
    let list: Vec<Song> = api.cluster().list("music").await.unwrap();
    assert_eq!(list.len(), 3);
    assert!(
        api.cluster()
            .get::<Song>("music", "d")
            .await
            .unwrap_err()
            .not_found()
    );
}

/// A key press acts at once or never, and the API server can have carried out the write.
#[tokio::test(start_paused = true)]
async fn a_write_goes_out_once_whatever_the_api_server_says() {
    for reply in [
        Reply::refused(503),
        Reply::refused(504),
        Reply::refused(500),
        Reply::refused(403),
        Reply::Broken,
        Reply::Never,
        Reply::Lost,
    ] {
        let api = songs();
        let answer = reply.clone();
        api.answer(move |_| answer.clone());
        let failure = patch(&api, json!({"spec": {"recorder": "x"}}))
            .await
            .unwrap_err();
        assert_eq!(api.asked().len(), 1, "{reply:?}");
        let answered = matches!(reply, Reply::Refused { .. });
        assert_eq!(failure.status() > 0, answered, "{failure}");
        assert_eq!(failure.refused(), reply == Reply::refused(403));
    }
}

#[tokio::test(start_paused = true)]
async fn a_429_is_sent_again_for_ten_seconds() {
    let api = songs();
    let mut left = 3;
    api.answer(move |_| {
        left -= 1;
        if left < 0 {
            Reply::Usual
        } else {
            Reply::refused(429)
        }
    });
    let began = Instant::now();
    patch(&api, json!({"spec": {"recorder": "x"}}))
        .await
        .unwrap();
    assert_eq!((api.asked().len(), began.elapsed()), (4, seconds(3)));

    api.answer(|_| Reply::refused(429));
    let failure = patch(&api, json!({"spec": {"recorder": "y"}}))
        .await
        .unwrap_err();
    assert_eq!((failure.status(), api.asked().len()), (429, 4 + 11));
}

#[tokio::test(start_paused = true)]
async fn a_request_has_a_limit() {
    let api = songs();
    api.answer(|_| Reply::Never);
    let began = Instant::now();
    let quick = api.cluster().limited(seconds(5));
    let failure = quick.get::<Song>("music", "a").await.unwrap_err();
    assert_eq!(began.elapsed(), seconds(5));
    assert_eq!(failure.status(), 0);
    let began = Instant::now();
    api.cluster().get::<Song>("music", "a").await.unwrap_err();
    assert_eq!(began.elapsed(), seconds(10));
}

/// The API server says that it carried out a write before the rest of its answer, also when it
/// says so at the end of the time.
#[tokio::test(start_paused = true)]
async fn a_write_went_through_when_only_the_rest_of_its_answer_is_missing() {
    for late in [0, 3900, 4100, 4999] {
        let api = songs();
        api.answer(|_| Reply::Half);
        let server = api.clone();
        let slow = Cluster::over(service_fn(move |request| {
            let server = server.clone();
            async move {
                after(Duration::from_millis(late)).await;
                server.serve(request).await
            }
        }));
        let began = Instant::now();
        let patch = br#"{"spec": {"recorder": "x"}}"#.to_vec();
        let written = slow
            .limited(seconds(5))
            .write(
                Method::PATCH,
                &Song::path("music", "a"),
                ("application/merge-patch+json", patch),
            )
            .await;
        assert_eq!(written, Ok(()), "headers after {late} ms");
        assert!(began.elapsed() <= seconds(5), "{:?}", began.elapsed());
        let song = api.get::<Song>("music", "a").unwrap();
        assert_eq!(song["spec"]["recorder"], "x");
    }
}

/// The API server can begin an answer and never end it.
#[tokio::test(start_paused = true)]
async fn an_answer_that_somebody_reads_has_the_same_limit() {
    let api = songs();
    api.answer(|_| Reply::Half);
    let quick = api.cluster().limited(seconds(5));
    let began = Instant::now();
    let list = timeout(seconds(60), quick.list::<Song>("music")).await;
    let failure = list.expect("the list ends").unwrap_err();
    assert_eq!((failure.status(), began.elapsed()), (0, seconds(5)));
}

/// The API server quotes the value that it refuses, and somebody can type a password by
/// mistake.
#[tokio::test(start_paused = true)]
async fn an_error_can_leave_out_what_somebody_typed() {
    let api = songs();
    api.answer(|_| Reply::Refused {
        status: 422,
        reason: "Invalid",
        message: "spec.name: Invalid value: \"hunter2\"".into(),
    });
    let failure = patch(&api, json!({"spec": {"recorder": "x"}}))
        .await
        .unwrap_err();
    assert_eq!(failure.message(), "spec.name: Invalid value: \"hunter2\"");
    assert!(failure.to_string().contains("hunter2"));
    let hidden = failure.without_names();
    assert_eq!(
        hidden.to_string(),
        "the API server answered 422 Unprocessable Entity"
    );
    assert!(hidden.refused() && !format!("{hidden:?} {}", hidden.message()).contains("hunter2"));
}

#[tokio::test(start_paused = true)]
async fn a_namespace_that_goes_away_has_an_answer_of_its_own() {
    let api = songs();
    api.terminate("music");
    let song: Song = serde_json::from_value(song("c")).unwrap();
    let failure = api.cluster().create("music", &song, "m").await.unwrap_err();
    assert!(failure.forbidden() && failure.namespace_terminating());
    assert!(
        failure
            .to_string()
            .ends_with(": the namespace is being deleted")
    );
    api.answer(|_| Reply::refused(403));
    let plain = patch(&api, json!({})).await.unwrap_err();
    assert!(plain.forbidden() && !plain.namespace_terminating());
}

/// The program that asked for it knows then which field is wrong, and not what it has.
#[tokio::test(start_paused = true)]
async fn an_object_that_nobody_can_read_has_an_error_without_its_values() {
    let api = songs();
    api.edit::<Song>("music", "a", |song| {
        song["spec"]["layers"] = json!([{"id": "l1"}, {"id": "l2", "muted": "hunter2"}]);
    });
    let one = api.cluster().get::<Song>("music", "a").await.unwrap_err();
    // One such object fails the list as a whole, as in Go.
    let all = api.cluster().list::<Song>("music").await.unwrap_err();
    for (failure, path) in [
        (one, "spec.layers[1].muted"),
        (all, "items[0].spec.layers[1].muted"),
    ] {
        let text = failure.to_string();
        assert!(
            text.contains(&format!("{path}: invalid type: string, expected a boolean")),
            "{text}"
        );
        assert!(!format!("{failure:?} {}", failure.message()).contains("hunter2"));
        assert_eq!((failure.status(), failure.refused()), (200, false));
    }
}

/// The real one refuses a version in a new object, and makes the UID and the time itself.
#[tokio::test(start_paused = true)]
async fn a_new_object_from_an_old_one_is_another_object() {
    let api = songs();
    let old: Song = api.cluster().get("music", "a").await.unwrap();
    after(seconds(60)).await;
    let mut copy = old.clone();
    copy.metadata.name = "copy".into();
    let failure = api.cluster().create("music", &copy, "m").await.unwrap_err();
    assert_eq!(failure.status(), 500);
    assert_eq!(
        failure.message(),
        "resourceVersion should not be set on objects to be created"
    );
    copy.metadata.resource_version.clear();
    let made = api.cluster().create("music", &copy, "m").await.unwrap();
    assert_ne!(made.metadata.uid, old.metadata.uid);
    assert!(made.metadata.creation_timestamp > old.metadata.creation_timestamp);
}

#[tokio::test(start_paused = true)]
async fn an_answer_that_nobody_can_read_is_no_refusal() {
    let api = songs();
    let failure = api
        .cluster()
        .request::<Vec<u8>>(
            Method::GET,
            "/apis/recording.liken.sh/v1alpha1/namespaces/music/songs/a",
            None,
        )
        .await
        .unwrap_err();
    assert_eq!(failure.status(), 200);
    assert!(!failure.refused(), "{failure}");
}
