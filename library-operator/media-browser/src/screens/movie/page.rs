// The movie page's front layer: a scrolled stack of blocks over the ground
// the page stands on. Every block is measured before anything draws, so a
// movie with no tagline, no set, or no credits leaves no hole where they would
// have been. The measure gives every block its place, and the focused block
// decides how far the stack has scrolled. The ground moves up with it.
//
// The browser's strip draws the clock, the glass, and the people at the top
// right of the frame with no plate under them. A row that scrolled up under the
// strip would put a headshot under the clock. So a scrolled page shows its
// blocks only under the line `VIEWPORT_TOP`, and a row leaves the view at that
// line.

use crate::audience::faces::Faces;
use std::cell::RefCell;
use std::convert::Infallible;

use iced_wgpu::Renderer;
use iced_widget::canvas;
use iced_winit::core::alignment::Vertical;
use iced_winit::core::{Point, Rectangle, Theme, mouse};

use super::super::Item;
use super::super::franchise::strips::Place;
use super::super::stripes::Face;
use super::{Focus, Movie, alike, row, watch};
use crate::art::{Art, Shape};
use crate::clock::Time;
use crate::look::{self, Typeface};
use crate::views::across::Across;
use crate::views::footing::{self, Footing};
use crate::views::ink;
use crate::views::{
    area, band, buttons, byline, card, clock, curtain, header, people, ratings, screen, strip,
    text, watch as line,
};

// The width of the column of text. The page keeps its own color this far, and
// past it the art shows, so no words that stand on the page run past it. A
// button and a mark have a plate of their own, and so the playback row and the
// marks under its bar may.
const COLUMN: f32 = 700.0;
const ROW_WIDTH: f32 = 806.0;
const MARKS_WIDTH: f32 = 1060.0;

// The box a logo draws in, and its top. A logo stands at the middle of the
// box, which is on the line of the strip's clock, as the heading of every wall
// is.
const LOGO_WIDTH: f32 = 460.0;
const LOGO_HEIGHT: f32 = 80.0;
const LOGO_TOP: f32 = clock::middle() - LOGO_HEIGHT / 2.0;

// The top of the first line under the logo.
const FACTS_TOP: f32 = 169.0;

// The space between two blocks of text, and over the playback row.
const GAP: f32 = 8.0;
const ROW_LEAD: f32 = 16.0;

// The face of the tagline. It is the film's own words, so it draws in the
// italic, as a card's tagline does.
const TAGLINE: Typeface = Typeface::italic(look::TAGLINE);
// The lines the tagline is cut to, and the lines the plot is cut to under a
// tagline of one line. A longer tagline takes its second line from the plot,
// so the words of a page are never taller for it.
const TAGLINE_LINES: usize = 2;
const PLOT_LINES: usize = 4;

// The highest the first row stands. A film with a short plot has its row
// here, so the art keeps its room over it.
const ROWS_TOP: f32 = 558.0;

// The least the status and its marks take, so the first row holds its place
// when a mark comes or goes, and the space under them.
const STATUS_HEIGHT: f32 = 32.0 + line::MARK_HEIGHT;
const STATUS_TAIL: f32 = 9.0;

// The space under a status that takes more than one line.
const LINES_TAIL: f32 = 26.0;

// The space under the last stripe, so its caption lines sit clear of the
// bottom edge of the frame when the page has scrolled to its end.
const FOOT: f32 = 36.0;

// The space over a row under the first one, and over the foot.
const STRIPE_LEAD: f32 = 32.0;

// The space over the files section, so its heading starts a part of
// the page of its own under the studios.
const FILES_LEAD: f32 = 56.0;

/// The top of the part of the frame a scrolled page shows, in logical
/// pixels: no block draws under the browser's strip. It leaves a row at rest
/// the room for its focus outline and no more, so no edge of a mark's plate
/// shows over the first row.
pub const VIEWPORT_TOP: f32 = REST - crate::views::REACH;

/// Where the top of a row comes to rest once the page has scrolled to it.
/// It is where the rows of every wall start. Every row stops at this one
/// line, so the ground of the page stands at one place for each of them.
pub const REST: f32 = band::HEIGHT;

/// The part of the frame the page shows at this scroll down. At rest it
/// is the whole frame. Its top edge moves down with the scroll until it reaches
/// `VIEWPORT_TOP`, so the head leaves the view as the page scrolls, and
/// it holds there, so no row draws under the strip.
pub fn shown(bounds: Rectangle, offset: f32) -> Rectangle {
    let top = offset.clamp(0.0, VIEWPORT_TOP).min(bounds.height);
    area(bounds.x, bounds.y + top, bounds.width, bounds.height - top)
}

/// The box the movie's logo draws in at these bounds, scroll included,
/// which is where the loading state starts the logo's move.
pub fn head(movie: &Movie, bounds: Rectangle) -> Rectangle {
    let (blocks, offset) = placed(movie, bounds);
    let at = blocks.title.at(offset);
    area(at.x, at.y, LOGO_WIDTH, LOGO_HEIGHT)
}

/// Every block of the page at these bounds, and how far the page scrolls
/// down to rest with the focused block in view.
pub(super) fn placed(movie: &Movie, bounds: Rectangle) -> (Blocks, f32) {
    let blocks = Blocks::of(movie, bounds);
    let offset = blocks.scroll(movie, bounds.height);
    (blocks, offset)
}

/// The foot of the playback row that starts at `at`, where the status
/// line under it starts.
pub(super) fn under(at: Point) -> Point {
    Point::new(at.x, at.y + buttons::HEIGHT)
}

/// What stands beside and under the playback row, with the bar the width of
/// the text column. `focus` is the mark that holds focus, and `ends` says
/// when the play would end.
pub(super) fn status_line<'a>(
    movie: &'a Movie,
    status: &'a watch::Status,
    marks: &'a [line::Mark<'a>],
    focus: Option<usize>,
    ends: &'a str,
) -> line::Line<'a> {
    line::Line {
        share: watch::share(movie.group.as_ref()),
        status: &status.words,
        finished: status.finished,
        people: &movie.people,
        marks,
        focus,
        weight: movie.weight,
        width: COLUMN,
        row: line::Row {
            after: row::reach(&movie.buttons()),
            marks: movie.raised(),
            ends,
            most: MARKS_WIDTH,
            status: line::Stands::UnderTheBar,
        },
    }
}

/// Whether the mark that marks the film watched has room after these buttons
/// on the playback row.
pub(super) fn holds(buttons: &[row::Button], mark: &line::Mark<'_>) -> bool {
    row::reach(buttons) + mark.width() <= ROW_WIDTH
}

/// The rows the page scrolls across, in the page's order: the stripes of
/// people, the set strip, the franchise strips, the More like this strip, and
/// the More from strip, at this scroll down and with focus where `focus` puts
/// it. Each row answers the scroll it
/// rests at, and draws at the scroll it is given.
pub(super) fn rows<'a>(
    movie: &'a Movie,
    blocks: &Blocks,
    bounds: Rectangle,
    offset: f32,
    focus: Option<Focus>,
) -> Vec<Across<'a, Item, Face>> {
    let region = screen::region(bounds);
    let place =
        |block: &Block, height: f32| area(region.x, block.top - offset, region.width, height);
    let mut rows = Vec::new();
    let stripes = movie.stripes.bands().iter().zip(&blocks.stripes);
    for (index, (band, block)) in stripes.enumerate() {
        rows.push(Across::Stripe(people::Stripe {
            people: &band.faces,
            focus: match focus {
                Some(Focus::Stripe(stripe, slot)) if stripe == index => Some(slot),
                _ => None,
            },
            heading: band.heading,
            library: &movie.library,
            region: place(block, people::HEIGHT),
            scroll: None,
        }));
    }
    if let (Some(set), Some(block)) = (&movie.set, &blocks.strip) {
        rows.push(Across::Strip(strip::Strip {
            faces: None,
            room: None,
            members: &set.members,
            current: Some(set.current),
            kept: None,
            focus: match focus {
                Some(Focus::Strip(index)) => Some(index),
                _ => None,
            },
            heading: &set.heading,
            library: &movie.library,
            last: None,
            lines: card::LINES,
            headed: false,
            weight: movie.weight,
            region: place(block, strip::height(card::LINES)),
            scroll: None,
        }));
    }
    let franchises = movie.franchises.bands().iter().zip(&blocks.franchises);
    for (index, (band, block)) in franchises.enumerate() {
        rows.push(Across::Strip(strip::Strip {
            faces: None,
            room: None,
            members: &band.members,
            current: band.current,
            kept: None,
            focus: match focus {
                Some(Focus::Franchise(strip, Place::Member(member))) if strip == index => {
                    Some(member)
                }
                _ => None,
            },
            heading: &band.heading,
            library: &movie.library,
            last: None,
            lines: card::LINES,
            headed: matches!(
                focus,
                Some(Focus::Franchise(strip, Place::Heading)) if strip == index
            ),
            weight: movie.weight,
            region: place(block, strip::height(card::LINES)),
            scroll: None,
        }));
    }
    if let (Some(like), Some(block)) = (&movie.like, &blocks.like) {
        rows.push(Across::Strip(strip::Strip {
            faces: None,
            room: None,
            members: &like.members,
            current: None,
            kept: None,
            focus: match focus {
                Some(Focus::Like(index)) => Some(index),
                _ => None,
            },
            heading: alike::HEADING,
            library: &movie.library,
            last: None,
            lines: card::LINES,
            headed: false,
            weight: movie.weight,
            region: place(block, strip::height(card::LINES)),
            scroll: None,
        }));
    }
    if let (Some(more), Some(block)) = (&movie.more, &blocks.more) {
        rows.push(Across::Strip(strip::Strip {
            faces: None,
            room: None,
            members: &more.members,
            current: None,
            kept: None,
            focus: match focus {
                Some(Focus::More(index)) => Some(index),
                _ => None,
            },
            heading: &more.heading,
            library: &movie.library,
            last: Some(more.last()),
            lines: card::LINES,
            headed: false,
            weight: movie.weight,
            region: place(block, strip::height(card::LINES)),
            scroll: None,
        }));
    }
    rows
}

/// The box of the focused studio on the foot at this scroll down, or
/// nothing while focus is elsewhere.
pub(super) fn studio(
    movie: &Movie,
    blocks: &Blocks,
    bounds: Rectangle,
    offset: f32,
) -> Option<Rectangle> {
    let Focus::Studio(index) = movie.focus else {
        return None;
    };
    let region = screen::region(bounds);
    let at = Point::new(region.x, blocks.foot.top - offset);
    movie
        .foot
        .placed(at, region.width, movie.weight)
        .get(index)
        .copied()
}

/// The page's front layer as one canvas.
pub struct Page<'a, A> {
    /// What the page stands on, which holds the colors it draws with.
    pub footing: &'a Footing,
    /// The movie the page is about.
    pub movie: &'a Movie,
    /// The store the logo and the strip's posters come from.
    pub store: &'a RefCell<A>,
    /// The faces a film's poster draws along its foot.
    pub faces: &'a Faces,
    /// Whether the loading state has lifted the logo off the page, so the
    /// head leaves its box empty.
    pub lifted: bool,
    /// Whether the page holds focus, or the browser's strip over it does.
    pub held: bool,
    /// The second this frame draws, which the scrolls ease on.
    pub at: f64,
    /// The wall clock's reading, which the playback row names its end
    /// time from.
    pub now: Time,
}

impl<A: Art> canvas::Program<Infallible, Theme, Renderer> for Page<'_, A> {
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
        let (blocks, offset) = self.movie.drawn(bounds, self.at);
        // The clip cuts the art and the fills at the top of what the page
        // shows, and `ink::under` keeps every line of text under it too,
        // because a line of text keeps the clip of its own band.
        let shown = shown(bounds, offset);
        ink::under(shown.y, || {
            crate::views::clip::within(&mut frame, shown, |frame| {
                self.blocks(frame, bounds, &blocks, offset);
            });
        });
        vec![frame.into_geometry()]
    }
}

impl<A: Art> Page<'_, A> {
    // Every block of the page at this scroll down.
    fn blocks(
        &self,
        frame: &mut canvas::Frame<Renderer>,
        bounds: Rectangle,
        blocks: &Blocks,
        offset: f32,
    ) {
        let movie = self.movie;
        let store = &mut *self.store.borrow_mut();
        let region = screen::region(bounds);
        let ink = &self.footing.ink;
        let title = blocks.title.at(offset);

        header::title(
            frame,
            self.footing,
            store,
            &header::Title {
                library: &movie.library,
                logo: &movie.logo,
                name: &movie.title,
                at: area(title.x, title.y, LOGO_WIDTH, LOGO_HEIGHT),
                stands: Vertical::Center,
                decode: curtain::logo_decode(bounds),
                width: COLUMN,
                lifted: self.lifted,
            },
        );

        // The facts line is one line, cut with an ellipsis where a long
        // list of genres runs past the column, so it never ends on a comma.
        let facts = text::measured_cut(&movie.facts, ink.muted.face(look::FACTS), COLUMN);
        text::line(
            frame,
            &facts,
            blocks.facts.at(offset),
            look::FACTS,
            ink.muted,
            COLUMN,
        );
        text::block_in(
            frame,
            &movie.tagline,
            blocks.tagline.at(offset),
            TAGLINE,
            ink.text.color,
            COLUMN,
            TAGLINE_LINES,
        );

        ratings::draw(frame, ink, &movie.ratings, blocks.ratings.at(offset));
        byline::paged(
            frame,
            ink,
            &movie.told.by,
            blocks.by.at(offset),
            COLUMN,
            self.faces,
        );

        text::block(
            frame,
            &movie.plot,
            blocks.plot.at(offset),
            look::PLOT,
            ink.text,
            COLUMN,
            plot_lines(movie),
        );

        // The page's focus while the page holds it, and none while the
        // browser's strip does, so a focused mark and a focused member
        // draw as focused only while the outline is on the page.
        let focus = self.held.then_some(movie.focus);

        let words = row::Button::drawn(&movie.buttons());
        let at = blocks.buttons.at(offset);
        buttons::draw(frame, &words, at);
        let ends = movie.ends(self.now);
        let status = movie.status();
        let marks = movie.drawn_marks();
        let marked = match focus {
            Some(Focus::Marks(index)) => Some(index),
            _ => None,
        };
        line::draw(
            frame,
            ink,
            &status_line(movie, &status, &marks, marked, &ends),
            under(at),
            self.faces,
        );

        // Each row draws at the scroll its own ease has reached at this
        // second, toward the place this frame's focus rests it at.
        for (index, row) in rows(movie, blocks, bounds, offset, focus)
            .into_iter()
            .enumerate()
        {
            let scroll = movie.rows.at(index, row.scrolled(), self.at);
            row.at(scroll).faced(self.faces).draw(frame, ink, store);
        }

        super::super::files::draw(
            frame,
            ink,
            &movie.files,
            Point::new(region.x, blocks.files.top - offset),
            region.width,
        );

        movie.foot.draw(
            frame,
            ink,
            Point::new(region.x, blocks.foot.top - offset),
            region.width,
        );
    }
}

// One block of the page: where it starts in the stack's own space, and
// how tall it is.
#[derive(Debug, Clone, Copy, PartialEq)]
pub(super) struct Block {
    left: f32,
    top: f32,
    height: f32,
}

impl Block {
    // Where the block draws at this scroll.
    pub(super) fn at(&self, offset: f32) -> Point {
        Point::new(self.left, self.top - offset)
    }

    fn bottom(&self) -> f32 {
        self.top + self.height
    }
}

// Every block of the page, measured before anything draws. The title takes
// the box the logo draws in whether or not a logo is there, so the blocks
// under it stand still while the decode lands.
pub(super) struct Blocks {
    title: Block,
    facts: Block,
    ratings: Block,
    by: Block,
    tagline: Block,
    plot: Block,
    pub(super) buttons: Block,
    strip: Option<Block>,
    franchises: Vec<Block>,
    stripes: Vec<Block>,
    like: Option<Block>,
    more: Option<Block>,
    foot: Block,
    files: Block,
    content: f32,
}

// Where the next block of the page goes. A block with no height takes no
// space over it.
struct Cursor {
    left: f32,
    foot: f32,
}

impl Cursor {
    fn place(&mut self, lead: f32, height: f32) -> Block {
        let block = Block {
            left: self.left,
            top: self.foot + lead,
            height,
        };
        if height > 0.0 {
            self.foot = block.bottom();
        }
        block
    }
}

impl Blocks {
    fn of(movie: &Movie, bounds: Rectangle) -> Self {
        let region = screen::region(bounds);
        let mut cursor = Cursor {
            left: region.x,
            foot: LOGO_TOP,
        };
        let title = cursor.place(0.0, LOGO_HEIGHT);
        // The first line of text has one place, whichever line it is.
        cursor.foot = FACTS_TOP - GAP;
        let drawn = |some: bool, height: f32| if some { height } else { 0.0 };
        let facts = cursor.place(
            GAP,
            drawn(!movie.facts.is_empty(), text::height(1, look::FACTS)),
        );
        let ratings = cursor.place(GAP, drawn(!movie.ratings.is_empty(), ratings::HEIGHT));
        let by = cursor.place(GAP, drawn(!movie.told.by.is_empty(), byline::height()));
        let tagline = cursor.place(
            GAP,
            text::block_height(&movie.tagline, TAGLINE, COLUMN, TAGLINE_LINES),
        );
        let plot = cursor.place(
            GAP,
            text::block_height(
                &movie.plot,
                Typeface::upright(look::PLOT, movie.weight),
                COLUMN,
                plot_lines(movie),
            ),
        );

        let status = movie.status();
        let marks = movie.drawn_marks();
        let ends = movie.ends(Time::default());
        let line = status_line(movie, &status, &marks, None, &ends);
        let (under, tail) = match line.height() {
            height if height > STATUS_HEIGHT => (height, LINES_TAIL),
            _ => (STATUS_HEIGHT, STATUS_TAIL),
        };
        let buttons = cursor.place(ROW_LEAD, buttons::HEIGHT + under);
        // A row's plates may lie on the art. Text on the page may not, so a foot
        // with no row over it starts where the art ends.
        let rowed = movie.set.is_some()
            || !movie.franchises.bands().is_empty()
            || !movie.stripes.bands().is_empty()
            || movie.like.is_some()
            || movie.more.is_some();
        let clear = match rowed {
            true => ROWS_TOP,
            false => footing::art_foot(Shape::Film, bounds.height),
        };
        cursor.foot = (cursor.foot + tail).max(clear) - STRIPE_LEAD;

        let mut row = |height: f32| cursor.place(STRIPE_LEAD, height);
        let cards = strip::height(card::LINES);
        let stripes: Vec<Block> = movie
            .stripes
            .bands()
            .iter()
            .map(|_| row(people::HEIGHT))
            .collect();
        let strip = movie.set.as_ref().map(|_| row(cards));
        let franchises: Vec<Block> = movie
            .franchises
            .bands()
            .iter()
            .map(|_| row(cards))
            .collect();
        let like = movie.like.as_ref().map(|_| row(cards));
        let more = movie.more.as_ref().map(|_| row(cards));

        let foot = cursor.place(STRIPE_LEAD, movie.foot.height(region.width, movie.weight));
        // The files take the foot's own place where the film names no studio.
        let lead = match foot.height > 0.0 || rowed {
            true => FILES_LEAD,
            false => STRIPE_LEAD,
        };
        let files = cursor.place(lead, movie.files.height());
        Self {
            title,
            facts,
            ratings,
            by,
            tagline,
            plot,
            buttons,
            strip,
            franchises,
            stripes,
            like,
            more,
            foot,
            files,
            content: cursor.foot + FOOT,
        }
    }

    // How far the page has scrolled: not at all while focus is on the
    // playback row or a mark, and to the line `REST` for the row focus is on.
    // The studios and the files are lines of text under the last row. The page
    // stays at that row where the frame shows them all there, and goes on to
    // the studios where it does not, because no focus stands on the files.
    fn scroll(&self, movie: &Movie, height: f32) -> f32 {
        let row = match movie.focus {
            Focus::Stripe(stripe, _) => self.stripes.get(stripe).copied(),
            Focus::Franchise(strip, _) => self.franchises.get(strip).copied(),
            Focus::Strip(_) => self.strip,
            Focus::Like(_) => self.like,
            Focus::More(_) => self.more,
            Focus::Studio(_) => {
                let last = self.last().map_or(0.0, |row| (row.top - REST).max(0.0));
                return match self.content - height <= last {
                    true => last,
                    false => self.foot.top - REST,
                };
            }
            Focus::Buttons(_) | Focus::Marks(_) => None,
        };
        row.map_or(0.0, |row| (row.top - REST).max(0.0))
    }

    /// How far the page's ground has moved up at this scroll.
    pub(super) fn rise(&self, scroll: f32, height: f32) -> f32 {
        let first = self
            .stripes
            .first()
            .copied()
            .or(self.strip)
            .or(self.franchises.first().copied())
            .or(self.like)
            .or(self.more)
            .unwrap_or(self.foot);
        footing::rise(Shape::Film, scroll, first.top - REST, height)
    }

    // The last row of the page, over the studios.
    fn last(&self) -> Option<Block> {
        self.more
            .or(self.like)
            .or(self.franchises.last().copied())
            .or(self.strip)
            .or(self.stripes.last().copied())
    }
}

// The lines this movie's plot is cut to: all of them, less the ones its
// tagline takes past the first.
fn plot_lines(movie: &Movie) -> usize {
    let taken = text::block_height(&movie.tagline, TAGLINE, COLUMN, TAGLINE_LINES);
    let more = (taken / text::height(1, look::TAGLINE)).round() as usize;
    PLOT_LINES - more.saturating_sub(1)
}

#[cfg(test)]
mod tests;
