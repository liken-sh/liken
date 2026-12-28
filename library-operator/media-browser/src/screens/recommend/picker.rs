// The picker that asks who would like a title: one tile for each person who
// is not at the screen, how far each of them got in the title, and a link
// that sends. It asks the way the picker of who is watching does, with the
// same tiles and the same link. Back leaves it without a change, because the
// page under it already says what stands.

use std::convert::Infallible;

use iced_wgpu::Renderer;
use iced_widget::canvas;
use iced_winit::core::{Rectangle, Theme, mouse};

use super::Subject;
use crate::audience::faces::Faces;
use crate::audience::{Person, Viewer};
use crate::catalog::{Got, Room};
use crate::look::{self, Ink, Typeface};
use crate::screens::audience::{NOBODY, link_at, link_height, word_at};
use crate::screens::movie::watch;
use crate::views::tiles::{self, Tiles};
use crate::views::{area, byline, extent, text};

/// The word on the link once a person is chosen.
pub const SEND: &str = "Recommend";

// The space under the question, under the people it is from, and over the
// link.
const FROM_LEAD: f32 = 12.0;
const TILES_LEAD: f32 = 44.0;
const LINK_LEAD: f32 = 44.0;

// The share of the frame's width the question may take. A longer title is
// cut, and the question keeps its mark.
const QUESTION_WIDTH: f32 = 0.8;

/// One person the picker offers.
#[derive(Debug, Clone, PartialEq)]
struct Offer {
    person: String,
    // How far they got in the title, as words, and no words for no play.
    got: String,
    chosen: bool,
}

/// What a press on the picker ended with.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum Answer {
    /// Back: nothing changes.
    Left,
    /// The link: these people are the ones to have the recommendation.
    Chose(Vec<String>),
}

/// The picker's state: the title, who recommends it, the people it offers,
/// and where focus is.
#[derive(Debug, Clone, PartialEq)]
pub struct Picker {
    pub subject: Subject,
    pub room: Room,
    offers: Vec<Offer>,
    tile: usize,
    on_link: bool,
}

impl Picker {
    /// The picker for this title, over how far each person who is away got in
    /// it. The people the room recommended it to before start chosen.
    pub fn open(subject: Subject, room: Room, got: Vec<(String, Got)>, chosen: &[String]) -> Self {
        let offers = got
            .into_iter()
            .map(|(person, got)| Offer {
                chosen: chosen.contains(&person),
                got: words(got),
                person,
            })
            .collect();
        Self {
            subject,
            room,
            offers,
            tile: 0,
            on_link: false,
        }
    }

    /// The people who are chosen, by name.
    pub fn chosen(&self) -> Vec<String> {
        self.offers
            .iter()
            .filter(|offer| offer.chosen)
            .map(|offer| offer.person.clone())
            .collect()
    }

    /// Take what the person did in the picker before this one, which the
    /// browser opened over a list that has changed since: the people they
    /// chose, and where focus is.
    pub fn resumed(mut self, before: &Self) -> Self {
        let chosen = before.chosen();
        for offer in &mut self.offers {
            offer.chosen = chosen.contains(&offer.person);
        }
        let focused = before.offers.get(before.tile);
        self.tile = focused
            .and_then(|held| {
                self.offers
                    .iter()
                    .position(|offer| offer.person == held.person)
            })
            .unwrap_or(before.tile)
            .min(self.offers.len().saturating_sub(1));
        self.on_link = before.on_link;
        self
    }

    /// The question over the tiles.
    pub fn question(&self) -> String {
        format!("Who would like {}?", self.subject.title)
    }

    /// The word on the link: Nobody while no person is chosen, Recommend once
    /// one is.
    pub fn word(&self) -> &'static str {
        match self.offers.iter().any(|offer| offer.chosen) {
            true => SEND,
            false => NOBODY,
        }
    }

    /// Fold one press. The answer is what the press ended with, or nothing
    /// while the picker still stands. The width of the frame says which people
    /// are in one row.
    pub fn key(&mut self, name: &str, width: f32) -> Option<Answer> {
        match (name, self.on_link) {
            ("escape" | "backspace", _) => return Some(Answer::Left),
            ("enter", true) => return Some(Answer::Chose(self.chosen())),
            ("enter", false) => {
                if let Some(offer) = self.offers.get_mut(self.tile) {
                    offer.chosen = !offer.chosen;
                }
            }
            ("up", true) => self.on_link = false,
            ("left" | "right" | "up" | "down", false) => match self.tiles(width).moved(name) {
                Some(tile) => self.tile = tile,
                None => self.on_link = true,
            },
            _ => {}
        }
        None
    }

    /// How many people the picker offers.
    pub fn people(&self) -> usize {
        self.offers.len()
    }

    /// The tiles on a frame of this width, with a name and how far the person
    /// got under each.
    pub fn tiles(&self, width: f32) -> Tiles {
        Tiles {
            count: self.people(),
            words: text::height(1, look::CAPTION) + text::height(1, look::FACE),
            focus: self.tile,
            width,
        }
    }
}

// How far a person got, in the words a title's page says it beside a face.
fn words(got: Got) -> String {
    match got {
        Got::Nothing => String::new(),
        Got::Share(share) => watch::person(Some(share), false),
        Got::Finished => watch::person(None, true),
    }
}

// Where the parts of the picker draw, as one block in the middle of the
// frame.
struct Placed {
    question: Rectangle,
    from: Rectangle,
    tiles: f32,
    link: f32,
}

fn placed(bounds: Rectangle, tiles: &Tiles) -> Placed {
    let question = text::height(1, look::TITLE);
    let from = byline::height();
    let over = question + FROM_LEAD + from + TILES_LEAD;
    let height = over + tiles.height() + LINK_LEAD + link_height();
    let top = bounds.y + (bounds.height - height) / 2.0;
    let band = |top: f32, height: f32| area(bounds.x, top, bounds.width, height);
    Placed {
        question: band(top, question),
        from: band(top + question + FROM_LEAD, from),
        tiles: top + over,
        link: top + over + tiles.height() + LINK_LEAD,
    }
}

// The band how far a person got draws in, under their name.
fn got_at(name: Rectangle) -> Rectangle {
    area(
        name.x,
        name.y + name.height,
        name.width,
        text::height(1, look::FACE),
    )
}

/// The picker as one layer over the stack.
pub struct Layer<'a> {
    pub picker: &'a Picker,
    /// The people the browser knows, which the tiles are named from.
    pub people: &'a [Person],
    pub faces: &'a Faces,
}

impl Layer<'_> {
    /// The box the browser's outline goes around at these bounds: the focused
    /// tile, or the link.
    pub fn focused(&self, bounds: Rectangle) -> Rectangle {
        let tiles = self.picker.tiles(bounds.width);
        let placed = placed(bounds, &tiles);
        match self.picker.on_link || tiles.count == 0 {
            true => link_at(bounds, placed.link, self.picker.word()),
            false => tiles.tile(bounds, placed.tiles, tiles.focus),
        }
    }

    // The person of one tile as a circle draws them.
    fn viewer(&self, name: &str) -> Viewer {
        self.people
            .iter()
            .find(|person| person.name == name)
            .map(Viewer::of)
            .unwrap_or_default()
    }
}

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
        frame.fill_rectangle(bounds.position(), extent(bounds), look::picker_shade());
        let picker = self.picker;
        let tiles = picker.tiles(bounds.width);
        let placed = placed(bounds, &tiles);
        text::shown(
            &mut frame,
            &question(&picker.question(), bounds.width * QUESTION_WIDTH),
            placed.question,
            look::TITLE,
            Ink::black().text,
        );
        byline::from(
            &mut frame,
            &Ink::black(),
            &picker.room.here,
            placed.from,
            self.faces,
        );

        for index in tiles.shown() {
            let offer = &picker.offers[index];
            let at = tiles.tile(bounds, placed.tiles, index);
            tiles::draw(
                &mut frame,
                at,
                self.faces.face(&self.viewer(&offer.person), tiles::FACE),
                self.faces.called(&offer.person),
                tiles.name(at),
                offer.chosen,
            );
            text::faced(
                &mut frame,
                &offer.got,
                got_at(tiles.name(at)),
                Typeface::italic(look::FACE),
                Ink::black().faint.color,
            );
        }

        let word = picker.word();
        text::shown(
            &mut frame,
            word,
            word_at(link_at(bounds, placed.link, word)),
            look::CAPTION,
            Ink::black().text,
        );
        vec![frame.into_geometry()]
    }
}

// The question cut to this width. The cut takes the end of the title, and the
// question keeps its mark.
fn question(words: &str, width: f32) -> String {
    if text::measured(words, Typeface::regular(look::TITLE)) <= width {
        return words.to_string();
    }
    let mark = text::measured("?", Typeface::regular(look::TITLE));
    format!(
        "{}?",
        text::measured_cut(words, Typeface::regular(look::TITLE), width - mark)
    )
}

#[cfg(test)]
mod tests;
