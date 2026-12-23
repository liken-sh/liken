// The block under a playback row: a bar the width of the text column, and
// under it the status line, which holds the status of the work, a face for
// each person at the screen with where that person stands, and the marks
// that change it. At rest the marks are quiet, a thin outline and
// muted words, so they read as bookkeeping beside the status and not as
// more ways to play. A focused mark takes a playback button's fill and
// full ink, and the browser's focus outline goes around it. While a mark
// holds focus, the bar is twice as
// tall and the status takes full ink, so the person sees the progress the
// mark will change.

use iced_wgpu::Renderer;
use iced_widget::canvas;
use iced_winit::core::alignment::Vertical;
use iced_winit::core::text::Alignment;
use iced_winit::core::{Color, Point, Rectangle};

use super::icon::{self, Icon};
use super::{area, clock, extent, label, progress, text};
use crate::audience::Viewer;
use crate::audience::faces::Faces;
use crate::look;

/// The space between the foot of the playback row and the top of the bar,
/// so the bar reads as a mark under the row and not as its edge.
pub const BAR_LEAD: f32 = 18.0;

// The height of the bar while a mark holds focus. It grows about the
// resting bar's middle, so nothing under it moves.
const BAR_HELD: f32 = 8.0;

// The space between the foot of the resting bar and the top of the line.
const LINE_LEAD: f32 = 14.0;

/// The height of a mark, which is the height of the line.
pub const MARK_HEIGHT: f32 = 48.0;

// The size of the status and of a mark's words, which `look` states.
const SIZE: f32 = look::STATUS;

// The space between the status and the first mark, and between two marks.
const STATUS_GAP: f32 = 28.0;
const MARK_GAP: f32 = 16.0;

// The space between the status and a person's face, and between one
// person's words and the next face, and the space between a face and its
// words.
const PERSON_GAP: f32 = 24.0;
const FACE_GAP: f32 = 8.0;

// The side of a face on the line: the circle the browser's strip draws a
// person in.
const FACE: f32 = clock::strip::CIRCLE;

// The padding at both ends of a mark. The check before a finished status
// stands a little closer to its word than a mark's icon does.
const PAD: f32 = 20.0;
const CHECK_GAP: f32 = 8.0;

// The side of an icon beside the line's words, and the space after it.
fn icon_side() -> f32 {
    icon::side(SIZE)
}

fn icon_gap() -> f32 {
    icon::gap(SIZE)
}

// The width of a resting mark's outline.
const EDGE: f32 = 2.0;

// The space between a mark's words and the faces after them, which are as
// far apart as the circles of the room in the browser's strip.
const TO_GAP: f32 = 10.0;

// The most people whose words share a line with the marks. A larger room
// gives the marks a line of their own, so the marks keep their place when
// somebody's words change length.
const BESIDE: usize = 2;

// The distance from one line of people to the next, and the space between
// the last of them and a line of marks under it.
const PEOPLE_PITCH: f32 = 38.0;
const MARKS_LEAD: f32 = 4.0;

/// One mark as the line draws it: a glyph, words, and the people the words
/// end on, by their `Person` names, on the mark that says who a title was
/// recommended to.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct Mark<'a> {
    pub icon: Icon,
    pub words: &'static str,
    pub to: &'a [String],
}

impl Mark<'_> {
    /// The width the mark takes around what it says.
    pub fn width(&self) -> f32 {
        let faces = match self.to.is_empty() {
            true => 0.0,
            false => TO_GAP + clock::strip::circles_width(self.to.len()),
        };
        2.0 * PAD + icon_side() + icon_gap() + text::measured(self.words, SIZE) + faces
    }
}

/// Everything the line draws.
pub struct Line<'a> {
    /// The share of the work the bar fills, from 0 to 1.
    pub share: f32,
    /// The status words.
    pub status: &'a str,
    /// Whether the work is finished, which draws a check before the
    /// status.
    pub finished: bool,
    /// Each person at the screen and the words that say where they stand,
    /// drawn after the status, and none while one person or nobody
    /// watches, because then the status says it all.
    pub people: &'a [(Viewer, String)],
    /// The marks, in order.
    pub marks: &'a [Mark<'a>],
    /// The mark that holds focus, or nothing while focus is elsewhere.
    pub focus: Option<usize>,
    /// Whether the status stands over art, which draws it over a halo of
    /// dark copies. A line inside a scrim's full shade needs none.
    pub halo: bool,
    /// The width of the bar, which the people stay inside too, because their
    /// words have no plate and need the shade under the text column.
    pub width: f32,
    /// How far the marks may run. They are plates of their own, so they may
    /// pass the end of the bar.
    pub reach: f32,
}

impl Line<'_> {
    /// The height the block adds under a playback row: the lead, the bar,
    /// the lead under the bar, and every line of people and of marks.
    pub fn height(&self) -> f32 {
        let band = band(Point::ORIGIN);
        band.y + placed(self, band).height
    }
}

/// The height the block adds under a playback row where everything is on one
/// line: the lead, the bar, the lead under the bar, and the marks.
pub fn height() -> f32 {
    BAR_LEAD + progress::HEIGHT + LINE_LEAD + MARK_HEIGHT
}

/// The bar's box for a line whose band starts at `at`, the foot of the
/// playback row, this wide. A held bar is taller about the same middle.
pub fn bar(at: Point, width: f32, held: bool) -> Rectangle {
    let rest = area(at.x, at.y + BAR_LEAD, width, progress::HEIGHT);
    match held {
        false => rest,
        true => area(rest.x, rest.center_y() - BAR_HELD / 2.0, width, BAR_HELD),
    }
}

/// The band the status and the marks draw in, under the resting bar.
pub fn band(at: Point) -> Rectangle {
    area(
        at.x,
        at.y + BAR_LEAD + progress::HEIGHT + LINE_LEAD,
        0.0,
        MARK_HEIGHT,
    )
}

/// The width the status takes, its check included.
pub fn status_width(status: &str, finished: bool) -> f32 {
    let check = match finished {
        true => icon_side() + CHECK_GAP,
        false => 0.0,
    };
    check + text::measured(status, SIZE)
}

// Where everything after the status draws: the box of each person's face,
// the box of each mark, and the height of all the lines.
struct Placed {
    people: Vec<Rectangle>,
    marks: Vec<Rectangle>,
    height: f32,
}

// Place the people after the status, and the marks after the people. A
// person who would run past the bar starts the next line. The marks stay
// together: they follow the people while there is room, and take the line
// under them where there is none or the room is large.
fn placed(line: &Line, band: Rectangle) -> Placed {
    let mut top = band.y;
    let mut left = band.x + status_width(line.status, line.finished);
    let mut people = Vec::with_capacity(line.people.len());
    for (_, words) in line.people {
        let width = FACE + FACE_GAP + text::measured(words, SIZE);
        let mut start = left + PERSON_GAP;
        if start + width > band.x + line.width {
            top += PEOPLE_PITCH;
            start = band.x;
        }
        people.push(area(start, top + (MARK_HEIGHT - FACE) / 2.0, FACE, FACE));
        left = start + width;
    }

    let widths: Vec<f32> = line.marks.iter().map(Mark::width).collect();
    let taken = widths.iter().sum::<f32>() + MARK_GAP * widths.len().saturating_sub(1) as f32;
    let right = band.x + line.reach;
    let mut start = left + STATUS_GAP;
    if line.people.len() > BESIDE || start + taken > right {
        top += MARK_HEIGHT + MARKS_LEAD;
        start = band.x;
    }
    let mut marks = Vec::with_capacity(widths.len());
    for width in widths {
        if start > band.x && start + width > right {
            top += MARK_HEIGHT + MARK_GAP;
            start = band.x;
        }
        marks.push(area(start, top, width, MARK_HEIGHT));
        start += width + MARK_GAP;
    }
    Placed {
        people,
        marks,
        height: top + MARK_HEIGHT - band.y,
    }
}

/// The box of the mark that holds focus on the line under a playback row
/// whose foot is at `at`, which the focus outline goes around, or nothing
/// while focus is elsewhere.
pub fn focused(line: &Line, at: Point) -> Option<Rectangle> {
    let index = line.focus?;
    placed(line, band(at)).marks.get(index).copied()
}

/// Draw the line under a playback row whose foot is at `at`.
pub fn draw(frame: &mut canvas::Frame<Renderer>, line: &Line, at: Point, people: &Faces) {
    let held = line.focus.is_some();
    let track = bar(at, line.width, held);
    frame.fill_rectangle(track.position(), extent(track), track_color(held));
    let watched = area(
        track.x,
        track.y,
        track.width * line.share.clamp(0.0, 1.0),
        track.height,
    );
    if watched.width > 0.0 {
        frame.fill_rectangle(watched.position(), extent(watched), look::text());
    }

    let band = band(at);
    let ink = match held {
        true => look::text(),
        false => look::muted(),
    };
    let mut words_at = Point::new(band.x, band.center_y());
    if line.finished {
        let side = icon_side();
        icon::draw(
            frame,
            Icon::Check,
            area(words_at.x, band.center_y() - side / 2.0, side, side),
            ink,
        );
        words_at.x += side + CHECK_GAP;
    }
    let status = |point: Point, color: Color| {
        label(
            line.status,
            point,
            SIZE,
            color,
            Alignment::Left,
            Vertical::Center,
            f32::INFINITY,
        )
    };
    if line.halo {
        for point in clock::halo(words_at) {
            crate::views::ink::ink(frame, status(point, look::BACKGROUND));
        }
    }
    crate::views::ink::ink(frame, status(words_at, ink));

    let placed = placed(line, band);
    for ((viewer, words), face) in line.people.iter().zip(placed.people) {
        clock::strip::circle(frame, face, viewer, people);
        crate::views::ink::ink(
            frame,
            label(
                words,
                Point::new(face.x + FACE + FACE_GAP, face.center_y()),
                SIZE,
                ink,
                Alignment::Left,
                Vertical::Center,
                f32::INFINITY,
            ),
        );
    }

    for (index, (mark, shape)) in line.marks.iter().zip(placed.marks).enumerate() {
        one_mark(frame, mark, shape, line.focus == Some(index), people);
    }
}

// The track of the bar: faint at rest, brighter while a mark holds focus.
fn track_color(held: bool) -> Color {
    let muted = look::muted();
    match held {
        true => Color { a: 0.9, ..muted },
        false => look::faint(),
    }
}

/// Draw one mark in its box, for a page that stands a mark beside its
/// buttons and not on a status line. At rest it is a translucent plate with
/// a thin outline and muted words. Focused, it is a playback button: the
/// button's fill and full ink.
pub fn one_mark(
    frame: &mut canvas::Frame<Renderer>,
    mark: &Mark,
    shape: Rectangle,
    focused: bool,
    people: &Faces,
) {
    let slot = look::slot();
    let ink = match focused {
        true => {
            frame.fill_rectangle(shape.position(), extent(shape), slot);
            look::text()
        }
        false => {
            frame.fill_rectangle(shape.position(), extent(shape), Color { a: 0.8, ..slot });
            // The toolkit centres a stroke on its path, so the outline
            // follows a box inset by half its width to stay inside the
            // mark.
            let inset = area(
                shape.x + EDGE / 2.0,
                shape.y + EDGE / 2.0,
                shape.width - EDGE,
                shape.height - EDGE,
            );
            frame.stroke_rectangle(
                inset.position(),
                extent(inset),
                canvas::Stroke::default()
                    .with_color(Color {
                        a: 0.55,
                        ..look::muted()
                    })
                    .with_width(EDGE),
            );
            look::muted()
        }
    };
    let left = shape.x + PAD;
    let side = icon_side();
    icon::draw(
        frame,
        mark.icon,
        area(left, shape.center_y() - side / 2.0, side, side),
        ink,
    );
    crate::views::ink::ink(
        frame,
        label(
            mark.words,
            Point::new(left + side + icon_gap(), shape.center_y()),
            SIZE,
            ink,
            Alignment::Left,
            Vertical::Center,
            f32::INFINITY,
        ),
    );
    let width = clock::strip::circles_width(mark.to.len());
    let row = area(
        shape.x + shape.width - PAD - width,
        shape.center_y() - FACE / 2.0,
        width,
        FACE,
    );
    for (index, name) in mark.to.iter().enumerate() {
        let at = clock::strip::circle_in(row, index);
        clock::strip::circle(frame, at, &people.viewer(name), people);
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    const AT: Point = Point::new(96.0, 555.0);

    #[test]
    fn the_resting_bar_stands_a_lead_under_the_row_at_the_width_it_is_given() {
        assert_eq!(bar(AT, 806.0, false), area(96.0, 573.0, 806.0, 4.0));
    }

    #[test]
    fn a_held_bar_is_twice_as_tall_about_the_same_middle() {
        let rest = bar(AT, 806.0, false);
        let held = bar(AT, 806.0, true);
        assert_eq!(held.height, 8.0);
        assert_eq!(held.center_y(), rest.center_y());
        assert_eq!((held.x, held.width), (rest.x, rest.width));
    }

    #[test]
    fn the_line_stands_under_the_bar_and_the_block_ends_at_its_foot() {
        let band = band(AT);
        assert_eq!(band.y, 591.0);
        assert_eq!(band.y + band.height, AT.y + height());
        assert_eq!(height(), 84.0);
    }

    const WATCHED: Mark = Mark {
        icon: Icon::Check,
        words: "Mark watched",
        to: &[],
    };
    const CLEAR: Mark = Mark {
        icon: Icon::Undo,
        words: "Clear progress",
        to: &[],
    };
    const TELL: Mark = Mark {
        icon: Icon::Tell,
        words: "Recommend",
        to: &[],
    };

    // The text column of a film's page and the place its scrim gives the art
    // back, on the frame the browser draws at.
    const WIDTH: f32 = 806.0;
    const REACH: f32 = 1_209.0;

    // The line of a film with this status, for these people, with focus on
    // its first mark.
    fn line<'a>(status: &'a str, people: &'a [(Viewer, String)], marks: &'a [Mark]) -> Line<'a> {
        Line {
            share: 0.5,
            status,
            finished: false,
            people,
            marks,
            focus: Some(0),
            halo: false,
            width: WIDTH,
            reach: REACH,
        }
    }

    // A room of this many people who all stand here in the film.
    fn room(count: usize, words: &str) -> Vec<(Viewer, String)> {
        (0..count)
            .map(|index| {
                let viewer = Viewer {
                    name: format!("person-{index}"),
                    letter: "P".to_string(),
                };
                (viewer, words.to_string())
            })
            .collect()
    }

    #[test]
    fn the_marks_follow_the_status_a_gap_apart_and_the_outline_goes_around_one() {
        let marks = [WATCHED, CLEAR];
        let mut line = line("Half watched", &[], &marks);
        let first = focused(&line, AT).expect("the first mark");
        line.focus = Some(1);
        let second = focused(&line, AT).expect("the second mark");
        line.focus = None;

        let status = status_width("Half watched", false);
        assert_eq!(first.x, AT.x + status + STATUS_GAP);
        assert_eq!((first.y, first.height), (band(AT).y, MARK_HEIGHT));
        assert_eq!(second.x, first.x + first.width + MARK_GAP);
        assert_eq!(focused(&line, AT), None);
    }

    #[test]
    fn each_face_follows_the_status_and_the_marks_follow_the_last_person() {
        let people = [room(1, "68%").remove(0), room(1, "not started").remove(0)];
        let line = line("Not started together", &people, &[WATCHED]);
        let band = band(AT);
        let placed = placed(&line, band);

        let faces = &placed.people;
        assert_eq!(
            faces[0].x,
            AT.x + status_width(line.status, false) + PERSON_GAP
        );
        assert_eq!(faces[0].center_y(), band.center_y());
        assert_eq!(
            faces[1].x,
            faces[0].x + FACE + FACE_GAP + text::measured("68%", SIZE) + PERSON_GAP
        );
        let after = faces[1].x + FACE + FACE_GAP + text::measured("not started", SIZE);
        assert_eq!(placed.marks[0].x, after + STATUS_GAP);
    }

    // The marks follow a small room on its line, and take the next line
    // under a larger one. The people never pass the end of the bar, and the
    // marks never pass the end of the shade.
    #[test]
    fn a_line_of_any_room_stays_over_the_shade() {
        let told: Vec<String> = (0..6).map(|index| format!("person-{index}")).collect();
        let sent = Mark {
            words: "Recommended to",
            to: &told,
            ..TELL
        };
        let all = [WATCHED, CLEAR, sent];
        let cases: [(&str, usize, &str, &[Mark], usize); 7] = [
            ("Not started · 2h 32m", 0, "", &[WATCHED, TELL], 1),
            ("Watched · December 2026", 0, "", &[CLEAR, sent], 1),
            ("1:08:00 watched · 1h 24m remaining", 0, "", &all, 2),
            (
                "Watched together · December 2026",
                2,
                "watched",
                &[CLEAR, TELL],
                1,
            ),
            (
                "Watched together · December 2026",
                3,
                "watched",
                &[CLEAR, TELL],
                2,
            ),
            (
                "Not started together · 2h 32m",
                5,
                "not started",
                &[WATCHED, TELL],
                3,
            ),
            ("Not started together · 2h 32m", 8, "not started", &all, 3),
        ];
        for (status, count, words, marks, lines) in cases {
            let people = room(count, words);
            let line = line(status, &people, marks);
            let placed = placed(&line, band(AT));
            let mut tops: Vec<i32> = placed
                .people
                .iter()
                .map(|face| face.y as i32 - 11)
                .collect();
            tops.push(band(AT).y as i32);
            tops.extend(placed.marks.iter().map(|mark| mark.y as i32));
            tops.sort();
            tops.dedup();

            assert_eq!(tops.len(), lines, "{count} at {status}: {tops:?}");
            let person = FACE + FACE_GAP + text::measured(words, SIZE);
            assert!(
                placed
                    .people
                    .iter()
                    .all(|face| face.x + person <= AT.x + WIDTH)
            );
            assert!(
                placed
                    .marks
                    .iter()
                    .all(|mark| mark.x + mark.width <= AT.x + REACH)
            );
            assert_eq!(
                line.height() - height(),
                placed.marks[0].y - band(AT).y,
                "{count} at {status}"
            );
        }
    }

    #[test]
    fn a_longer_word_or_a_face_takes_a_wider_mark_and_a_check_widens_the_status() {
        let told = ["ada".to_string(), "bo".to_string()];
        let sent = Mark { to: &told, ..TELL };
        assert!(CLEAR.width() > WATCHED.width());
        assert_eq!(sent.width(), TELL.width() + TO_GAP + 2.0 * FACE + 6.0);
        assert_eq!(
            status_width("Watched", true),
            status_width("Watched", false) + icon_side() + CHECK_GAP
        );
    }
}
