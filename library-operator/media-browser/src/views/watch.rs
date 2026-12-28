// What stands beside and under a playback row: the mark that changes where
// the audience stands, a bar the width of the text column, the time the play
// would end, and the status of the work, with a face for each person at the
// screen and where that person stands. On a film's page the words have a line
// of their own under the bar, with the marks that have no room on the row. On
// a series' page all of it is on the row, because a row of stills
// starts close under the bar. A mark is smaller than a button and its words
// are quiet at rest, so it reads as bookkeeping beside the status and not as
// one more way to play. While a mark holds focus, the bar is twice as tall
// and the status takes full ink, so the person sees the progress the mark
// will change.

use iced_wgpu::Renderer;
use iced_widget::canvas;
use iced_winit::core::alignment::Vertical;
use iced_winit::core::font::Weight;
use iced_winit::core::text::Alignment;
use iced_winit::core::{Point, Rectangle};

use super::icon::{self, Icon};
use super::{area, buttons, clock, extent, label, pixels, progress, text};
use crate::audience::Viewer;
use crate::audience::faces::Faces;
use crate::look::{self, Ink, Pen, Typeface};

/// The space between the foot of the playback row and the top of the bar,
/// so the bar reads as a mark under the row and not as its edge.
pub const BAR_LEAD: f32 = 18.0;

// The height of the bar while a mark holds focus. It grows about the
// resting bar's middle, so nothing under it moves.
const BAR_HELD: f32 = 8.0;

// The space between the foot of the resting bar and the top of the line.
const LINE_LEAD: f32 = 10.0;

/// The height of a mark.
pub const MARK_HEIGHT: f32 = 48.0;

// The size of the status and of a mark's words, which `look` states.
const SIZE: f32 = look::STATUS;

// The space between the status and the first mark, and between two marks.
const STATUS_GAP: f32 = 28.0;
const MARK_GAP: f32 = 16.0;

// The space between two things on the playback row.
const ROW_GAP: f32 = buttons::GAP;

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
        2.0 * PAD
            + icon_side()
            + icon_gap()
            + text::measured(self.words, Typeface::regular(SIZE))
            + faces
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
    /// The weight of the page's small words, which the words of the line are
    /// placed for. A mark's words are on its plate and stay regular.
    pub weight: Weight,
    /// The width of the bar, which the people stay inside too. A page with
    /// nothing to play gives it none, and draws no bar.
    pub width: f32,
    /// The playback row the line belongs to.
    pub row: Row<'a>,
}

/// What the playback row holds after its buttons.
#[derive(Debug, Clone, Copy, PartialEq)]
pub struct Row<'a> {
    /// How far the buttons reach, with the gap after the last one.
    pub after: f32,
    /// How many of the marks, from the first, stand right after the buttons.
    pub marks: usize,
    /// The words that say when the play would end.
    pub ends: &'a str,
    /// How far from the row's left edge the marks under the bar may run. The
    /// words always stop where the bar does, because they stand on the page
    /// and a mark is a plate of its own.
    pub most: f32,
    /// Where the words and the other marks stand.
    pub status: Stands,
}

/// Where the words and the marks after the first stand.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Stands {
    /// On the playback row.
    OnTheRow,
    /// On a line of their own under the bar.
    UnderTheBar,
}

impl Line<'_> {
    // The face the words of the line draw in.
    fn face(&self) -> Typeface {
        Typeface::upright(SIZE, self.weight)
    }

    /// The height the block adds under a playback row: the lead, the bar,
    /// the lead under the bar, and every line of people and of marks.
    pub fn height(&self) -> f32 {
        placed(self, Point::ORIGIN).foot
    }

    /// Whether the row has room for the status. Where it has none, the page
    /// says it on a line of its own text.
    pub fn says_status(&self) -> bool {
        placed(self, Point::ORIGIN).status.is_some()
    }
}

/// The bar's box for a line under a playback row whose foot is at `at`, this
/// wide. A held bar is taller about the same middle.
pub fn bar(at: Point, width: f32, held: bool) -> Rectangle {
    let rest = area(at.x, at.y + BAR_LEAD, width, progress::HEIGHT);
    match held {
        false => rest,
        true => area(rest.x, rest.center_y() - BAR_HELD / 2.0, width, BAR_HELD),
    }
}

// The top of the first line under the bar.
fn line_top(at: Point) -> f32 {
    at.y + BAR_LEAD + progress::HEIGHT + LINE_LEAD
}

/// The width the status takes, its check included.
fn status_width(status: &str, finished: bool, face: Typeface) -> f32 {
    let check = match finished {
        true => icon_side() + CHECK_GAP,
        false => 0.0,
    };
    check + text::measured(status, face)
}

// The widest words that say when a play ends.
const WIDEST: &str = "ends 10:00 pm";

// The width the time a play ends takes. It is one width at any time of the
// day, so nothing after it moves when the minute turns.
fn ends_width(ends: &str, face: Typeface) -> f32 {
    text::measured(ends, face).max(text::measured(WIDEST, face))
}

// Where everything beside and under the row draws: the middle of the left
// edge of the words, the box of each person's face, the box of each mark, and
// the foot of all the lines.
#[derive(Default)]
struct Placed {
    ends: Option<Point>,
    status: Option<Point>,
    people: Vec<Rectangle>,
    marks: Vec<Rectangle>,
    foot: f32,
}

// Place everything about a playback row whose foot is at `at`.
fn placed(line: &Line, at: Point) -> Placed {
    let row = &line.row;
    let middle = at.y - buttons::HEIGHT / 2.0;
    let mut placed = Placed {
        foot: at.y + BAR_LEAD + progress::HEIGHT,
        ..Placed::default()
    };
    let mut left = at.x + row.after;
    let widths: Vec<f32> = line.marks.iter().map(Mark::width).collect();
    let (first, others) = widths.split_at(row.marks.min(widths.len()));
    for width in first {
        placed
            .marks
            .push(area(left, middle - MARK_HEIGHT / 2.0, *width, MARK_HEIGHT));
        left += width + ROW_GAP;
    }

    match row.status {
        Stands::OnTheRow => {
            let right = at.x + line.width;
            let ends = ends_width(row.ends, line.face());
            let status = status_width(line.status, line.finished, line.face());
            // The status says more than the time the play ends, so that time
            // gives way first.
            let says = !line.status.is_empty() && left + status <= right;
            let before = if says { ROW_GAP + status } else { 0.0 };
            if !row.ends.is_empty() && left + ends + before <= right {
                placed.ends = Some(Point::new(left, middle));
                left += ends + ROW_GAP;
            }
            if says {
                placed.status = Some(Point::new(left, middle));
                left += status + ROW_GAP;
            }
            for width in others {
                placed
                    .marks
                    .push(area(left, middle - MARK_HEIGHT / 2.0, *width, MARK_HEIGHT));
                left += width + MARK_GAP;
            }
        }
        Stands::UnderTheBar => under_the_bar(line, at, others, &mut placed),
    }
    placed
}

// Place the time the play ends under the bar, the status after it, the people
// after the status, and the marks after the people. A person who would run
// past the bar starts the next line. The marks stay together: they follow the
// people while there is room, and take the line under them where there is none
// or the room is large.
fn under_the_bar(line: &Line, at: Point, widths: &[f32], placed: &mut Placed) {
    let top = line_top(at);
    let mut lines = 0.0;
    let ends = match line.row.ends.is_empty() {
        true => 0.0,
        false => ends_width(line.row.ends, line.face()) + ROW_GAP,
    };
    let mut left = at.x + ends + status_width(line.status, line.finished, line.face());
    let mut faces = Vec::with_capacity(line.people.len());
    for (_, words) in line.people {
        let width = FACE + FACE_GAP + text::measured(words, line.face());
        let mut start = left + PERSON_GAP;
        if start + width > at.x + line.width {
            lines += 1.0;
            start = at.x;
        }
        faces.push((start, lines));
        left = start + width;
    }

    let taken = widths.iter().sum::<f32>() + MARK_GAP * widths.len().saturating_sub(1) as f32;
    let right = at.x + line.row.most;
    let beside = line.people.len() <= BESIDE && left + STATUS_GAP + taken <= right;
    // Words that share their line with a mark stand on the mark's middle.
    let height = match beside && !widths.is_empty() {
        true => MARK_HEIGHT,
        false => text::height(1, SIZE),
    };
    let middle = |line: f32| top + height / 2.0 + line * PEOPLE_PITCH;
    placed.ends = (ends > 0.0).then(|| Point::new(at.x, middle(0.0)));
    placed.status = Some(Point::new(at.x + ends, middle(0.0)));
    placed.people = faces
        .into_iter()
        .map(|(left, line)| area(left, middle(line) - FACE / 2.0, FACE, FACE))
        .collect();
    let foot = middle(lines) + height / 2.0;
    placed.foot = foot;
    if widths.is_empty() {
        return;
    }

    let (mut start, mut top) = match beside {
        true => (left + STATUS_GAP, foot - MARK_HEIGHT),
        false => (at.x, foot + MARKS_LEAD),
    };
    for width in widths {
        if start > at.x && start + width > right {
            top += MARK_HEIGHT + MARK_GAP;
            start = at.x;
        }
        placed.marks.push(area(start, top, *width, MARK_HEIGHT));
        start += width + MARK_GAP;
    }
    placed.foot = top + MARK_HEIGHT;
}

/// The box of the mark that holds focus about a playback row whose foot is
/// at `at`, which the focus outline goes around, or nothing while focus is
/// elsewhere.
pub fn focused(line: &Line, at: Point) -> Option<Rectangle> {
    let index = line.focus?;
    placed(line, at).marks.get(index).copied()
}

/// Draw everything beside and under a playback row whose foot is at `at`.
pub fn draw(
    frame: &mut canvas::Frame<Renderer>,
    ink: &Ink,
    line: &Line,
    at: Point,
    people: &Faces,
) {
    let held = line.focus.is_some();
    if line.width > 0.0 {
        let track = bar(at, line.width, held);
        pixels::fill(
            frame,
            pixels::level(track),
            match held {
                true => ink.held,
                false => progress::track_of(ink),
            },
        );
        let watched = area(
            track.x,
            track.y,
            track.width * line.share.clamp(0.0, 1.0),
            track.height,
        );
        if watched.width > 0.0 {
            pixels::fill(frame, pixels::level(watched), ink.text.color);
        }
    }

    let pen = match held {
        true => ink.text,
        false => ink.muted,
    };
    let placed = placed(line, at);
    if let Some(at) = placed.ends {
        words(frame, line.row.ends, at, ink.muted);
    }
    if let Some(mut at) = placed.status {
        if line.finished {
            let side = icon_side();
            icon::draw(
                frame,
                Icon::Check,
                area(at.x, at.y - side / 2.0, side, side),
                pen.color,
            );
            at.x += side + CHECK_GAP;
        }
        words(frame, line.status, at, pen);
    }
    for ((viewer, stands), face) in line.people.iter().zip(placed.people) {
        clock::strip::circle(frame, ink, face, viewer, people);
        let at = Point::new(face.x + FACE + FACE_GAP, face.center_y());
        words(frame, stands, at, pen);
    }
    for (index, (mark, shape)) in line.marks.iter().zip(placed.marks).enumerate() {
        one_mark(frame, mark, shape, line.focus == Some(index), people);
    }
}

// Words on one line, from the middle of their left edge.
fn words(frame: &mut canvas::Frame<Renderer>, content: &str, at: Point, pen: Pen) {
    crate::views::ink::ink(
        frame,
        label(
            content,
            at,
            SIZE,
            pen,
            Alignment::Left,
            Vertical::Center,
            f32::INFINITY,
        ),
    );
}

/// Draw one mark in its box. A mark is a dark plate on every page, the plate
/// of a playback button, so its words stay light: muted at rest, and full ink
/// while it holds focus.
fn one_mark(
    frame: &mut canvas::Frame<Renderer>,
    mark: &Mark,
    shape: Rectangle,
    focused: bool,
    people: &Faces,
) {
    frame.fill_rectangle(shape.position(), extent(shape), look::slot());
    let on_plate = Ink::black();
    let color = match focused {
        true => on_plate.text.color,
        false => look::ON_PLATE,
    };
    let left = shape.x + PAD;
    let side = icon_side();
    icon::draw(
        frame,
        mark.icon,
        area(left, shape.center_y() - side / 2.0, side, side),
        color,
    );
    crate::views::ink::ink(
        frame,
        label(
            mark.words,
            Point::new(left + side + icon_gap(), shape.center_y()),
            SIZE,
            Pen::regular(color),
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
        clock::strip::circle(frame, &on_plate, at, &people.viewer(name), people);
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

    // The text column of a film's page and how far its row may run, on the
    // frame the browser draws at.
    const WIDTH: f32 = 700.0;
    const MOST: f32 = 806.0;

    // The face the words of the line draw in on a dark page.
    const WORDS: Typeface = Typeface::regular(SIZE);

    // The line of a film with this status, for these people, with focus on
    // its first mark, which stands on the row.
    fn line<'a>(status: &'a str, people: &'a [(Viewer, String)], marks: &'a [Mark]) -> Line<'a> {
        Line {
            share: 0.5,
            status,
            finished: false,
            people,
            marks,
            focus: Some(0),
            weight: Weight::Normal,
            width: WIDTH,
            row: Row {
                after: 180.0,
                marks: 1,
                ends: "ends 10:42 pm",
                most: MOST,
                status: Stands::UnderTheBar,
            },
        }
    }

    // The same line on a series' page.
    fn on_the_row<'a>(status: &'a str, marks: &'a [Mark]) -> Line<'a> {
        let line = line(status, &[], marks);
        Line {
            row: Row {
                after: buttons::reach(&["Play"]),
                status: Stands::OnTheRow,
                ..line.row
            },
            ..line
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
    fn the_first_mark_stands_on_the_row_and_the_words_start_the_line_under_it() {
        let marks = [WATCHED, CLEAR];
        let mut line = line("Half watched", &[], &marks);
        let first = focused(&line, AT).expect("the first mark");
        let middle = AT.y - buttons::HEIGHT / 2.0;
        assert_eq!((first.x, first.center_y()), (AT.x + 180.0, middle));
        assert_eq!(first.height, MARK_HEIGHT);

        line.focus = Some(1);
        let second = focused(&line, AT).expect("the second mark");
        let placed = placed(&line, AT);
        let ends = placed.ends.expect("the time it ends");
        let status = placed.status.expect("the status");
        assert_eq!(ends.x, AT.x);
        let after = ends.x + ends_width(line.row.ends, WORDS);
        assert_eq!(status.x, after + ROW_GAP);
        assert_eq!(
            second.x,
            status.x + status_width("Half watched", false, WORDS) + STATUS_GAP
        );
        assert_eq!(second.y, line_top(AT));
        line.focus = None;
        assert_eq!(focused(&line, AT), None);
    }

    #[test]
    fn the_time_a_play_ends_takes_one_width_at_any_time_of_the_day() {
        let widest = text::measured(WIDEST, WORDS);
        for minute in 0..24 * 60 {
            let ends = clock_ends(minute);
            assert!(text::measured(&ends, WORDS) <= widest, "{ends}");
        }
    }

    fn clock_ends(minute: i64) -> String {
        crate::clock::ends(crate::clock::Time::default(), minute * 60)
    }

    #[test]
    fn a_status_alone_stands_close_under_the_bar_and_the_block_ends_with_it() {
        let line = line("Not started", &[], &[WATCHED]);
        let status = placed(&line, AT).status.expect("the status");
        assert_eq!(line_top(AT), 587.0);
        assert_eq!(status.y, line_top(AT) + text::height(1, SIZE) / 2.0);
        let foot = line_top(AT) + text::height(1, SIZE);
        assert!((AT.y + line.height() - foot).abs() < 1e-3);
    }

    // On a series' row the time a play ends gives way to a long status, and a
    // status with no room at all is left to the page.
    #[test]
    fn the_status_on_the_row_keeps_its_place_before_the_time_it_ends() {
        let cases = [
            ("Watched", true, true),
            ("Not started, a longer line", false, true),
            (
                "1:08:00 watched and an hour and more remaining",
                true,
                false,
            ),
        ];
        for (status, ends, says) in cases {
            let line = on_the_row(status, &[WATCHED]);
            let placed = placed(&line, AT);
            assert_eq!(placed.ends.is_some(), ends, "{status}");
            assert_eq!(line.says_status(), says, "{status}");
            assert_eq!(line.height(), BAR_LEAD + progress::HEIGHT);
        }
    }

    #[test]
    fn the_other_marks_of_a_series_row_follow_its_status() {
        let marks = [WATCHED, CLEAR, TELL];
        let placed = placed(&on_the_row("Not started", &marks), AT);
        let status = placed.status.expect("the status");
        let after = status.x + status_width("Not started", false, WORDS);
        assert_eq!(placed.marks[1].x, after + ROW_GAP);
        assert!(placed.marks.iter().all(|mark| mark.center_y() == status.y));
    }

    #[test]
    fn each_face_follows_the_status_and_the_words_of_the_person_before_it() {
        let people = [room(1, "68%").remove(0), room(1, "not started").remove(0)];
        let line = line("Not started together", &people, &[WATCHED]);
        let placed = placed(&line, AT);
        let faces = &placed.people;
        let status = placed.status.expect("the status");
        assert_eq!(
            faces[0].x,
            status.x + status_width(line.status, false, WORDS) + PERSON_GAP
        );
        assert!((faces[0].center_y() - status.y).abs() < 1e-3);
        assert_eq!(
            faces[1].x,
            faces[0].x + FACE + FACE_GAP + text::measured("68%", WORDS) + PERSON_GAP
        );
    }

    // The marks follow a small room on its line, and take the next line
    // under a larger one. The people never pass the end of the bar, the marks
    // never pass their own end, and no two things on the block cross.
    #[test]
    fn a_line_of_any_room_stays_within_its_reach() {
        let told: Vec<String> = (0..6).map(|index| format!("person-{index}")).collect();
        let sent = Mark {
            words: "Recommended to",
            to: &told,
            ..TELL
        };
        let all = [WATCHED, CLEAR, sent];
        let cases: [(&str, usize, &str, &[Mark]); 6] = [
            ("Not started · 2h 32m", 0, "", &[WATCHED, TELL]),
            ("1:08:00 watched · 1h 24m remaining", 0, "", &all),
            ("Watched together", 2, "watched", &[WATCHED, CLEAR, TELL]),
            ("Watched together", 3, "watched", &[WATCHED, CLEAR, TELL]),
            ("Not started together", 5, "not started", &[WATCHED, TELL]),
            ("Not started together", 8, "not started", &all),
        ];
        for (status, count, words, marks) in cases {
            let people = room(count, words);
            let line = line(status, &people, marks);
            let placed = placed(&line, AT);
            let person = FACE + FACE_GAP + text::measured(words, WORDS);
            let faces = placed
                .people
                .iter()
                .map(|face| area(face.x, face.y, person, FACE));
            assert!(
                faces
                    .clone()
                    .all(|face| face.x + face.width <= AT.x + WIDTH)
            );
            assert!(
                placed
                    .marks
                    .iter()
                    .all(|mark| mark.x + mark.width <= AT.x + MOST)
            );
            let boxes: Vec<Rectangle> = faces.chain(placed.marks.iter().copied()).collect();
            for (index, one) in boxes.iter().enumerate() {
                assert!(one.y + one.height <= placed.foot + 1e-3, "{count}: {one:?}");
                assert!(
                    boxes[index + 1..]
                        .iter()
                        .all(|other| one.intersection(other).is_none()),
                    "{count} at {status}"
                );
            }
        }
    }

    #[test]
    fn a_longer_word_or_a_face_takes_a_wider_mark_and_a_check_widens_the_status() {
        let told = ["ada".to_string(), "bo".to_string()];
        let sent = Mark { to: &told, ..TELL };
        assert!(CLEAR.width() > WATCHED.width());
        assert_eq!(sent.width(), TELL.width() + TO_GAP + 2.0 * FACE + 6.0);
        assert_eq!(
            status_width("Watched", true, WORDS),
            status_width("Watched", false, WORDS) + icon_side() + CHECK_GAP
        );
    }

    // The words of a pale page are wider, and the marks are regular on every page.
    #[test]
    fn a_semibold_line_is_placed_by_the_width_of_its_own_words() {
        let people = room(2, "68%");
        let marks = [WATCHED, CLEAR];
        let regular = line("Not started together", &people, &marks);
        let semibold = Line {
            weight: Weight::Semibold,
            ..line("Not started together", &people, &marks)
        };
        let (rest, wide) = (placed(&regular, AT), placed(&semibold, AT));
        let words = Typeface::upright(SIZE, Weight::Semibold);
        let status = wide.status.expect("the status");
        assert_eq!(
            status.x,
            AT.x + ends_width(regular.row.ends, words) + ROW_GAP
        );
        assert_eq!(
            wide.people[0].x,
            status.x + status_width(regular.status, false, words) + PERSON_GAP
        );
        assert!(wide.people[0].x > rest.people[0].x);
        assert_eq!(wide.marks[0], rest.marks[0]);
    }
}
