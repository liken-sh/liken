//! The Ready page with an older session that isn't saved. The last session has
//! to stay on it, whatever became of it.

use iced_winit::core::Rectangle;

use crate::studio::{LAPTOP, RACK, Studio, example};
use crate::{Kind, count, kind};

const LAST: [(&str, &str); 5] = [
    ("saved", r#""state":"saved""#),
    ("saving", r#""state":"saving""#),
    ("empty", r#""state":"empty""#),
    ("retrying", RETRYING),
    ("failed", FAILED),
];
const OLDER: [(&str, &str); 2] = [("retrying", RETRYING), ("failed", FAILED)];

const RETRYING: &str = r#""state":"saving","message":"The next try is at 19:35. Writing kick.wav: No space left on device (os error 28)""#;
const FAILED: &str = r#""state":"failed","message":"The archive already has another kick.wav""#;

/// A Ready line with this last session, and with this older one.
fn line(last: &str, unsaved: Option<&str>) -> String {
    // A session without audio has no directory.
    let directory = match last {
        r#""state":"empty""# => "",
        _ => r#","directory":"practice-room/2026-12-22-1740""#,
    };
    let unsaved = unsaved.map_or(String::new(), |unsaved| {
        format!(r#","unsaved":{{{unsaved},"directory":"practice-room/2026-12-19-1915"}}"#)
    });
    let ready = example("ready-first-use");
    let open = ready.trim_end().strip_suffix('}').expect("an object");
    format!(r#"{open},"last":{{{last}{directory}}}{unsaved}}}"#)
}

/// The pixels of a part of the picture that aren't the background.
fn ink(picture: &image::RgbImage, part: Rectangle<u32>) -> usize {
    let ground = *picture.get_pixel(part.x, part.y);
    (part.y..part.y + part.height)
        .flat_map(|y| (part.x..part.x + part.width).map(move |x| (x, y)))
        .filter(|(x, y)| *picture.get_pixel(*x, *y) != ground)
        .count()
}

#[test]
fn both_sessions_are_on_the_page() {
    for (surface, prefix) in [(LAPTOP, ""), (RACK, "rack-")] {
        let mut studio = Studio::new(surface);
        let (_, height) = surface;
        let heading = Rectangle {
            x: height * 4 / 10,
            y: 0,
            width: height * 6 / 10,
            height: height * 14 / 100,
        };
        for (last, last_fields) in LAST {
            studio.hear_until(&line(last_fields, None), 1);
            let alone = studio.draw(&format!("{prefix}last-{last}"));
            for (older, older_fields) in OLDER {
                let name = format!("{prefix}last-{last}-older-{older}");
                studio.hear_until(&line(last_fields, Some(older_fields)), 1);
                let both = studio.draw(&name);
                assert!(
                    count(&both, Kind::Amber) > count(&alone, Kind::Amber),
                    "{name}"
                );
                let in_sentences = matches!(last, "retrying" | "failed");
                assert_eq!(ink(&both, heading) == 0, in_sentences, "{name}");
            }
        }
    }
}

/// A take without audio is lost, so its line in the heading isn't as quiet as
/// the one of a take that is saved.
#[test]
fn a_last_session_without_audio_is_amber_in_the_heading() {
    let mut studio = Studio::new(LAPTOP);
    let mut amber = |last: &str| {
        studio.hear_until(&line(last, Some(FAILED)), 1);
        let picture = studio.draw("heading");
        let (width, height) = LAPTOP;
        (height * 4 / 10..width / 2)
            .flat_map(|x| (0..height * 14 / 100).map(move |y| (x, y)))
            .filter(|(x, y)| kind(*picture.get_pixel(*x, *y)) == Kind::Amber)
            .count()
    };
    assert_eq!(amber(LAST[0].1), 0);
    assert!(amber(LAST[2].1) > 100);
}
