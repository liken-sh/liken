// The home page: the screen the shade lifts to, and the bottom of the
// stack. It draws the band across the top, then the rows top to bottom:
// the banner, what was released, what arrived, the strips the day drew
// from the pool, the libraries as the floor the page never loses, then every
// genre, every subgenre, and every franchise to close the page. A row that
// holds nothing draws nothing, and focus skips it.

pub mod banner;
mod layers;
mod layout;
// The motion of the page: where the focus outline goes, and how far the
// page and each row have scrolled while they ease to rest.
mod motion;
mod page;
mod recent;
mod refocus;
pub(crate) mod resume;
mod rows;
mod spread;

use std::cell::RefCell;
use std::convert::Infallible;

use iced_wgpu::Renderer;
use iced_widget::{Stack, canvas};
use iced_winit::core::{Element, Length, Rectangle, Size, Theme};

use self::banner::Banner;
use self::layers::{Ground, Program, Rise};
use self::layout::Layout;
pub use self::page::{Page, RowRead, read, read_rows};
use self::rows::{GENRE, LIBRARY, SUBGENRE, rows};
pub use self::rows::{Last, Row, Strip};
use super::{Screen, Step, slots};
use crate::art::{Art, Shape};
use crate::audience::Viewer;
use crate::audience::faces::Faces;
use crate::catalog::draw::Date;
use crate::catalog::{Room, Source};
use crate::motion::Glide;
use crate::views::footing::{Footing, Request};
use crate::views::{self, area, band, screen};

// The band's heading on the home page is the word "Home" and not the
// namespace, because a namespace is a cluster's word and the person on
// the couch has one home.
const HEADING: &str = "Home";

/// One row of the page as it is read: the banner, or one strip.
#[derive(Debug)]
pub enum Block {
    Banner(Banner),
    Strip(Strip),
}

impl Block {
    // The empty block one row reads into. Nothing is read here, because the
    // strips are read in the page's order, and the banner off the strips
    // after them.
    fn new(row: Row) -> Self {
        match row {
            Row::Banner => Self::Banner(Banner::default()),
            row => Self::Strip(Strip::new(row)),
        }
    }

    fn row(&self) -> Row {
        match self {
            Self::Banner(_) => Row::Banner,
            Self::Strip(strip) => strip.row.clone(),
        }
    }

    fn is_empty(&self) -> bool {
        match self {
            Self::Banner(banner) => banner.is_empty(),
            Self::Strip(strip) => strip.is_empty(),
        }
    }

    /// The strip this block is, or nothing for the banner.
    pub fn strip(&self) -> Option<&Strip> {
        match self {
            Self::Strip(strip) => Some(strip),
            Self::Banner(_) => None,
        }
    }
}

/// The home page: the heading as the band draws it, the rows in the
/// page's order, and the row that holds focus.
#[derive(Debug)]
pub struct Home {
    pub heading: String,
    pub blocks: Vec<Block>,
    pub focus: usize,
    /// The room the page was last read for, so a re-read of the page asks the
    /// progress store for the same people.
    pub room: Room,
    // Those people as the continue-watching row's heading draws them.
    pub viewers: Vec<Viewer>,
    // How far the page has scrolled down, as it eases to the place that
    // keeps the focused row in view.
    scroll: Glide,
    // The row that holds focus, by its index, and how far it has scrolled
    // across as it eases to the place that keeps its focused slot in view.
    // Every other strip keeps in view the slot focus left on it, so only
    // the row that holds focus ever scrolls on a press.
    slide: (usize, Glide),
}

impl Home {
    /// Read every row, with focus on the first row that holds anything.
    /// Read the home page. `known` is everyone the browser knows, and
    /// `viewers` the people at the screen.
    pub fn open(source: &mut dyn Source, known: &[String], viewers: &[Viewer]) -> Self {
        let mut home = Self {
            heading: HEADING.to_string(),
            blocks: Vec::new(),
            focus: 0,
            room: Room::default(),
            viewers: Vec::new(),
            scroll: Glide::still(0.0),
            slide: (0, Glide::still(0.0)),
        };
        home.apply(read(source, Date::today(), known, viewers));
        home
    }

    /// Read every strip again and keep focus where it was, because a change
    /// can empty the strip that held it. The draw runs again, so a strip the
    /// day no longer draws goes, a new one is read, and a strip that stays
    /// keeps its focus. Focus follows the row it was on where that row
    /// stays.
    pub fn reread(&mut self, source: &mut dyn Source) {
        let room = std::mem::take(&mut self.room);
        let viewers = std::mem::take(&mut self.viewers);
        self.apply(read(source, Date::today(), &room.known, &viewers));
    }

    /// Take a page the reader answered. A row the page holds and the
    /// screen already has keeps its focus on the title it was on, focus
    /// follows the row it was on where that row stays, and a strip the day no
    /// longer draws goes. Focus on a strip that went lands on the nearest one
    /// that stayed.
    ///
    /// A row about the people at the screen that comes in at the top while
    /// focus is still there takes focus: the continue-watching row, or the
    /// strip of what somebody recommended where they are in the middle of
    /// nothing. The row comes in above the first strip when a person is
    /// chosen, and focus that stayed on the strip under it would scroll the
    /// new row up out of view. The strip takes no focus from the banner,
    /// because both are in view together.
    pub fn apply(&mut self, page: Page) {
        let rows: Vec<Row> = self.blocks.iter().map(Block::row).collect();
        let at_top = (1..self.focus).all(|index| !self.holds(index));
        let on_banner = self.focus == 0;
        let led = self.leads().map(|index| self.blocks[index].row());
        self.room = page.room;
        self.viewers = page.viewers;
        let mut banner: Option<Banner> = None;
        let mut kept: Vec<Strip> = Vec::new();
        for block in std::mem::take(&mut self.blocks) {
            match block {
                Block::Banner(held) => banner = Some(held),
                Block::Strip(strip) => kept.push(strip),
            }
        }
        self.blocks = page
            .blocks
            .into_iter()
            .map(|block| match block {
                Block::Banner(fresh) => {
                    let mut held = banner.take().unwrap_or_default();
                    held.reread(fresh.titles);
                    Block::Banner(held)
                }
                Block::Strip(mut fresh) => {
                    if let Some(held) = kept.iter().find(|strip| strip.row.same(&fresh.row)) {
                        let here = rows.get(self.focus).is_some_and(|row| row.same(&fresh.row));
                        fresh.refocus(held, here);
                    }
                    Block::Strip(fresh)
                }
            })
            .collect();
        if let Some(index) = refocus::landing(&rows, self.focus, &self.blocks) {
            self.focus = index;
        }
        if at_top
            && let Some(index) = self.leads()
            && !led.is_some_and(|row| row.same(&self.blocks[index].row()))
            && !(on_banner && self.blocks[index].row() != Row::Continue)
        {
            self.focus = index;
        }
        self.settle();
    }

    // The index of the first row about the people at the screen that holds
    // anything.
    fn leads(&self) -> Option<usize> {
        self.blocks
            .iter()
            .position(|block| block.row().personal() && !block.is_empty())
    }

    /// Take the rows about the people at the screen, which the reader
    /// answered alone. Each replaces the one the page holds and keeps its
    /// focus on the title it was on, and every other row stays. A page read
    /// for an empty audience holds no row, and a row read for it is dropped:
    /// the page is read whole when the audience changes.
    pub fn apply_rows(&mut self, read: RowRead) {
        page::reach_rows(
            &mut self.blocks,
            &read.reach,
            &self.room.here,
            &self.viewers,
        );
        for mut fresh in read.rows {
            let held = self
                .blocks
                .iter_mut()
                .enumerate()
                .find_map(|(index, block)| match block {
                    Block::Strip(held) if held.row.same(&fresh.row) => Some((index, held)),
                    _ => None,
                });
            if let Some((index, held)) = held {
                fresh.refocus(held, index == self.focus);
                fresh.rung = held.rung;
                *held = fresh;
            }
        }
        self.settle();
    }

    /// The banner the page holds, or nothing where the rows name none.
    pub fn banner(&self) -> Option<&Banner> {
        self.blocks.iter().find_map(|block| match block {
            Block::Banner(banner) => Some(banner),
            Block::Strip(_) => None,
        })
    }

    // Where focus lands after a read: the row it was on, or the nearest
    // row below or above it that holds anything, or where it was when
    // no row holds anything.
    fn settle(&mut self) {
        if self.holds(self.focus) {
            return;
        }
        if let Some(index) = self.below(self.focus).or_else(|| self.above(self.focus)) {
            self.focus = index;
        }
    }

    fn holds(&self, index: usize) -> bool {
        self.blocks
            .get(index)
            .is_some_and(|block| !block.is_empty())
    }

    // The nearest strip above this one that holds anything.
    fn above(&self, index: usize) -> Option<usize> {
        (0..index).rev().find(|index| self.holds(*index))
    }

    // The nearest strip below this one that holds anything.
    fn below(&self, index: usize) -> Option<usize> {
        (index + 1..self.blocks.len()).find(|index| self.holds(*index))
    }

    /// Focus back on the first row, the banner. Home pressed on the home
    /// page lands here, so the key means the top everywhere.
    pub fn top(&mut self) {
        self.focus = 0;
    }

    /// Fold one press in. Up and down move between the rows, left and
    /// right move inside one, and select opens what the row names. Up
    /// from the first row moves nothing, which is how a press reaches
    /// the browser's strip.
    pub fn key(&mut self, key: &str, source: &mut dyn Source) -> Step {
        // Up from a card of a row that draws the circles lands on them
        // first, and up from the circles goes on to the row above. Down
        // from the circles returns to the card focus left.
        match key {
            "up" if self.climbs() => {}
            "up" => match self.above(self.focus) {
                Some(index) => self.leave_for(index),
                None => return Step::Still,
            },
            "down" if self.descends() => {}
            "down" => {
                if let Some(index) = self.below(self.focus) {
                    self.leave_for(index);
                }
            }
            _ => match self.blocks.get_mut(self.focus) {
                Some(Block::Banner(banner)) => return arrive(banner.key(key, source)),
                Some(Block::Strip(strip)) if key == "enter" => return arrive(strip.select(source)),
                Some(Block::Strip(strip)) => strip.moved(key),
                None => {}
            },
        }
        Step::Stay
    }

    // Whether an up press stops at the focused row's circles, which it
    // does when the row draws some and a card holds focus. The press then
    // moves focus to the circles and answers true.
    fn climbs(&mut self) -> bool {
        match self.blocks.get_mut(self.focus) {
            Some(Block::Strip(strip)) if !strip.rung && !strip.viewers.is_empty() => {
                strip.rung = true;
                true
            }
            _ => false,
        }
    }

    // Whether a down press returns from the focused row's circles to its
    // card, which it does while the circles hold focus. The press then
    // moves focus back and answers true.
    fn descends(&mut self) -> bool {
        match self.blocks.get_mut(self.focus) {
            Some(Block::Strip(strip)) if strip.rung => {
                strip.rung = false;
                true
            }
            _ => false,
        }
    }

    // Focus moves to another row, and the row it leaves stands on a card
    // again, so a return to it lands on the cards and not on the circles.
    fn leave_for(&mut self, index: usize) {
        if let Some(Block::Strip(strip)) = self.blocks.get_mut(self.focus) {
            strip.rung = false;
        }
        self.focus = index;
    }

    /// Whether a rest of focus on this page is worth a prefetch: while the
    /// banner or a title holds focus, because a select opens a page over a
    /// backdrop.
    pub fn prefetches(&self) -> bool {
        match self.blocks.get(self.focus) {
            Some(Block::Banner(banner)) => !banner.is_empty(),
            Some(Block::Strip(strip)) => strip
                .focused()
                .is_some_and(|item| ![LIBRARY, GENRE, SUBGENRE].contains(&item.kind.as_str())),
            None => false,
        }
    }

    /// The library and the backdrop the focused title's page draws over,
    /// so the store decodes it while focus rests.
    pub fn resting(&self, source: &mut dyn Source) -> Option<slots::Backdrop> {
        if !self.prefetches() {
            return None;
        }
        match self.blocks.get(self.focus)? {
            Block::Banner(banner) => banner.resting(),
            Block::Strip(strip) => slots::backdrop(strip.focused()?, source),
        }
    }

    /// The ground of the banner's current title, over its card, and nothing
    /// while the banner is scrolled off the frame.
    pub fn grounded(&self, bounds: Rectangle, at: f64) -> Option<Request> {
        let (layout, offset, _) = self.drawn(bounds, at);
        layers::carded(self, &layout, offset, bounds)
            .filter(|region| layers::in_view(*region, bounds))?;
        carded(self.banner()?.focused()?, bounds)
    }

    /// The grounds of the banner's titles on either side.
    pub fn beside(&self, bounds: Rectangle) -> Vec<Request> {
        let titles = self.banner().into_iter().flat_map(Banner::beside);
        titles.filter_map(|title| carded(title, bounds)).collect()
    }

    /// The view, in four layers: the banner's ground, the rows over it,
    /// the banner's rise out of its frame, and the band over all. A mesh draws under every image of its layer,
    /// so the ground takes a layer of its own under the banner's
    /// indicators and mark.
    /// The band needs a layer of its own so a row that scrolled up under
    /// it never shows through.
    ///
    /// `at` is the second the frame draws, which the scrolls ease on.
    pub fn view<'a, A: Art>(
        &'a self,
        store: &'a RefCell<A>,
        faces: &'a Faces,
        footing: &'a Footing,
        held: bool,
        at: f64,
    ) -> Element<'a, Infallible, Theme, Renderer> {
        let ground = canvas(Ground {
            home: self,
            footing,
            at,
        })
        .width(Length::Fill)
        .height(Length::Fill)
        .into();
        let front = canvas(Program {
            home: self,
            store,
            footing,
            faces,
            held,
            at,
        })
        .width(Length::Fill)
        .height(Length::Fill)
        .into();
        let rise = canvas(Rise {
            home: self,
            footing,
            at,
        })
        .width(Length::Fill)
        .height(Length::Fill)
        .into();
        let band = band::layer(&self.heading, "");
        Stack::with_children(vec![ground, front, rise, band])
            .width(Length::Fill)
            .height(Length::Fill)
            .into()
    }

    // The layout and the scroll at these bounds where the scroll comes to
    // rest, and the clip both layers draw inside.
    fn placed(&self, bounds: Rectangle) -> (Layout, f32, Rectangle) {
        let layout = Layout::of(self, bounds.height);
        let viewport = bounds.height - band::HEIGHT;
        let offset = layout.scroll(self, bounds.height, viewport);
        let clip = area(0.0, band::HEIGHT, bounds.width, viewport);
        (layout, offset, clip)
    }
}

// The ground of one title of the banner, over the card the banner takes on
// a page of these bounds.
fn carded(title: &banner::Title, bounds: Rectangle) -> Option<Request> {
    let size = Size::new(
        screen::region(bounds).width,
        views::banner::height(bounds.height),
    );
    Request::of(&title.item.library, &title.backdrop, Shape::Card, size)
}

// A home card or banner title that names one episode opens its series'
// page on that episode's row, with focus on its first button, so the play
// is one press from the card. A card that names the series alone opens the
// wall as a library's card does.
fn arrive(step: Step) -> Step {
    match step {
        Step::Open(Screen::Series(mut page)) => {
            page.arrive();
            Step::Open(Screen::Series(page))
        }
        step => step,
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::sample::Catalog;

    #[test]
    fn a_reread_keeps_the_rows_and_the_row_focus_was_on() {
        let mut home = Home::open(&mut Catalog, &[], &[]);
        home.key("down", &mut Catalog);
        let focus = home.focus;
        let rows = home.blocks.len();
        home.reread(&mut Catalog);
        assert_eq!(home.focus, focus);
        assert_eq!(home.blocks.len(), rows);
    }

    // The page of one person who is in the middle of nothing, with a strip of
    // what somebody recommended to them.
    fn recommended() -> Page {
        let people = ["ada", "bo"].map(String::from);
        let ada = Viewer {
            name: "ada".into(),
            letter: "A".into(),
        };
        let mut page = read(&mut Catalog, Date::today(), &people, &[ada]);
        page.blocks.retain(|block| block.row() != Row::Continue);
        page
    }

    // The banner and the strip under it are in view together. A strip that
    // comes in over the first row would push that row down with the focus on
    // it, and stay out of view.
    #[test]
    fn a_strip_of_recommendations_takes_focus_from_the_row_under_it_and_not_from_the_banner() {
        for (focus, lands) in [(0, 0), (1, 1)] {
            let mut home = Home::open(&mut Catalog, &[], &[]);
            home.focus = focus;
            home.apply(recommended());
            assert_eq!(home.focus, lands);
            assert!(home.blocks[1].row().personal());
        }
    }

    #[test]
    fn a_press_moves_over_a_drawn_row_that_holds_nothing() {
        let mut home = Home::open(&mut Catalog, &[], &[]);
        home.blocks.insert(1, Block::Strip(Strip::new(Row::Genres)));
        home.focus = 0;
        home.key("down", &mut Catalog);
        assert_eq!(home.focus, 2);
        home.key("up", &mut Catalog);
        assert_eq!(home.focus, 0);
    }

    #[test]
    fn a_press_past_the_rows_prefetches_nothing_and_moves_nothing() {
        let mut home = Home::open(&mut Catalog, &[], &[]);
        home.focus = 99;
        assert!(!home.prefetches());
        assert!(matches!(home.key("enter", &mut Catalog), Step::Stay));
        assert_eq!(home.focus, 99);
    }
}
