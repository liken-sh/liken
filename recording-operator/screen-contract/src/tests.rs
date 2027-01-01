use super::*;

fn line(text: &str) -> Line {
    read(text).expect("the line parses")
}

#[test]
fn every_state_has_its_word() {
    let cases = [
        ("ready", State::Ready),
        ("starting", State::Starting),
        ("interrupted", State::Interrupted),
        ("stopping", State::Stopping),
        ("unknown", State::Unknown),
        ("rehearsing", State::Unknown),
    ];
    for (word, state) in cases {
        assert_eq!(line(&format!(r#"{{"state":"{word}"}}"#)).state, state);
    }
}

#[test]
fn a_line_without_a_state_is_unknown() {
    assert_eq!(line("{}").state, State::Unknown);
}

#[test]
fn a_recording_line_has_the_session_and_the_levels() {
    let read = line(
        r#"{"state":"recording","studio":"practice-room",
            "session":{"name":"practice-1","seconds":83.4,"gaps":2},
            "tracks":[{"name":"kick","peak":-12.5},{"name":"vocal"}]}"#,
    );

    assert_eq!(read.studio, "practice-room");
    assert_eq!(
        read.session,
        Some(Session {
            name: "practice-1".into(),
            seconds: 83.4,
            gaps: 2,
            ..Session::default()
        })
    );
    assert_eq!(read.tracks[0].peak, Some(-12.5));
    assert_eq!(read.tracks[1].peak, None);
}

#[test]
fn a_line_has_the_mixer_and_the_instrument() {
    let read = line(
        r#"{"state":"recording","now":1000,"session":{"free_seconds":135},
        "tracks":[{"name":"synth","number":8,"rms":-20}],
        "instruments":[{"name":"synth","playedFrom":["keys"],"parts":[{"channel":1,"pan":-15}],
        "channels":[{"channel":1,"notes":[[60,88,950,null]],"controllers":{"1":40}}]}]}"#,
    );
    assert_eq!(read.session.unwrap().free_seconds, Some(135.0));
    assert_eq!(read.tracks[0].number, Some(8));
    let synth = &read.instruments[0];
    assert_eq!(synth.played_from, ["keys"]);
    assert_eq!(synth.parts[0].pan, Some(-15));
    assert_eq!(synth.channels[0].notes[0], (60, 88, 950.0, None));
    assert_eq!(synth.channels[0].controllers[&1], 40);
}

#[test]
fn fields_of_a_newer_control_are_ignored() {
    let read = line(
        r#"{"state":"stopping","tempo":120,
            "session":{"name":"a","seconds":7,"new_field":[1]},
            "tracks":[{"name":"kick","color":"blue"}],
            "last":{"state":"saved","files":4}}"#,
    );

    assert_eq!(read.state, State::Stopping);
    assert_eq!(read.session.unwrap().seconds, 7.0);
    assert_eq!(read.last.unwrap().state, LastState::Saved);
}

fn page(example: &str) -> Page {
    line(example).page.expect("the line has a page")
}

#[test]
fn a_page_has_its_rows_and_its_keys() {
    let page = page(include_str!(
        "../../screen/testdata/page-song-take-over.json"
    ));
    assert_eq!((page.name, page.taking), (PageName::Song, true));
    let header = page.header.unwrap();
    assert_eq!(header.state, "Recording");
    assert_eq!(header.fact.as_deref(), Some("guitar 2, take 3"));
    assert_eq!(header.action.as_deref(), Some("stop"));
    let kinds: Vec<RowKind> = page.rows.iter().map(|row| row.kind).collect();
    assert_eq!(kinds, [RowKind::Click, RowKind::Layer, RowKind::Layer]);
    let played = &page.rows[2];
    assert_eq!((played.take_from, played.lit), (Some(24.0), true));
    assert_eq!(played.wave.as_deref(), Some("l2-7"));
    let chart = page.chart.unwrap();
    assert_eq!(
        (chart.position, chart.runs, chart.place),
        (27.9, true, 24.0)
    );
    assert_eq!(chart.bars.unwrap().seconds, 2.4);
    assert_eq!(chart.places[1].label, "chorus");
    assert_eq!(page.foot[0].keys, "backspace");
}

#[test]
fn a_count_in_has_its_number_and_a_page_can_have_a_list_of_keys() {
    let count = page(include_str!(
        "../../screen/testdata/page-song-count-in.json"
    ));
    assert_eq!(count.count.unwrap().number, 4);
    assert!(!count.taking);
    let help = page(include_str!("../../screen/testdata/page-main-help.json"));
    let help = help.help.unwrap();
    assert_eq!((&*help[0].does, &help[0].pad), ("record the room", &None));
    let pads = page(include_str!(
        "../../screen/testdata/page-main-help-pads.json"
    ));
    assert_eq!(pads.help.unwrap()[0].pad.as_deref(), Some("pad 5"));
}

#[test]
fn a_page_that_makes_no_sense_is_absent_and_the_line_still_counts() {
    for page in [
        "null",
        "5",
        "{}",
        r#"{"name":"mixdown"}"#,
        r#"{"name":"song","chart":{}}"#,
    ] {
        let read = line(&format!(r#"{{"state":"ready","page":{page}}}"#));
        assert_eq!((read.state, read.page), (State::Ready, None), "{page}");
    }
    let read = line(r#"{"state":"ready","page":{"name":"song","rows":[{"kind":"fader"}]}}"#);
    assert_eq!(read.page.unwrap().rows[0].kind, RowKind::Other);
}

#[test]
fn a_null_is_the_same_as_an_absent_field() {
    let read = line(r#"{"state":"ready","message":null,"session":null,"last":null}"#);
    assert_eq!((read.message, read.session, read.last), (None, None, None));
}

#[test]
fn a_state_of_the_last_session_that_is_not_known_is_other() {
    let read = line(r#"{"state":"ready","last":{"state":"mixing"}}"#);
    assert_eq!(read.last.unwrap().state, LastState::Other);
}

#[test]
fn a_tuner_that_makes_no_sense_is_absent_and_the_line_still_counts() {
    for tuner in ["null", "5", r#"{"state":"failed","message":["No"]}"#] {
        let read = line(&format!(r#"{{"state":"ready","tuner":{tuner}}}"#));
        assert_eq!((read.state, read.tuner), (State::Ready, None), "{tuner}");
    }
}

#[test]
fn a_line_has_the_song_and_its_parts() {
    let backing = |rest: &str| {
        let text = format!(
            r#"{{"state":"ready","playAlong":{{"tracks":["phone-left","phone-right"]{rest}}}}}"#
        );
        line(&text).play_along.unwrap()
    };
    let playing = backing(
        r#","state":"playing","delay":6.5,"saved":true,"heard":{"left":-10.2,"right":null},
        "parts":[{"name":"vocals","key":"V","out":true},{"name":"bass","key":"B","out":false}]"#,
    );
    assert_eq!(playing.tracks, ["phone-left", "phone-right"]);
    assert_eq!(
        (playing.state, playing.delay),
        (PlayAlongState::Playing, Some(6.5))
    );
    let heard = playing.heard.unwrap();
    assert_eq!(heard.left, Some(-10.2));
    assert_eq!(heard.right, Some(f64::NEG_INFINITY), "silence");
    let parts: Vec<_> = playing.parts.iter().map(|p| (&*p.key, p.out)).collect();
    assert_eq!(parts, [("V", true), ("B", false)]);
    assert!(playing.saved);

    assert_eq!(backing("").heard, None, "nobody measured it");
    for (word, state) in [
        ("loading", PlayAlongState::Loading),
        ("silent", PlayAlongState::Silent),
        ("starting", PlayAlongState::Starting),
        ("late", PlayAlongState::Late),
        ("direct", PlayAlongState::Direct),
        ("failed", PlayAlongState::Failed),
        ("rewinding", PlayAlongState::Other),
    ] {
        assert_eq!(backing(&format!(r#","state":"{word}""#)).state, state);
    }
}

#[test]
fn a_song_that_makes_no_sense_is_absent_and_the_line_still_counts() {
    for backing in [
        "null",
        "true",
        r#"{"tracks":"phone"}"#,
        r#"{"tracks":["phone"],"parts":["vocals"]}"#,
        r#"{"tracks":["phone"],"heard":{"left":"loud"}}"#,
        r#"{"tracks":["phone"],"state":4}"#,
    ] {
        let read = line(&format!(r#"{{"state":"ready","playAlong":{backing}}}"#));
        assert_eq!(
            (read.state, read.play_along),
            (State::Ready, None),
            "{backing}"
        );
    }
}

#[test]
fn a_pitch_that_makes_no_sense_is_absent() {
    let read = |pitch: &str| {
        let text = format!(r#"{{"state":"ready","tracks":[{{"name":"a","pitch":{pitch}}}]}}"#);
        line(&text).tracks.remove(0).pitch
    };
    let pitch = |note, cents| {
        let hertz = None;
        Some(Pitch { note, cents, hertz })
    };
    assert_eq!(read(r#"{"note":70,"cents":-12.4}"#), pitch(70, -12.4));
    for nonsense in [
        "null",
        r#""E2""#,
        r#"{"note":70}"#,
        r#"{"note":128,"cents":0}"#,
        r#"{"note":-3,"cents":0}"#,
        r#"{"note":1e300,"cents":0}"#,
        r#"{"note":70,"cents":-1e300}"#,
    ] {
        assert_eq!(read(nonsense), None, "{nonsense}");
    }
}

#[test]
fn the_hertz_are_better_than_the_cents_when_they_make_sense() {
    let tuner = |reference| Tuner {
        reference,
        ..Tuner::default()
    };
    for (hertz, reference, want) in [
        (None, Some(440.0), 6950.0),
        (Some(455.0), None, 6950.0),
        (Some(455.0), Some(440.0), 6958.0),
        (Some(455.0), Some(442.0), 6950.0),
        (Some(0.0), Some(440.0), 6950.0),
        (Some(-3.0), Some(440.0), 6950.0),
    ] {
        let (note, cents) = (69, 50.0);
        let pitch = Pitch { note, cents, hertz };
        let got = pitch.above_zero(Some(&tuner(reference))).round();
        assert_eq!(got, want, "{hertz:?} at {reference:?}");
    }
}

#[test]
fn a_line_that_is_not_an_object_is_an_error() {
    assert!(read("ready").is_err());
    assert!(read(r#"["ready","practice-room",null,null,[],null]"#).is_err());
    assert!(read(r#"{"state":"recording","tracks":"#).is_err());
}

#[test]
fn a_line_that_contradicts_itself_is_an_error() {
    assert!(read(r#"{"state":"ready","session":{"name":"a","seconds":83}}"#).is_err());
    assert!(read(r#"{"state":"recording"}"#).is_err());
}

#[test]
fn a_written_line_reads_as_the_same_one() {
    let examples = concat!(env!("CARGO_MANIFEST_DIR"), "/../screen/testdata");
    let mut read = 0;
    for example in std::fs::read_dir(examples).unwrap() {
        let path = example.unwrap().path();
        let example = line(&std::fs::read_to_string(&path).unwrap());
        let written = serde_json::to_string(&example).unwrap();
        assert_eq!(line(&written), example, "{path:?}");
        read += 1;
    }
    assert!(read > 90, "only {read} examples");
}

#[test]
fn an_empty_field_is_left_out() {
    let line = Line {
        message: Some(String::new()),
        tracks: vec![Track {
            number: Some(0),
            peak: Some(-3.0),
            ..Track::default()
        }],
        ..Line::default()
    };
    assert_eq!(
        serde_json::to_value(&line).unwrap(),
        serde_json::json!({"state": "unknown", "studio": "", "tracks": [{"name": "", "peak": -3.0}]})
    );
}

#[test]
fn silence_is_a_null() {
    let heard = Heard {
        left: Some(f64::NEG_INFINITY),
        right: Some(-7.5),
    };
    let written = serde_json::to_string(&heard).unwrap();
    assert_eq!(written, r#"{"left":null,"right":-7.5}"#);
}

#[test]
fn a_layer_or_a_take_that_is_gone_says_how() {
    let row = |deleted, thrown_away| Row {
        deleted,
        thrown_away,
        ..Row::default()
    };
    assert_eq!(row(true, true).gone(), Some("deleted"));
    assert_eq!(row(false, true).gone(), Some("thrown away"));
    assert_eq!(row(false, false).gone(), None);
}

#[test]
fn a_bar_of_the_loop_is_over_bit_by_bit() {
    let bar = |from, until| Loop {
        from,
        until,
        ..Loop::default()
    };
    let lit = bar(Some(1000.0), Some(3000.0));
    assert_eq!(lit.over(0.5), Some(0.0));
    assert_eq!(lit.over(2.0), Some(0.5));
    assert_eq!(lit.over(9.0), Some(1.0));
    assert_eq!(bar(Some(1000.0), None).over(2.0), None);
    assert_eq!(bar(Some(1000.0), Some(1000.0)).over(2.0), None);
}

#[test]
fn a_session_that_is_over_is_in_trouble_when_a_fault_keeps_its_audio() {
    for (word, message, trouble) in [
        ("failed", None, true),
        ("saving", Some("The archive is full"), true),
        ("saving", None, false),
        ("saved", None, false),
        ("empty", None, false),
        ("mixing", Some("The archive is full"), false),
    ] {
        let text = serde_json::json!({"last": {"state": word, "message": message}});
        let last = line(&text.to_string()).last.expect("the line has it");
        assert_eq!(last.in_trouble(), trouble, "{word}");
    }
}

#[test]
fn only_the_parts_that_somebody_plays_have_a_row() {
    let read = line(r#"{"instruments":[{"parts":[{"number":1},{"number":2,"idle":true}]}]}"#);
    let numbers: Vec<_> = read.instruments[0]
        .played()
        .iter()
        .map(|part| part.number)
        .collect();
    assert_eq!(numbers, [1]);
}

/// The picture of the pads is for a newer screen, and one that doesn't know it has the same keys
/// at its foot as before.
#[test]
fn a_page_has_its_pads_as_they_lie() {
    let page = page(include_str!(
        "../../screen/testdata/page-main-pads-recording.json"
    ));
    let pads = page.pads.unwrap();
    let words = pads
        .rows
        .iter()
        .map(|row| row.iter().map(|square| &*square.does));
    let words: Vec<Vec<_>> = words.map(Iterator::collect).collect();
    assert_eq!(words[0], ["stop", "", "teach loop", "stop the drums"]);
    assert_eq!(words[1], ["", "next form", "tap tempo", "next pattern"]);
    let stop = &pads.rows[0][0];
    assert_eq!((&*stop.key, &*stop.label, stop.ends), ("space", "5", true));
    assert!(
        page.foot
            .iter()
            .any(|hint| hint.pad.as_deref() == Some("pad 8"))
    );
    assert_eq!(page.pad.as_deref(), Some("pad 5"));
}

/// The two programs can be of two versions during an upgrade.
#[test]
fn pads_that_make_no_sense_are_absent_and_the_page_still_counts() {
    for pads in [
        r#""pads":7"#,
        r#""pads":{"rows":[[1]]}"#,
        r#""pads":null"#,
        "",
    ] {
        let comma = if pads.is_empty() { "" } else { "," };
        let read = line(&format!(
            r#"{{"state":"ready","page":{{"name":"main"{comma}{pads}}}}}"#
        ));
        assert_eq!(read.page.expect("the page is there").pads, None, "{pads}");
    }
}

#[test]
fn a_pad_that_does_nothing_has_only_its_label() {
    let square = Square {
        label: "1".into(),
        ..Square::default()
    };
    let written = serde_json::to_value(&square).unwrap();
    assert_eq!(written, serde_json::json!({"label": "1"}));
}
