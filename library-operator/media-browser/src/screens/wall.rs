// The wall screen: the slots one query answers, as a wall of art under
// a band that carries the query's heading. A long wall draws a rail at
// its right edge whose bars jump through the list and whose button
// cycles the order. A wall over a `Search` holds the field a person
// types into, which the browser's strip draws, and the grid a remote
// with no keyboard picks letters from.

use std::cell::RefCell;
use std::convert::Infallible;

use iced_wgpu::Renderer;
use iced_widget::canvas;
use iced_winit::core::{Element, Length, Rectangle, Theme, mouse};

use super::Step;
use super::slots::{self, Slots, shape};
use crate::art::Art;
use crate::audience::Viewer;
use crate::audience::faces::Faces;
use crate::catalog::{Query, Source};
use crate::focus;
use crate::look::Ink;
use crate::motion::Glide;
use crate::views::{area, band, clip_marked, screen, wall};

// The dialogue module: the lines of dialogue a search wall draws among its
// titles.
mod dialogue;
// The mixed module: a wall of posters and stills, in runs.
mod mixed;
// The motion module: where the focus outline goes on a wall, and how far
// the wall has scrolled while it eases to rest.
mod motion;
// The progress module: the bars the wall's film slots draw, read per
// library the slots span.

// The rail module: which walls draw one, what its bars say, and how it
// draws beside the slots.
mod rail;
// The search module: what a wall over a `Search` holds, the presses it
// takes for itself, and the layer it draws over the band.
mod search;

pub use search::{Search, searched};
use search::{Typing, grid_height};

/// Where focus is on a wall: on the slots, or on one cell of the rail,
/// which is the sort button where the wall has one and then the bars
/// under it.
#[derive(Debug, Clone, Copy, Default, PartialEq, Eq)]
pub enum Focus {
    #[default]
    Slots,
    Rail(usize),
}

/// The wall screen: the slots the query answered and the heading as the
/// band draws it. The heading is built at every read and not on every
/// frame. `search` is the field and the grid a wall over a `Search`
/// types on, and nothing on every other wall.
#[derive(Debug)]
pub struct Wall {
    pub slots: Slots,
    pub heading: String,
    pub search: Option<Search>,
    /// The bars of the rail beside the slots, and none on a wall that
    /// draws no rail.
    pub bars: Vec<rail::Jump>,
    /// Where focus is.
    pub focus: Focus,
    // The people the last progress read named, so a re-read of the slots
    // draws the same bars again without the browser, which is where the
    // audience is held.
    people: Vec<String>,
    viewers: Vec<Viewer>,
    // How far the grid has scrolled down, as it eases to the place that
    // keeps the slot the wall stands at in view.
    scroll: Glide,
}

impl Wall {
    /// Read the query's slots, with focus on the first of them.
    pub fn open(query: Query, source: &mut dyn Source) -> Self {
        let band = read_band(&[], shape(&query));
        let mut wall = Self {
            slots: Slots::open(query, band, source),
            heading: String::new(),
            search: None,
            bars: Vec::new(),
            focus: Focus::Slots,
            people: Vec::new(),
            viewers: Vec::new(),
            scroll: Glide::still(0.0),
        };
        wall.headed();
        wall.railed();
        wall
    }

    /// Read the titles again and keep focus in range, because a change
    /// can remove the focused title.
    /// Read the slots again, and the bars with them. A re-read builds every
    /// slot afresh, and the browser is not behind every re-read: a resort
    /// and a letter typed into the search field both land here.
    pub fn reread(&mut self, source: &mut dyn Source) {
        let place = self.slots.focus;
        self.slots.reread(source);
        // The read answers titles alone, so a focus on a line of dialogue
        // goes back to its place in the order.
        if !self.sections().is_empty() {
            self.slots.focus = place;
        }
        self.weave();
        crate::screens::reached::read(&mut self.slots.items, source, &self.people, &self.viewers);
        self.headed();
        self.railed();
    }

    /// Read how far these people reached in the films this wall draws, and
    /// hold the names, so every later re-read of the slots draws the bars
    /// again.
    pub fn read_progress(
        &mut self,
        source: &mut dyn Source,
        people: &[String],
        viewers: &[Viewer],
    ) {
        self.people = people.to_vec();
        self.viewers = viewers.to_vec();
        crate::screens::reached::read(&mut self.slots.items, source, &self.people, &self.viewers);
    }

    // The bars again, because the answer they name has changed. Focus
    // returns to the slots where the rail no longer holds the cell it
    // was on.
    fn railed(&mut self) {
        self.bars = rail::bars(&self.slots.items, &self.slots.query, rail::region());
        self.slots.reband(read_band(&self.bars, self.slots.shape()));
        if let Focus::Rail(cell) = self.focus {
            let cells = rail::cells(&self.bars, &self.slots.query);
            self.focus = match self.bars.is_empty() {
                true => Focus::Slots,
                false => Focus::Rail(cell.min(cells - 1)),
            };
        }
    }

    // The band carries every query's heading, and a genre's carries the
    // counts by kind.
    fn headed(&mut self) {
        self.heading = match self.waiting() {
            true => "Search".to_string(),
            false => self.slots.heading(),
        };
    }

    /// Fold one press in. The arrows move across the slots, and up from
    /// the first row moves nothing, which is how a press reaches the
    /// browser's strip.
    ///
    /// On a search wall, a letter, a digit, or the space types and hides
    /// the grid. While the grid is shown, the arrows move its focus and
    /// select presses the focused cell into the field. A down press off
    /// the bottom of the grid hides it and lands on the first slot.
    pub fn key(&mut self, key: &str, source: &mut dyn Source) -> Step {
        if let Some(step) = self.typed(key, source) {
            return step;
        }
        match self.focus {
            Focus::Slots => self.on_slots(key, source),
            Focus::Rail(cell) => self.on_rail(cell, key, source),
        }
    }

    // One press while the slots hold focus. A right press at the right
    // edge of a row moves onto the bar that covers the row.
    fn on_slots(&mut self, key: &str, source: &mut dyn Source) -> Step {
        if key == "right"
            && let Some(cell) = self.onto()
        {
            self.focus = Focus::Rail(cell);
            return Step::Stay;
        }
        if key != "enter" {
            self.moved();
        }
        if self.sections().is_empty() || key == "enter" {
            if key == "up" && self.slots.focus < self.slots.shape().columns {
                return Step::Still;
            }
            return self.slots.key(key, source);
        }
        let to = mixed::step(self.sections(), self.slots.focus, key);
        if key == "up" && to == self.slots.focus {
            return Step::Still;
        }
        self.slots.focus = to;
        self.slots.stand(to);
        Step::Stay
    }

    // The cell of the rail a right press from the focused slot moves
    // onto, or nothing where the slot is not at the right edge of its
    // row or the wall draws no rail.
    fn onto(&self) -> Option<usize> {
        let last = self.slots.items.len().checked_sub(1)?;
        let index = self.slots.focus;
        let columns = self.slots.shape().columns;
        if index % columns != columns - 1 && index != last {
            return None;
        }
        let bar = rail::covering(&self.bars, index / columns)?;
        Some(bar + rail::first(&self.slots.query))
    }

    // One press while a cell of the rail holds focus: up and down along
    // the cells, select on a bar onto the first slot it covers, select on
    // the button into the next order, and left back to the slots. Up from
    // the top cell moves nothing, and the browser's strip takes that
    // press.
    fn on_rail(&mut self, cell: usize, key: &str, source: &mut dyn Source) -> Step {
        if key == "up" && cell == 0 {
            return Step::Still;
        }
        match (key, rail::barred_at(cell, &self.slots.query)) {
            ("up" | "down", _) => {
                let cells = rail::cells(&self.bars, &self.slots.query);
                self.focus = Focus::Rail(focus::list(cell, cells, key));
                let standing = self.standing();
                self.slots.stand(standing);
            }
            ("left" | "enter", Some(bar)) => {
                let head = self.head(bar);
                self.focus = Focus::Slots;
                self.slots.focus = head;
            }
            ("enter", None) => self.resort(source),
            ("left", None) => self.focus = Focus::Slots,
            _ => {}
        }
        Step::Stay
    }

    /// Whether a slot of the wall carries the focus mark: only while the
    /// slots hold focus and neither the keyboard grid, the rail, nor the
    /// browser's strip has taken it. `held` is whether the wall holds
    /// focus at all.
    pub fn marks(&self, held: bool) -> bool {
        held && self.grid().is_none() && self.focus == Focus::Slots
    }

    /// The cell of the rail that carries the mark, or nothing while the
    /// slots or the browser's strip hold focus.
    pub fn marked_cell(&self, held: bool) -> Option<usize> {
        match (held, self.focus) {
            (true, Focus::Rail(cell)) => Some(cell),
            _ => None,
        }
    }

    /// The slot the wall stands at: the focused slot, or the first item
    /// of the focused bar while a bar holds focus, so a move along the
    /// bars scrolls the wall to what a select on the bar lands on. The
    /// sort button moves the wall nowhere.
    pub fn standing(&self) -> usize {
        match self.focus {
            Focus::Slots => self.slots.focus,
            Focus::Rail(cell) => match rail::barred_at(cell, &self.slots.query) {
                Some(bar) => self.head(bar),
                None => self.slots.focus,
            },
        }
    }

    // The slot a select on one bar lands on: the first item the bar
    // covers, which is not the first item of its first row where a letter
    // range or a run starts in the middle of a row.
    fn head(&self, bar: usize) -> usize {
        let item = self.bars.get(bar).map(|jump| jump.item).unwrap_or_default();
        item.min(self.slots.items.len().saturating_sub(1))
    }

    // The same wall in the next order its button cycles to. The read
    // answers the new order, the heading counts it again, and the bars
    // are the new order's own.
    fn resort(&mut self, source: &mut dyn Source) {
        self.slots.requery(self.slots.query.resorted());
        self.reread(source);
    }

    /// Fold in the press that leaves a screen. A search wall with text
    /// in its field takes it: backspace removes one character, escape
    /// over a shown grid closes the grid, and escape over a hidden grid
    /// clears the text. Otherwise the answer is nothing, and the browser
    /// goes back.
    pub fn escape(&mut self, key: &str, source: &mut dyn Source) -> Option<Step> {
        self.cleared(key, source)
    }

    /// Whether a rest of focus on this wall is worth a prefetch. It is
    /// while the posters hold focus, because a select on either kind
    /// opens a page over a backdrop.
    pub fn prefetches(&self) -> bool {
        self.grid().is_none()
    }

    /// The library and the backdrop the focused title's page draws over.
    /// The browser asks the store for it once focus rests. A wall whose
    /// select opens no page over art answers nothing.
    pub fn resting(&self, source: &mut dyn Source) -> Option<slots::Backdrop> {
        if !self.prefetches() {
            return None;
        }
        self.slots.resting(source)
    }

    // The height a layer of the wall's own takes under the band: the
    // keyboard grid on a search wall, and nothing otherwise.
    fn under_band(&self) -> f32 {
        grid_height(self.grid().is_some())
    }

    /// The view: the wall of art, and the band as a layer over them.
    /// A search wall showing its grid draws a third layer over the band,
    /// because a layer draws every fill before every text and the band
    /// paints its own ground.
    ///
    /// `at` is the second the frame draws, which the scroll eases on.
    pub fn view<'a, A: Art>(
        &'a self,
        store: &'a RefCell<A>,
        faces: &'a Faces,
        held: bool,
        at: f64,
    ) -> Element<'a, Infallible, Theme, Renderer> {
        let grid = canvas(Program {
            wall: self,
            store,
            faces,
            held,
            at,
        })
        .width(Length::Fill)
        .height(Length::Fill)
        .into();
        let band = band::layer(&self.heading, "");
        let mut layers = vec![grid, band];
        if self.grid().is_some() {
            layers.push(
                canvas(Typing)
                    .width(Length::Fill)
                    .height(Length::Fill)
                    .into(),
            );
        }
        iced_widget::Stack::with_children(layers)
            .width(Length::Fill)
            .height(Length::Fill)
            .into()
    }
}

// The wall's drawing under the band: the head and the grid, on one frame.
struct Program<'a, A> {
    wall: &'a Wall,
    store: &'a RefCell<A>,
    faces: &'a Faces,
    // Whether the wall holds focus, or the browser's strip over it does.
    held: bool,
    // The second this frame draws, which the scroll eases on.
    at: f64,
}

impl<A: Art> canvas::Program<Infallible, Theme, Renderer> for Program<'_, A> {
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
        let shown = self.wall;
        // The rail takes its lane off the right of the region, and the
        // slots keep the rest. Neither draws the focus mark: the browser's
        // outline goes around the box `Wall::marked` answers.
        let whole = region(bounds, shown.under_band(), shown.slots.shape());
        if !shown.sections().is_empty() {
            shown.draw_mixed(
                &mut frame,
                &mut *self.store.borrow_mut(),
                bounds,
                self.faces,
                self.at,
            );
            return vec![frame.into_geometry()];
        }
        let (grid, settled) = shown.slotted(bounds);
        wall::draw(
            &mut frame,
            &Ink::black(),
            &mut *self.store.borrow_mut(),
            &wall::Grid {
                faces: Some(self.faces),
                offset: shown.scroll.toward(settled, self.at),
                ..grid
            },
        );
        // The clip reaches past the region by the gap and the outline's
        // whole stroke, so a bar's fill at the region's edge draws whole.
        crate::views::clip::within(&mut frame, clip_marked(whole), |frame| {
            rail::draw(
                frame,
                whole,
                &shown.bars,
                &shown.slots.query,
                shown.marked_cell(self.held),
            );
        });
        vec![frame.into_geometry()]
    }
}

// The width the read cuts the wall's cards to: one caption band of the
// grid the draw lays out beside these bars on `screen::FRAME`. The
// rail's lanes narrow every cell, so a wall with a rail cuts its cards
// narrower than a wall with none.
fn read_band(bars: &[rail::Jump], shape: wall::Shape) -> f32 {
    let region = slots_region(screen::FRAME, 0.0, bars, shape);
    wall::band(region, shape.columns)
}

// The part of the region the slots draw in: the region less the lanes
// the rail takes off its right edge.
fn slots_region(
    bounds: Rectangle,
    under: f32,
    bars: &[rail::Jump],
    shape: wall::Shape,
) -> Rectangle {
    rail::beside(region(bounds, under, shape), bars)
}

// The part of the frame the grid scrolls in: under the band, and under
// the space that keeps the mark of a focused slot in the first row off
// what is over it.
// `under` is the height a layer of the wall's own takes under the band,
// the keyboard grid's, so the slots start under that layer
// and never behind it.
fn region(bounds: Rectangle, under: f32, shape: wall::Shape) -> Rectangle {
    let top = band::HEIGHT + under;
    // The grid is the screen's content region widened by the cell gutter,
    // so the columns of art land on the region's edges.
    let grid = wall::columned(screen::region(bounds), shape.columns);
    area(
        grid.x,
        top + wall::HEAD,
        grid.width,
        bounds.height - top - wall::HEAD,
    )
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::sample::Catalog;

    const WIDTH: f32 = 1920.0;
    const HEIGHT: f32 = 1080.0;

    fn frame() -> Rectangle {
        area(0.0, 0.0, WIDTH, HEIGHT)
    }

    #[test]
    fn every_wall_starts_its_grid_under_the_band() {
        let bare = region(frame(), 0.0, wall::POSTERS);
        assert_eq!(bare.y, band::HEIGHT + wall::HEAD);
        assert_eq!(bare.y + bare.height, HEIGHT);

        let under = region(frame(), 200.0, wall::POSTERS);
        assert!(under.y > bare.y, "{under:?}");
        assert_eq!(under.y + under.height, HEIGHT);
    }

    #[test]
    fn the_grid_s_columns_stand_on_the_screen_s_side_margin() {
        let region = region(frame(), 0.0, wall::POSTERS);
        let cells = wall::lined(region.width, wall::POSTER, wall::COLUMNS, 1);
        let first = wall::slot(&cells, 0, 0.0, wall::COLUMNS);
        let last = wall::slot(&cells, wall::COLUMNS - 1, 0.0, wall::COLUMNS);

        let content = screen::region(frame());
        assert!((region.x + first.x - content.x).abs() < 0.01, "{first:?}");
        assert!(
            (region.x + last.x + last.width - (content.x + content.width)).abs() < 0.01,
            "{last:?}"
        );
    }

    #[test]
    fn a_row_of_posters_fits_under_the_band() {
        let cells = wall::lined(WIDTH, wall::POSTER, wall::COLUMNS, 1);
        assert!(cells.height <= region(frame(), 0.0, wall::POSTERS).height);
    }

    // The width of the band the wall draws its first slot's caption in
    // at these bounds.
    fn drawn_band(wall: &Wall, bounds: Rectangle) -> f32 {
        let (grid, _) = wall.slotted(bounds);
        let cells = wall::lined(grid.region.width, grid.ratio, grid.columns, 2);
        wall::caption(&cells, wall::slot(&cells, 0, 0.0, grid.columns)).width
    }

    #[test]
    fn the_read_cuts_the_cards_to_the_band_the_wall_draws_their_captions_in() {
        let query = Query::Library {
            library: "sample/features".into(),
            sort: crate::catalog::Sort::Oldest,
        };
        let wall = Wall::open(query, &mut Catalog);
        assert!(!wall.bars.is_empty(), "the wall draws a rail");

        let drawn = drawn_band(&wall, frame());
        assert_eq!(wall.slots.band(), drawn);
        let long = "Borat Subsequent Moviefilm: Delivery of Prodigious Bribe";
        let cut = crate::views::card::cut(long, wall.slots.band());
        assert!(
            crate::views::text::measured(
                &cut,
                crate::look::Typeface::regular(crate::look::CAPTION)
            ) <= drawn
        );
    }

    #[test]
    fn a_wall_with_no_rail_cuts_its_cards_to_the_whole_cell() {
        let query = Query::Search {
            text: "serial".into(),
        };
        let wall = Wall::open(query, &mut Catalog);
        assert!(wall.bars.is_empty(), "the wall draws no rail");

        assert_eq!(wall.slots.band(), drawn_band(&wall, frame()));
    }

    #[test]
    fn a_wall_showing_its_keyboard_grid_prefetches_nothing() {
        let query = Query::Search { text: "a".into() };
        let mut wall = Wall::open(query, &mut Catalog);
        wall.search = Some(search::Search::default());
        wall.show_grid();
        assert!(!wall.prefetches());
        assert_eq!(wall.resting(&mut Catalog), None);
    }

    // The wall of a season's episodes, as the sample invents them.
    fn episodes() -> Wall {
        let query = Query::SeasonEpisodes {
            theme: crate::catalog::theme::Theme::default(),
            picked: None,
        };
        Wall::open(query, &mut Catalog)
    }

    #[test]
    fn a_wall_of_episodes_draws_stills_four_across_on_the_screen_s_margins() {
        let wall = episodes();
        assert!(wall.bars.is_empty(), "the wall draws no rail");
        let (grid, _) = wall.slotted(frame());
        let cells = wall::lined(grid.region.width, grid.ratio, grid.columns, 2);
        let last = wall::slot(&cells, 3, 0.0, grid.columns);
        let content = screen::region(frame());

        assert_eq!((grid.ratio, grid.columns), (wall::STILL, 4));
        assert!(
            (grid.region.x + last.x + last.width - (content.x + content.width)).abs() < 0.01,
            "{last:?}"
        );
        assert_eq!(wall.slots.band(), drawn_band(&wall, frame()));
    }

    // Four presses right cross one row, and one press down crosses it too.
    #[test]
    fn the_arrows_cross_a_wall_of_episodes_by_its_own_rows() {
        let mut wall = episodes();
        assert!(matches!(wall.key("up", &mut Catalog), Step::Still));
        wall.key("down", &mut Catalog);
        assert_eq!(wall.slots.focus, 4);
        wall.key("up", &mut Catalog);
        for _ in 0..4 {
            wall.key("right", &mut Catalog);
        }
        assert_eq!(wall.slots.focus, 4);
        assert_eq!(wall.focus, Focus::Slots);
        assert!(!matches!(wall.key("up", &mut Catalog), Step::Still));
        assert_eq!(wall.slots.focus, 0);
    }

    #[test]
    fn a_select_on_an_episode_opens_its_series_at_that_episode() {
        let mut wall = episodes();
        wall.key("down", &mut Catalog);
        let place = wall.slots.items[4].episode.clone().unwrap();

        let Step::Open(crate::screens::Screen::Series(page)) = wall.key("enter", &mut Catalog)
        else {
            panic!("the select opens a series page");
        };

        let crate::screens::series::Focus::Still(index) = page.focus else {
            panic!("focus is on an episode: {:?}", page.focus);
        };
        assert_eq!(page.stills[index].episode, place.episode);
        assert_eq!(wall.slots.focus, 4);
    }
}
