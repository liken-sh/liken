use recording::{Click, Layer, Song, Take, TakeChords};
use serde_json::{Value, from_value, json};

use super::*;

/// The rate of the songs.
const SECOND: i64 = 48_000;

#[expect(
    clippy::cast_possible_truncation,
    reason = "the tests have short songs"
)]
fn frames(seconds: f64) -> i64 {
    (seconds * 48_000.).round() as i64
}

fn as_seconds(frames: i64) -> f64 {
    crate::numbers::real(frames) / 48_000.
}

/// Returns a take of the Recording `5b0e`: where its sound is in the file, how long it is, where
/// it is in the song, and which take it is over. The places are in seconds.
fn attempt(id: &str, from: f64, length: Option<f64>, at: f64, over: &str) -> Take {
    Take {
        id: id.into(),
        layer: "l1".into(),
        recording: from_value(json!({"uid": "5b0e"})).unwrap(),
        from: frames(from),
        frames: length.map(frames),
        at: frames(at),
        over: over.into(),
        ..Take::default()
    }
}

fn song(takes: Vec<Take>) -> Song {
    let mut song = Song::default();
    song.spec.sample_rate = SECOND;
    song.spec.takes = takes;
    song
}

/// Says what a layer with a take plays, such as "t1 20+48@0" for 48 s from second 20 of the
/// file at the start of the song.
fn said(song: &Song, take: &str) -> String {
    let layer = Layer {
        id: "l1".into(),
        take: take.into(),
        ..Layer::default()
    };
    let said: Vec<String> = pieces(song, &layer)
        .iter()
        .map(|piece| {
            let long = match piece.open {
                true => "…".into(),
                false => as_seconds(piece.frames).to_string(),
            };
            let (from, at) = (as_seconds(piece.from), as_seconds(piece.at));
            format!("{} {from}+{long}@{at}", piece.take.id)
        })
        .collect();
    said.join(", ")
}

#[test]
fn a_layer_plays_its_take_and_what_that_one_is_over() {
    let mut thrown = attempt("gone", 0., Some(10.), 0., "");
    thrown.thrown_away = true;
    let song = song(vec![
        attempt("whole", 20., Some(48.), 0., ""),
        attempt("chorus", 100., Some(6.), 24., "whole"),
        attempt("ending", 200., Some(10.), 40., "chorus"),
        attempt("inside", 300., Some(2.), 25., "chorus"),
        attempt("early", 400., Some(4.), -1., "whole"),
        attempt("covers", 500., Some(60.), -2., "whole"),
        attempt("over-nothing", 600., Some(1.), 3., "missing"),
        attempt("over-thrown", 700., Some(2.), 4., "gone"),
        attempt("a", 800., Some(1.), 0., "b"),
        attempt("b", 810., Some(5.), 0., "a"),
        thrown,
    ]);
    for (take, want) in [
        ("whole", "whole 20+48@0"),
        ("chorus", "whole 20+24@0, chorus 100+6@24, whole 50+18@30"),
        (
            "ending",
            "whole 20+24@0, chorus 100+6@24, whole 50+10@30, ending 200+10@40",
        ),
        (
            "inside",
            "whole 20+24@0, chorus 100+1@24, inside 300+2@25, chorus 103+3@27, whole 50+18@30",
        ),
        ("early", "early 400+4@-1, whole 23+45@3"),
        ("covers", "covers 500+60@-2"),
        ("over-nothing", "over-nothing 600+1@3"),
        ("over-thrown", "gone 0+4@0, over-thrown 700+2@4, gone 6+4@6"),
        ("a", "a 800+1@0, b 811+4@1"),
        ("gone", ""),
        ("missing", ""),
        ("", ""),
    ] {
        assert_eq!(said(&song, take), want, "{take}");
    }
}

#[test]
fn a_take_without_an_end_stops_at_the_next_one_or_with_its_recording() {
    let (first, next) = (
        attempt("t1", 10., None, 0., ""),
        attempt("t2", 40., None, 0., ""),
    );
    let mut elsewhere = attempt("t3", 15., None, 0., "");
    elsewhere.recording.uid = "77aa".into();
    for (held, takes, want) in [
        (0, vec![&first, &elsewhere], "t1 10+…@0"),
        (0, vec![&next, &first, &elsewhere], "t1 10+30@0"),
        (25, vec![&first, &elsewhere], "t1 10+15@0"),
        (90, vec![&first, &next], "t1 10+30@0"),
        // A Recording that lost the take.
        (5, vec![&first], ""),
    ] {
        let mut song = song(takes.into_iter().cloned().collect());
        let recordings = json!([{"uid": "5b0e", "frames": held * SECOND}]);
        song.status.recordings = from_value(recordings).unwrap();
        assert_eq!(said(&song, "t1"), want, "{held} seconds");
    }
}

/// Returns a take of 48 seconds from second 20 of the file. `breaks` has where its sound goes
/// on, in the file and in the song.
fn broken(id: &str, over: &str, breaks: &[(i64, i64)]) -> Take {
    let mut take = attempt(id, 20., Some(48.), 0., over);
    take.breaks = breaks
        .iter()
        .map(|(from, at)| recording::Break {
            from: from * SECOND,
            at: at * SECOND,
            ..recording::Break::default()
        })
        .collect();
    take
}

#[test]
fn a_take_goes_on_later_after_a_break() {
    let usual = [(30, 12), (50, 33)];
    let mut never = broken("never", "", &usual);
    (never.frames, never.recording.uid) = (None, "another".into());
    let mut song = song(vec![
        broken("t1", "", &usual),
        never,
        broken("back", "", &[(30, 8), (25, 20), (40, 21)]),
        broken("late", "", &[(30, 12), (50, 33), (68, 52)]),
        broken("first", "", &[(20, 3), (30, 12)]),
        attempt("across", 100., Some(6.), 9., "t1"),
        attempt("inside", 100., Some(2.), 13., "t1"),
        attempt("in-the-hole", 100., Some(1.), 10.5, "t1"),
        attempt("whole", 200., Some(60.), 0., ""),
        broken("over", "whole", &usual),
    ]);
    for (take, want) in [
        ("t1", "t1 20+10@0, t1 30+20@12, t1 50+18@33"),
        ("never", "never 20+10@0, never 30+20@12, never 50+…@33"),
        (
            "across",
            "t1 20+9@0, across 100+6@9, t1 33+17@15, t1 50+18@33",
        ),
        (
            "inside",
            "t1 20+10@0, t1 30+1@12, inside 100+2@13, t1 33+17@15, t1 50+18@33",
        ),
        (
            "in-the-hole",
            "t1 20+10@0, in-the-hole 100+1@10.5, t1 30+20@12, t1 50+18@33",
        ),
        (
            "over",
            "over 20+10@0, over 30+20@12, over 50+18@33, whole 251+9@51",
        ),
        ("back", "back 20+8@0, back 30+10@8, back 40+28@21"),
        ("late", "late 20+10@0, late 30+20@12, late 50+18@33"),
        ("first", "first 20+10@0, first 30+38@12"),
    ] {
        assert_eq!(said(&song, take), want, "{take}");
    }
    song.spec.layers = from_value(json!([{"take": "t1"}])).unwrap();
    assert_eq!(length(&song), 51 * SECOND);
}

/// While somebody plays over a stretch, nobody knows where the older take returns.
#[test]
fn a_take_that_is_still_open_hides_what_is_under_it() {
    let song = song(vec![
        attempt("t1", 20., Some(48.), 0., ""),
        attempt("t2", 100., None, 24., "t1"),
    ]);
    assert_eq!(said(&song, "t2"), "t1 20+24@0, t2 100+…@24");
}

#[test]
fn a_file_with_another_rate_takes_the_same_time() {
    let mut old = attempt("t1", 0., None, 0., "");
    old.recording.uid = "old".into();
    (old.from, old.frames) = (44_100, Some(4 * 44_100));
    let mut song = song(vec![old, attempt("t2", 0., Some(1.), 2., "t1")]);
    song.status.recordings = from_value(json!([{"uid": "old", "sampleRate": 44_100}])).unwrap();
    let layer = Layer {
        take: "t2".into(),
        ..Layer::default()
    };
    let last = *pieces(&song, &layer).last().unwrap();
    let last = (last.from, last.frames, last.at, last.end);
    assert_eq!(last, (4 * 44_100, 44_100, 3 * SECOND, 4 * SECOND));
}

#[test]
fn the_length_of_a_song() {
    let mut song = song(vec![
        attempt("t1", 20., Some(48.), 0., ""),
        attempt("t2", 100., Some(60.), 0., ""),
        attempt("t3", 200., None, 40., ""),
        attempt("t4", 90., Some(2.), -5., ""),
        attempt("t5", 80., Some(3.), 10., "t1"),
    ]);
    for (layers, want) in [
        (json!([]), 0),
        (json!([{"take": "t1"}, {"take": "t2", "muted": true}]), 60),
        (json!([{"take": "t1"}, {"take": "t2", "deleted": true}]), 48),
        (json!([{"take": "t1"}, {"take": "t3"}]), 48),
        (json!([{"take": "t4"}]), 0),
        (json!([{"take": "t5"}]), 48),
    ] {
        song.spec.layers = from_value(layers.clone()).unwrap();
        assert_eq!(length(&song), want * SECOND, "{layers}");
    }
}

fn click(beats_per_minute: f64, beats: i64, unit: i64, count_in_bars: i64) -> Option<Click> {
    Some(Click {
        beats_per_minute,
        beats,
        unit,
        count_in_bars,
        ..Click::default()
    })
}

#[test]
fn a_bar_line_is_where_its_click_is() {
    for (click, line, want) in [
        (click(120., 4, 4, 1), 3, 6 * SECOND),
        (click(120., 6, 8, 1), 2, 6 * SECOND),
        // A tempo without whole frames doesn't add up its error.
        (click(97., 4, 4, 1), 100, 11_876_289),
        (click(120., 4, 4, 1), -1, -2 * SECOND),
    ] {
        let mut song = song(vec![]);
        song.spec.click = click;
        assert_eq!(bars(&song).unwrap().line(line), want, "line {line}");
    }
}

#[test]
fn a_song_has_bars_when_its_layers_were_played_to_a_tempo() {
    let (click, grid) = (
        json!({"beatsPerMinute": 120, "beats": 4, "unit": 4}),
        json!({"beatsPerMinute": 120}),
    );
    for (spec, want) in [
        (json!({"click": click}), true),
        (
            json!({"click": click, "grid": grid, "layers": [{"id": "l1"}]}),
            true,
        ),
        (json!({"click": click, "layers": [{"id": "l1"}]}), false),
        (
            json!({"click": click, "layers": [{"id": "l1", "deleted": true}]}),
            true,
        ),
        (json!({"layers": [{"id": "l1"}]}), false),
    ] {
        let mut song = Song {
            spec: from_value(spec.clone()).unwrap(),
            ..Song::default()
        };
        song.spec.sample_rate = SECOND;
        assert_eq!(bars(&song).is_some(), want, "{spec}");
    }
}

/// The next layer of a song whose layers are all deleted decides the tempo again.
#[test]
fn a_song_without_layers_has_no_tempo_of_theirs() {
    let mut song = song(vec![]);
    song.spec.grid = from_value(json!({"beatsPerMinute": 100})).unwrap();
    for (deleted, want) in [(false, true), (true, false)] {
        song.spec.layers = from_value(json!([{"id": "l1", "deleted": deleted}])).unwrap();
        assert_eq!(played_to(&song.spec).is_some(), want);
    }
}

#[test]
fn the_lines_around_a_place() {
    let mut song = song(vec![]);
    song.spec.click = click(120., 4, 4, 1);
    let bars = bars(&song).unwrap();
    for (place, before, after) in [
        (0., -1, 1),
        (4., 1, 3),
        (4.01, 1, 3),
        (3.99, 1, 3),
        (5., 2, 3),
        (5.9, 2, 3),
        (-1., -1, 0),
    ] {
        let place = frames(place);
        let lines = (bars.before(place), bars.after(place));
        assert_eq!(lines, (before, after), "{place}");
    }
}

#[test]
fn a_count_in_begins_with_a_beat_one() {
    let four = |bars| click(120., 4, 4, bars);
    for (click, has_grid, place, from, beat_one) in [
        (four(1), true, 0., -2., 0.),
        (four(2), true, 0., -4., 0.),
        (four(0), true, 8., 8., 0.),
        (four(1), true, 8., 6., 0.),
        (four(1), true, 9., 6., 0.),
        (four(1), true, 8.2, 6.2, 8.2),
        (four(1), false, 8., 6., 8.),
        (None, false, 8., 4., 8.),
    ] {
        let mut song = song(vec![]);
        song.spec.layers = from_value(json!([{"id": "l1"}])).unwrap();
        song.spec.click = click;
        if has_grid {
            song.spec.grid = from_value(json!({"beatsPerMinute": 120})).unwrap();
        }
        let got = count_in(&song, frames(place));
        assert_eq!(got, (frames(from), frames(beat_one)), "{place}");
    }
}

#[test]
fn the_date_of_a_song() {
    let (first, made) = ("2026-12-03T20:00:00Z", "2026-12-04T20:00:00Z");
    for (song, want) in [
        (json!({}), None),
        (json!({"metadata": {"creationTimestamp": made}}), Some(made)),
        (
            json!({"metadata": {"creationTimestamp": made},
                "status": {"recordings": [{"startedAt": first}]}}),
            Some(first),
        ),
        // One without audio.
        (
            json!({"metadata": {"creationTimestamp": made}, "status": {"recordings": [{}]}}),
            Some(made),
        ),
    ] {
        let read: Song = from_value(song.clone()).unwrap();
        let want = want.map_or(Time::NEVER, |at| {
            Time::from(at.parse::<jiff::Timestamp>().unwrap())
        });
        assert_eq!(date(&read), want, "{song}");
    }
}

/// Returns the chords of a take, one for each 100 frames of the file from a place on. A dot is
/// silence, and a question mark a chord without a sure name.
fn heard(take: &str, input: &str, from: i64, names: &str) -> TakeChords {
    let chords: Vec<Value> = names
        .split(' ')
        .zip((from..).step_by(100))
        .filter(|(name, _)| *name != ".")
        .map(|(name, from)| json!({"name": name.trim_matches('?'), "from": from, "frames": 100}))
        .collect();
    from_value(json!({"take": take, "inputs": [input], "chords": chords})).unwrap()
}

/// Returns a song with a layer `guitar`, whose take is t1 at the frames from 1000 on, and a layer
/// `piano`, whose take is t2 at the frames from 5000 on, with the chords of both.
fn band() -> Song {
    let mut song = Song::default();
    song.spec.sample_rate = 100;
    song.spec.layers = from_value(json!([
        {"id": "guitar", "take": "t1"}, {"id": "piano", "take": "t2"},
    ]))
    .unwrap();
    song.spec.takes = from_value(json!([
        {"id": "t1", "layer": "guitar", "inputs": ["guitar"], "from": 1000, "frames": 400, "at": 0},
        {"id": "t2", "layer": "piano", "inputs": ["piano"], "from": 5000, "frames": 400, "at": 0},
    ]))
    .unwrap();
    song.status.chords = vec![
        heard("t1", "guitar", 1000, "Am F C G"),
        heard("t2", "piano", 5000, "Am7 F C G"),
    ];
    song
}

/// Plays 100 frames of the guitar again, and returns the song that has them in place of the old
/// ones.
fn played_over(at: i64) -> Song {
    let mut song = band();
    let take = json!({"id": "t3", "layer": "guitar", "inputs": ["guitar"], "over": "t1",
        "from": 9000, "frames": 100, "at": at});
    song.spec.takes.push(from_value(take).unwrap());
    song.spec.layers[0].take = "t3".into();
    song
}

/// The files of a take say where its chords are, so a chord stays with its sound whatever
/// becomes of the take. Nobody counts the chords of the vocals.
#[test]
fn the_chords_of_a_song() {
    const GUITAR: &str = "guitar: Am 0-100, F 100-200, C 200-300, G 300-400";
    const PIANO: &str = "piano: Am7 0-100, F 100-200, C 200-300, G 300-400";
    let with = |mut song: Song, change: fn(&mut Song)| {
        change(&mut song);
        song
    };
    for (name, song, want) in [
        ("the first layer has them", band(), GUITAR),
        (
            "a muted layer counts",
            with(band(), |song| song.spec.layers[0].muted = true),
            GUITAR,
        ),
        (
            "a deleted layer doesn't",
            with(band(), |song| song.spec.layers[0].deleted = true),
            PIANO,
        ),
        (
            "a layer without chords doesn't",
            with(band(), |song| song.status.chords[0].chords.clear()),
            PIANO,
        ),
        (
            "a layer that nobody has heard yet",
            with(band(), |song| drop(song.status.chords.remove(0))),
            PIANO,
        ),
        (
            "an input that isn't in the list doesn't",
            with(band(), |song| {
                song.spec.takes[0].inputs = vec!["vocal".into()];
                song.status.chords[0].inputs = vec!["vocal".into()];
            }),
            PIANO,
        ),
        (
            "a take from the count-in",
            with(band(), |song| song.spec.takes[0].at = -100),
            "guitar: Am -100-0, F 0-100, C 100-200, G 200-300",
        ),
        (
            "a shorter take",
            with(band(), |song| {
                (song.spec.takes[0].from, song.spec.takes[0].frames) = (1050, Some(200));
            }),
            "guitar: Am 0-50, F 50-150, C 150-200",
        ),
        (
            "silence, and a chord nobody knows",
            with(band(), |song| {
                song.status.chords[0] = heard("t1", "guitar", 1000, "Am . ? G");
            }),
            "guitar: Am 0-100, ? 200-300, G 300-400",
        ),
        (
            "a take over a stretch",
            with(played_over(150), |song| {
                song.status.chords.push(heard("t3", "guitar", 9000, "E"));
            }),
            "guitar: Am 0-100, F 100-150, E 150-250, C 250-300, G 300-400",
        ),
        (
            "a take over a stretch, not heard yet",
            played_over(150),
            "guitar: Am 0-100, F 100-150, ? 150-250, C 250-300, G 300-400",
        ),
        (
            "a chord that goes on in the next take",
            with(played_over(200), |song| {
                song.status.chords.push(heard("t3", "guitar", 9000, "F"));
            }),
            "guitar: Am 0-100, F 100-300, G 300-400",
        ),
        (
            "a take that somebody threw away",
            with(band(), |song| {
                song.spec.takes[0].thrown_away = true;
                song.spec.layers.truncate(1);
            }),
            "",
        ),
        (
            "another input than the one that was heard",
            with(band(), |song| {
                song.spec.takes[0].inputs = vec!["bass".into()]
            }),
            PIANO,
        ),
        (
            "one more input",
            with(band(), |song| {
                song.spec.takes[0].inputs = vec!["talkback".into(), "guitar".into()];
            }),
            GUITAR,
        ),
        (
            "nothing found",
            with(band(), |song| song.status.chords.clear()),
            "",
        ),
    ] {
        let counts = |inputs: &[String]| !inputs.iter().any(|name| name == "vocal");
        let got = chords(&song, counts, |_| false).map_or(String::new(), |(layer, chords)| {
            let said: Vec<String> = chords
                .iter()
                .map(|SongChord { name, at, end }| {
                    let name = if name.is_empty() { "?" } else { name };
                    format!("{name} {at}-{end}")
                })
                .collect();
            format!("{}: {}", layer.id, said.join(", "))
        });
        assert_eq!(got, want, "{name}");
    }
}
