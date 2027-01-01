//! The brackets, which change what the Sequencers play. The programs of a room go together: a
//! bass has patterns with the names of the drum patterns that they are for. So one press takes
//! every program along that plays the same pattern and has the next one too.

use std::sync::Arc;

use recording::Sequencer;
use serde_json::json;

use super::page::fields;
use super::{Performer, meter_of};
use crate::facts::Facts;
use crate::keys::KeyPress;
use crate::pages::Pages;

/// Says for whom a key brings another pattern or another form.
pub(super) fn another(what: &str, moves: &[&Arc<Sequencer>]) -> String {
    match moves {
        [] => format!("the {what} before or after"),
        [one] => format!("another {what} for {}", one.name()),
        [one, other] => format!("another {what} for {} and {}", one.name(), other.name()),
        [one, others @ ..] => {
            format!(
                "another {what} for {} and {} others",
                one.name(),
                others.len()
            )
        }
    }
}

impl Pages {
    /// The Sequencer whose list the brackets go through, if it has another pattern, and
    /// whether it changes alone. A selected one does. Otherwise it is the one that was changed
    /// last, or the first one with patterns of a style, because these are the ones that a
    /// person chooses among. A click has none, so it never changes in place of drums that have
    /// no pattern in this meter. The drums are what a room plays to, so one on their channel
    /// comes before the others.
    pub(crate) fn pattern_target<'a>(&self, f: &'a Facts) -> (Option<&'a Arc<Sequencer>>, bool) {
        let all = &f.clock.sequencers;
        let tempo = f.clock.tempo();
        let styles = all.iter().any(|each| each.has_styles());
        let mut target = None;
        let mut first: Option<&Arc<Sequencer>> = None;
        for each in all {
            let others = each.another_pattern(tempo, 1).is_some();
            if self.sequencer == each.name() {
                return (others.then_some(each), true);
            }
            if !others {
                continue;
            }
            if self.clock.changed == each.name() {
                target = Some(each);
            } else if each.has_styles() == styles
                && first.is_none_or(|first| each.is_on_drums() && !first.is_on_drums())
            {
                first = Some(each);
            }
        }
        (target.or(first), false)
    }

    /// The pattern that a bracket goes to, and the Sequencers that play it then, the target
    /// first.
    fn moves_to<'a>(
        &self,
        f: &'a Facts,
        by: isize,
        style: bool,
    ) -> (&'a str, Vec<&'a Arc<Sequencer>>) {
        let (Some(target), alone) = self.pattern_target(f) else {
            return ("", Vec::new());
        };
        let tempo = f.clock.tempo();
        let styled = target.another_style(tempo, by).filter(|_| style);
        let next = styled
            .or_else(|| target.another_pattern(tempo, by))
            .unwrap_or_default();
        let mut moves = vec![target];
        if !alone {
            let plays = target.pattern(tempo);
            let along = f.clock.sequencers.iter().filter(|each| {
                each.name() != target.name()
                    && each.pattern(tempo) == plays
                    && each.has(next, tempo)
            });
            moves.extend(along);
        }
        (next, moves)
    }

    pub(crate) fn change_pattern(&mut self, f: &Facts, k: &KeyPress, by: isize) {
        let (next, moves) = self.moves_to(f, by, k.shift);
        if let Some(target) = moves.first() {
            target.name().clone_into(&mut self.clock.changed);
        }
        for each in moves {
            self.write_sequencer(each, fields([("pattern", json!(next))]));
        }
    }

    /// Says whose pattern the brackets change.
    pub(crate) fn pattern_help(&self, f: &Facts) -> String {
        another("pattern", &self.moves_to(f, 1, false).1)
    }

    /// Adds to a trouble with a pattern which keys get the Sequencer to play.
    pub(crate) fn pattern_advice(&self, f: &Facts, sequencer: &Sequencer, trouble: &str) -> String {
        let tempo = f.clock.tempo();
        if sequencer.fitting(tempo).is_empty() {
            let press = if f.clock.heard().goes() {
                "press R"
            } else {
                "press J, and then R"
            };
            return format!(
                "has no pattern in {}: {press} for another meter",
                meter_of(tempo)
            );
        }
        let moves = self.moves_to(f, 1, false).1;
        let press = if moves.iter().any(|each| each.name() == sequencer.name()) {
            "press ] for another"
        } else {
            "select this row, and press ]"
        };
        format!("{trouble}: {press}")
    }
}
