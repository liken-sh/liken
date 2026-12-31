//! Whether somebody could hit a pad and nothing would happen.

use crate::time::{Span, Time};

/// How long the pads can be away before the page says so. A new connection takes a moment.
const PATIENCE: Span = Span::seconds(2);

#[derive(Clone, Copy, Debug, Default)]
pub struct PadsLost {
    /// When a hit of a pad last counted, or when control began to want the pads. It's never
    /// without pads.
    worked: Time,
    /// The page says that the pads don't work.
    missed: bool,
}

impl PadsLost {
    /// Says whether the page has to say it. Once it did, it says it until every pad works
    /// again, because people wait for that and then hit one.
    ///
    /// `works` says whether a hit would count now, and whether one of the pads that begin or
    /// end something would too. It's absent for a Recorder without pads.
    pub fn look(&mut self, works: Option<(bool, bool)>, now: Time) -> bool {
        let Some((works, takes_presses)) = works else {
            *self = Self::default();
            return false;
        };
        if self.worked.is_never() || works {
            self.worked = now;
        }
        self.missed = now - self.worked >= PATIENCE || self.missed && !takes_presses;
        self.missed
    }
}
