// What a title's page and the home page's banner stand on in one frame: the
// composed ground where it has landed, and the colors every view of the page
// draws with. The browser asks for the ground once a frame, before anything
// draws, and hands the answer to the page, the strip, and the outline, so
// the three always agree on whether the page is light or dark.

use iced_wgpu::Renderer;
use iced_widget::canvas;
use iced_winit::core::{Color, Rectangle, Size};

use super::{clock, extent};
use crate::art::{Ground, Shape};
use crate::look::{self, Ink};

/// One ground to ask the store for: the art, the shape it is composed in,
/// and the size in whole logical pixels. The prefetch and the page build the
/// same request, so the page finds the ground the prefetch composed.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Request {
    pub library: String,
    pub art: String,
    pub shape: Shape,
    pub size: (u32, u32),
}

impl Request {
    /// The ground of this art over a box of this size, or nothing for a title
    /// with no art. The size is rounded the way the harness rounds the window:
    /// a 1366 by 768 panel is 1920.9 logical pixels wide, and a size cut down
    /// to whole pixels would be another ground.
    pub fn of(library: &str, art: &str, shape: Shape, size: Size) -> Option<Self> {
        (!art.is_empty()).then(|| Self {
            library: library.to_string(),
            art: art.to_string(),
            shape,
            size: (size.width.round() as u32, size.height.round() as u32),
        })
    }
}

/// One logo to ask the store for, and the size it is decoded at. The browser
/// asks for it before the page draws, so the page knows whether its title is a
/// logo or text before it draws either.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Logo {
    pub library: String,
    pub art: String,
    pub size: (u32, u32),
}

// How far over its foot the art of a page starts to fade.
const FADE: f32 = 280.0;

/// Where the art of a ground ends, down a frame of this height. A card is art
/// to its foot.
pub fn art_foot(shape: Shape, height: f32) -> f32 {
    let share = match shape {
        Shape::Film => 750.0 / 1080.0,
        Shape::Series => 566.0 / 1080.0,
        Shape::Card => 1.0,
    };
    share * height
}

/// How far a page's ground has moved up at this scroll of the page. The art
/// ends lower than the first row stands, so the ground moves a little faster
/// than the page, and its art has left the frame when that row comes to rest
/// under the clock. `parked` is the scroll of that row.
pub fn rise(shape: Shape, scroll: f32, parked: f32, height: f32) -> f32 {
    if parked <= 0.0 || shape == Shape::Card {
        return scroll;
    }
    let more = (art_foot(shape, height) - parked).max(0.0);
    scroll + more * (scroll / parked).clamp(0.0, 1.0)
}

/// What this frame draws under the words of a page or of the banner.
#[derive(Debug, Clone, PartialEq)]
pub struct Footing {
    /// The composed ground, or nothing while it is on its way and where the
    /// title has none.
    pub ground: Option<Ground>,
    /// The colors of the words, the lines, and the focus on it.
    pub ink: Ink,
    /// The colors of the browser's strip over the art of it.
    pub strip: Ink,
    /// Whether the page draws its blocks. A page whose ground is on its way
    /// stays black for a moment first, so a ground that lands soon never
    /// shows light words that turn dark.
    pub words: bool,
    /// How far the page has risen out of black, from 0 to 1.
    pub risen: f32,
}

impl Default for Footing {
    fn default() -> Self {
        Self::black()
    }
}

impl Footing {
    /// Light words on black: every screen that composes no ground, and a
    /// page whose ground will not come.
    pub fn black() -> Self {
        Self {
            ground: None,
            ink: Ink::black(),
            strip: Ink::black(),
            words: true,
            risen: 1.0,
        }
    }

    /// The colors of this ground, which was composed in this shape. The home
    /// page's banner has the colors of a card, and the page of a title its own.
    pub fn on(ground: Ground, shape: Shape) -> Self {
        Self {
            ink: match shape {
                Shape::Card => Ink::card(&ground.page),
                Shape::Film | Shape::Series => Ink::on(&ground.page),
            },
            strip: Ink::over(&ground.page, ground.strip_dark),
            ground: Some(ground),
            ..Self::black()
        }
    }

    /// The colors of the strip with the ground moved up this far, in a frame
    /// of this height: the ones for the art, and the page's own once the art
    /// has gone from under it. They change as the fade at the art's foot goes
    /// by.
    pub fn strip_at(&self, shape: Shape, rise: f32, height: f32) -> Ink {
        let unit = height / 1080.0;
        let left = art_foot(shape, height) - rise - clock::middle() * unit;
        let gone = 1.0 - (left / (FADE * unit)).clamp(0.0, 1.0);
        self.strip.toward(&self.ink, look::eased(gone))
    }

    /// The color the page's logo stands on.
    pub fn top(&self) -> Color {
        self.ground
            .as_ref()
            .map_or(look::BACKGROUND, |ground| ground.page.top)
    }

    /// That color with the lights down, under the loading screen.
    pub fn dimmed(&self) -> Color {
        let [red, green, blue, _] = self.top().into_linear();
        let down = |part: f32| part * look::LIGHTS_FLOOR;
        Color::from_linear_rgba(down(red), down(green), down(blue), 1.0)
    }

    /// Whether the page is light, so a room that comes up onto it comes up
    /// slowly.
    pub fn pale(&self) -> bool {
        self.ground.as_ref().is_some_and(|ground| ground.page.pale)
    }

    /// Draw the ground over the whole of these bounds, moved up by `rise`,
    /// with the page's last color under its foot, and black where there is no
    /// ground. The page draws it whole, and the loading state draws it again
    /// over the page's words at the opacity those words leave by.
    pub fn draw(
        &self,
        frame: &mut canvas::Frame<Renderer>,
        bounds: Rectangle,
        rise: f32,
        opacity: f32,
    ) {
        let foot = self
            .ground
            .as_ref()
            .map_or(look::BACKGROUND, |ground| ground.page.foot);
        let foot = Color { a: opacity, ..foot };
        frame.fill_rectangle(bounds.position(), extent(bounds), foot);
        let Some(ground) = &self.ground else {
            return;
        };
        let at = Rectangle {
            y: bounds.y - rise,
            ..bounds
        };
        // Each band lands on whole panel pixels. The page scrolls through
        // fractions of a pixel, and two bands that meet inside one would show
        // a seam.
        for (band, handle) in ground.image.bands(at) {
            if band.y < bounds.y + bounds.height && band.y + band.height > bounds.y {
                frame.draw_image(band, canvas::Image::new(handle).snap(true).opacity(opacity));
            }
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    // The prefetch asks at the window's logical size, which the harness
    // rounds, and the page asks at its own bounds.
    #[test]
    fn a_page_and_its_prefetch_ask_for_one_ground() {
        for (width, height) in [(1366.0, 768.0), (1280.0, 720.0), (1920.0, 1080.0)] {
            let scale: f32 = height / 1080.0;
            let bounds = Size::new(width / scale, height / scale);
            let window = Size::new(bounds.width.round(), bounds.height.round());
            let asked = |size| Request::of("films", "backdrop.jpg", Shape::Film, size);
            assert_eq!(asked(bounds), asked(window), "{width} by {height}");
        }
    }

    #[test]
    fn a_title_with_no_art_asks_for_nothing() {
        let size = Size::new(1920.0, 1080.0);
        assert_eq!(Request::of("films", "", Shape::Film, size), None);
    }
}
