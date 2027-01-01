//! The tuner: a trumpet melody that ends in a long note, which drifts sharp
//! with a vibrato, and a guitar string that is tuned from 30 cents flat.

use image::{Rgb, RgbImage};
use serde_json::{Value, json};
use studio_screen::look;

use crate::Kind::{Amber, Red};
use crate::studio::{LAPTOP, RACK, Studio, example};
use crate::{Edge, FROM, NUMBER, edge, melody, pixels, song};

/// A studio that heard an example until this millisecond of its clock.
fn playing(surface: (u32, u32), name: &str, until: f64) -> Studio {
    let (lines, overview) = song::example(name);
    let mut studio = Studio::new(surface);
    let stream = melody::until(&melody::play(name, &lines), until);
    studio.replay(&stream, overview.as_deref());
    studio
}

/// How many pixels of this part are lighter than half of all greys.
fn light(picture: &RgbImage, x: std::ops::Range<u32>, y: std::ops::Range<u32>) -> usize {
    x.flat_map(|x| y.clone().map(move |y| (x, y)))
        .filter(|(x, y)| picture.get_pixel(*x, *y).0.iter().any(|value| *value > 128))
        .count()
}

type Part = (std::ops::Range<u32>, std::ops::Range<u32>);

fn part(picture: &RgbImage, (x, y): Part) -> impl Iterator<Item = &Rgb<u8>> {
    x.flat_map(move |x| y.clone().map(move |y| picture.get_pixel(x, y)))
}

/// How much red the reddest pixel of a part has over its blue, and how much
/// blue the bluest one has over its red.
fn lean(picture: &RgbImage, of: Part) -> [i32; 2] {
    let reds = part(picture, of).map(|pixel| i32::from(pixel.0[0]) - i32::from(pixel.0[2]));
    let reds: Vec<i32> = reds.collect();
    [*reds.iter().max().unwrap(), -reds.iter().min().unwrap()]
}

/// The letter with its octave, the trace of the last two seconds, the whole
/// chart, and the bar with the level.
const LETTER: Part = (46..262, 195..407);
const TRACE: Part = (1660..1860, 160..440);
const CHART: Part = (FROM..1860, 104..450);
const BAR: Part = (46..NUMBER, 419..425);

#[test]
fn a_trumpet_has_its_pitch_on_ready_and_during_a_session() {
    for (name, until, picture, want) in [
        ("flowing-trumpet", 20_000., "flowing-trumpet", Edge::None),
        (
            "recording-trumpet",
            30_200.,
            "recording-trumpet-melody",
            Edge::Closed(Red),
        ),
        (
            "recording-trumpet",
            36_000.,
            "recording-trumpet",
            Edge::Closed(Red),
        ),
    ] {
        let picture = playing(LAPTOP, name, until).draw(picture);
        assert_eq!(edge(&picture), want, "{name}");
        assert!(
            light(&picture, LETTER.0, LETTER.1) > 1000,
            "{name}: the note"
        );
        assert!(light(&picture, TRACE.0, TRACE.1) > 100, "{name}: the trace");
    }
}

#[test]
fn a_flat_note_is_red_a_sharp_one_blue_and_one_in_tune_white() {
    let look = |example: &str, until: f64, name: &str| {
        let picture = playing(LAPTOP, example, until).draw(name);
        // The number and the words are white with every note.
        let words = lean(&picture, (300..NUMBER, 300..400));
        assert!(words.iter().all(|lean| *lean < 20), "{name}: {words:?}");
        let now = (1840..1860, CHART.1);
        [LETTER, now].map(|part| lean(&picture, part))
    };
    let flat = look("flowing-guitar", 5_500., "guitar-flat");
    let sharp = look("recording-trumpet", 36_000., "trumpet-sharp");
    let tuned = look("flowing-guitar", 12_400., "guitar-in-tune");

    for [red, blue] in flat {
        assert!(red > 80 && blue < 20, "{flat:?}");
    }
    for [red, blue] in sharp {
        assert!(red < 20 && blue > 80, "{sharp:?}");
    }
    for [red, blue] in tuned {
        assert!(red < 20 && blue < 20, "{tuned:?}");
    }
}

/// The start of a glide keeps its color while its end is white.
#[test]
fn a_trace_has_the_color_of_each_place() {
    let picture = playing(LAPTOP, "flowing-guitar", 12_400.).draw("guitar-glide");
    let at = |now: u32| {
        let x = 1860 - (12_400 - now) / 10;
        lean(&picture, (x - 10..x, CHART.1))[0]
    };
    let reds = [6_700, 7_600, 9_800].map(at);
    assert!(reds[0] > reds[1] + 20 && reds[1] > reds[2] + 20, "{reds:?}");
    assert!(reds[2] < 20, "{reds:?}");
}

fn line(now: u32, state: &str, peak: f64, pitch: Option<(u8, f64)>) -> String {
    let mut line = json!({
        "now": now, "state": state, "live": true,
        "tracks": [{"name": "horn", "number": 1, "peak": peak}],
        "tuner": {"state": "listening", "reference": 440},
    });
    if let Some((note, cents)) = pitch {
        line["tracks"][0]["pitch"] = json!({"note": note, "cents": cents});
    }
    if state == "recording" {
        line["session"] = json!({"name": "evening", "seconds": f64::from(now) / 1000.});
    }
    line.to_string()
}

/// The runs of columns with ink in a part of a picture, as their edges.
fn runs(picture: &RgbImage, (x, y): Part) -> Vec<(u32, u32)> {
    let mut runs: Vec<(u32, u32)> = Vec::new();
    for x in x.filter(|x| light(picture, *x..*x + 1, y.clone()) > 0) {
        match runs.last_mut() {
            Some((_, end)) if *end == x => *end = x + 1,
            _ => runs.push((x, x + 1)),
        }
    }
    runs
}

/// The letters have different widths, and somebody reads the octave from across
/// the room.
#[test]
fn the_octave_and_the_accidental_stand_clear_of_every_letter() {
    const BASE: u32 = 391;
    let [low, high] = [BASE - 48..BASE + 2, BASE - 156..BASE - 60];
    for (key, accidental) in [
        (60, false),
        (61, true),
        (62, false),
        (63, true),
        (64, false),
        (65, false),
        (66, true),
        (67, false),
        (68, true),
        (69, false),
        (70, true),
        (71, false),
    ] {
        let mut studio = Studio::new(LAPTOP);
        for step in 0..20 {
            let line = line(1000 + step * 50, "ready", -12., Some((key, 0.)));
            studio.replay(&line, None);
        }
        let picture = studio.draw(&format!("letter-{key}"));
        let is_clear = |part: &std::ops::Range<u32>| {
            let runs = runs(&picture, (46..300, part.clone()));
            let [.., letter, sign] = runs[..] else {
                panic!("{key}: {runs:?}");
            };
            let wide = sign.1 - sign.0;
            assert!((12..36).contains(&wide), "{key}: {runs:?}");
            assert!(sign.0 - letter.1 >= 6, "{key}: {runs:?}");
        };
        is_clear(&low);
        if accidental {
            is_clear(&high);
        }
        // The letter stands on the line of the words beside it.
        assert_eq!(light(&picture, 46..300, BASE + 5..BASE + 20), 0, "{key}");
        assert!(light(&picture, 46..300, BASE - 5..BASE) > 20, "{key}");
    }
}

/// The stem of a flat is as high as the letter before it.
#[test]
fn a_flat_ends_at_the_top_of_its_letter() {
    let mut studio = Studio::new(LAPTOP);
    for step in 0..20 {
        let line = line(1000 + step * 50, "ready", -12., Some((68, 0.)));
        studio.replay(&line, None);
    }
    let picture = studio.draw("flat-top");
    let runs = runs(&picture, (46..300, 200..320));
    let [letter, flat] = runs[..] else {
        panic!("{runs:?}");
    };
    let top = |(from, to)| {
        let is_lit = |y: &u32| light(&picture, from..to, *y..*y + 1) > 0;
        (200..320).find(is_lit).unwrap()
    };
    assert!(top(letter).abs_diff(top(flat)) <= 1, "{runs:?}");
}

#[test]
fn a_run_of_short_notes_does_not_flash() {
    let mut studio = Studio::new(LAPTOP);
    for step in 0..40 {
        studio.replay(&line(1000 + step * 50, "ready", -12., Some((60, 0.))), None);
    }
    // Five notes in a second, and each is far off.
    for step in 0..32 {
        let key = 62 + 2 * (step / 4 % 4) as u8;
        let cents = if step / 4 % 2 == 0 { -30. } else { 30. };
        studio.replay(
            &line(3000 + step * 50, "ready", -12., Some((key, cents))),
            None,
        );
        let picture = studio.draw("fast-run");
        assert!(light(&picture, LETTER.0, LETTER.1) > 1000, "{step}");
        for part in [LETTER, CHART] {
            let lean = lean(&picture, part);
            assert!(lean.iter().all(|lean| *lean < 25), "{step}: {lean:?}");
        }
    }
}

#[test]
fn the_line_of_an_old_note_is_gone_after_a_second_and_a_half() {
    let mut studio = Studio::new(LAPTOP);
    studio.replay(&line(1000, "ready", -74., None), None);
    let empty = studio.draw("chart-empty");
    for step in 1..40 {
        studio.replay(
            &line(1000 + step * 50, "ready", -12., Some((60, 12.))),
            None,
        );
    }
    let mut drawn = |now: u32| {
        studio.replay(&line(now, "ready", -74., None), None);
        let picture = studio.draw(&format!("chart-{now}"));
        let pixels = part(&picture, CHART).zip(part(&empty, CHART));
        pixels.filter(|(one, other)| one != other).count()
    };
    assert!(drawn(3000) > 500, "it just ended");
    assert!(drawn(3900) > 500, "it fades");
    assert_eq!(drawn(4550), 0, "it is gone");
}

/// Where a color of the bar ends, from its left edge.
fn end(picture: &RgbImage, color: iced_winit::core::Color) -> u32 {
    let [r, g, b, _] = color.into_rgba8();
    let near = |x: &u32| {
        let pixel = picture.get_pixel(*x, 421).0;
        let mut channels = pixel.iter().zip([r, g, b]);
        channels.all(|(one, other)| one.abs_diff(other) < 3)
    };
    BAR.0.filter(near).max().map_or(0, |x| x + 1 - BAR.0.start)
}

/// A line on the page of the songs. The bar is on the pages that have no row for the
/// input of the player.
fn on_the_songs(line: &str) -> String {
    let mut line: Value = serde_json::from_str(line).unwrap();
    line["page"] = json!({"name": "songs", "rows": [], "foot": []});
    line.to_string()
}

#[test]
fn the_bar_shows_the_level_and_whether_it_is_saved() {
    let mut ends = Vec::new();
    for state in ["ready", "recording"] {
        let mut studio = Studio::new(LAPTOP);
        let mut draw = |from: u32, peak: f64, pitch: Option<(u8, f64)>| {
            for step in 0..20 {
                let line = line(from + step * 50, state, peak, pitch);
                studio.replay(&on_the_songs(&line), None);
            }
            studio.draw(&format!("bar-{state}-{from}"))
        };
        let note = Some((60, 0.));
        for (from, peak) in [(1000, -20.), (2000, -3.), (4000, -30.)] {
            let picture = draw(from, peak, note);
            let fill = *picture.get_pixel(BAR.0.start + 20, 421);
            let [r, g, b, _] = look::SAVED.into_rgba8();
            assert_eq!(fill == Rgb([r, g, b]), state == "recording", "{peak}");
            // The tick is at the end of a steady level, and behind a fall.
            let tick = end(&picture, look::text());
            let filled = (BAR.0)
                .filter(|x| *picture.get_pixel(*x, 421) == fill)
                .count() as u32;
            ends.push((filled, tick));
        }
        let quiet = draw(9000, -74., None);
        assert_eq!(
            end(&quiet, look::RULE),
            NUMBER - 46,
            "only the track is left"
        );
        assert!(part(&quiet, BAR).all(|pixel| pixel == quiet.get_pixel(60, 421)));
    }
    // The scale has -20 dBFS at the half of the bar.
    let middle = (NUMBER - 46) / 2;
    assert_eq!(ends[..3], ends[3..]);
    let [(half, half_tick), (loud, loud_tick), (fell, highest)] = ends[..3] else {
        panic!("{ends:?}");
    };
    assert_eq!((half + 4, half_tick), (middle, middle));
    assert!(loud > 415 && loud_tick == loud + 4, "{ends:?}");
    assert!(fell < 153 && highest > fell + 100, "{ends:?}");
}

/// A session that stopped saves nothing more, also of a sound that falls.
#[test]
fn the_bar_is_green_only_while_its_sound_is_saved() {
    let mut studio = Studio::new(LAPTOP);
    for step in 0..20 {
        let line = line(1000 + step * 50, "recording", -12., Some((60, 0.)));
        studio.replay(&on_the_songs(&line), None);
    }
    assert!(pixels(&studio.draw("bar-saved"), look::SAVED) > 1000);
    let mut stopping: Value = serde_json::from_str(&line(2000, "stopping", 0., None)).unwrap();
    stopping["session"] = json!({"name": "evening", "seconds": 1});
    stopping["tracks"][0]
        .as_object_mut()
        .unwrap()
        .remove("peak");
    studio.replay(&on_the_songs(&stopping.to_string()), None);
    let picture = studio.draw("bar-stopping");
    let [r, g, b, _] = look::SAVED.into_rgba8();
    assert!(part(&picture, BAR).all(|pixel| pixel.0 != [r, g, b]));
    let track = picture.get_pixel(BAR.0.end - 2, 421);
    assert_ne!(
        picture.get_pixel(BAR.0.start + 2, 421),
        track,
        "it still falls"
    );
}

/// The reading dims when its note is over, and leaves before the trace does.
#[test]
fn a_reading_fades_and_leaves() {
    let mut studio = playing(LAPTOP, "flowing-guitar", 12_400.);
    let silent = |now: u32| {
        format!(
            r#"{{"now":{now},"state":"ready","live":true,"tracks":[{{"name":"guitar","number":5,"peak":-81}}],"tuner":{{"state":"listening","reference":440}}}}"#
        )
    };
    let mut look = |now: Option<u32>, name: &str| {
        now.into_iter()
            .for_each(|now| studio.replay(&silent(now), None));
        let picture = studio.draw(name);
        let brightest = (LETTER.0)
            .flat_map(|x| (LETTER.1).map(move |y| (x, y)))
            .map(|(x, y)| picture.get_pixel(x, y).0[0])
            .max();
        (brightest, light(&picture, LAST.0, LAST.1) > 100)
    };
    let sounding = look(None, "guitar-ends");
    let (over, gone) = (
        look(Some(14_400), "guitar-over"),
        look(Some(15_600), "guitar-gone"),
    );
    assert!(sounding.0 > over.0 && over.0 > gone.0);
    assert_eq!([sounding.1, over.1, gone.1], [false, true, false], "last");
}

#[test]
fn other_surfaces_have_the_pitch() {
    for (surface, name) in [
        (RACK, "rack-trumpet"),
        ((800, 1280), "portrait-trumpet"),
        ((3840, 2160), "large-trumpet"),
    ] {
        let picture = playing(surface, "recording-trumpet", 36_000.).draw(name);
        assert_eq!(edge(&picture), Edge::Closed(Red), "{name}");
    }
}

/// The tuner has its place whether or not there is a pitch, so no other part
/// of the page changes with it.
#[test]
fn a_pitch_moves_nothing_else() {
    for (example, tuner) in [("recording-crowded", 104..284), ("recording-rig", 104..450)] {
        let (lines, overview) = song::example(example);
        let picture = |lines: &str, name: &str| {
            let mut studio = Studio::new(LAPTOP);
            studio.replay(lines, overview.as_deref());
            studio.draw(name)
        };
        let sings = r#""pitch":{"note":66,"cents":-14.2},"name":"vocal""#;
        let with = lines.replace(r#""name":"vocal""#, sings);
        let (with, without) = (
            picture(&with, &format!("{example}-pitch")),
            picture(&lines, example),
        );
        let changed: Vec<_> = with
            .enumerate_pixels()
            .filter(|(x, y, pixel)| *pixel != without.get_pixel(*x, *y))
            .map(|(x, y, _)| (x, y))
            .collect();
        assert!(changed.len() > 5_000, "{example}");
        let moved = changed.iter().find(|(_, y)| !tuner.contains(y));
        assert_eq!(moved, None, "{example}");
    }
}

#[test]
fn a_tuner_that_cannot_listen_has_one_quiet_line() {
    let picture = |name: &str| {
        let mut studio = Studio::new(LAPTOP);
        studio.hear_until(&example(name), 1);
        studio.draw(name)
    };
    let (starting, failed) = (
        picture("ready-tuner-starting"),
        picture("ready-tuner-failed"),
    );
    let heading = |picture: &RgbImage| picture.as_raw()[..1920 * 3 * 150].to_vec();
    assert!(heading(&starting) == heading(&failed));
    let foot: Part = (60..1856, 735..1060);
    let ground = |pixel: &&Rgb<u8>| *pixel == starting.get_pixel(60, 1060);
    assert!(part(&starting, foot.clone()).all(|pixel| ground(&pixel)));
    let sentence = part(&failed, foot).filter(|pixel| !ground(pixel));
    assert!(sentence.count() > 1000);
}

#[test]
fn a_player_without_a_level_has_a_pitch() {
    let mut studio = Studio::new(LAPTOP);
    let lines: Vec<String> = (0..60)
        .map(|line| {
            format!(
                r#"{{"now":{},"state":"ready","tracks":[{{"name":"kick","number":1}},{{"name":"violin","number":2,"pitch":{{"note":76,"cents":-6.2}}}}],"tuner":{{"state":"listening","reference":442.5}}}}"#,
                1000 + line * 50
            )
        })
        .collect();
    studio.replay(&lines.join("\n"), None);
    let picture = studio.draw("violin-without-levels");
    assert!(light(&picture, TRACE.0, TRACE.1) > 500);
}

/// The trumpet of `recording-trumpet` at 35 s, after a change to each line.
fn changed(name: &str, change: impl Fn(&mut Value, f64)) -> RgbImage {
    let (lines, overview) = song::example("recording-trumpet");
    let stream = melody::until(&melody::play("recording-trumpet", &lines), 35_000.);
    let stream: Vec<String> = stream
        .lines()
        .map(|line| {
            let mut line: Value = serde_json::from_str(line).unwrap();
            let now = line["now"].as_f64().unwrap();
            change(&mut line, now);
            line.to_string()
        })
        .collect();
    let mut studio = Studio::new(LAPTOP);
    studio.replay(&stream.join("\n"), overview.as_deref());
    studio.draw(name)
}

#[test]
fn the_tuner_has_its_place_in_every_state() {
    let state = |state: &'static str, from: f64| {
        move |line: &mut Value, now: f64| {
            if now > from {
                line["state"] = json!(state);
                line["session"]["seconds"] = json!((from - 22_000.) / 1000. + 2518.);
            }
        }
    };
    let starting = |line: &mut Value, _: f64| {
        line["state"] = json!("starting");
        line["session"] = json!({"name": "evening", "seconds": 0});
    };
    let warning = |line: &mut Value, _: f64| {
        line["message"] = json!("The disk has room for 20 more minutes of this session");
        line["session"]["free_seconds"] = json!(1230);
    };
    for (picture, want) in [
        (changed("trumpet-starting", starting), Edge::None),
        (
            changed("trumpet-stopping", state("stopping", 33_500.)),
            Edge::Dashed(Red),
        ),
        (
            changed("trumpet-interrupted", state("interrupted", 30_300.)),
            Edge::Top(Amber),
        ),
        (changed("trumpet-warning", warning), Edge::Closed(Red)),
    ] {
        assert_eq!(edge(&picture), want);
        assert!(light(&picture, LETTER.0, LETTER.1) > 1000, "{want:?}");
    }
}

/// Three people play or one of them alone. The loudest one has the only place,
/// and nothing about it tells how many there are.
#[test]
fn a_note_looks_the_same_alone_and_with_others() {
    let picture = |name: &str, others: bool| {
        changed(name, |line: &mut Value, now: f64| {
            for (track, key, off) in [(4, 40, -8.), (2, 64, 6.)] {
                let note = key + 2 * ((now / 1700.) as u8 % 3);
                line["tracks"][track]["pitch"] = json!({"note": note, "cents": off});
                line["tracks"][track]["peak"] = json!(-20);
            }
            for track in line["tracks"].as_array_mut().unwrap() {
                if !others && track["name"] != "trumpet" {
                    track["peak"] = json!(-90);
                    track.as_object_mut().unwrap().remove("pitch");
                }
            }
        })
    };
    let (alone, others) = (picture("one-player", false), picture("three-players", true));
    assert!(light(&others, LETTER.0, LETTER.1) > 1000);
    let tuner: Part = (46..1860, 104..450);
    assert!(part(&alone, tuner.clone()).eq(part(&others, tuner)));
}

/// Nothing of a tuner is on the page of a `Recorder` that has none, and all of
/// its place is there while it starts.
#[test]
fn only_a_recorder_with_a_tuner_has_a_chart() {
    let ground = |name: &str| {
        let mut studio = Studio::new(LAPTOP);
        studio.hear_until(&example(name), 1);
        let picture = studio.draw(name);
        // Below it are the times of the rows.
        let whole: Part = (46..1860, 104..425);
        part(&picture, whole).all(|pixel| pixel == picture.get_pixel(46, 104))
    };
    assert!(ground("ready"));
    assert!(ground("starting"));
    assert!(!ground("ready-tuner-starting"));
    assert!(!ground("ready-tuner-failed"));
}

#[test]
fn a_session_that_is_not_saved_stays_on_the_page_of_a_player() {
    let unsaved: Value = serde_json::from_str(&example("ready-both-unsaved")).unwrap();
    let (lines, _) = song::example("flowing-guitar");
    let stream = melody::until(&melody::play("flowing-guitar", &lines), 12_400.);
    let stream: Vec<String> = stream
        .lines()
        .map(|line| {
            let mut line: Value = serde_json::from_str(line).unwrap();
            line["last"] = unsaved["last"].clone();
            line["unsaved"] = unsaved["unsaved"].clone();
            line.to_string()
        })
        .collect();
    let mut studio = Studio::new(LAPTOP);
    studio.replay(&stream.join("\n"), None);
    let picture = studio.draw("guitar-unsaved-session");
    assert!(light(&picture, LETTER.0, LETTER.1) > 1000);
    assert!(light(&picture, 1000..1640, 16..80) > 5000, "the tile");
    assert!(light(&picture, 60..1400, 690..1060) > 1000, "the sentence");
}

/// Lines at 20 Hz of a guitar that is this far off, from this second on.
/// `None` is a line without a pitch.
fn plays(studio: &mut Studio, from: u32, lines: u32, cents: Option<f64>) {
    for step in 0..lines {
        let pitch = cents.map(|cents| (60, cents));
        studio.replay(&line(from + step * 50, "ready", -12., pitch), None);
    }
}

/// The place of the word `last`.
const LAST: Part = (460..NUMBER, 120..150);

#[test]
fn a_note_that_is_plucked_again_keeps_its_color() {
    let mut studio = Studio::new(LAPTOP);
    plays(&mut studio, 1000, 30, Some(-20.));
    let before = lean(&studio.draw("plucked-once"), LETTER);
    plays(&mut studio, 2500, 5, None);
    for from in [2750, 2900, 3050, 3300] {
        plays(&mut studio, from, 1, Some(-20.));
        let again = lean(&studio.draw(&format!("plucked-again-{from}")), LETTER);
        assert_eq!(again, before, "at {from}");
    }
}

#[test]
fn a_moment_without_a_pitch_does_not_dim_the_reading() {
    let mut studio = Studio::new(LAPTOP);
    plays(&mut studio, 1000, 30, Some(-20.));
    let sounding = studio.draw("dropout-before");
    plays(&mut studio, 2500, 3, None);
    let hole = studio.draw("dropout");
    for area in [LETTER, LAST, (300..NUMBER, 300..400)] {
        assert!(part(&sounding, area.clone()).eq(part(&hole, area)));
    }
    plays(&mut studio, 2650, 2, None);
    let over = studio.draw("dropout-over");
    assert!(light(&over, LAST.0, LAST.1) > 100, "the note is over");
}

#[test]
fn a_fading_trace_is_never_darker_than_the_chart() {
    for (cents, name) in [(0., "tuned"), (-20., "flat"), (20., "sharp")] {
        let mut studio = Studio::new(LAPTOP);
        plays(&mut studio, 1000, 1, None);
        let empty = studio.draw("chart-empty");
        plays(&mut studio, 1050, 30, Some(cents));
        for now in [2550, 3300, 3700, 3900] {
            plays(&mut studio, now, 1, None);
            let faded = studio.draw(&format!("fade-{name}-{now}"));
            let sum = |pixel: &Rgb<u8>| pixel.0.iter().map(|value| u32::from(*value)).sum::<u32>();
            let pixels = part(&faded, CHART).zip(part(&empty, CHART));
            let darker = pixels.filter(|(one, other)| sum(one) + 3 < sum(other));
            assert_eq!(darker.count(), 0, "{name} at {now}");
        }
    }
}
