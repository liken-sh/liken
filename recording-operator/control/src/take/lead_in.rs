//! What the inputs had before the place of a take. Somebody who begins early played part of the
//! take there.

use std::collections::BTreeSet;

use super::ears::Ears;
use crate::facts::Level;
use crate::numbers::frames_in;
use crate::time::Span;

/// How long an input has to sound in a lead-in. The click from a loudspeaker is shorter.
const HELD_IN_LEAD_IN: Span = Span::millis(300);

/// How long before a section somebody can begin. A longer sound is from somebody who plays
/// along to what is there.
const LONGEST_PICKUP: Span = Span::millis(1400);

/// How long before its level a sound can have begun.
const BEFORE_LEVEL: Span = Span::millis(100);

/// The places, each with the tracks that somebody played there.
#[derive(Clone, Debug, Default)]
pub(super) struct LeadIn(Vec<(i64, BTreeSet<String>)>);

impl LeadIn {
    pub fn hear(&mut self, ears: &Ears, levels: &[Level], place: i64) {
        let up = levels
            .iter()
            .filter(|level| ears.rises(level))
            .map(|level| level.name.clone());
        self.0.push((place, up.collect()));
    }

    /// Returns the place at which somebody began to play one of the tracks, and nothing when
    /// nobody did before the end of the lead-in. `whole` asks for the first sound that lasts.
    /// Otherwise, only one that goes on into the take counts, because a section has music before
    /// it. The decay of what somebody played earlier is no beginning.
    pub fn began(&self, tracks: &[String], end: i64, rate: i64, whole: bool) -> Option<i64> {
        let frames = |time| frames_in(time, rate);
        let mut begin = None;
        let mut silent = false;
        for (place, up) in &self.0 {
            if tracks.iter().any(|name| up.contains(name)) {
                if begin.is_none() && silent {
                    begin = Some(*place);
                }
                continue;
            }
            if let Some(begin) =
                begin.filter(|begin| whole && place - begin >= frames(HELD_IN_LEAD_IN))
            {
                return Some(begin - frames(BEFORE_LEVEL));
            }
            (begin, silent) = (None, true);
        }
        let begin = begin?;
        let long = end - begin;
        let counts = if whole {
            long >= frames(HELD_IN_LEAD_IN)
        } else {
            long < frames(LONGEST_PICKUP)
        };
        counts.then(|| begin - frames(BEFORE_LEVEL))
    }
}
