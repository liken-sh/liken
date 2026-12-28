// Who recommended a title, as each place says it. A card says "by" and draws
// the faces. A title's page draws the faces and names the people after them.
// The picker says who a recommendation is from. Every one of them is one line
// in a room of its own width, so each names or draws the people that fit and
// counts the others.

use iced_wgpu::Renderer;
use iced_widget::canvas;
use iced_winit::core::alignment::Vertical;
use iced_winit::core::text::Alignment;
use iced_winit::core::{Point, Rectangle};

use super::clock::strip::{CIRCLE, circle, circle_in, circles_width};
use super::{area, ink, label, progress, text};
use crate::audience::faces::Faces;
use crate::look::{self, Ink, Pen, Typeface};

// The word a card starts its line with, and the space after it.
const BY: &str = "by";
const BY_GAP: f32 = 8.0;

// A card's faces are as large and as far apart as the ones on a poster, so
// the browser cuts no further size of a picture for them.
const FACE: f32 = progress::FACE;
const FACE_GAP: f32 = 4.0;

/// The words a page starts its line with.
const RECOMMENDED: &str = "Recommended by";

// The space between the last face and the words after it, and between the
// word before the faces and the first of them.
const NAMES_GAP: f32 = 10.0;
const FROM_GAP: f32 = 6.0;

/// The height of a page's line.
pub fn height() -> f32 {
    text::height(1, look::FACTS)
}

// A card's line in its band: where the word starts, the box of each face,
// and the count of the people with no face on it.
#[derive(Debug, Clone, PartialEq)]
struct Card {
    word: f32,
    faces: Vec<Rectangle>,
    more: Option<(f32, String)>,
}

// The line of a card with this many people, centred in its band. Everyone
// has a face where the band has the room. Where it has not, the last faces
// make room for a count.
fn card(band: Rectangle, people: usize, face: Typeface) -> Card {
    let word = text::measured(BY, face) + BY_GAP;
    let row = |faces: usize| faces as f32 * (FACE + FACE_GAP);
    let count = |faces: usize| format!("+{}", people - faces);
    let whole = |faces: usize| match faces == people {
        true => word + row(faces) - FACE_GAP,
        false => word + row(faces) + text::measured(&count(faces), face),
    };
    let shown = (1..=people)
        .rev()
        .find(|faces| whole(*faces) <= band.width)
        .unwrap_or(1);
    let left = band.x + (band.width - whole(shown)) / 2.0;
    let start = left + word;
    Card {
        word: left,
        faces: (0..shown)
            .map(|index| area(start + row(index), band.center_y() - FACE / 2.0, FACE, FACE))
            .collect(),
        more: (shown < people).then(|| (start + row(shown), count(shown))),
    }
}

/// Draw a card's line in its band: "by", and the faces of these people, by
/// their `Person` names.
pub fn carded(
    frame: &mut canvas::Frame<Renderer>,
    ink: &Ink,
    people: &[String],
    band: Rectangle,
    faces: &Faces,
) {
    let line = card(band, people.len(), ink.muted.face(look::CAPTION));
    let words = |frame: &mut _, x: f32, content: &str| {
        written(
            frame,
            content,
            Point::new(x, band.center_y()),
            look::CAPTION,
            ink.muted,
        );
    };
    words(frame, line.word, BY);
    for (name, at) in people.iter().zip(line.faces) {
        progress::face(frame, at, &faces.viewer(name), faces);
    }
    if let Some((x, count)) = &line.more {
        words(frame, *x, count);
    }
}

/// These names as one phrase, such as "Ada, Bo and Cy".
pub fn listed(names: &[&str]) -> String {
    match names {
        [] => String::new(),
        [one] => (*one).to_string(),
        [first @ .., last] => format!("{} and {last}", first.join(", ")),
    }
}

// The words of a page's line, and how many of the people they name: everyone
// where the line has the room, and as many as fit before a count where it
// has not.
fn named(names: &[&str], face: Typeface, width: f32) -> (usize, String) {
    let words = |shown: usize| match names.len() - shown {
        0 => format!("{RECOMMENDED} {}", listed(names)),
        more => format!(
            "{RECOMMENDED} {} and {more} more",
            names[..shown].join(", ")
        ),
    };
    let taken =
        |shown: usize| circles_width(shown) + NAMES_GAP + text::measured(&words(shown), face);
    let shown = (1..=names.len())
        .rev()
        .find(|shown| taken(*shown) <= width)
        .unwrap_or(1);
    (shown, words(shown))
}

/// Draw a page's line at this point: the faces of the people who recommended
/// the title, the first to recommend first, and their names. The answer is
/// the height it took, which is nothing where nobody did.
pub fn paged(
    frame: &mut canvas::Frame<Renderer>,
    ink: &Ink,
    people: &[String],
    at: Point,
    width: f32,
    faces: &Faces,
) -> f32 {
    if people.is_empty() {
        return 0.0;
    }
    let names: Vec<&str> = people.iter().map(|name| faces.called(name)).collect();
    let face = ink.text.face(look::FACTS);
    let (shown, words) = named(&names, face, width);
    let middle = at.y + height() / 2.0;
    let start = circled(
        frame,
        ink,
        &people[..shown],
        Point::new(at.x, middle),
        faces,
    );
    let room = width - (start - at.x);
    written(
        frame,
        &text::measured_cut(&words, face, room),
        Point::new(start, middle),
        look::FACTS,
        ink.text,
    );
    height()
}

/// Draw who a recommendation is from, centred in this band: "from", the
/// faces of the people at the screen, and their names.
pub fn from(
    frame: &mut canvas::Frame<Renderer>,
    ink: &Ink,
    people: &[String],
    band: Rectangle,
    faces: &Faces,
) {
    let names: Vec<&str> = people.iter().map(|name| faces.called(name)).collect();
    let names = listed(&names);
    let face = ink.muted.face(look::FACTS);
    let word = text::measured("from", face) + FROM_GAP;
    let taken = word + circles_width(people.len()) + NAMES_GAP + text::measured(&names, face);
    let left = band.x + (band.width - taken) / 2.0;
    let middle = band.center_y();
    let muted = ink.muted;
    written(frame, "from", Point::new(left, middle), look::FACTS, muted);
    let start = circled(frame, ink, people, Point::new(left + word, middle), faces);
    written(frame, &names, Point::new(start, middle), look::FACTS, muted);
}

// Draw a row of faces from this point, about its middle line. The answer is
// where the words after them start.
fn circled(
    frame: &mut canvas::Frame<Renderer>,
    ink: &Ink,
    people: &[String],
    at: Point,
    faces: &Faces,
) -> f32 {
    let width = circles_width(people.len());
    let row = area(at.x, at.y - CIRCLE / 2.0, width, CIRCLE);
    for (index, name) in people.iter().enumerate() {
        circle(
            frame,
            ink,
            circle_in(row, index),
            &faces.viewer(name),
            faces,
        );
    }
    at.x + width + NAMES_GAP
}

// One run of words from this point, about its middle line.
fn written(frame: &mut canvas::Frame<Renderer>, content: &str, at: Point, size: f32, pen: Pen) {
    ink::ink(
        frame,
        label(
            content,
            at,
            size,
            pen,
            Alignment::Left,
            Vertical::Center,
            f32::INFINITY,
        ),
    );
}

#[cfg(test)]
mod tests {
    use super::*;

    // The band under a poster of a strip, and the text column of a page.
    const BAND: Rectangle = Rectangle {
        x: 100.0,
        y: 400.0,
        width: 190.0,
        height: 29.0,
    };
    const COLUMN: f32 = 806.0;

    #[test]
    fn a_card_draws_five_faces_and_counts_the_rest_of_a_larger_family() {
        let cases = [
            (1, 1, None),
            (3, 3, None),
            (5, 5, None),
            (6, 4, Some("+2")),
            (12, 4, Some("+8")),
        ];
        for (people, faces, more) in cases {
            let line = card(BAND, people, Typeface::regular(look::CAPTION));
            let count = line.more.as_ref().map(|(_, count)| count.as_str());
            assert_eq!((line.faces.len(), count), (faces, more), "{people}");
        }
    }

    #[test]
    fn a_cards_line_stands_in_the_middle_of_its_band() {
        for people in [1, 4, 5, 9] {
            let line = card(BAND, people, Typeface::regular(look::CAPTION));
            let last = line.faces[line.faces.len() - 1];
            let right = match &line.more {
                Some((x, count)) => x + text::measured(count, Typeface::regular(look::CAPTION)),
                None => last.x + last.width,
            };
            let (before, after) = (line.word - BAND.x, BAND.x + BAND.width - right);
            assert!((before - after).abs() < 0.01, "{people}");
            assert!(before >= 0.0, "{people}");
            assert_eq!(last.center_y(), BAND.center_y());
        }
    }

    #[test]
    fn names_read_as_a_person_says_them() {
        let cases: [(&[&str], &str); 4] = [
            (&[], ""),
            (&["Ada"], "Ada"),
            (&["Ada", "Bo"], "Ada and Bo"),
            (&["Ada", "Bo", "Cy"], "Ada, Bo and Cy"),
        ];
        for (names, words) in cases {
            assert_eq!(listed(names), words);
        }
    }

    #[test]
    fn a_page_names_everyone_who_fits_and_counts_the_rest() {
        let long = ["Bartholomew"; 12];
        let cases: [(&[&str], usize, &str); 3] = [
            (&["Ada"], 1, "Recommended by Ada"),
            (&["Ada", "Bo", "Cy"], 3, "Recommended by Ada, Bo and Cy"),
            (
                &long,
                2,
                "Recommended by Bartholomew, Bartholomew and 10 more",
            ),
        ];
        for (names, shown, words) in cases {
            assert_eq!(
                named(names, Typeface::regular(look::FACTS), COLUMN),
                (shown, words.to_string())
            );
        }
    }

    #[test]
    fn one_name_that_is_too_long_still_leaves_a_line() {
        assert_eq!(
            named(
                &["Bartholomew", "Ada"],
                Typeface::regular(look::FACTS),
                10.0
            )
            .0,
            1
        );
    }
}
