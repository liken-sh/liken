// The stripe: one heading over a scrolled row of headshots, each with a
// name and a part under it. A title's page draws one stripe per part at
// its end, and the stripe is built the way the set strip is, so the two
// read as parts of one page. The stripe draws no focus mark: it answers
// the box the browser's outline goes around.

use iced_wgpu::Renderer;
use iced_widget::canvas;
use iced_winit::core::alignment::Vertical;
use iced_winit::core::text::Alignment;
use iced_winit::core::{Point, Rectangle};

use super::{Card, Picture, Tone, area, artwork, label, scroll, text, wall};
use crate::art::Art;
use crate::look::{self, Ink, Typeface};

/// The height of a headshot. It is smaller than a strip's poster, so
/// the three stripes of a page take less than the episode wall above
/// them.
pub const HEADSHOT: f32 = 195.0;

/// The height the heading, the headshots, and the two caption
/// lines take together, so a page lays its stripes out before it draws.
pub const HEIGHT: f32 = HEADING + HEADSHOT + FOOT + CAPTIONS;

// The height the heading takes over the headshots.
const HEADING: f32 = 46.0;

// The gap between two headshots. A name draws a little wider than its
// headshot, and the gap is what gives a name of two ordinary words the
// room to draw whole. A taller headshot would give it the room too, and
// would push every row under the stripe down. Ten people and the edge of the
// next one show on a 1920 screen, and that edge says that the row goes on.
const GAP: f32 = 42.0;

// The space between a headshot and the first caption line under
// it.
const FOOT: f32 = 12.0;

// The height of the two caption lines, stated from the leading
// because the height a page reserves is a constant.
const CAPTIONS: f32 = 2.0 * look::FACE * text::LEADING;

/// The width of one headshot: the height at the wall's poster
/// ratio.
pub fn headshot_width() -> f32 {
    HEADSHOT / wall::POSTER
}

/// The distance from one headshot to the next.
pub fn pitch() -> f32 {
    headshot_width() + GAP
}

/// The band the headshots draw in, under the heading, which a
/// page reads to place the row.
pub fn row(region: Rectangle) -> Rectangle {
    area(region.x, region.y + HEADING, region.width, HEADSHOT)
}

/// The headshot of one index, in frame space after the scroll
/// that keeps the focused slot in view.
pub fn slot(region: Rectangle, count: usize, focus: Option<usize>, index: usize) -> Rectangle {
    placed(region, offset(region, count, focus), index)
}

// The headshot of one index, in frame space after this scroll.
fn placed(region: Rectangle, offset: f32, index: usize) -> Rectangle {
    area(
        region.x + index as f32 * pitch() - offset,
        row(region).y,
        headshot_width(),
        HEADSHOT,
    )
}

// How far the row has scrolled: the offset that keeps the focused
// slot in view, and none where nothing holds focus.
fn offset(region: Rectangle, count: usize, focus: Option<usize>) -> f32 {
    scroll::offset(focus.unwrap_or(0), count, pitch(), region.width)
}

/// One stripe to draw: the people, the one that holds focus, the
/// part the heading names, and the region it draws in.
pub struct Stripe<'a, T> {
    /// The people in the order the catalog answered them.
    pub people: &'a [T],
    /// The person that holds focus, or nothing while another row
    /// of the page holds it.
    pub focus: Option<usize>,
    /// The part the stripe is of, drawn over the headshots.
    pub heading: &'a str,
    /// The library the art paths resolve against.
    pub library: &'a str,
    /// The part of the frame the stripe draws in.
    pub region: Rectangle,
    /// How far the row has scrolled as this frame draws it, where the
    /// page eases the row toward `scrolled`'s answer, and nothing to draw
    /// the row at that answer.
    pub scroll: Option<f32>,
}

/// How far the row scrolls to rest with its focused headshot in view.
pub fn scrolled<T>(stripe: &Stripe<'_, T>) -> f32 {
    offset(stripe.region, stripe.people.len(), stripe.focus)
}

/// The headshot the focus outline goes around, where the row's scroll
/// comes to rest, or nothing while another row of the page holds focus.
pub fn focused<T>(stripe: &Stripe<'_, T>) -> Option<Rectangle> {
    let index = stripe.focus.filter(|index| *index < stripe.people.len())?;
    Some(placed(stripe.region, scrolled(stripe), index))
}

/// Draw the stripe. Only the headshots inside the region become
/// geometry, so a cast of any length costs one row of slots.
pub fn draw<T: Card, A: Art>(
    frame: &mut canvas::Frame<Renderer>,
    ink: &Ink,
    store: &mut A,
    stripe: &Stripe<'_, T>,
) {
    crate::views::ink::ink(
        frame,
        label(
            stripe.heading,
            Point::new(stripe.region.x, stripe.region.y),
            look::HEADING,
            ink.muted,
            Alignment::Left,
            Vertical::Top,
            stripe.region.width,
        ),
    );

    let count = stripe.people.len();
    let offset = stripe.scroll.unwrap_or_else(|| scrolled(stripe));
    let range = scroll::visible(offset, stripe.region.width, pitch(), count, 1);

    for index in range {
        let person = &stripe.people[index];
        let slot = placed(stripe.region, offset, index);
        artwork(
            frame,
            ink,
            store,
            Picture {
                library: stripe.library,
                art: person.art(),
                name: person.name(),
            },
            slot,
            Tone::Full,
        );
        let name = captioned(slot);
        let cut = |line: &str, face: Typeface| text::measured_cut(line, face, name.width);
        let called = cut(person.name(), ink.text.face(look::FACE));
        text::shown(frame, &called, name, look::FACE, ink.text);
        // The second line draws the way a card's does, small, faint, and
        // italic, so a headshot and a poster read as one.
        let italic = Typeface::italic(look::FACE);
        let detail = cut(person.detail(), italic);
        text::faced(frame, &detail, under(name), italic, ink.faint.color);
    }
}

// The least space between two captions side by side.
const CLEAR: f32 = 11.0;

// The band the first caption line draws in, under the headshot. It is a
// little wider than the headshot, and clear of its neighbour's.
fn captioned(slot: Rectangle) -> Rectangle {
    let width = pitch() - CLEAR;
    area(
        slot.center_x() - width / 2.0,
        slot.y + slot.height + FOOT,
        width,
        text::height(1, look::FACE),
    )
}

// The band the second caption line draws in, under the first.
fn under(band: Rectangle) -> Rectangle {
    area(band.x, band.y + band.height, band.width, band.height)
}

#[cfg(test)]
mod tests {
    use iced_winit::core::font::Weight;

    use super::*;
    use crate::views::{REACH, strip};

    // The region a page gives one stripe on a 1920 screen.
    fn region() -> Rectangle {
        area(120.0, 400.0, 1680.0, HEIGHT)
    }

    #[test]
    fn a_headshot_keeps_the_walls_poster_ratio() {
        assert_eq!(HEADSHOT / headshot_width(), wall::POSTER);
        const { assert!(HEADSHOT < strip::POSTER) };
    }

    #[test]
    fn the_height_is_the_heading_the_headshot_and_two_caption_lines() {
        assert_eq!(
            HEIGHT,
            HEADING + HEADSHOT + FOOT + text::height(2, look::FACE)
        );
    }

    #[test]
    fn a_caption_is_cut_inside_its_own_column_and_clear_of_the_next() {
        let first = captioned(slot(region(), 4, None, 0));
        let second = captioned(slot(region(), 4, None, 1));
        assert!(second.x - (first.x + first.width) >= 11.0);
        for line in [
            "Wilhelmina Wainwright",
            "MMMMMMMMMMMMMMMM",
            "Dr. Ada Marlowe",
        ] {
            let cut = text::measured_cut(line, Typeface::regular(look::FACE), first.width);
            assert!(
                text::measured(&cut, Typeface::regular(look::FACE)) <= first.width,
                "{cut}"
            );
        }
    }

    // The names of ordinary length on one row, in both weights a page draws
    // them in.
    #[test]
    fn a_name_of_two_ordinary_words_draws_whole() {
        let band = captioned(slot(region(), 4, None, 0));
        for weight in [Weight::Normal, Weight::Semibold] {
            let face = Typeface::upright(look::FACE, weight);
            for name in ["Anna Lindqvist", "Celeste Moreau", "Robert Wiene"] {
                assert_eq!(text::measured_cut(name, face, band.width), name);
            }
        }
    }

    // The row is the width of the content of a 1920 screen.
    #[test]
    fn a_row_shows_ten_whole_people_and_the_edge_of_the_next() {
        let content = crate::views::screen::region(area(0.0, 0.0, 1920.0, 1080.0));
        let tenth = slot(content, 60, None, 9);
        assert!(tenth.x + tenth.width <= content.x + content.width);
        assert!(slot(content, 60, None, 10).x < content.x + content.width);
    }

    #[test]
    fn the_row_sits_under_the_heading() {
        let row = row(region());
        assert_eq!(row.y, region().y + HEADING);
        assert_eq!(row.height, HEADSHOT);
        assert_eq!(row.width, region().width);
    }

    #[test]
    fn slots_sit_beside_each_other_by_the_pitch() {
        let first = slot(region(), 4, None, 0);
        let second = slot(region(), 4, None, 1);
        assert_eq!(first.x, region().x);
        assert_eq!(second.x, first.x + pitch());
        assert_eq!(second.y, first.y);
        assert_eq!(first.width, headshot_width());
        assert_eq!(first.height, HEADSHOT);
    }

    #[test]
    fn a_stripe_that_fits_the_region_never_scrolls() {
        assert_eq!(slot(region(), 4, Some(3), 0).x, region().x);
    }

    #[test]
    fn a_stripe_longer_than_the_region_scrolls_its_focus_into_view() {
        let last = slot(region(), 60, Some(59), 59);
        assert!(last.x + last.width <= region().x + region().width);
        assert!(slot(region(), 60, Some(59), 0).x < region().x);
    }

    #[test]
    fn a_stripe_with_no_focus_starts_at_its_first_slot() {
        assert_eq!(slot(region(), 60, None, 0).x, region().x);
    }

    // A stripe of sixty people with focus on the last of them, which
    // scrolls the row to its end.
    fn at_the_end(people: &[()]) -> Stripe<'_, ()> {
        Stripe {
            people,
            focus: Some(people.len() - 1),
            heading: "Cast",
            library: "",
            region: region(),
            scroll: None,
        }
    }

    #[test]
    fn the_outline_goes_around_the_focused_headshot_where_the_scroll_lands() {
        let people = [(); 60];
        let mut stripe = at_the_end(&people);
        let landed = slot(region(), 60, Some(59), 59);
        assert_eq!(focused(&stripe), Some(landed));

        // A row drawn part way through its scroll still answers the place
        // the scroll lands, so the outline travels to the headshot's last
        // place.
        stripe.scroll = Some(0.0);
        assert_eq!(focused(&stripe), Some(landed));
        assert_eq!(scrolled(&stripe), region().x + 59.0 * pitch() - landed.x);

        stripe.focus = None;
        assert_eq!(focused(&stripe), None);
    }

    #[test]
    fn a_headshot_has_room_beside_it_for_the_mark() {
        const { assert!(GAP / 2.0 > REACH) };
    }

    #[test]
    fn the_two_caption_lines_sit_under_the_headshot_in_order() {
        let slot = slot(region(), 4, None, 0);
        let name = captioned(slot);
        let part = under(name);
        assert!(name.y > slot.y + slot.height);
        assert_eq!(part.y, name.y + name.height);
        assert!((part.y + part.height - (region().y + HEIGHT)).abs() < 1e-3);
    }
}
