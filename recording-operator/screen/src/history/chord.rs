//! The chord that somebody plays on an input, in the place of a note. `control` decides which
//! of the two an input has, and until when.

use crate::contract;

/// A chord that the page can show.
#[derive(Debug, Clone, PartialEq)]
pub struct Chord {
    pub name: String,
    /// When the input went from notes to chords. Another name doesn't change it.
    pub since: f64,
    /// Since when the chord has been over.
    pub over: Option<f64>,
}

impl Chord {
    /// What an input has after the chord of a line, or after a line without one.
    pub(super) fn after(
        old: Option<Self>,
        heard: Option<&contract::Chord>,
        now: f64,
    ) -> Option<Self> {
        let heard = heard.filter(|chord| !chord.name.is_empty())?;
        let over = heard
            .over
            .then(|| old.as_ref().and_then(|old| old.over).unwrap_or(now));
        Some(Self {
            name: heard.name.clone(),
            since: old.map_or(now, |old| old.since),
            over,
        })
    }
}
