// The picker the browser draws over the stack to ask who is watching: one
// tile per known person, a link under the row that answers, and the presses
// that move focus, toggle a person, and answer. The layout is pure functions
// of the frame's bounds and the number of tiles, so the placement is tested
// with numbers and no window.

use std::convert::Infallible;

use iced_wgpu::Renderer;
use iced_widget::canvas;
use iced_winit::core::{Rectangle, Theme, mouse};

use crate::audience::faces::{Face, Faces};
use crate::audience::{Person, Viewer};
use crate::look::{self, Ink, Typeface};
use crate::views::tiles::{self, Tiles};
use crate::views::{area, extent, text};

// The unit's name and parts at the bottom left of the picker.
pub mod identity;

/// The word on the link while no person is chosen. The link then answers
/// that nobody is watching.
pub const NOBODY: &str = "Nobody";

/// The word on the link once a person is chosen. The link then answers the
/// people the row holds.
pub const START: &str = "Start";

// The space between the heading and the row of tiles.
const HEADING_GAP: f32 = 48.0;

// The space between the names under the row and the link under them.
const LINK_GAP: f32 = 48.0;

// The padding around the link's word, inside the box the focus mark goes
// around.
const LINK_PAD: f32 = 12.0;

/// The height of the box the link draws in: one line of the caption face
/// and the padding around it.
pub fn link_height() -> f32 {
    text::height(1, look::CAPTION) + 2.0 * LINK_PAD
}

/// The tiles of a picker over this many people on a frame of this width, with
/// focus on or last on this one.
pub fn tiles(people: usize, focus: usize, width: f32) -> Tiles {
    Tiles {
        count: people,
        words: text::height(1, look::CAPTION),
        focus,
        width,
    }
}

// The height the heading, the tiles, and the link take together, so the
// block centres in the frame.
fn height(tiles: &Tiles) -> f32 {
    text::height(1, look::TITLE) + HEADING_GAP + tiles.height() + LINK_GAP + link_height()
}

// The top of the block.
fn top(bounds: Rectangle, tiles: &Tiles) -> f32 {
    bounds.y + (bounds.height - height(tiles)) / 2.0
}

/// The band the heading draws in, across the frame.
pub fn heading(bounds: Rectangle, tiles: &Tiles) -> Rectangle {
    area(
        bounds.x,
        top(bounds, tiles),
        bounds.width,
        text::height(1, look::TITLE),
    )
}

// The top of the first row of circles, under the heading.
fn row_top(bounds: Rectangle, tiles: &Tiles) -> f32 {
    top(bounds, tiles) + text::height(1, look::TITLE) + HEADING_GAP
}

/// The square one tile's circle draws in.
pub fn tile(bounds: Rectangle, tiles: &Tiles, index: usize) -> Rectangle {
    tiles.tile(bounds, row_top(bounds, tiles), index)
}

/// The box the link draws in: under the names, centered across the frame,
/// as wide as its word and the padding around it.
pub fn link(bounds: Rectangle, tiles: &Tiles, word: &str) -> Rectangle {
    link_at(
        bounds,
        row_top(bounds, tiles) + tiles.height() + LINK_GAP,
        word,
    )
}

/// A picker's link at this height, for the pickers that ask in the same way.
pub fn link_at(bounds: Rectangle, top: f32, word: &str) -> Rectangle {
    let width = text::measured(word, Typeface::regular(look::CAPTION)) + 2.0 * LINK_PAD;
    area(
        bounds.x + (bounds.width - width) / 2.0,
        top,
        width,
        link_height(),
    )
}

/// The band the link's word draws in, inside the box the focus mark goes
/// around.
pub fn word_at(link: Rectangle) -> Rectangle {
    area(
        link.x,
        link.y + LINK_PAD,
        link.width,
        text::height(1, look::CAPTION),
    )
}

/// What the picker's focus stands on: one tile of the row, or the link
/// under it.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Focus {
    /// The tile at this index in the known list.
    Tile(usize),
    /// The link under the row, which answers.
    Link,
}

/// The picker's own state: which of the known people are chosen, which
/// tile focus was last on, and whether it stands on the link. The people
/// themselves stay with the browser's audience, so the picker names them
/// by index, and a new list maps the picker across by `Person` name.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Picker {
    chosen: Vec<bool>,
    tile: usize,
    on_link: bool,
}

impl Picker {
    /// The picker over this many known people, with these of them chosen
    /// and focus on the first tile.
    pub fn open(people: usize, chosen: &[usize]) -> Self {
        let mut holds = vec![false; people];
        for index in chosen {
            if let Some(hold) = holds.get_mut(*index) {
                *hold = true;
            }
        }
        Self {
            chosen: holds,
            tile: 0,
            on_link: false,
        }
    }

    /// The same picker over a new list. A chosen person stays chosen, and
    /// focus stays on the same person, both by `Person` name, so a list
    /// that grows, shrinks, or reorders under a person part way through an
    /// answer keeps what they did. A chosen person the new list dropped is
    /// no longer chosen. Focus on a person the new list dropped stays at
    /// the same index, moved back onto the last tile where the row is now
    /// shorter.
    pub fn relisted(&self, before: &[Person], after: &[Person]) -> Self {
        let index_in = |name: &str| after.iter().position(|person| person.name == name);
        let chosen: Vec<usize> = before
            .iter()
            .enumerate()
            .filter(|(index, _)| self.holds(*index))
            .filter_map(|(_, person)| index_in(&person.name))
            .collect();
        let mut picker = Self::open(after.len(), &chosen);
        picker.tile = before
            .get(self.tile)
            .and_then(|person| index_in(&person.name))
            .unwrap_or_else(|| self.tile.min(after.len().saturating_sub(1)));
        picker.on_link = self.on_link;
        picker
    }

    /// How many people the picker offers.
    pub fn people(&self) -> usize {
        self.chosen.len()
    }

    /// The tiles of the picker on a frame of this width: one per known person.
    pub fn tiles(&self, width: f32) -> Tiles {
        tiles(self.people(), self.tile, width)
    }

    /// What holds focus: one tile of the row, or the link.
    pub fn focus(&self) -> Focus {
        match self.on_link {
            true => Focus::Link,
            false => Focus::Tile(self.tile),
        }
    }

    /// Whether nobody has moved inside the picker yet: focus on the first
    /// tile and nobody chosen, which is how a picker the ask raised
    /// stands. An answer that arrives from elsewhere may close such a
    /// picker, because nobody is part way through an answer of their own.
    pub fn untouched(&self) -> bool {
        !self.on_link && self.tile == 0 && !self.chosen.iter().any(|chosen| *chosen)
    }

    /// Whether the person at this index is chosen.
    pub fn holds(&self, index: usize) -> bool {
        self.chosen.get(index).copied().unwrap_or_default()
    }

    /// The word on the link: Nobody while no person is chosen, Start once
    /// one is.
    pub fn word(&self) -> &'static str {
        match self.chosen.iter().any(|chosen| *chosen) {
            true => START,
            false => NOBODY,
        }
    }

    /// Fold one press. The answer is the people the press chose, by their
    /// index in the known list, or nothing while the picker still stands.
    /// Enter on a person toggles them. Down from the last row reaches the
    /// link, and up returns to the tile focus left. Enter on the link, back,
    /// and the people key all answer whichever people are chosen. The people
    /// key raised the picker, so the same button closes it without a walk to
    /// the link. The width of the frame says which people are in one row.
    pub fn key(&mut self, name: &str, width: f32) -> Option<Vec<usize>> {
        match (name, self.on_link) {
            ("left" | "right" | "up" | "down", false) => {
                match self.tiles(width).moved(name) {
                    Some(tile) => self.tile = tile,
                    None => self.on_link = true,
                }
                None
            }
            ("up", true) => {
                self.on_link = false;
                None
            }
            ("enter", false) => {
                if let Some(chosen) = self.chosen.get_mut(self.tile) {
                    *chosen = !*chosen;
                }
                None
            }
            ("enter", true) | ("escape" | "backspace" | "people", _) => Some(self.answer()),
            _ => None,
        }
    }

    // The people that are chosen, by their index in the known list.
    fn answer(&self) -> Vec<usize> {
        self.chosen
            .iter()
            .enumerate()
            .filter(|(_, chosen)| **chosen)
            .map(|(index, _)| index)
            .collect()
    }
}

/// The picker as one layer over the stack: the shade that dims what is
/// under it, the heading, the row of tiles, and the unit's identity block.
pub struct Layer<'a> {
    /// The people the picker offers, in the order the list came.
    pub people: &'a [Person],
    /// The faces of the people, which the browser cut when it learned
    /// the list.
    pub faces: &'a Faces,
    /// What is chosen and where focus stands.
    pub picker: &'a Picker,
    /// The unit the last status named, which the identity block draws.
    pub unit: &'a identity::Unit,
}

impl Layer<'_> {
    /// The box the focus mark goes around at these bounds: the focused
    /// tile, or the link under the row. The picker draws no mark of its
    /// own; the browser's outline goes around this box, over the picker.
    pub fn focused(&self, bounds: Rectangle) -> Rectangle {
        match self.picker.focus() {
            Focus::Tile(index) => tile(bounds, &self.picker.tiles(bounds.width), index),
            Focus::Link => link(bounds, &self.picker.tiles(bounds.width), self.picker.word()),
        }
    }

    // The name under one tile: the person's display name.
    fn caption(&self, index: usize) -> &str {
        self.people
            .get(index)
            .map_or("", |person| person.display_name.as_str())
    }

    /// What the tile at this index draws inside its circle.
    pub fn face(&self, index: usize) -> Face<'_> {
        let viewer = self.people.get(index).map(Viewer::of).unwrap_or_default();
        self.faces.face(&viewer, tiles::FACE)
    }
}

/// The question the picker asks.
pub const QUESTION: &str = "Who is watching?";

impl canvas::Program<Infallible, Theme, Renderer> for Layer<'_> {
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
        let tiles = self.picker.tiles(bounds.width);
        frame.fill_rectangle(bounds.position(), extent(bounds), look::picker_shade());
        identity::draw(&mut frame, self.unit, bounds);
        text::centered(
            &mut frame,
            QUESTION,
            heading(bounds, &tiles),
            look::TITLE,
            Ink::black().text,
        );

        for index in tiles.shown() {
            tiles::draw(
                &mut frame,
                tile(bounds, &tiles, index),
                self.face(index),
                self.caption(index),
                tiles.name(tile(bounds, &tiles, index)),
                self.picker.holds(index),
            );
        }

        let word = self.picker.word();
        text::shown(
            &mut frame,
            word,
            word_at(link(bounds, &tiles, word)),
            look::CAPTION,
            Ink::black().text,
        );

        vec![frame.into_geometry()]
    }
}

#[cfg(test)]
mod tests;
