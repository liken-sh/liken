// What a page draws at its head: the item's logo where the volume holds
// one that can be read on the page, and the item's title in large text where
// it does not.

use iced_wgpu::Renderer;
use iced_widget::canvas;
use iced_winit::core::alignment::Vertical;
use iced_winit::core::text::Alignment;
use iced_winit::core::{Point, Rectangle};

use super::footing::Footing;
use super::text::{self, script};
use super::{Tone, area, curtain, label, paint};
use crate::art::{Art, Image, Shown};
use crate::look::{Pen, Typeface};

/// What a page draws at its head.
pub struct Title<'a> {
    /// The library the art paths resolve against.
    pub library: &'a str,
    /// The path of the logo file, empty where the item has none.
    pub logo: &'a str,
    /// The name a person reads.
    pub name: &'a str,
    /// The box the logo draws in, at its left edge, and the box the title
    /// text is centred in down the page. The head takes the whole box
    /// whatever it draws, so nothing under it moves when a logo lands.
    pub at: Rectangle,
    /// Where a logo shorter than the box stands in it.
    pub stands: Vertical,
    /// The size the logo is decoded at. A page passes the loading state's
    /// size, [`crate::views::curtain::logo_decode`], so the head draws the
    /// decode the state will slide to the centre, scaled down into its box.
    pub decode: (u32, u32),
    /// The width the title text keeps to.
    pub width: f32,
    /// Whether the loading state has lifted the logo off the page. The
    /// state draws the logo itself on its way to the centre, so the head
    /// leaves the logo's box empty rather than draw a second one under
    /// it. A head with no logo draws its title as it always does, and
    /// the state fades that title under its own art.
    pub lifted: bool,
}

// The pen of a title. A title is regular at every size, and a long one shrinks
// past the size at which the page's own pen is semibold.
fn pen(footing: &Footing) -> Pen {
    Pen::regular(footing.ink.text.color)
}

/// Draw the head on this page. A logo on its way leaves its box empty,
/// because a title that drew as text first would turn into a logo a moment
/// later.
pub fn title<A: Art>(
    frame: &mut canvas::Frame<Renderer>,
    footing: &Footing,
    store: &mut A,
    head: &Title<'_>,
) {
    let (width, height) = head.decode;
    match readable(logo(store, head.library, head.logo, width, height), footing) {
        Shown::Waiting => return,
        Shown::Ready(logo) => {
            if !head.lifted {
                paint(
                    frame,
                    &logo,
                    within(&logo, head.at, head.stands),
                    Tone::Full,
                );
            }
            return;
        }
        Shown::Missing => {}
    }

    let size = size(head.name, head.width);
    crate::views::ink::ink(
        frame,
        label(
            &text::measured_cut(head.name, Typeface::regular(size), head.width),
            Point::new(
                head.at.x,
                head.at.center_y() + script::sink(head.name) * size,
            ),
            size,
            pen(footing),
            Alignment::Left,
            Vertical::Center,
            f32::INFINITY,
        ),
    );
}

// The logo this page can draw: none where the logo cannot be seen on the page,
// so the title draws as text.
fn readable(logo: Shown, footing: &Footing) -> Shown {
    match logo {
        Shown::Ready(logo) if !logo.reads_on(footing.top()) => Shown::Missing,
        logo => logo,
    }
}

/// Where a logo draws in its box: at the box's left edge, at its own ratio.
pub fn within(logo: &Image, at: Rectangle, stands: Vertical) -> Rectangle {
    let (width, height) = logo.size();
    let (width, height) = curtain::fitted(at.width, at.height, height as f32 / width as f32);
    let clear = at.height - height;
    let down = match stands {
        Vertical::Top => 0.0,
        Vertical::Center => clear / 2.0,
        Vertical::Bottom => clear,
    };
    area(at.x, at.y + down, width, height)
}

// The sizes a title draws at: the largest, the smallest, and the step between
// two of them.
const LARGEST: f32 = 76.0;
const SMALLEST: f32 = 32.0;
const STEP: f32 = 2.0;

// The largest size this name fits its width at, on one line. The letters of a
// tall script such as Tibetan start smaller, so they take no more height than
// the largest title in Latin letters.
fn size(name: &str, width: f32) -> f32 {
    let mut size = LARGEST * text::LEADING / script::leading(name);
    while size > SMALLEST && text::measured(name, Typeface::regular(size)) > width {
        size -= STEP;
    }
    size
}

/// The logo at this path, and none for a title that has no path.
pub fn logo<A: Art>(store: &mut A, library: &str, art: &str, width: u32, height: u32) -> Shown {
    match art.is_empty() {
        true => Shown::Missing,
        false => store.fitted(library, art, width, height),
    }
}

#[cfg(test)]
mod tests {
    use iced_winit::core::Color;

    use iced_winit::core::font::Weight;

    use super::*;
    use crate::art::{Ground, PageColor, Shape};

    #[test]
    fn a_wide_logo_stands_where_the_page_puts_it_in_its_box() {
        let logo = Image::new(400, 40, vec![255; 400 * 40 * 4].into());
        let at = area(96.0, 110.0, 560.0, 80.0);
        let cases = [(Vertical::Top, 110.0), (Vertical::Center, 122.0)];
        for (stands, top) in cases {
            let want = area(96.0, top, 560.0, 56.0);
            assert_eq!(within(&logo, at, stands), want, "{stands:?}");
        }
    }

    // One pixel of one gray.
    fn flat(level: u8) -> Image {
        Image::new(1, 1, vec![level, level, level, 255].into())
    }

    fn page_of(level: u8) -> Footing {
        let color = Color::from_rgb8(level, level, level);
        let ground = Ground {
            image: flat(level),
            page: PageColor {
                pale: level > 0x80,
                top: color,
                foot: color,
                hue: 0.0,
                chroma: 0.0,
            },
            strip_dark: level > 0x80,
        };
        Footing::on(ground, Shape::Film)
    }

    #[test]
    fn a_page_draws_the_logo_it_can_show_and_the_name_in_place_of_another() {
        let cases = [
            ("white on dark", 0xff, 0x14, true),
            ("black on pale", 0x00, 0xe0, true),
            ("white on pale", 0xff, 0xf0, false),
            ("black on dark", 0x00, 0x14, false),
        ];
        for (name, logo, page, drawn) in cases {
            let shown = readable(Shown::Ready(flat(logo)), &page_of(page));
            assert_eq!(matches!(shown, Shown::Ready(_)), drawn, "{name}");
        }
        let waiting = readable(Shown::Waiting, &page_of(0x14));
        assert!(matches!(waiting, Shown::Waiting));
    }

    #[test]
    fn a_title_on_a_pale_page_is_regular_at_every_size_it_shrinks_to() {
        let footing = page_of(0xe0);
        assert_eq!(
            footing.ink.text.face(SMALLEST).font.weight,
            Weight::Semibold
        );
        for size in [LARGEST, SMALLEST] {
            assert_eq!(pen(&footing).face(size), Typeface::regular(size));
        }
        assert_eq!(pen(&footing).color, footing.ink.text.color);
    }

    #[test]
    fn a_title_of_a_tall_script_takes_the_height_of_a_latin_one() {
        for name in ["བོད", "หมอ", "\u{627}\u{644}"] {
            let taken = size(name, 700.0) * script::leading(name);
            assert!((taken - LARGEST * text::LEADING).abs() < 0.01, "{name}");
        }
    }

    #[test]
    fn a_long_title_draws_smaller_until_it_fits_and_a_short_one_does_not() {
        assert_eq!(size("One", 700.0), LARGEST);
        let long = "A Long Title of a Film That Needs a Smaller Size";
        let fitted = size(long, 700.0);
        assert!(fitted < LARGEST);
        assert!(fitted == SMALLEST || text::measured(long, Typeface::regular(fitted)) <= 700.0);
    }
}
