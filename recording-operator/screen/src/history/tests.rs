use crate::stream::Heard;
use crate::studio::Studio;

fn send(studio: &mut Studio, at: f64, text: &str) {
    studio.hear(&Heard::Line(text.into()), at);
}

fn overview(studio: &mut Studio, document: &str) {
    studio.hear(
        &Heard::Overview(Box::new(serde_json::from_str(document).unwrap())),
        1.0,
    );
}

fn play(studio: &mut Studio, seconds: f64, peak: f64) {
    send(
        studio,
        seconds,
        &format!(
            r#"{{"state":"recording","now":{},"session":{{"name":"a","seconds":{seconds}}},"tracks":[{{"name":"voice","peak":{peak},"rms":{peak}}}]}}"#,
            10000.0 + seconds * 1000.0
        ),
    );
}

#[test]
fn the_server_clock_counts_between_lines() {
    let mut studio = Studio::default();
    play(&mut studio, 2.0, -30.0);
    assert_eq!(studio.history.now(3.0), 13.0);
    assert_eq!(studio.history.start, Some(10.0));
    assert_eq!(studio.next_change(2.0), Some(2.0));
    send(
        &mut studio,
        3.0,
        r#"{"state":"interrupted","session":{"name":"a","seconds":2},"now":13000}"#,
    );
    assert_eq!(studio.history.interrupted, Some((13.0, 13.0)));
    assert_eq!(studio.history.start, Some(10.0));
    assert_eq!(studio.elapsed(4.0), Some(2.0));
    play(&mut studio, 4.0, -20.0);
    assert_eq!(studio.history.interrupted, None);
}

#[test]
fn a_late_overview_adds_the_past_and_keeps_the_live_end() {
    let mut studio = Studio::default();
    play(&mut studio, 1.25, -12.0);
    overview(
        &mut studio,
        r#"{"session":"a","tracks":[{"name":"voice","peaks":[-0.1,-20],"means":[-10,-30]}],"gaps":[[0.7,0.2]]}"#,
    );
    let history = &studio.history;
    assert_eq!(history.revision, 1);
    assert_eq!(history.gaps, [(0.7, 0.2)]);
    let track = &history.tracks["voice"];
    assert!(track.clips(true, history.now(1.25)));
    assert!(!track.clips(false, history.now(1.25)));
    assert_eq!(track.in_view(history.now(1.25)), Some(-12.0));
}

#[test]
fn a_new_session_does_not_show_an_old_reply() {
    let mut studio = Studio::default();
    play(&mut studio, 4.0, -12.0);
    send(
        &mut studio,
        5.0,
        r#"{"state":"recording","session":{"name":"b","seconds":1},"now":15000}"#,
    );
    overview(
        &mut studio,
        r#"{"session":"a","tracks":[{"name":"voice","peaks":[0]}]}"#,
    );
    let voice = &studio.history.tracks["voice"];
    assert!(!voice.clips(true, 15.0) && !voice.clips(false, 15.0));
}

#[test]
fn a_sound_check_counts_until_the_session_ends() {
    let mut studio = Studio::default();
    send(
        &mut studio,
        0.0,
        r#"{"state":"ready","live":true,"now":9000,"tracks":[{"name":"voice","peak":0}]}"#,
    );
    assert!(studio.history.flowing(29.9));
    assert!(!studio.history.flowing(30.0));
    assert_eq!(studio.next_change(0.0), Some(0.0));
    send(
        &mut studio,
        0.5,
        r#"{"state":"starting","session":{"name":"a"},"now":9500}"#,
    );
    assert_eq!(studio.history.start, None);
    play(&mut studio, 1.0, -90.0);
    let sound = &studio.history.tracks["voice"];
    assert!(sound.heard);
    assert!(!sound.clips(true, 19.0));
    assert_eq!(sound.quiet_since, Some(11.0));
    assert_eq!(sound.detail.front().unwrap().at, 9.0);
    assert!(!sound.detail.front().unwrap().saved);
    send(
        &mut studio,
        2.0,
        r#"{"state":"ready","live":true,"now":12000,"tracks":[{"name":"voice","peak":-70}]}"#,
    );
    assert!(!studio.history.tracks["voice"].heard);
    assert!(studio.history.flowing(2.0), "the rows stay for a while");
}

#[test]
fn a_late_line_does_not_make_the_detail_scroll_backwards() {
    let mut studio = Studio::default();
    send(
        &mut studio,
        0.0,
        r#"{"state":"ready","live":true,"now":1000}"#,
    );
    let prior = studio.history.now(1.1);
    send(
        &mut studio,
        1.1,
        r#"{"state":"ready","live":true,"now":2000}"#,
    );
    assert!(studio.history.now(1.1) >= prior);
}

#[test]
fn reconnect_keeps_a_continuous_silence_but_never_counts_a_missing_second() {
    let mut studio = Studio::default();
    play(&mut studio, 2532.0, -95.0);
    let past = serde_json::json!({
        "session":"a",
        "from":2438,
        "tracks":[{"name":"voice","peaks":vec![-90;94]}]
    });
    overview(&mut studio, &past.to_string());
    assert_eq!(studio.history.tracks["voice"].quiet_since, Some(2448.0));

    let mut studio = Studio::default();
    play(&mut studio, 2532.0, -95.0);
    overview(
        &mut studio,
        r#"{"session":"a","from":2528,"tracks":[{"name":"voice","peaks":[-90,null,-90,-90]}]}"#,
    );
    assert_eq!(studio.history.tracks["voice"].quiet_since, Some(2540.0));
}

#[test]
fn ready_counts_notes_only_while_live_and_wakes_no_frames_for_a_dark_page() {
    let mut studio = Studio::default();
    send(
        &mut studio,
        0.0,
        r#"{"state":"ready","now":1200,"live":true,"instruments":[{"name":"keys","channels":[{"channel":1,"notes":[[65,90,800,1200]]}]}]}"#,
    );
    assert!(studio.history.flowing(1.0));
    assert_eq!(studio.next_change(0.0), Some(0.0));
    send(
        &mut studio,
        1.0,
        r#"{"state":"ready","now":2200,"live":true,"dark":true}"#,
    );
    assert_eq!(studio.next_change(1.0), Some(6.0));
    send(&mut studio, 2.0, r#"{"state":"ready","now":3200}"#);
    assert!(!studio.history.flowing(2.0));
    assert_eq!(studio.next_change(2.0), Some(2.0), "the note is in view");
    send(&mut studio, 17.0, r#"{"state":"ready","now":18200}"#);
    assert_eq!(studio.next_change(17.0), Some(22.0));
}

#[test]
fn an_overview_does_not_make_the_last_line_fresh_again() {
    let mut studio = Studio::default();
    play(&mut studio, 1.0, -10.0);
    overview(&mut studio, r#"{"session":"a"}"#);
    assert_eq!(studio.next_change(6.0), None);
    assert_eq!(
        studio.status(6.0),
        crate::studio::Status::Unknown(crate::studio::Doubt::Silent)
    );
}

#[test]
fn stream_loss_breaks_silence_but_keeps_an_overview_until_the_session_changes() {
    let mut studio = Studio::default();
    play(&mut studio, 0.0, -20.0);
    play(&mut studio, 0.1, -95.0);
    overview(&mut studio, r#"{"session":"a"}"#);
    studio.hear(&Heard::End, 0.2);
    play(&mut studio, 14.0, -95.0);
    assert_eq!(studio.history.tracks["voice"].quiet_since, Some(24.0));
    let sound = &studio.history.tracks["voice"];
    assert_eq!(sound.dead_since(33.9), None);
    assert_eq!(sound.dead_since(34.0), Some(24.0));
}

#[test]
fn joining_an_interruption_uses_the_resumed_clock_for_wall_time() {
    let mut studio = Studio::default();
    send(
        &mut studio,
        31.,
        r#"{"state":"interrupted","now":41000,"session":{"name":"a","seconds":1}}"#,
    );
    play(&mut studio, 32., -14.);
    assert_eq!(studio.history.start, Some(10.));
}

#[test]
fn explicit_silence_and_an_unmeasured_input_are_different() {
    let mut studio = Studio::default();
    send(
        &mut studio,
        0.,
        r#"{"state":"ready","tracks":[{"name":"mute","peak":null},{"name":"unknown"}]}"#,
    );
    assert_eq!(studio.history.tracks["mute"].quiet_since, Some(0.));
    assert_eq!(studio.history.tracks["unknown"].quiet_since, None);
}

#[test]
fn an_empty_detail_waits_for_the_next_line_instead_of_animating() {
    let mut studio = Studio::default();
    send(&mut studio, 0., r#"{"state":"starting","now":1000}"#);
    assert_eq!(studio.next_change(0.), Some(5.));
}

#[test]
fn missing_beats_cannot_prove_ten_seconds_of_silence() {
    let mut studio = Studio::default();
    play(&mut studio, 0., -12.);
    play(&mut studio, 1., -90.);
    play(&mut studio, 4., -90.);
    assert_eq!(studio.history.tracks["voice"].quiet_since, Some(14.));
}

#[test]
fn stopping_before_the_first_sample_leaves_the_sound_check_unsaved() {
    let mut studio = Studio::default();
    send(
        &mut studio,
        6.,
        r#"{"now":6000,"state":"starting","session":{"name":"a","seconds":0}}"#,
    );
    send(
        &mut studio,
        8.,
        r#"{"now":8000,"state":"stopping","session":{"name":"a","seconds":0},"live":true,"tracks":[{"name":"vocal","number":11,"peak":-20}]}"#,
    );
    assert_eq!(studio.history.start, None);
}

#[test]
fn the_first_fresh_length_aligns_the_plot_with_the_clock() {
    let mut studio = Studio::default();
    // Join on a meter update 900 ms after the preceding /state.
    send(
        &mut studio,
        0.,
        r#"{"state":"recording","now":30900,"session":{"name":"a","seconds":20}}"#,
    );
    send(
        &mut studio,
        0.1,
        r#"{"state":"recording","now":31000,"session":{"name":"a","seconds":21}}"#,
    );
    send(
        &mut studio,
        0.3,
        r#"{"state":"recording","now":31200,"session":{"name":"a","seconds":21},"tracks":[{"name":"voice","peak":-3}]}"#,
    );
    assert_eq!(studio.elapsed(0.3), Some(21.2));
    assert_eq!(studio.history.start, Some(10.));
}

#[test]
fn a_held_pitch_alone_is_music_for_thirty_seconds() {
    let mut studio = Studio::default();
    let mut hear = |ms: u32, pitch: &str| {
        let line = format!(r#"{{"state":"ready","now":{ms},"tracks":[{{"name":"horn"{pitch}}}]}}"#);
        send(&mut studio, f64::from(ms) / 1000.0, &line);
        studio.history.flowing(f64::from(ms) / 1000.0)
    };
    let note = r#","pitch":{"note":70,"cents":3}"#;
    let held: Vec<bool> = (0..=10).map(|line| hear(line * 50, note)).collect();
    assert_eq!(held.iter().position(|flows| *flows), Some(10));
    assert!(hear(30_400, ""));
    assert!(!hear(30_500, ""));
}

#[test]
fn a_page_with_a_pitch_moves_until_the_trace_has_left() {
    let mut studio = Studio::default();
    let note = r#""pitch":{"note":70,"cents":3},"#;
    let line = |ms: u32, pitch: &str| {
        format!(r#"{{"state":"ready","now":{ms},"tracks":[{{{pitch}"name":"horn"}}]}}"#)
    };
    for second in 0..=2 {
        send(&mut studio, f64::from(second), &line(second * 1000, note));
    }
    assert_eq!(studio.next_change(2.0), Some(2.0));
    send(&mut studio, 17.0, &line(17_000, ""));
    assert_eq!(studio.next_change(17.0), Some(17.0));
    send(&mut studio, 18.0, &line(18_000, ""));
    assert_eq!(studio.next_change(18.0), Some(23.0));
}

#[test]
fn the_time_without_saved_sound_is_known_until_it_is_saved_again() {
    let mut studio = Studio::default();
    let mut unsaved = |ms: u32, state: &str| {
        let line = format!(
            r#"{{"state":"{state}","now":{ms},"session":{{"name":"a","seconds":5}},"tracks":[]}}"#
        );
        send(&mut studio, f64::from(ms) / 1000.0, &line);
        studio.history.unsaved_since
    };
    assert_eq!(unsaved(10_000, "recording"), None);
    assert_eq!(unsaved(11_000, "interrupted"), Some(11.0));
    assert_eq!(unsaved(12_000, "unknown"), Some(11.0));
    assert_eq!(unsaved(13_000, "recording"), None);
    assert_eq!(unsaved(14_000, "unknown"), None);
    assert_eq!(unsaved(29_000, "stopping"), Some(29.0));
}

#[test]
fn a_loss_is_known_before_the_recorder_says_when_it_was() {
    let mut studio = Studio::default();
    play(&mut studio, 1.0, -20.0);
    send(
        &mut studio,
        1.5,
        r#"{"state":"interrupted","now":11500,"session":{"name":"a","seconds":1.5}}"#,
    );
    assert_eq!(studio.history.lost(0.0), []);
    play(&mut studio, 3.0, -20.0);
    assert_eq!(studio.history.lost(0.0), [(11.5, 13.0)]);
    overview(&mut studio, r#"{"session":"a","gaps":[[1.4,1.5]]}"#);
    assert_eq!(studio.history.lost(0.0), [(11.4, 12.9)]);
    assert_eq!(studio.history.lost(13.0), []);
}

#[test]
fn levels_leave_after_the_time_axis() {
    let mut studio = Studio::default();
    play(&mut studio, 1.0, -3.0);
    play(&mut studio, 14.0, -30.0);
    let sound = &studio.history.tracks["voice"];
    assert_eq!(sound.in_view(24.0), Some(-3.0));
    assert_eq!(sound.in_view(24.5), Some(-30.0));
}

fn line(studio: &mut Studio, now: f64, state: &str, rest: &str) {
    let ms = now * 1000.0;
    let text = format!(r#"{{"state":"{state}","live":true,"now":{ms}{rest}}}"#);
    send(studio, now, &text);
}

const VOICE: &str = r#","tracks":[{"name":"voice","peak":-10}]"#;

fn session(seconds: f64) -> String {
    format!(r#","session":{{"name":"a","seconds":{seconds},"gaps":0}}"#)
}

/// A player who sees a loss throws the take away, so a stream that broke
/// must not look like one.
#[test]
fn only_a_loss_that_control_reports_is_a_loss() {
    for (state, want) in [
        ("interrupted", vec![(102.0, 104.0)]),
        ("unknown", vec![]),
        ("rehearsing", vec![]),
    ] {
        let mut studio = Studio::default();
        for step in 0..8 {
            let now = 100.0 + f64::from(step) / 2.0;
            line(
                &mut studio,
                now,
                "recording",
                &(session(now - 90.0) + VOICE),
            );
        }
        for now in [102.0 + 2.0, 105.0] {
            line(&mut studio, now, state, &session(14.0));
        }
        line(&mut studio, 106.0, "recording", &(session(16.0) + VOICE));
        let lost = studio.history.lost(0.0);
        assert_eq!(lost.is_empty(), want.is_empty(), "{state}: {lost:?}");
        let sound = &studio.history.tracks["voice"];
        let heard = |from: f64, to: f64| sound.detail.iter().any(|s| s.at > from && s.at < to);
        assert!(heard(100.0, 104.0) && !heard(104.0, 106.0), "{state}");
    }
}

/// The page stays as it was when a session starts and when it ends.
#[test]
fn a_session_begins_and_ends_with_the_sound_before_it() {
    let mut studio = Studio::default();
    let backing: [(&str, Option<f64>, &str); 6] = [
        ("ready", None, VOICE),
        ("starting", Some(0.0), ""),
        ("starting", Some(0.0), VOICE),
        ("recording", Some(0.5), VOICE),
        ("stopping", Some(1.0), ""),
        ("ready", None, VOICE),
    ];
    for (step, (state, seconds, rest)) in backing.into_iter().enumerate() {
        let now = 100.0 + step as f64 / 2.0;
        let rest = seconds.map(session).unwrap_or_default() + rest;
        line(&mut studio, now, state, &rest);
        let names: Vec<_> = studio.line().tracks.iter().map(|t| &t.name).collect();
        assert_eq!(names, ["voice"], "{state}");
        let detail = &studio.history.tracks["voice"].detail;
        assert_eq!(detail[0].at, 100.0, "{state}");
    }
    let detail = &studio.history.tracks["voice"].detail;
    let saved: Vec<_> = detail.iter().filter(|s| s.saved).map(|s| s.at).collect();
    assert_eq!(saved, [101.5]);
    assert_eq!(studio.history.start, None);
}

#[test]
fn a_studio_that_cannot_record_keeps_no_old_rows() {
    let mut studio = Studio::default();
    line(&mut studio, 100.0, "ready", VOICE);
    line(
        &mut studio,
        101.0,
        "ready",
        r#","message":"The mixer is off""#,
    );
    assert!(studio.line().tracks.is_empty());
}
