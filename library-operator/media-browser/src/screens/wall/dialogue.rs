// The dialogue half of a search wall: the lines of dialogue that hold the
// text, among the titles it found. The titles answer on the press and the
// lines land after them, from a thread of their own, so this module holds
// what a person sees in between: which cards stand while a read is out,
// and where new ones may go without moving the card a person is on.

use std::ops::Range;

use super::{Focus, Wall};
use crate::catalog::dialogue::ask::Ask;
use crate::catalog::dialogue::{Heard, How};
use crate::catalog::{Slot, Source};
use crate::screens::Item;
use crate::views::wall;

/// The lines a search wall holds, and what is still to come.
#[derive(Debug, Default)]
pub struct Lines {
    // The lines on the wall. They stand while the next text is read, so the
    // wall does not empty and fill again at each key.
    slots: Vec<Slot>,
    place: Place,
    /// The runs of the wall while it holds a line, and none otherwise.
    pub sections: Vec<Section>,
    /// Whether an answer for the text in the field is still to come.
    pub pending: bool,
    /// Whether the person has moved the focus since they typed. Until they
    /// do, the focus belongs to the best hit, whichever that is.
    pub moved: bool,
}

// Where the lines stand among the titles.
#[derive(Debug, Clone, Copy, Default, PartialEq, Eq)]
enum Place {
    /// After the titles whose name met the text, and before the ones where
    /// only an episode's title or a plot did.
    #[default]
    Named,
    /// After every title.
    Last,
}

/// One run of a wall that holds lines: its heading, its items, and the shape
/// their slots take.
#[derive(Debug, Clone, PartialEq)]
pub struct Section {
    /// The words over the run. The titles that lead a wall have none,
    /// because the band over the wall already counts them.
    pub heading: &'static str,
    pub items: Range<usize>,
    pub shape: wall::Shape,
}

const DIALOGUE: &str = "Dialogue";
const ASIDE: &str = "Episodes and plots";

// What names a card, across a new read of the wall: the library and the id
// of the work, and whether the card is a line of it. A film can have both
// kinds of card for as long as two answers overlap.
type Card = (String, String, bool);

fn card(item: &Item) -> Card {
    (item.library.clone(), item.id.clone(), item.said.is_some())
}

impl Wall {
    /// Ask for the lines that hold the text in the field. The titles of the
    /// same text are on the wall already.
    pub(super) fn listen(&mut self, source: &mut dyn Source) {
        let Some(search) = &mut self.search else {
            return;
        };
        let ask = Ask {
            text: search.field.text().to_string(),
            named: self
                .slots
                .items
                .iter()
                .filter(|item| !item.aside && item.said.is_none())
                .map(|item| (item.library.clone(), item.id.clone()))
                .collect(),
        };
        let asked = ask.words().is_some();
        let lines = &mut search.lines;
        lines.moved = false;
        lines.pending = source.listen(asked.then_some(ask));
        lines.pending &= asked;
        if !lines.pending {
            lines.slots.clear();
        }
        self.weave();
        self.slots.focus = 0;
        self.headed();
    }

    /// Take an answer that landed. The answer is whether it changed the
    /// wall: one for another text than the field holds changes nothing.
    pub fn hear(&mut self, heard: Heard) -> bool {
        let Some(search) = &mut self.search else {
            return false;
        };
        if search.field.text() != heard.text {
            return false;
        }
        let lines = &mut search.lines;
        lines.pending = heard.more;
        let on = self.slots.items.get(self.slots.focus);
        let settled = lines.moved && self.focus == Focus::Slots;
        // The lines stand over a title that only a plot matched.
        let over =
            |item: &Item| item.aside && !lines.slots.is_empty() && lines.place == Place::Named;
        match on.filter(|_| settled) {
            // The person is on a title under the lines, so the lines stay as
            // they are: one more or one less could move the card.
            Some(item) if over(item) => {}
            // The person is on a line, so every line on the wall keeps its
            // place and the new ones go after them.
            Some(item) if item.said.is_some() => {
                let held: Vec<(String, String)> = lines
                    .slots
                    .iter()
                    .map(|slot| (slot.library.clone(), slot.id.clone()))
                    .collect();
                let room = heard.lines.len().max(held.len()) - held.len();
                let new = heard
                    .lines
                    .into_iter()
                    .filter(|slot| !held.contains(&(slot.library.clone(), slot.id.clone())));
                lines.slots.extend(new.take(room));
            }
            on => {
                lines.slots = heard.lines;
                // Lines over the card the person is on would push it down.
                lines.place = match heard.how == How::Exact && !on.is_some_and(|item| item.aside) {
                    true => Place::Named,
                    false => Place::Last,
                };
            }
        }
        self.weave();
        self.headed();
        true
    }

    // Put the lines among the titles, and keep focus on the card it was on.
    pub(super) fn weave(&mut self) {
        let Some(search) = &mut self.search else {
            return;
        };
        let lines = &mut search.lines;
        let held_any = !lines.sections.is_empty();
        if lines.slots.is_empty() && !held_any {
            return;
        }
        let on = self.slots.items.get(self.slots.focus).map(card);
        let mut titles = std::mem::take(&mut self.slots.items);
        titles.retain(|item| item.said.is_none());
        let named = match lines.place {
            Place::Named => titles.iter().take_while(|item| !item.aside).count(),
            Place::Last => titles.len(),
        };
        let aside = titles.split_off(named);
        let count = lines.slots.len();
        let mut items = titles;
        items.extend(
            lines
                .slots
                .iter()
                .cloned()
                .map(|slot| Item::of(&self.slots.query, slot)),
        );
        items.extend(aside);

        lines.sections = match count {
            0 => Vec::new(),
            _ => [
                ("", 0..named, wall::POSTERS),
                (DIALOGUE, named..named + count, wall::STILLS),
                (ASIDE, named + count..items.len(), wall::POSTERS),
            ]
            .into_iter()
            .filter(|(_, items, _)| !items.is_empty())
            .map(|(heading, items, shape)| Section {
                heading,
                items,
                shape,
            })
            .collect(),
        };
        let focus = match lines.moved {
            true => on.and_then(|on| items.iter().position(|item| card(item) == on)),
            false => Some(0),
        };
        if let Some(focus) = focus {
            self.slots.focus = focus;
        }
        self.slots.rearrange(items);
    }

    /// The runs of a search wall that holds lines, and none on every other
    /// wall, which is one grid.
    pub(super) fn sections(&self) -> &[Section] {
        match &self.search {
            Some(search) => &search.lines.sections,
            None => &[],
        }
    }

    // Whether the wall has nothing to show yet and an answer is on its way,
    // so the heading does not say that nothing matches.
    pub(super) fn waiting(&self) -> bool {
        self.slots.items.is_empty()
            && self
                .search
                .as_ref()
                .is_some_and(|search| search.lines.pending)
    }

    pub(super) fn moved(&mut self) {
        if let Some(search) = &mut self.search {
            search.lines.moved = true;
        }
    }
}
