//! What a watch tells its reader.

use crate::{Room, after, seconds, song, songs};
use recording::{Object, Song};
use std::time::Duration;
use studio_control::cluster::{Absent, Options, Seen};
use studio_control::fake_api::{End, FakeApi, Reply};

const LATE: Options = Options {
    absent: Absent::MissingOrForbidden,
    recheck: seconds(60),
    recheck_at_first: seconds(3),
    trusts_old_objects: false,
};

#[tokio::test(start_paused = true)]
async fn each_change_wakes_the_reader() {
    let room = Room::ready().await;
    let mut before = *room.wakes.lock().unwrap();
    let mut woke = |what: &str| {
        let now = *room.wakes.lock().unwrap();
        assert!(now > std::mem::replace(&mut before, now), "{what}");
    };
    room.api.put::<Song>(song("c"));
    after(seconds(1)).await;
    woke("a new object");
    room.api.edit::<Song>("music", "c", |song| {
        song["spec"]["recorder"] = "other".into()
    });
    after(seconds(1)).await;
    woke("a changed object");
    assert_eq!(room.watch.objects()[2].spec.recorder, "other");
    room.api.delete::<Song>("music", "c");
    after(seconds(1)).await;
    woke("a deleted object");
    assert_eq!(room.names(), ["a", "b"]);
    room.api.go_down();
    after(seconds(2)).await;
    woke("an outage");
    room.api.recover();
    after(seconds(10)).await;
    woke("the end of it");
}

/// The API server of one machine restarts now and then. Nobody has to hear of a moment.
#[tokio::test(start_paused = true)]
async fn an_outage_of_half_a_second() {
    let room = Room::ready().await;
    after(seconds(5)).await;
    room.api.go_down();
    for _ in 0..5 {
        after(Duration::from_millis(100)).await;
        assert_eq!(room.watch.seen(), Seen::There);
    }
    room.api.put::<Song>(song("c"));
    room.api.recover();
    // The watch asks again up to 1.6 seconds after the break.
    after(seconds(2)).await;
    assert_eq!(room.watch.seen(), Seen::There);
    assert_eq!(room.names(), ["a", "b", "c"]);
}

#[tokio::test(start_paused = true)]
async fn it_knows_nothing_before_the_first_answer() {
    let api = songs();
    api.answer(|_| Reply::Late(seconds(2)));
    let room = Room::watching(api, Options::default());
    after(seconds(3)).await;
    assert_eq!(
        room.watch.seen(),
        Seen::Unknown,
        "the list is there, and no watch"
    );
    after(seconds(2)).await;
    assert_eq!(room.watch.seen(), Seen::There);
}

#[tokio::test(start_paused = true)]
async fn what_only_a_screen_shows_can_stay_through_an_outage() {
    let options = Options {
        trusts_old_objects: true,
        ..Options::default()
    };
    let room = Room::watching(songs(), options);
    after(seconds(5)).await;
    room.api.go_down();
    after(seconds(60)).await;
    assert_eq!(room.watch.seen(), Seen::There);
    room.api.answer(|_| Reply::refused(403));
    after(seconds(60)).await;
    assert_eq!(room.watch.seen(), Seen::Unknown);
}

#[tokio::test(start_paused = true)]
async fn an_object_that_nobody_can_read_leaves_the_others() {
    let room = Room::ready().await;
    room.api.edit::<Song>("music", "a", |song| {
        song["spec"]["sampleRate"] = "hunter2, expected".into()
    });
    room.api.put::<Song>(song("c"));
    after(seconds(1)).await;
    assert_eq!(room.names(), ["b", "c"]);
    assert!(room.watch.synced());
    room.api.compact();
    room.api.end_watches(End::Closed);
    after(seconds(1)).await;
    assert_eq!(room.lists(), 2);
    assert_eq!(
        room.log().len(),
        1,
        "once for each version: {:?}",
        room.log()
    );
    // The value can be what somebody typed.
    let want =
        "Reading the Song music/a failed: spec.sampleRate: invalid type: string, expected i64";
    assert_eq!(room.log(), [want]);
}

/// A Role can grant one and not the other.
#[tokio::test(start_paused = true)]
async fn a_refused_watch_beside_a_list_that_works_waits_and_is_logged() {
    let missing = Options {
        absent: Absent::Missing,
        ..Options::default()
    };
    for (options, status) in [(LATE, 403), (LATE, 404), (missing, 404), (missing, 403)] {
        let api = songs();
        let mut left = 1000;
        api.answer(move |asked| {
            left -= 1;
            match asked.is_watch() {
                // The clock stands still while requests follow each other at once.
                _ if left < 0 => Reply::Never,
                true => Reply::refused(status),
                false => Reply::Usual,
            }
        });
        let room = Room::watching(api, options);
        after(seconds(600)).await;
        let asked = room.api.asked().len();
        assert!((20..100).contains(&asked), "{status}: {asked} requests");
        assert_eq!(room.watch.seen(), Seen::Unknown, "{status}");
        assert_eq!(room.log().len(), 1, "{status}: {:?}", room.log());
        room.api.recover();
        after(seconds(31)).await;
        assert_eq!(room.watch.seen(), Seen::There);
    }
}

#[tokio::test(start_paused = true)]
async fn a_kind_can_come_after_the_pod() {
    let room = Room::watching(FakeApi::new(), LATE);
    after(seconds(1)).await;
    assert_eq!(room.watch.seen(), Seen::Missing);
    assert!(room.watch.refusal().is_none());
    room.api.define::<Song>();
    room.api.put::<Song>(song("a"));
    after(seconds(3)).await;
    assert_eq!(room.watch.seen(), Seen::There);
    assert_eq!(room.names(), ["a"]);
    assert_eq!(room.log(), [""; 0]);
}

#[tokio::test(start_paused = true)]
async fn a_kind_that_never_comes_is_looked_for_every_minute() {
    let room = Room::watching(FakeApi::new(), LATE);
    after(seconds(3600)).await;
    let asked = room.api.asked().len();
    assert!((75..=81).contains(&asked), "{asked}");
    assert_eq!(room.log(), [""; 0]);
}

#[tokio::test(start_paused = true)]
async fn a_role_can_come_after_the_pod() {
    let api = songs();
    api.answer(|_| Reply::refused(403));
    let room = Room::watching(api, LATE);
    after(seconds(1)).await;
    assert_eq!(room.watch.seen(), Seen::Missing);
    assert!(room.watch.refusal().unwrap().forbidden());
    room.api.recover();
    after(seconds(3)).await;
    assert_eq!(room.names(), ["a", "b"]);
    assert!(room.watch.refusal().is_none());
}

#[tokio::test(start_paused = true)]
async fn a_kind_without_the_option_is_a_failure() {
    let room = Room::watching(FakeApi::new(), Options::default());
    after(seconds(30)).await;
    assert_eq!(room.watch.seen(), Seen::Unknown);
    assert_eq!(room.log().len(), 1);
}

#[tokio::test(start_paused = true)]
async fn a_removed_kind_is_missing() {
    let room = Room::watching(songs(), LATE);
    after(seconds(100)).await;
    room.api.undefine::<Song>();
    after(seconds(2)).await;
    assert_eq!(room.watch.seen(), Seen::Missing);
    assert_eq!(room.names(), [""; 0]);
}

/// An API server that starts can lack a kind for a moment.
#[tokio::test(start_paused = true)]
async fn the_objects_stay_through_a_short_absence() {
    let room = Room::watching(songs(), LATE);
    after(seconds(100)).await;
    room.api.answer(|_| Reply::refused(404));
    room.api.end_watches(End::Closed);
    after(seconds(200)).await;
    assert_eq!(room.watch.seen(), Seen::Unknown);
    assert_eq!(room.names(), ["a", "b"]);
    after(seconds(150)).await;
    assert_eq!(room.watch.seen(), Seen::Missing);
    assert_eq!(room.names(), [""; 0]);
    room.api.recover();
    after(seconds(61)).await;
    assert_eq!(room.names(), ["a", "b"]);
}

/// A missing kind says nothing about its objects when another error follows, as while the
/// API server restarts.
#[tokio::test(start_paused = true)]
async fn another_error_after_an_absence_is_no_answer() {
    let room = Room::watching(FakeApi::new(), LATE);
    after(seconds(1)).await;
    room.api.answer(|_| Reply::refused(503));
    after(seconds(10)).await;
    assert_eq!(room.watch.seen(), Seen::Unknown);
}

#[tokio::test(start_paused = true)]
async fn a_dropped_watch_sends_nothing_more() {
    let room = Room::ready().await;
    let api = room.api.clone();
    drop(room);
    after(seconds(1)).await;
    assert_eq!(api.open_watches(), 0);
    let before = api.asked().len();
    after(seconds(1000)).await;
    assert_eq!(api.asked().len(), before);
}

#[tokio::test(start_paused = true)]
async fn a_watch_has_only_its_namespace() {
    let room = Room::ready().await;
    let mut other = song("c");
    other["metadata"]["namespace"] = "elsewhere".into();
    room.api.put::<Song>(other);
    after(seconds(1)).await;
    assert_eq!(room.names(), ["a", "b"]);
    assert!(
        room.api
            .asked()
            .iter()
            .all(|asked| asked.path == Song::collection("music"))
    );
}

/// Go reads a null as a field that isn't there, and an object that it wrote can have one.
#[tokio::test(start_paused = true)]
async fn a_null_is_a_field_that_is_not_there() {
    let room = Room::ready().await;
    room.api.edit::<Song>("music", "a", |song| {
        song["spec"]["sampleRate"] = serde_json::Value::Null;
        song["metadata"]["labels"] = serde_json::Value::Null;
    });
    after(seconds(1)).await;
    assert_eq!(room.names(), ["a", "b"]);
    assert_eq!(room.log(), [""; 0]);
}
