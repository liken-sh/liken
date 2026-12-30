//! The pages of `page`: a song with its waves and its takes, the list of songs, and
//! the keys.

use image::RgbImage;
use serde_json::{Value, json};
use studio_screen::contract;
use studio_screen::look;
use studio_screen::song::{self, COUNT, Piece};
use studio_screen::stream::Heard;

use crate::live::cpu_time;
use crate::studio::{LAPTOP, RACK, Studio, example, examples, tracks};
use crate::{FROM, NUMBER, pixels};

fn read(name: &str) -> Value {
    serde_json::from_str(&example(name)).unwrap()
}

/// A level that moves like music. Each layer has another speed.
fn music(at: f64, layer: usize) -> f32 {
    let speed = 1.2 + 0.31 * (layer % 5) as f64;
    let beat = (at * speed).fract();
    let phrase = (at * 0.21 + layer as f64).sin();
    (-14. - 22. * beat * (0.6 + 0.4 * phrase) - 3. * phrase) as f32
}

/// The waves that the player sends for this line. The second layer begins later,
/// and all of them end at 47 seconds.
fn waves(line: &str) -> Vec<Heard> {
    let line = contract::read(line).unwrap();
    let requests = line.page.as_ref().map(song::wanted).unwrap_or_default();
    let piece = |(layer, request): (usize, song::Request)| {
        let seconds = request.step as f64 / f64::from(request.rate);
        let begins = if layer % 4 == 1 { 9.6 } else { 0. };
        let level = |i: usize| {
            let at = i as f64 * seconds;
            (at >= begins && at < 47.4).then(|| music(at, layer))
        };
        Heard::Wave(Piece {
            from: request.from,
            peaks: (0..COUNT).map(level).collect(),
            whole: true,
            request,
        })
    };
    requests.into_iter().enumerate().map(piece).collect()
}

/// A studio that heard the seconds before this example. The song runs up to its
/// position, and each input that somebody plays has music.
fn played(line: &Value) -> Studio {
    let mut studio = Studio::new(LAPTOP);
    let chart = line["page"]["chart"].clone();
    let runs = chart["runs"] == json!(true);
    let position = chart["position"].as_f64().unwrap_or_default();
    let rows = line["page"]["rows"].as_array().unwrap();
    let start = rows.iter().find_map(|row| row["takeFrom"].as_f64());
    let length = start.map_or(3., |start| position - start);
    let end = line["now"].as_f64().unwrap();
    let steps = (length * 20.).round() as i32;
    for step in (0..=steps).rev() {
        let ago = f64::from(step) / 20.;
        let mut line = line.clone();
        line["now"] = json!(end - ago * 1000.);
        if runs {
            line["page"]["chart"]["position"] = json!(position - ago);
        }
        for (i, track) in line["tracks"]
            .as_array_mut()
            .into_iter()
            .flatten()
            .enumerate()
        {
            if let Some(peak) = track["peak"].as_f64().filter(|peak| *peak > -40.) {
                let cents = -2. + 3. * (ago * 5.).sin();
                track["pitch"] = json!({"note": 57, "cents": cents, "hertz": 219.75});
                track["peak"] = json!(f64::from(music(ago, i)) + 14. + peak);
            }
        }
        let text = line.to_string();
        if step == steps {
            studio.replay(&text, None);
            for wave in waves(&text) {
                studio.hear(&wave);
            }
        } else {
            studio.replay(&text, None);
        }
    }
    studio
}

/// The rows of a song and the chart beside them.
const LABELS: [u32; 4] = [46, 452, 480, 466];
const CHART: [u32; 4] = [FROM, 452, 1860 - FROM, 466];

fn area(picture: &RgbImage, [x, y, width, height]: [u32; 4]) -> RgbImage {
    image::imageops::crop_imm(picture, x, y, width, height).to_image()
}

/// A take is green, a layer is slate, and sound that isn't in the song is an
/// outline.
#[test]
fn the_colors_of_a_song_say_what_is_saved_now() {
    for name in examples().iter().filter(|name| name.starts_with("page-")) {
        let line = read(name);
        let picture = played(&line).draw(&format!("live-{name}"));
        let page = &line["page"];
        let is_help = page["help"].is_array();
        let rows = page["rows"].as_array().unwrap();
        let has = |field: &str| !is_help && rows.iter().any(|row| !row[field].is_null());
        if page["name"] == json!("main") {
            continue;
        }
        let chart = area(&picture, CHART);
        let is_dim = rows
            .iter()
            .all(|row| row["wave"].is_null() || row["dim"] == json!(true));
        let slate = pixels(&chart, look::PLAYED) > 1500;
        assert_eq!(slate, has("wave") && !is_dim, "{name}");
        let is_saved = line["state"] == json!("recording");
        let green = pixels(&chart, look::SAVED) > 1500;
        assert_eq!(green, has("takeFrom") && is_saved, "{name}");
    }
}

/// The position of the chart, from the white line across the lowest row.
fn position(picture: &RgbImage) -> Option<u32> {
    let bright = |x: &u32| picture.get_pixel(*x, 900).0[1] > 200;
    (FROM..1860).find(bright)
}

/// `control` sends a line only when something changes.
#[test]
fn the_position_runs_on_between_two_lines() {
    let mut studio = played(&read("page-song-take"));
    let before = position(&studio.draw("runs")).unwrap();
    studio.wait(2);
    let after = position(&studio.draw("runs")).unwrap();
    // A minute has 1300 pixels.
    assert!((42..=45).contains(&(after - before)), "{before} to {after}");
}

/// A song can be open for hours, also while the room is being saved.
#[test]
fn a_page_of_a_song_that_stands_still_draws_nothing() {
    for name in [
        "page-song-between-takes",
        "page-song-new",
        "page-songs",
        "page-song-help",
    ] {
        let mut line = read(name);
        for track in line["tracks"].as_array_mut().unwrap() {
            track["peak"] = json!(-62.);
        }
        let mut studio = Studio::new(LAPTOP);
        studio.hear_until(&line.to_string(), 1);
        studio.frame();
        assert_eq!(studio.next_frame(), Some(5.), "{name}: only the silence");
    }
    let mut runs = read("page-song-listening");
    runs["page"]["chart"]["to"] = json!(960);
    let mut studio = Studio::new(LAPTOP);
    studio.hear_until(&runs.to_string(), 1);
    studio.frame();
    let next = studio.next_frame().unwrap();
    assert!((0.05..0.75).contains(&next), "a song of 16 minutes: {next}");
}

/// The hints and the rows are on their places on every page of a song, so a page
/// can't jump.
#[test]
fn a_fault_comes_before_the_hints_and_moves_no_row() {
    let picture = |message: Option<&str>| {
        let mut line = read("page-song-player-failed");
        match message {
            Some(message) => line["message"] = json!(message),
            None => drop(line.as_object_mut().unwrap().remove("message")),
        }
        let mut studio = Studio::new(LAPTOP);
        studio.hear_until(&line.to_string(), 1);
        studio.draw("fault")
    };
    let long = "The song can't be read, because the archive didn't answer. ".repeat(6);
    let quiet = picture(None);
    for message in ["The mixer is off", long.trim_end()] {
        let faulty = picture(Some(message));
        let above = [0, 0, 1920, 960];
        assert!(area(&quiet, above) == area(&faulty, above));
        let list = [1740, 985, 180, 60];
        assert!(area(&quiet, list) == area(&faulty, list), "the place of /");
        assert!(pixels(&faulty, look::amber()) > 200);
        let margin = area(&faulty, [0, 1060, 1920, 20]);
        assert!(margin.pixels().all(|pixel| pixel == margin.get_pixel(0, 0)));
    }
}

/// Somebody who plays over a layer hears the old one until there, and it comes
/// back when the take is thrown away.
#[test]
fn a_take_over_a_layer_leaves_it_pale_after_the_position() {
    let picture = played(&read("page-song-take-over")).draw("take-over");
    let line = read("page-song-take-over");
    let rows = line["page"]["rows"].as_array().unwrap();
    let row = rows
        .iter()
        .position(|row| !row["takeFrom"].is_null())
        .unwrap() as u32;
    let from = rows[row as usize]["takeFrom"].as_f64().unwrap();
    let to = line["page"]["chart"]["position"].as_f64().unwrap();
    let x = |at: f64| FROM + (at / 60. * 1300.) as u32;
    let part = |left: u32, right: u32| {
        let place = [left + 4, 452 + row * 42 + 2, right - left - 8, 38];
        let part = area(&picture, place);
        (pixels(&part, look::PLAYED), pixels(&part, look::SAVED))
    };
    let (slate, green) = part(x(0.), x(from));
    assert!(slate > 500 && green == 0, "before: {slate} {green}");
    let (slate, green) = part(x(from), x(to));
    assert!(slate < 20 && green > 100, "the take: {slate} {green}");
    let (slate, green) = part(x(to), x(46.));
    assert!(slate < 20 && green < 20, "after: {slate} {green}");
}

/// The lit row is always there, and the click stays.
#[test]
fn the_rows_scroll_to_the_lit_one() {
    let picture = |lit: usize| {
        let mut line = read("page-song-listening");
        let rows = line["page"]["rows"].as_array_mut().unwrap();
        let layer = rows[1].clone();
        for i in 0..14 {
            let mut layer = layer.clone();
            layer["name"] = json!(format!("double {i}"));
            rows.insert(15, layer);
        }
        for (i, row) in rows.iter_mut().enumerate() {
            row["lit"] = json!(i == lit);
        }
        let mut studio = Studio::new(LAPTOP);
        studio.hear_until(&line.to_string(), 1);
        studio.draw(&format!("scrolled-{lit}"))
    };
    let click = [46, 452, 1828, 28];
    let (first, last) = (picture(1), picture(29));
    assert!(area(&first, click) == area(&last, click));
    assert!(area(&first, LABELS) != area(&last, LABELS));
    for (picture, name) in [(&first, "first"), (&last, "last"), (&picture(12), "middle")] {
        assert!(
            pixels(
                picture,
                look::lit(look::background(studio_screen::studio::Status::Ready))
            ) > 20_000,
            "{name}"
        );
    }
}

/// The number of a count-in is where the tuner has its letter.
#[test]
fn a_count_in_has_a_large_number() {
    let place = [50, 220, 160, 180];
    let ink = |name: &str| {
        let picture = played(&read(name)).draw("count");
        let place = area(&picture, place);
        let ground = *place.get_pixel(0, 0);
        place.pixels().filter(|pixel| **pixel != ground).count()
    };
    for name in [
        "page-song-count-in",
        "page-song-count-in-from-a-section",
        "page-song-lead-in",
    ] {
        assert!(ink(name) > 2000, "{name}");
    }
    assert_eq!(ink("page-song-new"), 0);
}

/// `control` writes the state on the pages of a song, and the clock has its place.
#[test]
fn a_long_state_stays_clear_of_the_clock() {
    for state in ["Between takes", "Between the second takes"] {
        let mut line = read("page-song-between-takes");
        line["page"]["header"]["state"] = json!(state);
        let mut studio = Studio::new(LAPTOP);
        studio.hear_until(&line.to_string(), 1);
        let picture = studio.draw("state");
        let written = pixels(&area(&picture, [60, 20, 440, 60]), look::text());
        assert!(written > 1000, "{state}: {written}");
        let gap = area(&picture, [FROM - 28, 12, 26, 80]);
        let ground = gap.get_pixel(0, 0);
        assert!(gap.pixels().all(|pixel| pixel == ground), "{state}");
    }
}

/// A key, a badge or a lit row must not hide a name that was whole without them.
#[test]
fn an_input_with_a_key_and_a_badge_keeps_its_place() {
    let picture = |i: usize, row: Value| {
        let mut line = read("page-main-ready");
        for (field, value) in row.as_object().unwrap() {
            line["page"]["rows"][i][field] = value.clone();
        }
        let mut studio = Studio::new(LAPTOP);
        studio.hear_until(&line.to_string(), 1);
        studio.draw("input")
    };
    // The second one is the widest, with the numbers of two inputs after its name.
    for i in [1, 2] {
        let usual = picture(i, json!({}));
        let muted = picture(i, json!({"muted": true}));
        assert!(usual != muted);
        let top = 452 + 80 * i as u32;
        let other = |y, height| {
            let place = [0, y, 1920, height];
            assert!(area(&usual, place) == area(&muted, place), "{i}");
        };
        other(0, top);
        other(top + 80, 1000 - top);
        let name = [46, top, 322, 80];
        assert!(area(&usual, name) == area(&muted, name), "{i}");
    }
}

/// The columns of a label with ink in them, without the padding of its row.
fn ink(picture: &RgbImage, top: u32, height: u32) -> Vec<u32> {
    let row = area(picture, [50, top + 4, NUMBER - 50, height - 8]);
    let ground = i32::from(row.get_pixel(0, 0).0[1]);
    let ink =
        |x: &u32| (0..row.height()).any(|y| i32::from(row.get_pixel(*x, y).0[1]) > ground + 25);
    (0..row.width()).filter(ink).map(|x| x + 50).collect()
}

/// An input with two numbers and a badge has the widest label of the main page. The
/// badge must not look like a part of the numbers.
#[test]
fn the_numbers_of_a_muted_pair_stand_clear_of_its_badge() {
    let draw = |muted: bool| {
        let mut line = read("page-main-recording");
        let row = &mut line["page"]["rows"][2];
        assert_eq!(row["name"], json!("overhead"));
        assert_eq!(row["print"], json!(["in 3·4"]));
        row["muted"] = json!(muted);
        let mut studio = Studio::new(LAPTOP);
        studio.hear_until(&line.to_string(), 1);
        ink(&studio.draw("muted-pair"), 612, 80)
    };
    let (usual, muted) = (draw(false), draw(true));
    let badge = *muted.iter().find(|x| !usual.contains(x)).expect("a badge");
    let numbers = *usual.iter().rfind(|x| **x < badge).unwrap();
    assert!(numbers > 300, "the numbers end at {numbers}");
    assert!(badge - numbers >= 40, "{numbers} to {badge}");
}

/// A sound with a long name has its channel and also its place in the synthesizer.
#[test]
fn a_sound_with_a_long_name_has_its_channel_and_its_place() {
    let mut line = read("ready-play-along-starting");
    let mut draw = |bank: &str| {
        let part = &mut line["instruments"][0]["parts"][0];
        assert_eq!(part["patch"], json!("Slow Copper Pad"));
        part["bank"] = json!(bank);
        let mut studio = Studio::new(LAPTOP);
        studio.hear_until(&line.to_string(), 1);
        ink(&studio.draw("long-sound"), 888, 40)
    };
    let whole = *draw("PR-C 47").last().unwrap();
    let channel = *draw("").last().unwrap();
    assert!(channel + 60 < whole, "{channel} to {whole}");
    assert!(whole + 20 < NUMBER, "it ends at {whole}");
}

/// The rows of the main page for all inputs of this line, as `control` makes them.
/// Every second one is muted, and the third one is lit.
fn keyed(mut line: Value, solos: bool) -> Value {
    let tracks = line["tracks"].as_array().unwrap();
    let names: Vec<&str> = tracks.iter().map(|t| t["name"].as_str().unwrap()).collect();
    let mut rows: Vec<Value> = Vec::new();
    for name in names {
        let base = name.trim_end_matches("-left").trim_end_matches("-right");
        if let Some(row) = rows.iter_mut().find(|row| row["name"] == json!(base)) {
            row["tracks"].as_array_mut().unwrap().push(json!(name));
            continue;
        }
        let i = rows.len();
        let digit = (i + 1) % 10;
        let shift = if i > 9 { "⇧" } else { "" };
        rows.push(json!({
            "kind": "input", "name": base, "tracks": [name], "cap": format!("{shift}{digit}"),
            "muted": i % 2 == 1, "soloed": solos && i % 3 == 1, "lit": i == 2,
            "print": [format!("in {}", i + 1)],
        }));
    }
    let foot = read("page-main-ready")["page"]["foot"].clone();
    line["page"] = json!({"name": "main", "rows": rows, "foot": foot});
    line
}

/// The keys and the badges of a large studio, with an instrument and a song.
#[test]
fn a_crowded_main_page_has_a_key_for_each_input() {
    let crowded: Value =
        serde_json::from_str(&tracks("recording", 30, |i| -20. - i as f64)).unwrap();
    for (name, line, solos) in [
        ("keys-30", crowded, true),
        ("keys-song", read("ready-play-along"), false),
        ("keys-unsaved", read("ready-older-failed"), false),
    ] {
        let line = keyed(line, solos).to_string();
        for (surface, prefix) in [(LAPTOP, ""), (RACK, "rack-"), ((800, 1280), "portrait-")] {
            let mut studio = Studio::new(surface);
            studio.hear_until(&line, 2);
            let picture = studio.draw(&format!("{prefix}{name}"));
            let edge = picture.width() - 1;
            assert_eq!(
                picture.get_pixel(0, 0),
                picture.get_pixel(edge, 0),
                "{name}"
            );
        }
    }
}

/// The largest page of a song that moves: a take over fourteen layers. The studio's
/// computer can be old, and it also has the recorder to run.
#[test]
fn a_frame_of_a_take_over_fourteen_layers() {
    let mut line = read("page-song-listening");
    let take = read("page-song-take");
    for field in ["state", "session", "tracks"] {
        line[field] = take[field].clone();
    }
    line["page"]["taking"] = json!(true);
    let new = line["page"]["rows"]
        .as_array_mut()
        .unwrap()
        .last_mut()
        .unwrap();
    new["tracks"] = json!(["guitar"]);
    new["takeFrom"] = json!(0);
    let mut studio = played(&line);
    studio.draw("take-over-fourteen-layers");
    let mut elapsed = std::time::Duration::ZERO;
    for frame in 1..=40 {
        let ahead = f64::from(frame) / 20.;
        let mut next = line.clone();
        next["now"] = json!(line["now"].as_f64().unwrap() + ahead * 1000.);
        let position = line["page"]["chart"]["position"].as_f64().unwrap();
        next["page"]["chart"]["position"] = json!(position + ahead);
        next["tracks"][0]["peak"] = json!(-12. - f64::from(frame % 9));
        studio.replay(&next.to_string(), None);
        let start = cpu_time();
        studio.frame();
        elapsed += cpu_time() - start;
    }
    eprintln!(
        "a take over 14 layers, CPU time per frame: {:?}",
        elapsed / 40
    );
}
