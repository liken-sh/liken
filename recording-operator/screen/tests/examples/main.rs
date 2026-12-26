//! Draws the examples of the contract in `testdata/` offscreen, and checks
//! the pictures. Set `STUDIO_SCREEN_PICTURES` to a directory to keep them
//! as PNG files.
//!
//! The tests need a Vulkan device and no compositor. Mesa's lavapipe is
//! enough.

mod dark;
mod live;
mod melody;
mod older;
mod pitch;
mod song;
mod studio;

use image::Rgb;
use studio::{LAPTOP, RACK, Studio, example, tracks};
use studio_screen::look;

/// The colors at the corner of the surface and in the middle of the space
/// after the first dash of the top border, which together identify the
/// border.
fn border(picture: &image::RgbImage) -> (Kind, Kind) {
    (
        kind(*picture.get_pixel(2, 2)),
        kind(*picture.get_pixel(134, 2)),
    )
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
enum Kind {
    Ground,
    Pale,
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
        () if near(look::muted()) => Kind::Pale,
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
fn every_example_has_the_border_of_its_state() {
    let cases = [
        ("ready", (Kind::Ground, Kind::Ground)),
        ("ready-first-use", (Kind::Ground, Kind::Ground)),
        ("ready-saving", (Kind::Ground, Kind::Ground)),
        ("ready-failed", (Kind::Ground, Kind::Ground)),
        ("ready-key-failed", (Kind::Ground, Kind::Ground)),
        ("ready-no-studio", (Kind::Ground, Kind::Ground)),
        ("ready-mixer-off", (Kind::Ground, Kind::Ground)),
        ("ready-retrying", (Kind::Ground, Kind::Ground)),
        ("ready-empty", (Kind::Ground, Kind::Ground)),
        ("ready-older-failed", (Kind::Ground, Kind::Ground)),
        ("ready-both-unsaved", (Kind::Ground, Kind::Ground)),
        ("ready-dark", (Kind::Ground, Kind::Ground)),
        ("starting", (Kind::Pale, Kind::Pale)),
        ("recording", (Kind::Red, Kind::Red)),
        ("recording-warning", (Kind::Red, Kind::Red)),
        ("interrupted", (Kind::Amber, Kind::Amber)),
        ("stopping", (Kind::Red, Kind::Ground)),
        ("unknown-during-session", (Kind::Amber, Kind::Ground)),
        ("unknown-idle", (Kind::Amber, Kind::Ground)),
        ("ready-tuner-starting", (Kind::Ground, Kind::Ground)),
        ("ready-tuner-failed", (Kind::Ground, Kind::Ground)),
        ("ready-tuner-pitch", (Kind::Ground, Kind::Ground)),
        ("recording-tuner-pitch", (Kind::Red, Kind::Red)),
    ];
    let mut studio = Studio::new(LAPTOP);
    for (name, want) in cases {
        studio.hear_until(&example(name), 12);
        let output = match name {
            "recording" | "interrupted" | "starting" | "stopping" => format!("old-{name}"),
            _ => name.into(),
        };
        assert_eq!(border(&studio.draw(&output)), want, "{name}");
    }
}

/// An example that no test names would go unseen.
#[test]
fn every_example_is_tested() {
    let source = include_str!("main.rs");
    for name in studio::examples() {
        assert!(
            source.contains(&format!("(\"{name}\", ")),
            "{name}.json has no case in every_example_has_the_border_of_its_state"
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
fn a_louder_track_has_a_longer_bar_and_a_clip_is_red() {
    let mut studio = Studio::new(LAPTOP);
    let mut picture = |peak: f64| {
        studio.hear_until(&tracks("recording", 1, |_| peak), 1);
        studio.draw("bar")
    };
    let bar = |picture: &image::RgbImage| {
        let fill = look::fill().into_rgba8();
        picture
            .pixels()
            .filter(|pixel| pixel.0[..] == fill[..3])
            .count()
    };
    let (quiet, loud, clipping) = (picture(-40.0), picture(-10.0), picture(0.0));

    assert!(bar(&quiet) > 0);
    assert!(bar(&loud) > bar(&quiet) * 2);
    assert!(count(&clipping, Kind::Red) > count(&loud, Kind::Red) + 500);
}

#[test]
fn a_dead_track_turns_amber_after_ten_seconds() {
    let mut studio = Studio::new(LAPTOP);
    let dead = tracks("recording", 2, |track| [-12.0, -144.5][track]);
    studio.hear_until(&dead, 9);
    assert_eq!(count(&studio.draw("dead"), Kind::Amber), 0);
    studio.hear_until(&dead, 1);
    assert!(count(&studio.draw("dead"), Kind::Amber) > 200);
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
    used.hear_until(&example("ready"), 1);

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
        border(&studio.draw("silent-after-ready")),
        (Kind::Amber, Kind::Ground)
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
    assert_eq!(border(&picture), (Kind::Amber, Kind::Ground));
}

#[test]
fn many_tracks_and_other_surfaces_keep_the_border_and_every_meter() {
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

        let (width, height) = surface;
        let edges = [
            (1, height / 2),
            (width - 2, height / 2),
            (width / 2, 1),
            (width / 2, height - 2),
        ];
        for (x, y) in edges {
            assert_eq!(kind(*picture.get_pixel(x, y)), Kind::Red, "{name}");
        }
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
        let below = (20..780).flat_map(|x| (524..600).map(move |y| (x, y)));
        let drawn = below.filter(|(x, y)| *picture.get_pixel(*x, *y) != ground);
        assert_eq!(drawn.count(), 0, "{name}");
    }
}
