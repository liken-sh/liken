// The strip: the browser's own layer across the top of every screen. On
// most screens it is at the right: the circles of the room, a magnifying
// glass at the clock's left, then the clock. A title's page draws its art at
// the right, so the strip is at the left there, over the page color: the
// clock, the circles, then the glass. On a search wall the glass
// expands into the text field, which draws leftward from the clock with
// the glass inside its left end. The browser's focus outline goes around
// whichever of the strip's two targets holds focus: the glass, or the
// field it expanded into, or the circles. It is the browser's layer and not a screen's, so
// every screen carries it in the same place and an up press that moves
// nothing on any screen reaches it.

use std::convert::Infallible;

use iced_wgpu::Renderer;
use iced_widget::canvas;
use iced_winit::core::{Color, Point, Rectangle, Theme, mouse};

use super::{SIZE, filling, left, middle, reading, widest};
use crate::audience::Viewer;
use crate::audience::faces::{Face, Faces};
use crate::clock::Time;
use crate::look::{self, Ink};
use crate::motion::Ring;
use crate::views::field::{self, TextField};
use crate::views::{area, screen, text};

/// The space between two parts of the strip: the circles, the glass or
/// the field, and the reading are this far apart. It is not a screen
/// margin. The screen's own side inset is `views::screen::MARGIN_X`, and
/// the two are separate measures.
pub const GAP: f32 = 32.0;

/// The side of the icon's square box. The icon is the size of the
/// reading beside it, so the two read as one strip.
pub const GLASS: f32 = SIZE;

// The circle's radius and the center it turns about, as shares of the
// box, and where the handle ends, so the icon scales with the box.
const RADIUS: f32 = 0.32;
const CENTER: f32 = 0.38;
const HANDLE: f32 = 0.94;

// The width of the circle's stroke and the handle's, thin enough that
// the icon stays lighter than the reading beside it.
const LINE: f32 = 2.0;

/// The side of the frame the strip is at.
#[derive(Debug, Clone, Copy, Default, PartialEq, Eq)]
pub enum Side {
    /// Over the page color of a title's page: the clock, the circles, then
    /// the glass, from the left margin.
    Left,
    /// On every other screen: the circles, the glass, then the clock, which
    /// ends on the right margin.
    #[default]
    Right,
}

// The middle of the line a strip at the left draws on. It is higher than the
// line at the right, so the logo of a page starts under it.
const LEFT_MIDDLE: f32 = 65.0;

impl Side {
    /// The middle of the line every part of the strip draws on.
    pub fn middle(self) -> f32 {
        match self {
            Self::Left => LEFT_MIDDLE,
            Self::Right => middle(),
        }
    }
}

/// The icon's box in a frame this wide, where no field expands it: a
/// margin to the left of the clock, on the same middle line, and at the left
/// a margin after the circles, or after the clock where the room is empty.
pub fn glass_at(side: Side, width: f32, circles: usize) -> Rectangle {
    let x = match (side, circles) {
        (Side::Right, _) => left(width) - GAP - GLASS,
        (Side::Left, 0) => after_the_clock(),
        (Side::Left, circles) => after_the_clock() + circles_width(circles) + GAP,
    };
    area(x, side.middle() - GLASS / 2.0, GLASS, GLASS)
}

// Where the parts after the clock start on a strip at the left: a gap after
// the widest reading, so they hold their place as the minute turns.
fn after_the_clock() -> f32 {
    screen::MARGIN_X + widest() + GAP
}

// The magnifying glass in its box: a circle, and a handle out along the
// diagonal from the circle's edge to the box's corner.
fn glass(frame: &mut canvas::Frame<Renderer>, at: Rectangle, ink: Color) {
    let side = at.width.min(at.height);
    let center = Point::new(at.x + side * CENTER, at.y + side * CENTER);
    let radius = side * RADIUS;
    let stroke = || {
        canvas::Stroke::default()
            .with_color(ink)
            .with_width(LINE)
            .with_line_cap(canvas::LineCap::Round)
    };
    frame.stroke(&canvas::Path::circle(center, radius), stroke());
    let step = radius * std::f32::consts::FRAC_1_SQRT_2;
    frame.stroke(
        &canvas::Path::line(
            Point::new(center.x + step, center.y + step),
            Point::new(at.x + side * HANDLE, at.y + side * HANDLE),
        ),
        stroke(),
    );
}

/// What the strip's focus stands on: one of two targets, not one per
/// person.
#[derive(Debug, Clone, Copy, Default, PartialEq, Eq)]
pub enum Target {
    /// The glass, or the field it expanded into.
    #[default]
    Glass,
    /// The circles of the room, as one target.
    Circles,
}

/// The strip as one frame draws it: the reading, the text of the search
/// wall on top of the stack or nothing where the top screen is not one,
/// the room, and which target holds the browser's focus.
pub struct Strip<'a> {
    pub time: Time,
    /// The side of the frame the strip is at.
    pub side: Side,
    /// The colors of the page under the strip.
    pub ink: Ink,
    pub field: Option<&'a TextField>,
    /// The target the focus mark goes on, or nothing while the strip does
    /// not hold the browser's focus.
    pub focus: Option<Target>,
    /// Each person in the room, in the order of the answer; the one
    /// [`Viewer::nobody`] where nobody is watching and the picker is not
    /// up; and none where the browser holds no answer.
    pub viewers: Vec<Viewer>,
    // Whether the viewers are the one "?" that stands for nobody, which
    // draws fainter than a person's circle.
    pub asking: bool,
    /// The mark of a catalog that is still arriving, and nothing where this
    /// screen has the whole of it.
    pub filling: Option<Ring>,
    /// The faces of the known people, which a circle draws in place of
    /// the letter.
    pub faces: &'a Faces,
}

/// The side of one circle of the room: the glass's own size, so the
/// circles and the glass read as one strip. A face draws across the whole
/// circle, because no stroke draws on a circle's rim. The focus mark goes
/// around the row, outside every circle, so no face covers it.
pub const CIRCLE: f32 = GLASS;

// The gap between two circles, narrow enough that the row reads as one
// thing.
const CIRCLE_GAP: f32 = 6.0;

// The width a row of this many circles takes, and nothing at all where
// the room is empty.
pub fn circles_width(count: usize) -> f32 {
    match count {
        0 => 0.0,
        _ => count as f32 * CIRCLE + (count - 1) as f32 * CIRCLE_GAP,
    }
}

/// The box this many circles take in a frame this wide: a row that ends a
/// margin before the glass, or at the left starts a margin after the clock,
/// and nothing at all where the room is empty.
pub fn circles_at(side: Side, width: f32, count: usize) -> Rectangle {
    let taken = circles_width(count);
    let x = match side {
        Side::Left => after_the_clock(),
        Side::Right => glass_at(side, width, count).x - GAP - taken,
    };
    area(x, side.middle() - CIRCLE / 2.0, taken, CIRCLE)
}

/// The box one circle of the row draws in.
pub fn circle_at(side: Side, width: f32, count: usize, index: usize) -> Rectangle {
    circle_in(circles_at(side, width, count), index)
}

// The box one circle of a row draws in, by its index, for a row that
// starts at this box.
pub fn circle_in(row: Rectangle, index: usize) -> Rectangle {
    area(
        row.x + index as f32 * (CIRCLE + CIRCLE_GAP),
        row.y,
        CIRCLE,
        CIRCLE,
    )
}

/// One circle of the room: the person's face, or a muted disc with the
/// letter in a dark ink on it, the way the strip, the continue-watching row's heading,
/// and a franchise page all draw a person.
pub fn circle(
    frame: &mut canvas::Frame<Renderer>,
    ink: &Ink,
    at: Rectangle,
    viewer: &Viewer,
    faces: &Faces,
) {
    drawn(
        frame,
        at,
        faces.face(viewer, CIRCLE),
        ink.muted,
        letter_on(ink),
    );
}

// The color of a letter on a disc of the page's own ink. The rule of a
// composed page is the page's color with a little ink in it, so the letter
// reads as cut out of the disc on a light page and on a dark one.
fn letter_on(ink: &Ink) -> Color {
    match *ink == Ink::black() {
        true => look::slot(),
        false => ink.rule,
    }
}

// One circle with this face on it. A letter draws on a disc of this fill,
// and the "?" of nobody draws in the faint fill.
fn drawn(
    frame: &mut canvas::Frame<Renderer>,
    at: Rectangle,
    face: Face<'_>,
    fill: Color,
    on: Color,
) {
    match face {
        Face::Picture(image) => {
            for (band, handle) in image.bands(at) {
                frame.draw_image(band, canvas::Image::new(handle));
            }
        }
        Face::Letter(letter) => disc(frame, at, &letter, fill, on),
    }
}

// A disc of this fill with the letter on it.
fn disc(frame: &mut canvas::Frame<Renderer>, at: Rectangle, letter: &str, fill: Color, on: Color) {
    frame.fill(
        &canvas::Path::circle(Point::new(at.center_x(), at.center_y()), at.width / 2.0),
        fill,
    );
    text::shown(
        frame,
        letter,
        area(
            at.x,
            at.center_y() - text::height(1, look::FACE) / 2.0,
            at.width,
            text::height(1, look::FACE),
        ),
        look::FACE,
        on,
    );
}

impl Strip<'_> {
    /// The box the focus mark goes around in a frame this wide, or nothing
    /// while the strip does not hold the browser's focus: the glass alone,
    /// the field the glass expanded into, or the row of circles. The strip
    /// draws no mark of its own; the browser's outline goes around this
    /// box.
    pub fn focused(&self, width: f32) -> Option<Rectangle> {
        match (self.focus?, self.field) {
            (Target::Glass, Some(_)) => Some(field::bounds(width)),
            (Target::Glass, None) => Some(glass_at(self.side, width, self.viewers.len())),
            (Target::Circles, None) if !self.viewers.is_empty() => {
                Some(circles_at(self.side, width, self.viewers.len()))
            }
            (Target::Circles, _) => None,
        }
    }

    /// What the circle at this index of the row draws.
    pub fn face(&self, index: usize) -> Face<'_> {
        let viewer = self.viewers.get(index).cloned().unwrap_or_default();
        self.faces.face(&viewer, CIRCLE)
    }
}

impl canvas::Program<Infallible, Theme, Renderer> for Strip<'_> {
    type State = ();

    fn draw(
        &self,
        _state: &Self::State,
        renderer: &Renderer,
        _theme: &Theme,
        bounds: Rectangle,
        _cursor: mouse::Cursor,
    ) -> Vec<canvas::Geometry<Renderer>> {
        let mut frame = canvas::Frame::new(renderer, bounds.size());
        let ink = &self.ink;
        match self.field {
            Some(field) => {
                field::draw(&mut frame, bounds.width, field);
                glass(
                    &mut frame,
                    field::icon(field::bounds(bounds.width)),
                    ink.muted,
                );
            }
            None => glass(
                &mut frame,
                glass_at(self.side, bounds.width, self.viewers.len()),
                ink.muted,
            ),
        }
        // The field draws leftward from the clock over the same band, so
        // the circles stand down while a search wall is on top.
        if !self.viewers.is_empty() && self.field.is_none() {
            let count = self.viewers.len();
            let fill = match self.asking {
                true => ink.faint,
                false => ink.muted,
            };
            for index in 0..count {
                drawn(
                    &mut frame,
                    circle_at(self.side, bounds.width, count, index),
                    self.face(index),
                    fill,
                    letter_on(ink),
                );
            }
        }
        if let Some(ring) = self.filling {
            let at = filling::at(
                self.side,
                bounds.width,
                self.field.is_some(),
                self.viewers.len(),
            );
            filling::draw(&mut frame, ink, at, ring);
        }
        reading(&mut frame, ink, self.side, bounds, self.time);
        vec![frame.into_geometry()]
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::views::band;
    use crate::views::clock::{right, room};

    const WIDTH: f32 = 1920.0;

    // The strip with focus on this target, over a search field or not,
    // with this many people in the room.
    fn focused_on(target: Target, field: Option<&TextField>, people: usize) -> Option<Rectangle> {
        let faces = Faces::default();
        let strip = Strip {
            time: Time::default(),
            side: Side::Right,
            ink: Ink::black(),
            field,
            focus: Some(target),
            viewers: vec![Viewer::nobody(); people],
            asking: false,
            filling: None,
            faces: &faces,
        };
        strip.focused(WIDTH)
    }

    #[test]
    fn the_outline_goes_around_the_target_that_holds_focus() {
        let field = TextField::default();
        let cases = [
            (
                Target::Glass,
                None,
                2,
                Some(glass_at(Side::Right, WIDTH, 0)),
            ),
            (Target::Glass, Some(&field), 2, Some(field::bounds(WIDTH))),
            (
                Target::Circles,
                None,
                2,
                Some(circles_at(Side::Right, WIDTH, 2)),
            ),
            (Target::Circles, None, 0, None),
            (Target::Circles, Some(&field), 2, None),
        ];
        for (target, field, people, around) in cases {
            assert_eq!(focused_on(target, field, people), around, "{target:?}");
        }
    }

    #[test]
    fn the_icon_stands_a_margin_to_the_left_of_the_clock() {
        let at = glass_at(Side::Right, WIDTH, 0);
        assert_eq!(at.x + at.width + GAP, left(WIDTH));
        assert_eq!(at.width, GLASS);
        assert_eq!(at.height, GLASS);
        assert_eq!(at.center_y(), middle());
        assert!(at.y > 0.0);
        assert!(at.y + at.height < band::HEIGHT);
    }

    #[test]
    fn the_circles_of_the_room_end_a_margin_before_the_glass() {
        let row = circles_at(Side::Right, WIDTH, 3);

        assert_eq!(row.x + row.width + GAP, glass_at(Side::Right, WIDTH, 0).x);
        assert_eq!(row.width, 3.0 * CIRCLE + 2.0 * CIRCLE_GAP);
        assert_eq!(row.height, CIRCLE);
        assert_eq!(row.center_y(), glass_at(Side::Right, WIDTH, 0).center_y());
    }

    #[test]
    fn a_room_of_nobody_takes_no_room() {
        let row = circles_at(Side::Right, WIDTH, 0);

        assert_eq!(row.width, 0.0);
        assert_eq!(row.x + GAP, glass_at(Side::Right, WIDTH, 0).x);
    }

    #[test]
    fn one_circle_sits_beside_the_next_and_the_last_ends_the_row() {
        let row = circles_at(Side::Right, WIDTH, 2);
        let first = circle_at(Side::Right, WIDTH, 2, 0);
        let last = circle_at(Side::Right, WIDTH, 2, 1);

        assert_eq!(first.x, row.x);
        assert_eq!(first.width, CIRCLE);
        assert_eq!(last.x, first.x + CIRCLE + CIRCLE_GAP);
        assert_eq!(last.x + last.width, row.x + row.width);
        assert_eq!(last.y, first.y);
    }

    #[test]
    fn the_field_reaches_the_same_margin_and_holds_the_icon_at_its_left_end() {
        let box_of = field::bounds(WIDTH);
        assert_eq!(box_of.x + box_of.width + GAP, left(WIDTH));
        assert_eq!(box_of.x + box_of.width + GAP + room(), right(WIDTH));

        let icon = field::icon(box_of);
        assert!(icon.x > box_of.x);
        assert!(icon.x + icon.width < box_of.x + box_of.width);
        assert_eq!(icon.width, GLASS);
        assert_eq!(icon.center_y(), box_of.center_y());
    }
}
