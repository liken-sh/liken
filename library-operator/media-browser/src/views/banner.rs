// The banner is two primitives on two layers. A mesh in one layer
// draws under every image of that layer, so the backdrop takes a layer of
// its own. This module holds the frame's geometry, the backdrop under it,
// and the head, the facts, the genres, the scores, the tagline or the
// plot, and the indicators over it. The focus outline around the frame is the browser's own layer.

use iced_wgpu::Renderer;
use iced_widget::canvas;
use iced_winit::core::alignment::Vertical;
use iced_winit::core::{Color, Point, Rectangle};

use super::footing::Footing;
use super::stack::Stack;
use super::{Tone, area, extent, header, paint, pixels, ratings, text};
use crate::art::Art;
use crate::look::{self, Typeface};

// The share of the page's height the frame takes.
const SHARE: f32 = 0.40;

// The inset from the frame's left edge to its text and its indicators,
// and from its top edge to its first line.
const INSET: f32 = 64.0;
const TOP: f32 = 40.0;

// The width of the text column, which stays at the left of the art.
const COLUMN: f32 = 700.0;

// The space under the logo, and between two blocks of text.
const LOGO_GAP: f32 = 22.0;
const GAP: f32 = 10.0;

// The box a logo draws in.
const LOGO_WIDTH: f32 = 460.0;
const LOGO_HEIGHT: f32 = 100.0;

/// The size a banner's logo is decoded at.
pub const LOGO: (u32, u32) = (LOGO_WIDTH as u32, LOGO_HEIGHT as u32);

// The lines the tagline is cut to.
const TAGLINE_LINES: usize = 2;

// One indicator's size, the gap between two, and the space under the
// row before the frame's foot.
const INDICATOR_WIDTH: f32 = 36.0;
const INDICATOR_HEIGHT: f32 = 4.0;
const INDICATOR_GAP: f32 = 10.0;

// How much of the quiet ink the indicator of a title at rest takes.
const AT_REST: f32 = 0.45;
const FOOT: f32 = 28.0;

/// The height the frame takes on a page this tall. The least rounds up,
/// not to the nearest pixel, because a least that rounds down makes the
/// frame a fraction of a pixel shorter than its text, and the tagline's
/// last line then overlaps the indicators.
pub fn height(page: f32) -> f32 {
    (page * SHARE).round().max(least().ceil())
}

// The least the frame can be: the space over the head, the head, the
// facts line, the genres line, the ratings row, the tagline, the gaps
// between them, and the indicator row over the foot. The frame is one
// height for every title, so the genres and the tagline count as tall as
// the tallest script draws them. The facts are figures, so they count as one
// plain line. Every size here is a fixed number of pixels, so a page under
// about 1070 pixels tall takes this and not the
// share, and the column never runs into the indicators.
fn least() -> f32 {
    TOP + LOGO_HEIGHT
        + LOGO_GAP
        + text::height(1, look::FACTS)
        + GAP
        + text::tallest(1, look::FACTS)
        + GAP
        + ratings::HEIGHT
        + GAP
        + text::tallest(TAGLINE_LINES, look::TAGLINE)
        + INDICATOR_HEIGHT
        + FOOT
}

/// The indicator of one title, inside the frame's foot.
pub fn indicator(region: Rectangle, index: usize) -> Rectangle {
    area(
        region.x + INSET + index as f32 * (INDICATOR_WIDTH + INDICATOR_GAP),
        region.y + region.height - FOOT - INDICATOR_HEIGHT,
        INDICATOR_WIDTH,
        INDICATOR_HEIGHT,
    )
}

/// The under layer: the composed ground over the frame, the slot color until
/// it lands. An image draws over every mesh of its layer,
/// so it is here under the indicators and the mark and not on the over
/// layer with them.
pub fn backdrop(frame: &mut canvas::Frame<Renderer>, footing: &Footing, region: Rectangle) {
    match &footing.ground {
        Some(ground) => paint(frame, &ground.image, region, Tone::Full),
        None => frame.fill_rectangle(region.position(), extent(region), look::slot()),
    }
}

/// The frame's own fill at this opacity over the whole card, which a ground
/// that landed after a wait rises out of.
pub fn cover(frame: &mut canvas::Frame<Renderer>, region: Rectangle, opacity: f32) {
    let color = Color {
        a: opacity,
        ..look::slot()
    };
    frame.fill_rectangle(region.position(), extent(region), color);
}

/// One banner to draw over its backdrop: the current title's words, the
/// count, the current index, and the frame.
pub struct Banner<'a> {
    /// The library the art paths resolve against.
    pub library: &'a str,
    /// The logo path, empty where the title has none.
    pub logo: &'a str,
    /// The name, drawn where the title has no logo.
    pub name: &'a str,
    /// The facts line under the head.
    pub facts: &'a str,
    /// The genres on one line, cut with an ellipsis where they run past
    /// the column.
    pub genres: &'a str,
    /// The scores the ratings row draws. An empty slice draws no row and
    /// takes no height.
    pub ratings: &'a [ratings::Score],
    /// The tagline, empty where the title has none.
    pub tagline: &'a str,
    /// The plot, which draws where the title has no tagline.
    pub plot: &'a str,
    /// How many titles the banner holds.
    pub count: usize,
    /// The index of the title the frame shows.
    pub current: usize,
    /// The frame in the page's space.
    pub region: Rectangle,
}

/// The words under the ratings row and the face they draw in. A tagline
/// is the film's own words, so it draws in the italic, as a card's tagline
/// does. Most titles have no tagline, and the frame would then show an
/// empty band, so a title with none draws its plot in the roman face, cut
/// to the whole sentences the lines hold in a column this wide.
pub fn words(tagline: &str, plot: &str, column: f32) -> (String, Typeface) {
    match tagline.is_empty() {
        false => (tagline.to_string(), Typeface::italic(look::TAGLINE)),
        true => {
            let face = Typeface::regular(look::TAGLINE);
            (text::sentences(plot, face, column, TAGLINE_LINES), face)
        }
    }
}

/// The over layer: the head, the facts, the tagline or the plot, and the
/// indicators.
pub fn draw<A: Art>(
    frame: &mut canvas::Frame<Renderer>,
    footing: &Footing,
    store: &mut A,
    banner: &Banner<'_>,
) {
    let region = banner.region;
    let ink = &footing.ink;
    // A short window makes a narrow frame, whose text stops at its edge.
    let column = COLUMN.min(region.width - 2.0 * INSET);
    let head = area(
        region.x + INSET,
        region.y + TOP,
        LOGO_WIDTH.min(column),
        LOGO_HEIGHT,
    );
    header::title(
        frame,
        footing,
        store,
        &header::Title {
            library: banner.library,
            logo: banner.logo,
            name: banner.name,
            at: head,
            stands: Vertical::Top,
            decode: LOGO,
            width: column,
            lifted: false,
        },
    );
    let mut stack = Stack::new(Point::new(head.x, head.y + LOGO_HEIGHT + LOGO_GAP), GAP);

    let taken = text::block(
        frame,
        banner.facts,
        stack.at(),
        look::FACTS,
        ink.muted,
        column,
        1,
    );
    stack.add(taken);

    // The genres are cut to one line with an ellipsis, so a title with
    // many of them never pushes the blocks under it down.
    let taken = text::block(
        frame,
        &text::measured_cut(banner.genres, Typeface::regular(look::FACTS), column),
        stack.at(),
        look::FACTS,
        ink.muted,
        column,
        1,
    );
    stack.add(taken);

    let taken = ratings::draw(frame, ink, banner.ratings, stack.at());
    stack.add(taken);

    let (words, face) = words(banner.tagline, banner.plot, column);
    text::block_in(
        frame,
        &words,
        stack.at(),
        face,
        ink.text.color,
        column,
        TAGLINE_LINES,
    );

    for index in 0..banner.count {
        let bar = indicator(region, index);
        let color = match index == banner.current {
            true => ink.text.color,
            false => Color {
                a: AT_REST,
                ..ink.muted.color
            },
        };
        pixels::fill(frame, pixels::level(bar), color);
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn region() -> Rectangle {
        area(32.0, 104.0, 1856.0, height(1080.0))
    }

    #[test]
    fn a_title_with_a_tagline_shows_it_in_the_italic() {
        let (shown, face) = words("Some tagline.", "A plot. More plot.", 700.0);
        assert_eq!(
            (shown.as_str(), face),
            ("Some tagline.", Typeface::italic(look::TAGLINE))
        );
    }

    #[test]
    fn a_title_with_no_tagline_shows_its_plot_cut_to_whole_sentences() {
        let plot = "A spy goes to Harlem. ".repeat(12);
        let (shown, face) = words("", &plot, 700.0);
        assert_eq!(face, Typeface::regular(look::TAGLINE));
        assert!(shown.ends_with("Harlem."), "{shown}");
        assert!(
            text::wrapped(&shown, Typeface::regular(look::TAGLINE), 700.0).len() <= TAGLINE_LINES
        );
        assert!(shown.len() < plot.trim_end().len());
    }

    #[test]
    fn the_frame_takes_about_four_tenths_of_the_page() {
        assert_eq!(height(1080.0), 432.0);
    }

    #[test]
    fn a_short_page_gives_the_frame_the_height_its_text_needs() {
        assert_eq!(height(720.0), least().ceil());
        assert!(height(720.0) > 720.0 * SHARE);
    }

    #[test]
    fn the_indicators_stand_in_a_row_inside_the_frames_foot() {
        let region = region();
        let first = indicator(region, 0);
        let second = indicator(region, 1);
        assert_eq!(first.x, region.x + INSET);
        assert_eq!(second.x, first.x + INDICATOR_WIDTH + INDICATOR_GAP);
        assert_eq!(first.y, second.y);
        assert!(first.y + first.height < region.y + region.height);
        assert!(first.y > region.y + region.height / 2.0);
    }

    // The text column of a title that has every line and a tagline that runs
    // past its last one: the head, the facts line, the genres line, the
    // ratings row, the tagline, and a gap between each two of them.
    fn column(words: &str) -> f32 {
        let line = |size, cap| {
            let words = words.repeat(cap * 40);
            text::block_height(&words, Typeface::regular(size), COLUMN, cap)
        };
        TOP + LOGO_HEIGHT
            + LOGO_GAP
            + text::height(1, look::FACTS)
            + GAP
            + line(look::FACTS, 1)
            + GAP
            + ratings::HEIGHT
            + GAP
            + line(look::TAGLINE, TAGLINE_LINES)
    }

    // The room the frame leaves between the foot of the text column and
    // the indicator row on a page this tall.
    fn room(page: f32, words: &str) -> f32 {
        let region = area(32.0, 104.0, 1856.0, height(page));
        indicator(region, 0).y - (region.y + column(words))
    }

    #[test]
    fn the_text_and_the_indicators_stay_clear_of_each_other() {
        for words in ["words ", "བོད་སྐད་ ", "ภาษาไทย "] {
            for page in [1080.0, 720.0] {
                let room = room(page, words);
                assert!(room >= 0.0, "{words} at {page}: {room}");
            }
        }
    }
}
