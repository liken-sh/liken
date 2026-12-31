//! The start, the tempo, and the stop.

use crate::room::{Room, USUAL, start_command, wait};
use recording::Recorder;
use serde_json::{Value, json};
use studio_control::fake_api::{FakeApi, Reply};

const STOP: &str = r#"{"do":"stop"}"#;
const STOP_NOW: &str = r#"{"do":"stop","now":true}"#;
const SLOWER: &str = r#"{"do":"change","beatsPerMinute":90,"beats":4,"unit":4}"#;

#[tokio::test(start_paused = true)]
async fn a_start_a_tempo_and_a_stop() {
    let room = Room::with(json!({})).await;
    assert!(room.commands().is_empty());
    let at = room.start().await;
    room.expect("running", "");
    room.set(|clock| {
        clock["beatsPerMinute"] = 180.into();
        clock["beats"] = 6.into();
        clock["unit"] = 8.into();
    })
    .await;
    room.stop().await;
    room.expect("stopping", "");
    wait(60).await;
    room.conductor.end_bar();
    wait(1).await;
    room.expect("stopped", "");
    let change = r#"{"do":"change","beatsPerMinute":180,"beats":6,"unit":8}"#;
    assert_eq!(room.commands(), [&start_command(&at, USUAL), change, STOP]);
}

#[tokio::test(start_paused = true)]
async fn a_stop_without_the_rest_of_the_bar() {
    for waits_first in [false, true] {
        let room = Room::with(json!({})).await;
        let at = room.start().await;
        let mut want = vec![start_command(&at, USUAL)];
        if waits_first {
            room.stop().await;
            want.push(STOP.into());
        }
        room.set(|clock| {
            crate::room::remove(clock, "startAt");
            clock["stopImmediately"] = true.into();
        })
        .await;
        want.push(STOP_NOW.into());
        room.expect("stopped", "");
        assert_eq!(room.commands(), want);
    }
}

/// Somebody presses the key twice while the bar plays to its end.
#[tokio::test(start_paused = true)]
async fn a_start_while_the_clock_stops_waits_for_the_bar() {
    let room = Room::with(json!({})).await;
    let first = room.start().await;
    room.stop().await;
    let second = room.start().await;
    wait(20).await;
    assert_eq!(room.commands(), [&start_command(&first, USUAL), STOP]);
    room.conductor.end_bar();
    wait(1).await;
    room.expect("running", "");
    let last = start_command(&second, USUAL);
    assert_eq!(
        room.commands(),
        [&start_command(&first, USUAL), STOP, &last]
    );
}

#[tokio::test(start_paused = true)]
async fn another_start_while_the_clock_runs_changes_nothing() {
    let room = Room::with(json!({})).await;
    let first = room.start().await;
    room.start().await;
    let lost = json!({"state": "stopped", "run": first, "reason": "SinkLost", "message": "gone"});
    room.conductor.change(|model| model.state = lost);
    wait(60).await;
    room.expect("stopped", "SinkLost");
    assert_eq!(room.commands(), [start_command(&first, USUAL)]);
}

/// A clock must not start because a machine did.
#[tokio::test(start_paused = true)]
async fn a_start_has_to_be_of_the_present() {
    for (age, reason) in [
        (24 * 3600, "StartExpired"),
        (11, "StartExpired"),
        (-3600, "StartTooEarly"),
        (-8, ""),
        (8, ""),
    ] {
        let at = (FakeApi::new().now() - jiff::SignedDuration::from_secs(age)).to_string();
        let room = Room::with(json!({"startAt": at})).await;
        wait(2 * 3600).await;
        room.expect(
            if reason.is_empty() {
                "running"
            } else {
                "stopped"
            },
            reason,
        );
        assert_eq!(room.says()["run"], *at);
    }
}

#[tokio::test(start_paused = true)]
async fn a_time_that_nobody_can_read_is_refused() {
    let room = Room::with(json!({"startAt": "now"})).await;
    room.expect("stopped", "StartRefused");
    room.start().await;
    room.expect("running", "");
}

#[tokio::test(start_paused = true)]
async fn a_start_that_failed_is_not_tried_again() {
    let room = Room::with(json!({})).await;
    room.conductor.change(|model| model.fails = "SinkMissing");
    room.start().await;
    wait(60).await;
    room.expect("stopped", "SinkMissing");
    room.conductor.change(|model| model.fails = "");
    wait(60).await;
    room.expect("stopped", "SinkMissing");
    room.start().await;
    room.expect("running", "");
}

#[tokio::test(start_paused = true)]
async fn a_start_that_the_conductor_refuses_has_its_words() {
    let room = Room::with(json!({})).await;
    let why = "beatsPerMinute: got 500, want 40 to 480";
    room.conductor.change(|model| model.refuses = why);
    room.start().await;
    room.expect("stopped", "StartRefused");
    let message = format!("The conductor refused the start: {why}");
    assert_eq!(room.says()["message"], message);
}

/// The conductor goes on when this container starts again, and gets no second start.
#[tokio::test(start_paused = true)]
async fn the_clock_goes_on_when_the_program_starts_again() {
    let room = Room::with(json!({})).await;
    let at = room.start().await;
    room.stop_program();
    wait(1).await;
    room.start_program().await;
    room.expect("running", "");
    room.set(|clock| clock["beatsPerMinute"] = 90.into()).await;
    wait(3600).await;
    assert_eq!(room.commands(), [&start_command(&at, USUAL), SLOWER]);
}

#[tokio::test(start_paused = true)]
async fn a_tempo_can_change_between_two_connections() {
    let room = Room::with(json!({})).await;
    let at = room.start().await;
    room.conductor.change(|model| model.down = true);
    room.set(|clock| clock["beatsPerMinute"] = 90.into()).await;
    room.expect("connecting", "");
    room.conductor.change(|model| model.down = false);
    wait(2).await;
    room.expect("running", "");
    assert_eq!(room.commands(), [&start_command(&at, USUAL), SLOWER]);
}

#[tokio::test(start_paused = true)]
async fn a_conductor_that_started_again_starts_no_clock() {
    let room = Room::with(json!({})).await;
    room.conductor.restart().await;
    wait(3).await;
    room.expect("stopped", "");
    assert!(room.commands().is_empty(), "before the first start");

    room.start().await;
    room.conductor.restart().await;
    wait(3).await;
    room.expect("stopped", "ConductorRestarted");
    assert_eq!(room.commands().len(), 1, "while the clock runs");

    room.conductor.change(|model| model.fails = "SinkMissing");
    room.start().await;
    room.conductor.restart().await;
    wait(3).await;
    room.expect("stopped", "SinkMissing");
    assert_eq!(room.commands().len(), 2, "after a fault");
}

/// The start arrives while there is no connection. It is good for ten seconds.
#[tokio::test(start_paused = true)]
async fn a_start_waits_for_the_conductor() {
    for (time, state, reason) in [(5, "running", ""), (15, "stopped", "StartExpired")] {
        let room = Room::with(json!({})).await;
        room.conductor.change(|model| model.down = true);
        wait(1).await;
        room.start().await;
        wait(time - 2).await;
        room.expect("connecting", "");
        room.conductor.change(|model| model.down = false);
        wait(2).await;
        room.expect(state, reason);
    }
}

/// Somebody pressed the key in the last bar, and the conductor's container ended.
#[tokio::test(start_paused = true)]
async fn a_start_that_waited_for_a_conductor_that_is_gone_is_judged_again() {
    let room = Room::with(json!({})).await;
    let first = room.start().await;
    room.stop().await;
    room.start().await;
    room.conductor.change(|model| {
        model.state = json!({"state": "stopped"});
        model.down = true;
    });
    wait(300).await;
    room.conductor.change(|model| model.down = false);
    wait(3).await;
    assert_eq!(room.commands(), [&start_command(&first, USUAL), STOP]);
    room.expect("stopped", "StartExpired");
}

/// The operator and the screen read the same line, and they end the connection at one of
/// more than 64 KiB.
#[tokio::test(start_paused = true)]
async fn the_longest_state_is_a_line_that_both_readers_take() {
    let run = "2026-12-29T20:14:07.123456789+01:00";
    let tempo = json!({"beatsPerMinute": 200.000_000_000_000_03, "beats": 16, "unit": 16});
    let mut change = tempo.clone();
    for (field, value) in [
        ("run", Value::from(run)),
        ("bar", i32::MAX.into()),
        ("beat", 16.into()),
        ("position", u64::MAX.into()),
        ("nanoseconds", u64::MAX.into()),
        ("sampleRate", 768_000.into()),
        ("newClock", true.into()),
    ] {
        change[field] = value;
    }
    let mut state = tempo;
    state["state"] = "stopping".into();
    state["run"] = run.into();
    state["reason"] = "StartExpired".into();
    state["message"] = "x".repeat(4096).into();
    state["changes"] = vec![change; 1000].into();
    let room = Room::with(json!({"startAt": run})).await;
    room.conductor.change(|model| model.state = state);
    wait(1).await;
    let says = room.says();
    assert_eq!(says["changes"].as_array().unwrap().len(), 200);
    let length = says.to_string().len();
    assert!(length < 64 << 10, "the line has {length} bytes");
}

#[tokio::test(start_paused = true)]
async fn a_conductor_that_hangs_gets_a_new_connection() {
    let room = Room::with(json!({})).await;
    room.conductor.change(|model| model.silent = true);
    wait(27).await;
    room.expect("connecting", "");
    assert!(room.conductor.look(|model| model.dials) >= 2);
}

#[tokio::test(start_paused = true)]
async fn a_dead_conductor_has_one_line_in_the_log() {
    let room = Room::with(json!({})).await;
    room.conductor.change(|model| model.down = true);
    wait(3600).await;
    let log = room.log.lock().unwrap().clone();
    assert_eq!(
        log.len(),
        2,
        "one for the end, and one for the refusals: {log:?}"
    );
}

#[tokio::test(start_paused = true)]
async fn a_recorder_that_goes_stops_the_clock() {
    let room = Room::with(json!({})).await;
    let at = room.start().await;
    room.api.delete::<Recorder>("music", "practice");
    wait(1).await;
    assert_eq!(room.commands(), [&start_command(&at, USUAL), STOP]);
}

#[tokio::test(start_paused = true)]
async fn an_outage_of_the_api_server_changes_nothing() {
    let room = Room::with(json!({})).await;
    let at = room.start().await;
    room.api.go_down();
    wait(600).await;
    room.expect("running", "");
    room.api.recover();
    wait(60).await;
    assert_eq!(room.commands(), [start_command(&at, USUAL)]);
}

#[tokio::test(start_paused = true)]
async fn nothing_starts_before_the_recorder_is_read() {
    let api = FakeApi::new();
    api.define::<Recorder>();
    api.answer(|_| Reply::refused(403));
    let room = Room::of(api).await;
    room.expect("connecting", "");
    assert_eq!(room.says()["message"], "It hasn't read the Recorder yet");
    assert!(room.commands().is_empty());
}
