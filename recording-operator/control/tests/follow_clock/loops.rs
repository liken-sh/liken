//! The chord loop on its way to the conductor.

use crate::room::{Room, USUAL, remove, start_command, wait};
use serde_json::json;

const BARS: &str = r#"{"do":"loop","bars":[[[9,9,3,7,0]],[[0,4,4,7,0],[7,7,4,7,0]],[]]}"#;
const NO_LOOP: &str = r#"{"do":"loop"}"#;

async fn looping() -> Room {
    Room::with(json!({"loop": {"bars": ["Am", "C/E G", ""]}})).await
}

/// The conductor has the loop before the first tick, and each change of it.
#[tokio::test(start_paused = true)]
async fn each_change_of_the_loop_goes_to_the_conductor() {
    let room = looping().await;
    let at = room.start().await;
    room.set(|clock| clock["loop"]["begins"] = json!({"startAt": at, "bar": 7}))
        .await;
    room.set(|clock| {
        clock["loop"]["learn"] = json!({"startAt": at, "bar": 15, "length": 4, "heard": ["A5"]});
    })
    .await;
    room.set(|clock| clock["loop"]["off"] = true.into()).await;
    room.set(|clock| remove(&mut clock["loop"], "learn")).await;
    room.set(|clock| {
        remove(&mut clock["loop"], "off");
        remove(&mut clock["loop"], "begins");
    })
    .await;
    room.set(|clock| remove(clock, "loop")).await;
    room.stop().await;

    let begins = format!(
        r#"{},"begins":{{"run":"{at}","bar":7}}"#,
        BARS.trim_end_matches('}')
    );
    let learn =
        format!(r#""learn":{{"run":"{at}","bar":15,"length":4,"heard":[[[9,9,0,7,0]]]}}}}"#);
    assert_eq!(
        room.commands(),
        [
            BARS.to_string(),
            start_command(&at, USUAL),
            format!("{begins}}}"),
            format!("{begins},{learn}"),
            // Somebody can teach a new loop while the old one is off.
            format!(r#"{{"do":"loop",{learn}"#),
            NO_LOOP.to_string(),
            BARS.to_string(),
            NO_LOOP.to_string(),
            r#"{"do":"stop"}"#.to_string(),
        ]
    );
}

#[tokio::test(start_paused = true)]
async fn the_conductor_gets_the_loop_again_after_a_restart() {
    let room = looping().await;
    let at = room.start().await;
    let before = [BARS.to_string(), start_command(&at, USUAL)];
    let since = |room: &Room| room.commands().split_off(before.len());
    assert_eq!(room.commands(), before);
    wait(3600).await;
    assert!(since(&room).is_empty(), "nothing started again");

    room.stop_program();
    room.start_program().await;
    assert_eq!(since(&room), [BARS], "the program did");

    room.conductor.restart().await;
    wait(3).await;
    assert_eq!(
        since(&room),
        [BARS, BARS],
        "the conductor did, and forgot it"
    );

    room.stop_program();
    room.set(|clock| remove(clock, "loop")).await;
    room.start_program().await;
    assert_eq!(
        since(&room),
        [BARS, BARS, NO_LOOP],
        "the loop went away meanwhile"
    );
}

/// The clock starts without the chords, and says nothing about a refused start.
#[tokio::test(start_paused = true)]
async fn a_loop_that_the_conductor_refuses_leaves_the_clock() {
    let room = Room::with(json!({})).await;
    room.conductor
        .change(|model| model.refuses_loop = "bars: got 33 bars, want at most 32");
    let at = room.api.now().to_string();
    room.set(|clock| {
        clock["loop"] = json!({"bars": ["Am"]});
        clock["startAt"] = at.clone().into();
    })
    .await;
    wait(60).await;
    room.expect("running", "");
    room.conductor
        .change(|model| model.state = json!({"state": "stopped", "run": at}));
    wait(1).await;
    room.expect("stopped", "");
    let bars = r#"{"do":"loop","bars":[[[9,9,3,7,0]]]}"#;
    assert_eq!(room.commands(), [bars, &start_command(&at, USUAL)]);
}

/// An older or a newer schema can let a name through that this program can't read.
#[tokio::test(start_paused = true)]
async fn a_loop_that_nobody_can_read_is_none() {
    let room = Room::with(json!({"loop": {"bars": ["Am", "H7"]}})).await;
    let at = room.start().await;
    room.set(|clock| clock["loop"]["bars"] = json!(["Am"]))
        .await;
    room.set(|clock| clock["loop"]["bars"] = json!(["what"]))
        .await;
    room.expect("running", "");
    let bars = r#"{"do":"loop","bars":[[[9,9,3,7,0]]]}"#;
    assert_eq!(room.commands(), [&start_command(&at, USUAL), bars, NO_LOOP]);
}
