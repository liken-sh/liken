//! Draws the examples of the contract in `testdata/` offscreen, and checks
//! the pictures. Set `STUDIO_SCREEN_PICTURES` to a directory to keep them
//! as PNG files.
//!
//! The tests need a Vulkan device and no compositor. Mesa's lavapipe is
//! enough.

mod chords;
mod clock;
mod dark;
mod live;
mod melody;
mod names;
mod older;
mod page;
mod pitch;
mod play_along;
mod song;
mod studio;

use image::Rgb;
use studio::{LAPTOP, RACK, Studio, example, tracks};
use studio_screen::look;

/// The right edge of the levels, and the start of the time axis, on a page whose
/// rows are all below each other.
const NUMBER: u32 = 538;
const FROM: u32 = 560;

/// What the edge of the surface looks like.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
enum Edge {
    None,
    Closed(Kind),
    Dashed(Kind),
    /// Only the top has a color, which is no frame.
    Top(Kind),
}

fn edge(picture: &image::RgbImage) -> Edge {
    let (width, height) = picture.dimensions();
    let color = kind(*picture.get_pixel(1, 1));
    let has = |(x, y): (u32, u32)| kind(*picture.get_pixel(x, y)) == color;
    let top = (0..width).all(|x| has((x, 1)));
    let bottom = (0..width).all(|x| has((x, height - 2)));
    let sides = (0..height).all(|y| has((1, y)) && has((width - 2, y)));
    match (top, bottom && sides) {
        _ if color == Kind::Ground => Edge::None,
        (true, true) => Edge::Closed(color),
        (true, false) => Edge::Top(color),
        (false, _) => Edge::Dashed(color),
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
enum Kind {
    Ground,
    Red,
    Amber,
}

fn kind(pixel: Rgb<u8>) -> Kind {
    let near = |color: iced_winit::core::Color| {
        let [r, g, b, _] = color.into_rgba8();
        pixel
            .0
            .iter()
            .zip([r, g, b])
            .all(|(one, other)| one.abs_diff(other) < 8)
    };
    match () {
        () if near(look::RED) => Kind::Red,
        () if near(look::amber()) => Kind::Amber,
        () => Kind::Ground,
    }
}

fn count(picture: &image::RgbImage, want: Kind) -> usize {
    picture
        .pixels()
        .filter(|pixel| kind(**pixel) == want)
        .count()
}

#[test]
fn only_a_session_that_is_saved_has_a_closed_frame() {
    let cases = [
        ("ready", Edge::None),
        ("ready-first-use", Edge::None),
        ("ready-saving", Edge::None),
        ("ready-failed", Edge::None),
        ("ready-key-failed", Edge::None),
        ("ready-no-studio", Edge::None),
        ("ready-mixer-off", Edge::None),
        ("ready-retrying", Edge::None),
        ("ready-empty", Edge::None),
        ("ready-older-failed", Edge::None),
        ("ready-both-unsaved", Edge::None),
        ("ready-dark", Edge::None),
        ("starting", Edge::None),
        ("recording", Edge::Closed(Kind::Red)),
        ("recording-warning", Edge::Closed(Kind::Red)),
        ("interrupted", Edge::Top(Kind::Amber)),
        ("stopping", Edge::Dashed(Kind::Red)),
        ("unknown-during-session", Edge::Dashed(Kind::Amber)),
        ("unknown-idle", Edge::Dashed(Kind::Amber)),
        ("ready-tuner-starting", Edge::None),
        ("ready-tuner-failed", Edge::None),
        ("ready-tuner-chord", Edge::None),
        ("ready-tuner-pitch", Edge::None),
        ("recording-tuner-pitch", Edge::Closed(Kind::Red)),
        ("ready-play-along", Edge::None),
        ("ready-play-along-loading", Edge::None),
        ("ready-play-along-silent", Edge::None),
        ("ready-play-along-starting", Edge::None),
        ("ready-play-along-late", Edge::None),
        ("ready-play-along-failed", Edge::None),
        ("recording-play-along", Edge::Closed(Kind::Red)),
        ("page-main-clock-bass-help", Edge::None),
        ("page-main-clock-cant-start", Edge::None),
        ("page-main-clock-count-in", Edge::None),
        ("page-main-clock-crowded", Edge::None),
        ("page-main-clock-help", Edge::None),
        ("page-main-clock-help-pads", Edge::None),
        ("page-main-clock-last-bar", Edge::None),
        ("page-main-clock-loop", Edge::None),
        ("page-main-clock-loop-32", Edge::None),
        ("page-main-clock-loop-8", Edge::None),
        ("page-main-clock-loop-help", Edge::None),
        ("page-main-clock-loop-off", Edge::None),
        ("page-main-clock-loop-ready", Edge::None),
        ("page-main-clock-loop-taught", Edge::None),
        ("page-main-clock-loop-taught-first", Edge::None),
        ("page-main-clock-loop-taught-last", Edge::None),
        ("page-main-clock-loop-typing", Edge::None),
        ("page-main-clock-loop-wrong", Edge::None),
        ("page-main-clock-no-pattern", Edge::None),
        ("page-main-clock-not-ready", Edge::None),
        ("page-main-clock-band", Edge::None),
        ("page-main-clock-band-count-in", Edge::None),
        ("page-main-clock-band-ready", Edge::None),
        ("page-main-clock-parts", Edge::None),
        ("page-main-clock-ready", Edge::None),
        ("page-main-clock-recording", Edge::Closed(Kind::Red)),
        ("page-main-clock-running", Edge::None),
        ("page-main-clock-song", Edge::None),
        ("page-main-clock-starting", Edge::None),
        ("page-main-clock-without-a-bar", Edge::None),
        ("page-main-chords", Edge::None),
        ("page-main-chords-form", Edge::None),
        ("page-main-chords-12-bars", Edge::None),
        ("page-main-chords-not-sure", Edge::None),
        ("page-main-chords-not-the-loop", Edge::None),
        ("page-main-direct", Edge::None),
        ("page-main-help-pads", Edge::None),
        ("page-main-help", Edge::None),
        ("page-main-mute-refused", Edge::None),
        ("page-main-pads", Edge::None),
        ("page-main-pads-crowded", Edge::None),
        ("page-main-pads-help", Edge::None),
        ("page-main-pads-phone-song", Edge::None),
        ("page-main-pads-recording", Edge::Closed(Kind::Red)),
        ("page-main-pads-recording-warning", Edge::Closed(Kind::Red)),
        ("page-main-pads-teaching", Edge::None),
        ("page-main-clock-form", Edge::None),
        ("page-main-pads-typing", Edge::None),
        ("page-main-pads-warning", Edge::None),
        ("page-song-pads", Edge::None),
        ("page-song-pads-between-takes", Edge::Closed(Kind::Red)),
        ("page-song-pads-help", Edge::None),
        ("page-song-pads-name", Edge::Closed(Kind::Red)),
        ("page-song-pads-take", Edge::Closed(Kind::Red)),
        ("page-songs-pads", Edge::None),
        ("page-songs-pads-drums", Edge::None),
        ("page-main-pads-lost", Edge::None),
        ("page-main-ready", Edge::None),
        ("page-main-recording", Edge::Closed(Kind::Red)),
        ("page-main-recording-direct", Edge::Closed(Kind::Red)),
        ("page-main-split", Edge::None),
        ("page-song-another-tempo", Edge::None),
        ("page-song-between-takes", Edge::Closed(Kind::Red)),
        ("page-song-chords", Edge::Closed(Kind::Red)),
        ("page-song-chords-long-names", Edge::None),
        ("page-song-chords-long-rows", Edge::None),
        ("page-song-chords-many", Edge::None),
        ("page-song-chords-no-sections", Edge::None),
        ("page-song-chords-not-sure", Edge::None),
        ("page-song-chords-one-row", Edge::None),
        ("page-song-chords-sections", Edge::None),
        ("page-song-count-in-from-a-section", Edge::Closed(Kind::Red)),
        ("page-song-count-in", Edge::Closed(Kind::Red)),
        ("page-song-help-pads", Edge::None),
        ("page-song-help", Edge::None),
        ("page-song-interrupted", Edge::Top(Kind::Amber)),
        ("page-song-layer-lit", Edge::Closed(Kind::Red)),
        ("page-song-layer-deleted", Edge::Closed(Kind::Red)),
        ("page-song-lead-in", Edge::Closed(Kind::Red)),
        ("page-song-listening", Edge::None),
        ("page-song-name", Edge::Closed(Kind::Red)),
        ("page-song-name-empty", Edge::Closed(Kind::Red)),
        ("page-song-name-long", Edge::Closed(Kind::Red)),
        ("page-song-new", Edge::None),
        ("page-song-nothing-heard", Edge::Closed(Kind::Red)),
        ("page-song-player-failed", Edge::None),
        ("page-song-session-unknown", Edge::None),
        ("page-song-starting", Edge::None),
        ("page-song-take-click-muted", Edge::Closed(Kind::Red)),
        ("page-song-take-help", Edge::Closed(Kind::Red)),
        ("page-song-take-over", Edge::Closed(Kind::Red)),
        ("page-song-take", Edge::Closed(Kind::Red)),
        ("page-song-tapping", Edge::None),
        ("page-songs", Edge::None),
        ("page-songs-name", Edge::None),
        ("page-songs-name-session", Edge::None),
        ("page-songs-no-layers", Edge::None),
    ];
    for (name, want) in cases {
        let mut studio = Studio::new(LAPTOP);
        studio.hear_until(&example(name), 12);
        let output = match name {
            "recording" | "interrupted" | "starting" | "stopping" => format!("old-{name}"),
            _ => name.into(),
        };
        assert_eq!(edge(&studio.draw(&output)), want, "{name}");
    }
}

/// An example that no test names would go unseen.
#[test]
fn every_example_is_tested() {
    let source = include_str!("main.rs");
    for name in studio::examples() {
        assert!(
            source.contains(&format!("(\"{name}\", ")),
            "{name}.json has no case in only_a_session_that_is_saved_has_a_closed_frame"
        );
    }
}

#[test]
fn a_warning_on_the_ready_screen_is_drawn_in_amber() {
    let mut studio = Studio::new(LAPTOP);
    let mut amber = |name: &str| {
        studio.hear_until(&example(name), 1);
        count(&studio.draw("warning"), Kind::Amber)
    };
    assert_eq!(amber("ready"), 0);
    assert!(amber("ready-key-failed") > 500);
    assert!(amber("ready-failed") > 500);
    assert!(amber("ready-retrying") > 500);
    assert!(amber("ready-mixer-off") > 500);
}

#[test]
fn a_louder_track_has_a_higher_wave_and_a_clip_is_red() {
    let picture = |peak: f64| {
        let mut studio = Studio::new(LAPTOP);
        studio.hear_until(&tracks("recording", 1, |_| peak), 5);
        studio.draw("wave")
    };
    let (quiet, loud, clipping) = (picture(-40.0), picture(-10.0), picture(0.0));

    assert!(pixels(&quiet, look::SAVED) > 1000);
    assert!(pixels(&loud, look::SAVED) > 4 * pixels(&quiet, look::SAVED));
    assert_eq!(pixels(&quiet, look::SAVED_HOT), 0);
    assert!(pixels(&loud, look::SAVED_HOT) > 500);
    assert!(count(&clipping, Kind::Red) > count(&loud, Kind::Red) + 5000);
}

fn pixels(picture: &image::RgbImage, color: iced_winit::core::Color) -> usize {
    let [r, g, b, _] = color.into_rgba8();
    let near = |pixel: &&Rgb<u8>| {
        let channels = pixel.0.iter().zip([r, g, b]);
        channels
            .into_iter()
            .all(|(one, other)| one.abs_diff(other) < 8)
    };
    picture.pixels().filter(near).count()
}

#[test]
fn sound_is_filled_only_while_it_is_saved() {
    for state in ["starting", "stopping", "interrupted"] {
        let mut studio = Studio::new(LAPTOP);
        studio.hear_until(&tracks(state, 1, |_| -20.0), 5);
        let picture = studio.draw(&format!("outline-{state}"));
        assert_eq!(pixels(&picture, look::SAVED), 0, "{state}");
        assert!(pixels(&picture, look::UNSAVED) > 200, "{state}");
    }
}

/// The parts that don't move are kept between frames, so a picture must not
/// depend on the ones before it.
#[test]
fn a_page_leaves_nothing_behind_on_the_next_one() {
    let mut used = Studio::new(LAPTOP);
    for name in ["recording-warning", "interrupted", "ready-failed"] {
        used.hear_until(&example(name), 1);
        used.draw("behind");
    }
    // The traces of the session leave with the time.
    used.hear_until(&example("ready"), 16);

    let mut fresh = Studio::new(LAPTOP);
    fresh.hear_until(&example("ready"), 1);
    assert!(used.draw("behind") == fresh.draw("behind"));
}

#[test]
fn a_silent_stream_does_not_look_ready() {
    let mut studio = Studio::new(LAPTOP);
    studio.hear_until(&example("ready"), 1);
    studio.wait(6);
    assert_eq!(
        edge(&studio.draw("silent-after-ready")),
        Edge::Dashed(Kind::Amber)
    );
}

/// `control` doesn't know the name of the studio until it has read the
/// cluster once.
#[test]
fn a_studio_without_a_name_is_still_unknown() {
    let mut studio = Studio::new(LAPTOP);
    let line = example("unknown-idle").replace("practice-room\",\"message", "\",\"message");
    assert!(line.contains(r#""studio":"""#));
    studio.hear_until(&line, 1);
    let picture = studio.draw("unknown-without-a-name");
    assert_eq!(edge(&picture), Edge::Dashed(Kind::Amber));
}

#[test]
fn many_tracks_and_other_surfaces_keep_the_frame() {
    let cases = [
        ("recording-18-tracks", LAPTOP, 18),
        ("recording-32-tracks", LAPTOP, 32),
        ("rack-recording-18-tracks", RACK, 18),
        ("rack-recording-4-tracks", RACK, 4),
        ("portrait-recording-18-tracks", (800, 1280), 18),
    ];
    for (name, surface, count) in cases {
        let mut studio = Studio::new(surface);
        let line = tracks("recording", count, |track| match track {
            3 => -144.5,
            7 => 0.0,
            _ => -8.0 - 3.0 * (track % 12) as f64,
        });
        studio.hear_until(&line, 9);
        studio.hear_until(&line.replace("\"peak\":0.0", "\"peak\":-14.0"), 2);
        let picture = studio.draw(name);

        assert_eq!(edge(&picture), Edge::Closed(Kind::Red), "{name}");
    }
}

/// The states of one session follow each other in one studio. Every other
/// example has its own, so a new one changes no picture but its own.
#[test]
fn every_page_draws_on_a_rack_screen() {
    let session = ["recording", "recording-warning", "starting", "stopping"];
    let alone: Vec<String> = studio::examples()
        .into_iter()
        .filter(|name| name != "ready-dark" && !session.contains(&name.as_str()))
        .collect();
    let studios = alone.iter().map(|name| vec![name.as_str()]);
    for names in studios.chain([session.to_vec()]) {
        let mut studio = Studio::new(RACK);
        for name in names {
            studio.hear_until(&example(name), 1);
            let picture = studio.draw(&format!("rack-{name}"));
            let ground = *picture.get_pixel(400, 200);
            assert!(picture.pixels().any(|pixel| *pixel != ground), "{name}");
        }
    }
}

/// A sentence at the foot that is one line on a wide surface can need two on
/// a narrow one. Nothing may reach below the page.
#[test]
fn a_long_sentence_at_the_foot_stays_on_a_portrait_page() {
    let why = "The tuner can't hear the mixer, because the audio service of the machine \
               refused the connection twice and will try again in a while";
    for (name, line) in [
        (
            "portrait-tuner-failed",
            serde_json::json!({
                "state": "ready", "tuner": {"state": "failed", "message": why},
            }),
        ),
        (
            "portrait-warning",
            serde_json::json!({"state": "ready", "message": why}),
        ),
    ] {
        let mut studio = Studio::new((800, 1280));
        studio.hear_until(&line.to_string(), 1);
        let picture = studio.draw(name);
        let ground = *picture.get_pixel(400, 700);
        let below = (0..800).flat_map(|x| (1268..1280).map(move |y| (x, y)));
        let drawn = below.filter(|(x, y)| *picture.get_pixel(*x, *y) != ground);
        assert_eq!(drawn.count(), 0, "{name}");
    }
}
