//! The picture: which page a status gets, how large everything is, and what
//! is drawn again when something moves.

pub mod border;
pub mod foot;
pub mod meters;
pub mod pen;
pub mod statement;

use iced_wgpu::Renderer;
use iced_widget::canvas::{self, Cache, Frame};
use iced_winit::core::{Point, Rectangle, Size, Theme, mouse};

use self::meters::Meters;
use crate::dark;
use crate::elapsed;
use crate::look;
use crate::meter::Reading;
use crate::studio::{Status, Studio};
use crate::words::Words;

/// A surface that is wider than this, in heights, puts its parts side by
/// side. Stacked, they would be too small to read across a room.
const WIDE: f32 = 2.4;

/// How much larger text is on a wide surface.
const WIDE_TEXT: f32 = 1.5;

/// How the canvas fits a surface.
#[derive(Debug, Clone, Copy, PartialEq)]
pub struct Layout {
    pub size: Size,
    /// The length in pixels of one canvas pixel.
    pub unit: f32,
    pub wide: bool,
}

impl Layout {
    pub fn new(size: Size) -> Self {
        let surface = (size.width as u32, size.height as u32);
        Self {
            size,
            unit: size.height.max(1.0) / look::CANVAS_HEIGHT,
            wide: look::canvas_width(surface) > look::CANVAS_HEIGHT * WIDE,
        }
    }

    /// The length on the surface of a length on the canvas. The drawing code
    /// scales each length by this and doesn't scale the frame, because a
    /// scaled frame of `iced_wgpu` doesn't scale the width at which a text
    /// breaks.
    pub fn of(&self, length: f32) -> f32 {
        length * self.unit
    }

    /// The length on the surface of a size of text, or of something that has
    /// to fit around text. A wide surface has few rows for its size, so the
    /// type that is right on a 16:9 monitor would be too small on it.
    pub fn text(&self, size: f32) -> f32 {
        self.of(size) * if self.wide { WIDE_TEXT } else { 1.0 }
    }

    /// The part of the surface inside the margins, where all text is.
    pub fn inside(&self) -> Rectangle {
        let across = self.of(look::MARGIN_X);
        let down = self.of(look::MARGIN_Y);
        Rectangle {
            x: across,
            y: down,
            width: (self.size.width - 2.0 * across).max(1.0),
            height: (self.size.height - 2.0 * down).max(1.0),
        }
    }
}

/// Moves the edges of a rectangle to whole pixels, so they are sharp.
pub fn snapped(shape: Rectangle) -> (Point, Size) {
    let (left, top) = (shape.x.round(), shape.y.round());
    let right = (shape.x + shape.width).round();
    let bottom = (shape.y + shape.height).round();
    (Point::new(left, top), Size::new(right - left, bottom - top))
}

/// The parts that move while a session is being recorded.
#[derive(Debug, Clone, PartialEq)]
pub struct Moving {
    pub elapsed: String,
    pub readings: Vec<Reading>,
}

/// Everything that one picture depends on. Two equal pages draw the same
/// pixels, so the screen draws only when this changes.
#[derive(Debug, Clone, PartialEq)]
pub struct Page {
    pub words: Words,
    /// The screen is black, and nothing of the words is on it.
    pub dark: bool,
    /// `None` outside Recording, when nothing on the page moves.
    pub moving: Option<Moving>,
}

impl Page {
    pub fn of(studio: &Studio, at: f64) -> Self {
        let words = Words::of(studio, at);
        let moving = (words.status == Status::Recording).then(|| Moving {
            elapsed: elapsed::text(studio.elapsed(at).unwrap_or_default()),
            readings: studio.readings(at),
        });
        Self {
            words,
            dark: dark::covers(studio, at),
            moving,
        }
    }
}

/// Draws a page on a canvas. `still` keeps the geometry of everything that
/// doesn't move, and whoever owns it clears it when the words change. Most
/// of the text is in it, so a frame of the meters shapes little text.
pub struct Picture<'a> {
    pub page: &'a Page,
    pub still: &'a Cache<Renderer>,
}

impl<Message> canvas::Program<Message, Theme, Renderer> for Picture<'_> {
    type State = ();

    fn draw(
        &self,
        _state: &Self::State,
        renderer: &Renderer,
        _theme: &Theme,
        bounds: Rectangle,
        _cursor: mouse::Cursor,
    ) -> Vec<canvas::Geometry<Renderer>> {
        if self.page.dark {
            return Vec::new();
        }
        let layout = Layout::new(bounds.size());
        let words = &self.page.words;

        let still = self.still.draw(renderer, bounds.size(), |frame| {
            border::draw(frame, &layout, words.status);
            foot::draw(frame, &layout, words);
            let below = statement::draw(frame, &layout, words);
            if words.status == Status::Recording {
                Meters::new(&layout, &words.tracks, below).still(frame);
            }
        });
        let Some(moving) = &self.page.moving else {
            return vec![still];
        };
        let mut frame = Frame::new(renderer, bounds.size());
        statement::time(&mut frame, &layout, words, &moving.elapsed);
        let below = statement::below(&layout, words);
        Meters::new(&layout, &words.tracks, below).moving(&mut frame, &moving.readings);
        vec![still, frame.into_geometry()]
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn layout(width: f32, height: f32) -> Layout {
        Layout::new(Size::new(width, height))
    }

    #[test]
    fn the_canvas_is_1080_rows_tall() {
        assert_eq!(layout(1920.0, 1080.0).unit, 1.0);
        assert_eq!(layout(3840.0, 2160.0).unit, 2.0);
    }

    #[test]
    fn only_a_very_wide_surface_puts_the_parts_side_by_side() {
        let cases = [
            ((1920.0, 1080.0), false),
            ((2560.0, 1080.0), false),
            ((1280.0, 400.0), true),
            ((800.0, 1280.0), false),
        ];
        for ((width, height), want) in cases {
            assert_eq!(layout(width, height).wide, want, "{width}x{height}");
        }
    }

    #[test]
    fn a_wide_surface_has_larger_text() {
        assert_eq!(layout(1920.0, 1080.0).text(26.0), 26.0);
        assert_eq!(layout(4000.0, 1080.0).text(26.0), 39.0);
    }

    #[test]
    fn every_surface_has_room_inside_the_border() {
        for (width, height) in [
            (1920.0, 1080.0),
            (1280.0, 400.0),
            (800.0, 1280.0),
            (1.0, 1.0),
        ] {
            let layout = layout(width, height);
            let inside = layout.inside();
            assert!(layout.unit > 0.0, "{width}x{height}");
            assert!(inside.width >= 1.0 && inside.height >= 1.0);
        }
    }

    #[test]
    fn a_shape_snaps_to_whole_pixels_without_a_gap_to_its_neighbor() {
        let shape = |x: f32| Rectangle {
            x,
            y: 0.4,
            width: 10.3,
            height: 2.0,
        };
        let (first, size) = snapped(shape(0.0));
        let (second, _) = snapped(shape(10.3));
        assert_eq!((first, size), (Point::ORIGIN, Size::new(10.0, 2.0)));
        assert_eq!(first.x + size.width, second.x);
    }
}
