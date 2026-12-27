// The layers a page draws over itself while the loading state runs: the
// page's own ground again over everything the page drew, and over that
// the mark, the logo on its way to the centre, and the
// line under the mark that names the work where the logo names another.
//
// The ground is drawn a second time rather than the page being faded
// out block by block, because inside one layer the renderer draws every
// mesh, then every image, then every text, so nothing a page draws can
// cover its own text. A layer of its own can. The mark is the same rule
// again: it is a mesh, so a mark drawn beside the ground would be
// painted under it, and it takes a layer of its own over the art.

use std::cell::RefCell;
use std::convert::Infallible;

use iced_wgpu::Renderer;
use iced_widget::canvas;
use iced_winit::core::alignment::Vertical;
use iced_winit::core::text::Alignment;
use iced_winit::core::{Color, Point, Rectangle, Theme, mouse};

use liken_iced::mark;

use super::footing::Footing;
use super::{Tone, area, header, label, paint, text};
use crate::art::{Art, Image, Shown};
use crate::look::{self, Ink};

// The box the centred logo draws in, as a share of the frame. The logo
// keeps its own ratio inside it, so a wide logo takes the width and a
// tall one takes the height.
const LOGO_WIDTH: f32 = 0.34;
const LOGO_HEIGHT: f32 = 0.26;

// Where the foot of the logo sits, as a share of the height. The logo and
// the mark under it straddle the middle of the frame.
const LOGO_FOOT: f32 = 0.5;

// The span of the mark, as a share of the width.
const SPAN: f32 = 0.12;

// The space between the foot of the logo and the top of the mark, as a
// share of the height.
const GAP: f32 = 0.05;

// The width the centred name wraps in, as a share of the frame, where the
// item has no logo.
const NAME: f32 = 0.7;

// The line under the mark that names the work: the space between the
// foot of the mark's box and the top of the line, as a share of the
// height, and the width the line is cut to with an ellipsis, as a share of
// the width. The gap is smaller than the one over the mark, because the
// line belongs to the mark and the logo's foot does not. The pulse swells
// each tile about its own centre by up to a tenth, so the bottom tiles
// reach a few pixels past the box and the gap stays clear of them.
const LINE_GAP: f32 = 0.03;
const LINE_WIDTH: f32 = 0.5;

/// The loading state as one frame draws it.
#[derive(Debug, Clone, Copy, PartialEq)]
pub struct Curtain<'a> {
    /// How far the page has gone, from 0 whole to 1 fully away.
    pub away: f32,
    /// The clock the mark pulses on, in seconds.
    pub phase: f64,
    /// The work that starts, in the words drawn under the mark, and empty
    /// where the logo or the centred name already names it.
    pub line: &'a str,
    /// How far the line has faded in, from 0 to 1. It fades in from the
    /// second its words were set and leaves with the mark.
    pub named: f32,
}

/// What the layers of a page read off the page itself: the box the page draws
/// its logo in at this frame's bounds, which is where the logo starts its move
/// to the centre, and how far its ground has scrolled.
pub trait Head {
    /// The box the page's head draws in now, scroll included.
    fn head(&self, bounds: Rectangle) -> Rectangle;

    /// How far the page's ground has moved up out of the frame at this
    /// second.
    fn rise(&self, bounds: Rectangle, at: f64) -> f32;
}

/// The art layer of the loading state over one page.
pub struct Layer<'a, A> {
    /// The library the art paths resolve against.
    pub library: &'a str,
    /// What the page stands on, which draws again over the page's words.
    pub footing: &'a Footing,
    /// The second this frame draws.
    pub at: f64,
    /// The path of the logo file, empty where the item has none.
    pub logo: &'a str,
    /// The name a person reads, which the state centres where the item
    /// has no logo.
    pub name: &'a str,
    /// The store the logo comes from.
    pub store: &'a RefCell<A>,
    /// The page under this layer, which says where its logo sits now.
    pub head: &'a dyn Head,
    /// What this frame draws.
    pub curtain: Curtain<'a>,
}

impl<A> Clone for Layer<'_, A> {
    fn clone(&self) -> Self {
        *self
    }
}

impl<A> Copy for Layer<'_, A> {}

// The layer over the art: the mark, the logo on its way to the centre, the
// name where the item has no logo, and the line under the mark that names
// the work that starts. The mark is a mesh and the logo is an image, so the
// logo draws over the mark, and the mark sits under the logo where the two
// never overlap.
pub struct Front<'a, A>(pub Layer<'a, A>);

impl<A: Art> canvas::Program<Infallible, Theme, Renderer> for Layer<'_, A> {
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
        let away = self.away();
        if away <= 0.0 {
            return vec![frame.into_geometry()];
        }
        // The ground again, at the state's own opacity, over everything the
        // page drew. It is the picture the page already stands on, so only
        // the words leave.
        let rise = self.head.rise(bounds, self.at);
        self.footing.draw(&mut frame, bounds, rise, away);

        vec![frame.into_geometry()]
    }
}

impl<A: Art> canvas::Program<Infallible, Theme, Renderer> for Front<'_, A> {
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
        let layer = self.0;
        let away = layer.away();

        let store = &mut *layer.store.borrow_mut();

        // The mark stays in its place under the centre and fades in and
        // out there, at the state's own share, while the logo slides past
        // it to the centre. It swells at the state's own energy, so it is
        // at full swing while the state holds and it stills over the exit.
        let at = mark_box(bounds);
        let logo = layer.logo(store, bounds);
        mark::draw(
            &mut frame,
            at.center(),
            at.width,
            f64::from(away),
            layer.curtain.phase,
            away,
        );

        // The line leaves with the mark, because the two are one block
        // under the logo. It fades in from the second its words were set,
        // which is the press's own second for a press, and the second the
        // request lands for an offer taken off the player's display.
        text::centered(
            &mut frame,
            layer.curtain.line,
            line_band(bounds),
            look::FACTS,
            Color {
                a: layer.curtain.named.clamp(0.0, 1.0),
                ..Ink::black().text
            },
        );

        let named = match &logo {
            Shown::Ready((image, at)) => {
                let title = Title::of(image, layer.footing);
                if let Some(tone) = title.tone(away) {
                    paint(&mut frame, image, *at, tone);
                }
                !title.dimmed
            }
            Shown::Missing => true,
            Shown::Waiting => false,
        };
        if named {
            crate::views::ink::ink(
                &mut frame,
                label(
                    layer.name,
                    Point::new(bounds.center_x(), layer.centre(bounds)),
                    look::TITLE,
                    Color {
                        a: away,
                        ..Ink::black().text
                    },
                    Alignment::Center,
                    Vertical::Bottom,
                    bounds.width * NAME,
                ),
            );
        }

        vec![frame.into_geometry()]
    }
}

// Whether a logo can be seen where the loading state ends: over the dimmed art
// at the page's edge, and over the near black that the rest of the art goes
// down to. The logo stands in the middle of the frame and lies on both.
fn reads_in_the_dark(logo: &Image, footing: &Footing) -> bool {
    logo.reads_on(footing.dimmed()) && logo.reads_on(look::BACKGROUND)
}

// Where a logo can be seen: on the page as it is, and on the page with the
// lights down, where the loading state ends.
#[derive(Debug, Clone, Copy, PartialEq)]
struct Title {
    page: bool,
    dimmed: bool,
}

impl Title {
    fn of(logo: &Image, footing: &Footing) -> Self {
        Self {
            page: logo.reads_on(footing.top()),
            dimmed: reads_in_the_dark(logo, footing),
        }
    }

    // How the logo draws once the page has gone this far. The page under
    // these layers leaves its logo's box empty while the state runs, so a logo
    // that reads on both draws whole: there is one logo on the screen, and it
    // moves. One that reads only on the page fades out as the name fades in,
    // and one that reads only in the dark fades in.
    fn tone(self, away: f32) -> Option<Tone> {
        match (self.page, self.dimmed) {
            (true, true) => Some(Tone::Full),
            (true, false) => Some(Tone::At(1.0 - away)),
            (false, true) => Some(Tone::At(away)),
            (false, false) => None,
        }
    }
}

impl<A: Art> Layer<'_, A> {
    // How far the page has gone, from 0 whole to 1 fully away.
    fn away(&self) -> f32 {
        self.curtain.away.clamp(0.0, 1.0)
    }

    // Where the foot of the logo, or the base line of the name, sits.
    fn centre(&self, bounds: Rectangle) -> f32 {
        centre(bounds)
    }

    // The logo and the box it draws in at this point of the motion.
    //
    // The box comes from the shares of the frame and not from the size
    // the store decoded at, so a small logo file draws at the same share
    // of the width as a large one. The store fits a decode inside the box
    // it is asked for and never scales one up, and this state is one
    // image over a still frame, so the scale costs nothing to draw.
    fn logo(&self, store: &mut A, bounds: Rectangle) -> Shown<(Image, Rectangle)> {
        let page = self.head.head(bounds);
        let (width, height) = logo_decode(bounds);
        let image = match header::logo(store, self.library, self.logo, width, height) {
            Shown::Ready(image) => image,
            Shown::Waiting => return Shown::Waiting,
            Shown::Missing => return Shown::Missing,
        };
        let (width, height) = image.size();
        let ratio = height as f32 / width as f32;

        let to = fitted(
            bounds.width * LOGO_WIDTH,
            bounds.height * LOGO_HEIGHT,
            ratio,
        );
        let to = area(
            bounds.center_x() - to.0 / 2.0,
            self.centre(bounds) - to.1,
            to.0,
            to.1,
        );
        let from = header::within(&image, page, Vertical::Center);
        // A logo that gives way to the name stays where the page drew it.
        let share = match reads_in_the_dark(&image, self.footing) {
            true => self.away(),
            false => 0.0,
        };
        Shown::Ready((image, between(from, to, share)))
    }
}

// Where the foot of the logo, or the base line of the name, sits.
fn centre(bounds: Rectangle) -> f32 {
    bounds.y + bounds.height * LOGO_FOOT
}

// The box the mark draws in: centred across the frame, a gap under the
// logo's foot, at the mark's own ratio.
fn mark_box(bounds: Rectangle) -> Rectangle {
    let shape = mark::bounds();
    let span = bounds.width * SPAN;
    let height = span * shape.height / shape.width;
    area(
        bounds.center_x() - span / 2.0,
        centre(bounds) + bounds.height * GAP,
        span,
        height,
    )
}

// The band the line that names the work draws in: one line tall, a gap
// under the mark's box, centred across the frame.
fn line_band(bounds: Rectangle) -> Rectangle {
    let mark = mark_box(bounds);
    let width = bounds.width * LINE_WIDTH;
    area(
        bounds.center_x() - width / 2.0,
        mark.y + mark.height + bounds.height * LINE_GAP,
        width,
        text::height(1, look::FACTS),
    )
}

/// The size the logo is decoded at for a frame of these bounds: the box
/// it lands in at the centre. A page's head asks for the same decode and
/// draws it scaled down into its own box, so the head and the state draw
/// one image, and the state's logo never waits on a second decode while
/// the head falls back to text.
pub fn logo_decode(bounds: Rectangle) -> (u32, u32) {
    (
        (bounds.width * LOGO_WIDTH) as u32,
        (bounds.height * LOGO_HEIGHT) as u32,
    )
}

/// The largest width and height at this ratio that fit inside a box.
pub fn fitted(width: f32, height: f32, ratio: f32) -> (f32, f32) {
    match width * ratio <= height {
        true => (width, width * ratio),
        false => (height / ratio, height),
    }
}

// One rectangle on its way to another.
fn between(from: Rectangle, to: Rectangle, share: f32) -> Rectangle {
    let step = |from: f32, to: f32| from + (to - from) * share;
    area(
        step(from.x, to.x),
        step(from.y, to.y),
        step(from.width, to.width),
        step(from.height, to.height),
    )
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::art::{Ground, PageColor};

    fn flat(level: u8) -> Image {
        Image::new(1, 1, vec![level, level, level, 255].into())
    }

    fn page_of(level: u8) -> Footing {
        let color = Color::from_rgb8(level, level, level);
        Footing::on(Ground {
            image: flat(level),
            page: PageColor {
                pale: level > 0x80,
                top: color,
                foot: color,
                hue: 0.0,
                chroma: 0.0,
            },
            strip_dark: level > 0x80,
        })
    }

    fn from() -> Rectangle {
        area(120.0, 130.0, 400.0, 100.0)
    }

    fn to() -> Rectangle {
        area(760.0, 340.0, 640.0, 160.0)
    }

    #[test]
    fn the_start_of_the_move_is_where_the_page_draws_it() {
        assert_eq!(between(from(), to(), 0.0), from());
    }

    #[test]
    fn the_end_of_the_move_is_the_centre() {
        assert_eq!(between(from(), to(), 1.0), to());
    }

    #[test]
    fn the_middle_of_the_move_is_between_the_two() {
        let at = between(from(), to(), 0.5);
        assert_eq!(at, area(440.0, 235.0, 520.0, 130.0));
    }

    #[test]
    fn the_decode_is_the_centre_box_of_the_frame() {
        let bounds = area(0.0, 0.0, 1920.0, 1080.0);
        assert_eq!(logo_decode(bounds), (652, 280));
    }

    // At 1920 by 1080 the mark is 230 px wide and its box ends at 854 px,
    // so the line starts 32 px under it.
    #[test]
    fn the_line_draws_a_gap_under_the_mark() {
        let bounds = area(0.0, 0.0, 1920.0, 1080.0);
        let mark = mark_box(bounds);
        let band = line_band(bounds);

        assert_eq!(band.x, 480.0);
        assert_eq!(band.width, 960.0);
        assert!((band.y - (mark.y + mark.height + 32.4)).abs() < 1e-3);
    }

    // The room goes down over the page, so a logo that is plain on the page can
    // disappear in the dark. The name then takes its place.
    #[test]
    fn a_logo_is_judged_on_the_page_and_in_the_dark() {
        let cases = [
            ("white on dark", 0xff, 0x14, (true, true), Some(Tone::Full)),
            (
                "dark on mid",
                0x18,
                0x90,
                (true, false),
                Some(Tone::At(0.75)),
            ),
            (
                "dark on pale",
                0x18,
                0xf0,
                (true, false),
                Some(Tone::At(0.75)),
            ),
            (
                "white on pale",
                0xff,
                0xf0,
                (false, true),
                Some(Tone::At(0.25)),
            ),
            ("black on dark", 0x00, 0x14, (false, false), None),
        ];
        for (name, logo, page, (on_page, dimmed), tone) in cases {
            let title = Title::of(&flat(logo), &page_of(page));
            let want = Title {
                page: on_page,
                dimmed,
            };
            assert_eq!(title, want, "{name}");
            assert_eq!(title.tone(0.25), tone, "{name}");
        }
    }

    #[test]
    fn a_wide_logo_takes_the_width_of_its_box() {
        assert_eq!(fitted(640.0, 216.0, 0.25), (640.0, 160.0));
    }

    #[test]
    fn a_tall_logo_takes_the_height_of_its_box() {
        assert_eq!(fitted(640.0, 216.0, 1.0), (216.0, 216.0));
    }

    #[test]
    fn a_logo_smaller_than_its_box_still_fills_it() {
        assert_eq!(fitted(1280.0, 432.0, 0.25), (1280.0, 320.0));
    }
}
