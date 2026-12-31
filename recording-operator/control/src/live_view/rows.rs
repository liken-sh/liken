//! The rows of the live view from the top. The sound of an instrument comes first, and the
//! Sequencers that play it are below it.

use std::collections::BTreeSet;
use std::sync::Arc;

use recording::Sequencer;

use crate::clock::Performer;
use crate::facts::Facts;
use crate::inputs::InputRow;

/// A row of the live view. An input and a Sequencer can have the same name.
#[derive(Clone, Copy, Debug)]
pub(super) enum MainRow<'a> {
    Input(&'a InputRow),
    Sequencer(&'a Arc<Sequencer>),
}

impl MainRow<'_> {
    /// Tells the rows of a page apart.
    pub fn id(&self) -> String {
        match self {
            Self::Input(row) => format!("input {}", row.id()),
            Self::Sequencer(sequencer) => format!("sequencer {}", sequencer.name()),
        }
    }
}

impl Facts {
    /// Every row of the live view. Without the rows of the inputs, the Sequencers of one
    /// instrument are still together, because the screen puts them below its sound.
    pub(super) fn all_main_rows(&self) -> Vec<MainRow<'_>> {
        let all = &self.clock.sequencers;
        let mut rows = Vec::new();
        let mut taken = BTreeSet::new();
        let mut add_below = |rows: &mut Vec<_>, sounds: &dyn Fn(&str) -> bool| {
            for each in all {
                let plays = self
                    .clock
                    .plays_into(each)
                    .iter()
                    .any(|track| sounds(track));
                if plays && taken.insert(each.name()) {
                    rows.push(MainRow::Sequencer(each));
                }
            }
        };
        for row in &self.inputs {
            rows.push(MainRow::Input(row));
            add_below(&mut rows, &|track| row.has(track));
        }
        for sound in &self.clock.returns {
            add_below(&mut rows, &|track| {
                sound.tracks.iter().any(|each| each == track)
            });
        }
        rows.extend(
            all.iter()
                .filter(|each| taken.insert(each.name()))
                .map(MainRow::Sequencer),
        );
        rows
    }

    /// The rows that the keys can light and mute.
    pub(super) fn main_rows(&self) -> Vec<MainRow<'_>> {
        let mut rows = self.all_main_rows();
        rows.retain(|row| !matches!(row, MainRow::Input(row) if !row.is_mutable()));
        rows
    }
}
