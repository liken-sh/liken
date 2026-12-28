//! Names in Japanese and in Korean. A character of them is as wide as its size, and
//! its font has another baseline than the brand's.

use image::RgbImage;
use serde_json::{Value, json};

use crate::NUMBER;
use crate::studio::{LAPTOP, Studio, example};

/// The fonts of the tests have only a few characters.
const NAMES: [&str; 2] = ["東京物語", "기생충"];

/// An example with another name in the place of `name`, and the place of its row.
struct Named {
    example: &'static str,
    name: &'static str,
    row: usize,
    top: u32,
    height: u32,
}

const INPUT: Named = Named {
    example: "page-main-ready",
    name: "bass",
    row: 1,
    top: 532,
    height: 80,
};

/// A layer has the name of an input or of a person.
const LAYER: Named = Named {
    example: "page-song-take",
    name: "guitar 2",
    row: 2,
    top: 452 + 2 * 42,
    height: 42,
};

const SONG: Named = Named {
    example: "page-songs",
    name: "Harbor Lights",
    row: 1,
    top: 452 + 58,
    height: 58,
};

/// An example with another name for an input, a layer or a song. A track has the
/// name of its input.
fn renamed(name: &str, old: &str, new: &str) -> Value {
    let line = example(name);
    let quoted = |name: &str| format!("\"{name}\"");
    assert!(line.contains(&quoted(old)));
    serde_json::from_str(&line.replace(&quoted(old), &quoted(new))).unwrap()
}

impl Named {
    fn draw(&self, name: &str, small: &str) -> RgbImage {
        let mut line = renamed(self.example, self.name, name);
        line["page"]["rows"][self.row]["print"] = json!([small]);
        let mut studio = Studio::new(LAPTOP);
        studio.hear_until(&line.to_string(), 1);
        studio.draw(&format!("{}-{name}", self.example))
    }
}

/// The places that two pictures have in different colors.
fn changes(one: &RgbImage, other: &RgbImage) -> Vec<(u32, u32)> {
    let pixels = one.enumerate_pixels();
    let changes = pixels.filter(|(x, y, pixel)| *pixel != other.get_pixel(*x, *y));
    changes.map(|(x, y, _)| (x, y)).collect()
}

/// The boxes of a font without the characters would be the same in any order.
#[test]
fn a_name_in_another_script_is_whole_in_its_row() {
    for row in [INPUT, LAYER, SONG] {
        for name in NAMES {
            let picture = row.draw(name, "");
            let backwards: String = name.chars().rev().collect();
            let other = row.draw(&backwards, "");
            assert!(changes(&picture, &other).len() > 100, "{name}: boxes");

            let changes = changes(&picture, &row.draw("", ""));
            let inside = row.top..row.top + row.height;
            let outside = changes.iter().find(|(_, y)| !inside.contains(y));
            assert_eq!(outside, None, "{name} on {}", row.example);
        }
    }
}

/// The first and the last line of the last digit after a name.
fn digit(picture: &RgbImage, row: &Named) -> (u32, u32) {
    let ground = i32::from(picture.get_pixel(50, row.top + 4).0[1]);
    let ink = |x: u32, y: u32| i32::from(picture.get_pixel(x, y).0[1]) - ground > 40;
    let lines = || row.top + 2..row.top + row.height - 2;
    let right = (50..NUMBER - 66)
        .rev()
        .find(|x| lines().any(|y| ink(*x, y)));
    let right = right.expect("small print");
    let mut lines = lines().filter(|y| (right - 5..=right).any(|x| ink(x, *y)));
    let first = lines.next().unwrap();
    (first, lines.next_back().unwrap())
}

#[test]
fn the_small_print_has_its_place_after_a_name_in_any_script() {
    for row in [INPUT, LAYER, SONG] {
        let want = digit(&row.draw("bass", "in 10"), &row);
        for name in NAMES {
            let got = digit(&row.draw(name, "in 10"), &row);
            assert_eq!(got, want, "{name} on {}", row.example);
        }
    }
}

/// A long name gets smaller and then loses its middle, and never covers the badge
/// or the level.
#[test]
fn a_long_name_in_another_script_stays_clear_of_the_badge_and_the_level() {
    let picture = |name: &str, muted: bool| {
        let mut line = renamed("page-main-recording", "vocal", name);
        let vocal = &mut line["page"]["rows"][3];
        vocal["print"] = json!([]);
        vocal["muted"] = json!(muted);
        let mut studio = Studio::new(LAPTOP);
        studio.hear_until(&line.to_string(), 1);
        studio.draw("long-name")
    };
    let columns = |one: &RgbImage, other: &RgbImage| -> Vec<u32> {
        let changes = changes(one, other);
        changes.into_iter().map(|(x, _)| x).collect()
    };
    let nameless = picture("", true);
    let badge = columns(&nameless, &picture("", false));
    let badge = badge.into_iter().min().expect("a badge");
    for name in NAMES {
        let long = columns(&picture(&name.repeat(8), true), &nameless);
        assert!(long.len() > 500, "{name}");
        let right = long.into_iter().max().unwrap();
        assert!(right + 4 < badge, "{name} ends at {right} of {badge}");
    }
}
