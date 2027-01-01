//! A clock that waits for the first chord of a loop, on its way to the conductor.

use crate::room::{Room, USUAL, start_command, wait};
use serde_json::json;

const BARS: &str = r#"{"do":"loop","bars":[[[9,9,3,7,0]]]}"#;

fn listening_start(at: &str) -> String {
    start_command(at, &format!(r#"{USUAL},"listen":true"#))
}

fn enter(at: &str, beat: i64) -> String {
    format!(r#"{{"do":"enter","run":"{at}","beat":{beat}}}"#)
}

/// Starts a clock that listens, as `L` does.
async fn listening() -> (Room, String) {
    let room = Room::with(json!({})).await;
    let at = room.api.now().to_string();
    room.set(|clock| {
        clock["loop"] = json!({"listen": {"startAt": at}});
        clock["startAt"] = at.clone().into();
    })
    .await;
    (room, at)
}

async fn play(room: &Room, beat: i64) {
    room.set(|clock| {
        clock["loop"]["bars"] = json!(["Am"]);
        clock["loop"]["listen"]["enterAt"] = beat.into();
    })
    .await;
}

#[tokio::test(start_paused = true)]
async fn the_first_bar_has_its_chords_before_it_begins() {
    let (room, at) = listening().await;
    assert_eq!(room.says()["listening"], json!({"beat": 1}));
    play(&room, 42).await;
    wait(60).await;
    let want = [listening_start(&at), BARS.into(), enter(&at, 42)];
    assert_eq!(room.commands(), want);
    // Bar 1 plays, and `listen` goes away.
    room.conductor.change(|model| {
        model.state["listening"].take();
        model.state["bar"]["number"] = 1.into();
    });
    room.set(|clock| clock["loop"] = json!({"bars": ["Am"]}))
        .await;
    assert_eq!(room.commands(), want);
}

#[tokio::test(start_paused = true)]
async fn a_start_with_everything_at_once_has_the_same_order() {
    let room = Room::with(json!({})).await;
    let at = room.api.now().to_string();
    room.set(|clock| {
        clock["loop"] = json!({"bars": ["Am"], "listen": {"startAt": at, "enterAt": 9}});
        clock["startAt"] = at.clone().into();
    })
    .await;
    let want = [BARS.into(), listening_start(&at), enter(&at, 9)];
    assert_eq!(room.commands(), want);
}

#[tokio::test(start_paused = true)]
async fn the_field_is_about_one_start() {
    let listen = json!({"startAt": "2026-12-29T20:14:07Z", "enterAt": 9});
    let room = Room::with(json!({"loop": {"listen": listen}})).await;
    let at = room.start().await;
    assert_eq!(room.commands(), [start_command(&at, USUAL)]);
}

#[tokio::test(start_paused = true)]
async fn another_tempo_goes_to_a_clock_that_listens() {
    let (room, at) = listening().await;
    room.set(|clock| clock["beatsPerMinute"] = 90.into()).await;
    room.stop().await;
    let change = r#"{"do":"change","beatsPerMinute":90,"beats":4,"unit":4}"#;
    let want = [
        listening_start(&at),
        change.into(),
        r#"{"do":"stop"}"#.into(),
    ];
    assert_eq!(room.commands(), want);
}

#[tokio::test(start_paused = true)]
async fn a_new_connection_gets_the_beat_again_while_the_clock_listens() {
    let (room, at) = listening().await;
    room.stop_program();
    play(&room, 42).await;
    let before = room.commands().len();
    let since = |room: &Room| room.commands().split_off(before);
    room.start_program().await;
    let both = [BARS.to_string(), enter(&at, 42)];
    assert_eq!(since(&room), both);

    // The connection breaks, and the conductor goes on.
    room.conductor.change(|model| model.down = true);
    wait(3).await;
    room.conductor.change(|model| model.down = false);
    wait(3).await;
    assert_eq!(since(&room), [&both[..], &both].concat());

    room.conductor.change(|model| {
        model.state["listening"].take();
        model.down = true;
    });
    wait(3).await;
    room.conductor.change(|model| model.down = false);
    wait(3).await;
    assert_eq!(since(&room), [&both[..], &both, &both[..1]].concat());
}
