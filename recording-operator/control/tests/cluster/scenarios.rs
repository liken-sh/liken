//! The scenarios that each watch has to pass (`.agents/skills/operators/SKILL.md`).

use crate::{Room, after, seconds, song, songs};
use recording::Song;
use serde_json::json;
use std::time::Duration;
use studio_control::cluster::Options;
use studio_control::fake_api::{End, Reply};
use tokio::time::Instant;

const MOMENT: Duration = Duration::from_millis(100);

#[tokio::test(start_paused = true)]
async fn a_watch_that_ran_goes_on_from_the_last_version() {
    let room = Room::ready().await;
    room.api.put::<Song>(song("c"));
    after(MOMENT).await;
    // After a break the API server may need a moment.
    for (end, pause) in [(End::Closed, MOMENT), (End::Broken, seconds(2))] {
        let version =
            room.api.put::<Song>(song(&format!("{end:?}")))["metadata"]["resourceVersion"].clone();
        after(seconds(5)).await;
        room.api.end_watches(end);
        after(pause).await;
        let last = room.api.asked().pop().unwrap();
        assert!(last.is_watch());
        assert_eq!(last.parameter("resourceVersion"), version.as_str());
        let waited = (pause - last.at.elapsed()).as_millis();
        assert_eq!(
            (800..=1601).contains(&waited),
            end == End::Broken,
            "{waited}"
        );
        assert_eq!(room.lists(), 1);
        assert!(room.watch.synced());
    }
    assert_eq!(room.log(), [""; 0]);
}

#[tokio::test(start_paused = true)]
async fn a_quiet_watch_stays_current_for_hours() {
    let room = Room::ready().await;
    let before = *room.wakes.lock().unwrap();
    after(seconds(3 * 60 * 60)).await;
    assert!(room.watch.synced());
    assert_eq!((room.lists(), room.log().len()), (1, 0));
    assert_eq!(*room.wakes.lock().unwrap(), before);
    // The API server ends each watch after 290 seconds.
    assert_eq!(room.watches().len(), 1 + 3 * 60 * 60 / 290);
}

#[tokio::test(start_paused = true)]
async fn a_bookmark_moves_the_version() {
    let room = Room::ready().await;
    room.api.compact();
    room.api.bookmark();
    after(seconds(5)).await;
    room.api.end_watches(End::Closed);
    after(MOMENT).await;
    assert_eq!(room.lists(), 1, "the version of the bookmark isn't too old");
    assert_eq!(room.api.open_watches(), 1);
}

#[tokio::test(start_paused = true)]
async fn a_watch_that_ends_within_a_second_waits_longer_each_time() {
    let room = Room::ready().await;
    for _ in 0..400 {
        room.api.end_watches(End::Closed);
        after(MOMENT).await;
    }
    // Without the wait there would be 400 more.
    assert!(room.watches().len() < 12, "{}", room.watches().len());
    assert_eq!(room.lists(), 1);
    assert_eq!(room.log().len(), 1);
    after(seconds(40)).await;
    assert!(room.watch.synced());
}

#[tokio::test(start_paused = true)]
async fn an_old_version_costs_one_list_at_once() {
    let room = Room::ready().await;
    room.api.put::<Song>(song("c"));
    room.api.compact();
    room.api.end_watches(End::Closed);
    after(MOMENT).await;
    assert_eq!(room.lists(), 2);
    assert_eq!(room.names(), ["a", "b", "c"]);
    assert!(room.watch.synced());
}

#[tokio::test(start_paused = true)]
async fn an_old_version_as_an_event_costs_one_list_at_once() {
    let room = Room::ready().await;
    let gone = json!({"type": "ERROR", "object": {"kind": "Status", "code": 410, "reason": "Expired", "message": "too old"}});
    room.api.send_line(&gone.to_string());
    after(MOMENT).await;
    assert_eq!(room.lists(), 2);
    assert_eq!(room.api.open_watches(), 1);
    assert!(room.watch.synced());
}

#[tokio::test(start_paused = true)]
async fn a_410_for_every_version_waits_before_each_list() {
    let room = Room::watching(songs(), Options::default());
    room.api.answer(|asked| match asked.is_watch() {
        true => Reply::refused(410),
        false => Reply::Usual,
    });
    after(seconds(300)).await;
    let lists = room.lists();
    assert!((8..20).contains(&lists), "{lists}");
    assert!(!room.watch.synced());
    room.api.recover();
    after(seconds(31)).await;
    assert!(room.watch.synced());
}

#[tokio::test(start_paused = true)]
async fn another_error_or_garbage_on_the_stream_closes_it_and_lists_after_a_wait() {
    let trouble = json!({"type": "ERROR", "object": {"kind": "Status", "code": 500, "message": "etcd is away"}});
    let garbage = json!({"type": "ADDED", "object": {"metadata": "nothing"}});
    for line in [trouble.to_string(), garbage.to_string(), "}{".to_string()] {
        let room = Room::ready().await;
        room.api.send_line(&line);
        after(MOMENT).await;
        assert_eq!(room.api.open_watches(), 0, "{line} closed the watch");
        assert_eq!(room.lists(), 1, "{line} waits");
        assert!(!room.watch.synced());
        room.api.put::<Song>(song("c"));
        after(seconds(1)).await;
        assert_eq!(room.lists(), 2);
        assert_eq!(room.names(), ["a", "b", "c"]);
        assert!(room.watch.synced());
        assert_eq!(room.log().len(), 1, "{:?}", room.log());
    }
}

#[tokio::test(start_paused = true)]
async fn a_refused_watch_is_logged_once_and_goes_on_with_the_permission() {
    let room = Room::ready().await;
    room.api.answer(|asked| match asked.is_watch() {
        true => Reply::refused(403),
        false => Reply::Usual,
    });
    room.api.end_watches(End::Closed);
    after(seconds(50 * 60)).await;
    assert!(!room.watch.synced());
    assert_eq!(room.log().len(), 1, "{:?}", room.log());
    assert!(room.watches().len() < 160, "{}", room.watches().len());
    room.api.recover();
    after(seconds(31)).await;
    assert!(room.watch.synced());
    after(seconds(60)).await;
    assert!(room.log()[1].contains("works again"), "{:?}", room.log());
}

#[tokio::test(start_paused = true)]
async fn a_dead_server_is_asked_every_half_a_minute() {
    let room = Room::ready().await;
    room.api.go_down();
    after(seconds(60 * 60 - 60)).await;
    assert!(!room.watch.synced());
    assert_eq!(room.names(), ["a", "b"], "the last objects stay");
    assert_eq!(room.log().len(), 1, "{:?}", room.log());
    let asked = room.watches();
    let last: Vec<_> = asked
        .windows(2)
        .rev()
        .take(20)
        .map(|pair| pair[1] - pair[0])
        .collect();
    assert!(
        last.iter()
            .all(|wait| *wait >= seconds(22) && *wait <= seconds(30)),
        "{last:?}"
    );

    room.api.recover();
    room.api.put::<Song>(song("c"));
    after(seconds(31)).await;
    assert!(room.watch.synced());
    assert_eq!(room.names(), ["a", "b", "c"]);
}

/// kube sends such a request and waits for nearly five minutes.
#[tokio::test(start_paused = true)]
async fn a_watch_without_an_answer_is_a_failed_one() {
    let room = Room::ready().await;
    room.api.answer(|_| Reply::Never);
    room.api.end_watches(End::Closed);
    after(seconds(2)).await;
    assert!(room.watch.synced(), "it can still come");
    after(seconds(2)).await;
    assert!(!room.watch.synced());
    room.api.recover();
    after(seconds(28)).await;
    assert!(
        room.watch.synced(),
        "a new request followed after 30 seconds"
    );
}

#[tokio::test(start_paused = true)]
async fn a_late_answer_loses_nothing() {
    let room = Room::ready().await;
    room.api.answer(|_| Reply::Late(seconds(20)));
    room.api.end_watches(End::Closed);
    after(seconds(5)).await;
    assert!(!room.watch.synced());
    room.api.put::<Song>(song("c"));
    after(seconds(16)).await;
    assert!(room.watch.synced());
    assert_eq!(room.names(), ["a", "b", "c"]);
    room.api.put::<Song>(song("d"));
    after(MOMENT).await;
    assert_eq!(room.names(), ["a", "b", "c", "d"]);
    assert_eq!(room.lists(), 1);
}

#[tokio::test(start_paused = true)]
async fn slow_refusals_wait_longer_each_time_too() {
    for status in [403, 410, 503] {
        let room = Room::ready().await;
        room.api.answer(move |asked| match asked.is_watch() {
            true => Reply::RefusedLate(seconds(2), status),
            false => Reply::Usual,
        });
        room.api.end_watches(End::Closed);
        after(seconds(600)).await;
        let asked = room.watches();
        let last = asked[asked.len() - 1] - asked[asked.len() - 2];
        assert!(last >= seconds(24), "{status}: {last:?}");
        assert!(!room.watch.synced());
    }
}

#[tokio::test(start_paused = true)]
async fn an_end_after_a_failed_time_starts_the_backoff_anew() {
    let room = Room::ready().await;
    room.api.go_down();
    after(seconds(600)).await;
    room.api.recover();
    after(seconds(60)).await;
    room.api.go_down();
    after(MOMENT).await;
    room.api.recover();
    let down = Instant::now();
    after(seconds(1)).await;
    assert!(room.watch.synced(), "{:?}", down.elapsed());
}
