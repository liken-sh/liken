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
    assert_eq!(studio.history.interrupted, Some(13.0));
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
    assert!(history.overview);
    assert_eq!(history.revision, 1);
    assert_eq!(history.gaps, [(0.7, 0.2)]);
    let track = &history.tracks["voice"];
    let columns = track.columns(220.0);
    assert!(track.clipped);
    assert_eq!(columns[0].peak, Some(-0.1));
    assert_eq!(columns[0].rms(), Some(-10.0));
    assert_eq!(columns[1].peak, Some(-12.0));
    assert_eq!(columns[2].peak, None);
    assert_eq!(columns[2].rms(), None);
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
    assert!(!studio.history.overview);
    assert!(studio.history.tracks.is_empty());
}

#[test]
fn the_overview_alone_can_bring_a_track_and_a_take_back() {
    let mut studio = Studio::default();
    play(&mut studio, 303.0, -90.0);
    overview(
        &mut studio,
        r#"{"session":"a","from":300,"tracks":[{"name":"voice","peaks":[-12,-24,null]}]}"#,
    );
    let sound = &studio.history.tracks["voice"];
    assert!(sound.heard);
    assert_eq!(sound.columns(660.0)[100].peak, Some(-12.0));
    assert_eq!(studio.history.take, Some(1.0));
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
    assert!(!sound.clipped);
    assert_eq!(sound.quiet_since, Some(11.0));
    assert_eq!(sound.detail.front().unwrap().at, 9.0);
    assert_eq!(sound.columns(60.0)[0].peak, None);
    send(
        &mut studio,
        2.0,
        r#"{"state":"ready","live":true,"now":12000,"tracks":[{"name":"voice","peak":-70}]}"#,
    );
    assert!(!studio.history.tracks["voice"].heard);
    assert!(!studio.history.flowing(2.0));
}

#[test]
fn a_take_pauses_then_starts_again_after_eight_quiet_seconds() {
    let mut studio = Studio::default();
    play(&mut studio, 1.0, -50.0);
    assert_eq!(studio.history.take, None);
    play(&mut studio, 2.0, -49.0);
    play(&mut studio, 3.0, -30.0);
    play(&mut studio, 7.0, -75.0);
    assert_eq!(studio.history.take, Some(1.0));
    play(&mut studio, 11.0, -30.0);
    assert_eq!(studio.history.take, Some(0.0));
}

#[test]
fn detail_averages_power_and_session_keeps_subsecond_peaks() {
    let mut studio = Studio::default();
    play(&mut studio, 0.05, -20.0);
    play(&mut studio, 0.10, -10.0);
    play(&mut studio, 0.45, -30.0);
    let sound = &studio.history.tracks["voice"];
    assert!((sound.detail[1].rms.unwrap() + 12.596).abs() < 0.001);
    assert_eq!(sound.detail[2].rms, Some(-30.0));
    let columns = sound.columns(60.0);
    assert_eq!(columns[0].peak, Some(-10.0));
    assert!((columns[0].rms().unwrap() + 12.596).abs() < 0.001);
    assert_eq!(columns[1].peak, Some(-30.0));
    assert_eq!(sound.columns(900.0)[0].peak, Some(-10.0));
}

#[test]
fn detail_expires_and_a_long_recording_keeps_its_latest_hours() {
    let mut studio = Studio::default();
    play(&mut studio, 1.0, -30.0);
    play(&mut studio, 43210.0, -10.0);
    let sound = &studio.history.tracks["voice"];
    assert_eq!(sound.detail.len(), 1);
    let columns = sound.columns(57600.0);
    assert_eq!(columns[0].peak, None);
    assert_eq!(columns[165].peak, Some(-10.0));
}

#[test]
fn a_mixer_can_send_peaks_without_an_average() {
    let mut studio = Studio::default();
    send(
        &mut studio,
        0.0,
        r#"{"state":"ready","live":true,"now":1000,"tracks":[{"name":"voice","peak":-60}]}"#,
    );
    assert!(!studio.history.tracks["voice"].heard);
    send(
        &mut studio,
        1.0,
        r#"{"state":"ready","live":true,"now":2000,"tracks":[{"name":"voice","peak":-59}]}"#,
    );
    assert!(studio.history.tracks["voice"].heard);
    assert_eq!(studio.history.tracks["voice"].detail[1].rms, None);
    send(
        &mut studio,
        2.0,
        r#"{"state":"ready","live":true,"now":3000,"tracks":[{"name":"voice"}]}"#,
    );
    assert_eq!(studio.history.tracks["voice"].quiet_since, None);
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
fn a_clip_earlier_in_the_current_second_remains_visible_after_reconnect() {
    let mut studio = Studio::default();
    play(&mut studio, 1.25, -12.0);
    overview(
        &mut studio,
        r#"{"session":"a","tracks":[{"name":"voice","peaks":[-30,0]}]}"#,
    );
    assert_eq!(
        studio.history.tracks["voice"].columns(220.0)[1].peak,
        Some(0.0)
    );
    assert_eq!(studio.readings(1.25)[0].mark, crate::meter::Mark::Clipping);
}

#[test]
fn an_overview_on_a_long_session_keeps_the_live_end_and_discards_stale_seconds() {
    let mut studio = Studio::default();
    play(&mut studio, 43211.0, -15.0);
    overview(
        &mut studio,
        r#"{"session":"a","from":10,"tracks":[{"name":"voice","peaks":[-10,-20]}]}"#,
    );
    let columns = studio.history.tracks["voice"].columns(57600.0);
    assert_eq!(columns[0].peak, Some(-20.0));
    assert_eq!(columns[165].peak, Some(-15.0));
}

#[test]
fn a_long_session_averages_the_power_of_whole_seconds() {
    let mut studio = Studio::default();
    play(&mut studio, 450.0, -90.0);
    overview(
        &mut studio,
        r#"{"session":"a","tracks":[{"name":"voice","peaks":[-5,-10],"means":[-10,-20]}]}"#,
    );
    let columns = studio.history.tracks["voice"].columns(900.0);
    assert_eq!(columns[0].peak, Some(-5.0));
    assert!((columns[0].rms().unwrap() + 12.596).abs() < 0.001);
}

#[test]
fn the_first_five_minutes_do_not_outlive_the_recording_window() {
    let mut studio = Studio::default();
    play(&mut studio, 0.05, -10.0);
    play(&mut studio, 32768.0, -20.0);
    play(&mut studio, 32769.0, -30.0);
    play(&mut studio, 44000.0, -40.0);
    let sound = &studio.history.tracks["voice"];
    assert_eq!(sound.columns(60.0)[0].peak, None);
    let wide = sound.columns(57600.0);
    assert_eq!(wide[125].peak, Some(-20.0));
    assert_eq!(wide[168].peak, Some(-40.0));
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
    assert_eq!(studio.next_change(2.0), Some(7.0));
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
    assert!(studio.history.overview);
    assert_eq!(
        studio.readings(14.0)[0].mark,
        crate::meter::Mark::BelowScale
    );
}

#[test]
fn an_unnamed_document_cannot_open_the_session_column() {
    let mut studio = Studio::default();
    send(&mut studio, 1.0, r#"{"state":"recording","session":{}}"#);
    overview(&mut studio, r#"{}"#);
    assert!(!studio.history.overview);
}

#[test]
fn live_peak_mark_expires_at_two_seconds_even_while_the_bar_is_falling() {
    let mut studio = Studio::default();
    play(&mut studio, 0.0, -3.0);
    play(&mut studio, 1.0, -40.0);
    play(&mut studio, 2.0, -52.0);
    assert_eq!(studio.readings(2.0)[0].mark, crate::meter::Mark::Peak(-3));
    assert_eq!(studio.readings(2.01)[0].mark, crate::meter::Mark::Peak(-40));
    assert_eq!(studio.readings(2.01)[0].hold, crate::meter::along(-40.0));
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
    let columns = studio.history.tracks["voice"].columns(220.);
    assert_eq!(columns[21].peak, Some(-3.));
}

#[test]
fn a_mixer_peak_does_not_carry_into_the_recording_meter() {
    let mut studio = Studio::default();
    send(
        &mut studio,
        0.,
        r#"{"now":10000,"state":"starting","session":{"name":"a"},"tracks":[{"name":"voice","peak":0}]}"#,
    );
    play(&mut studio, 0.05, -30.);
    let bar = studio.readings(0.05)[0];
    assert_eq!(bar.level, crate::meter::along(-30.));
    assert_eq!(bar.mark, crate::meter::Mark::Peak(-30));
}

#[test]
fn stopping_with_audio_keeps_the_boundary_and_only_the_recorded_peaks() {
    let mut studio = Studio::default();
    send(
        &mut studio,
        8.,
        r#"{"now":8000,"state":"stopping","session":{"name":"a","seconds":2},"tracks":[{"name":"voice","peak":-20}]}"#,
    );
    assert_eq!(studio.history.start, Some(6.));
    assert_eq!(studio.history.tracks["voice"].columns(220.)[2].peak, None);
}

/// The tuner works without the live view, and then no input has a level.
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
    send(&mut studio, 18.0, &line(18_000, ""));
    assert_eq!(studio.next_change(18.0), Some(18.0));
    send(&mut studio, 20.0, &line(20_000, ""));
    assert_eq!(studio.next_change(20.0), Some(25.0));
}

#[test]
fn the_time_without_saved_sound_is_known_until_it_has_left() {
    let mut studio = Studio::default();
    let mut unsaved = |ms: u32, state: &str| {
        let line = format!(
            r#"{{"state":"{state}","now":{ms},"session":{{"name":"a","seconds":5}},"tracks":[]}}"#
        );
        send(&mut studio, f64::from(ms) / 1000.0, &line);
        studio.history.unsaved.clone()
    };
    assert_eq!(unsaved(10_000, "recording"), []);
    assert_eq!(unsaved(11_000, "interrupted"), [(11.0, None)]);
    assert_eq!(unsaved(12_000, "interrupted"), [(11.0, None)]);
    assert_eq!(unsaved(13_000, "recording"), [(11.0, Some(13.0))]);
    assert_eq!(unsaved(73_500, "stopping"), [(73.5, None)]);
}
