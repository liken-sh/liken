//! The dark screen. Every pixel is black, and each way out of it is the
//! normal page at once.

use crate::studio::{LAPTOP, RACK, Studio, example};

fn is_black(picture: &image::RgbImage) -> bool {
    picture.pixels().all(|pixel| pixel.0 == [0; 3])
}

/// A screen that has been dark for a minute.
fn dark() -> Studio {
    let mut studio = Studio::new(LAPTOP);
    studio.hear_until(&example("ready"), 1);
    studio.draw("before-dark");
    studio.hear_until(&example("ready-dark"), 60);
    studio
}

#[test]
fn every_pixel_of_a_dark_screen_is_black() {
    assert!(is_black(&dark().draw("old-dark")));
    for surface in [RACK, (800, 1280)] {
        let mut studio = Studio::new(surface);
        studio.hear_until(&example("ready-dark"), 1);
        assert!(is_black(&studio.draw("dark-surface")), "{surface:?}");
    }
}

/// The first picture after the next line is the same as on a screen that was
/// never dark, so nothing fades in and nothing is missing.
#[test]
fn the_first_picture_after_dark_is_the_whole_page() {
    for name in [
        "ready",
        "ready-key-failed",
        "ready-saving",
        "ready-failed",
        "ready-retrying",
        "ready-empty",
        "ready-older-failed",
        "ready-mixer-off",
        "starting",
        "recording",
        "interrupted",
        "stopping",
        "unknown-idle",
    ] {
        let mut lit = dark();
        assert!(is_black(&lit.draw("old-dark")));
        lit.hear_until(&example(name), 0);
        let mut fresh = Studio::new(LAPTOP);
        fresh.hear_until(&example(name), 0);
        assert!(
            lit.draw(&format!("lit-{name}")) == fresh.draw("fresh"),
            "{name}"
        );
    }
}

/// A black screen can't say that it lost touch with the studio.
#[test]
fn a_silent_or_unreadable_stream_lights_a_dark_screen() {
    let mut silent = dark();
    silent.wait(6);
    assert!(!is_black(&silent.draw("silent-after-dark")));

    let mut unreadable = dark();
    unreadable.hear_until("ready", 0);
    assert!(!is_black(&unreadable.draw("unreadable-after-dark")));
}

/// A `control` that asks for a dark screen while there is something to see
/// is wrong, and the screen shows what it knows.
#[test]
fn only_a_ready_line_without_a_message_is_dark() {
    for name in [
        "ready-key-failed",
        "starting",
        "recording",
        "interrupted",
        "stopping",
        "unknown-idle",
    ] {
        let mut studio = Studio::new(LAPTOP);
        let line = example(name).replacen("\"studio\"", "\"dark\":true,\"studio\"", 1);
        studio.hear_until(&line, 1);
        assert!(!is_black(&studio.draw("dark-by-mistake")), "{name}");
    }
}
