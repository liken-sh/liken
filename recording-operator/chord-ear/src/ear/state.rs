//! What a person knows who hears the sound at a place.

use super::beats::FRAME_TIME;
use super::filter::NO_CHORD;
use super::history::Stretch;
use super::next::LATE_BY;
use super::spectrum::EAR_RATE;
use super::{Ear, Heard, MOST_HEARD, State, Third};
use crate::{Nanos, SECOND};

/// How long a glance counts against the chord that the filter still has.
const GLANCE_LASTS: Nanos = 900_000_000;

/// How long before a strike the filter can put the beginning of the same chord.
const EARLIER: Nanos = 150_000_000;

impl Ear {
    /// Writes into `s` what a person knows who hears the sound at this place. At [`Ear::heard`],
    /// that's what is known live, and `next` is a prediction from what was there before. At an
    /// earlier place, as when the splitter plays the song later, `next` is what the ear has heard
    /// already.
    pub fn at(&self, place: Nanos, s: &mut State) {
        s.reset();
        s.beat = self.clock.length();
        let second = self
            .second
            .as_ref()
            .filter(|second| second.knows(self.names.count, place));
        let names = second.map_or(&self.names, |second| &second.names);
        let list = &names.now;
        let Some(live) = list.last() else { return };
        let Some(mut now) = (list.first()..=live)
            .rev()
            .find(|&i| list.at(i).from() <= place)
        else {
            return;
        };
        let mut shown = live;
        if now == live
            && now > list.first()
            && !list.at(now).holds()
            && list.at(now - 1).chord != NO_CHORD
        {
            // It can still be a slip, so the name on the screen waits a moment.
            now -= 1;
            shown -= 1;
        }
        for i in list.first().max(now.saturating_sub(MOST_HEARD))..now {
            if list.at(i).chord != NO_CHORD {
                s.past.push(list.heard(i));
            }
        }
        if list.at(now).chord != NO_CHORD {
            let mut heard = list.heard(now);
            if now >= shown {
                heard.to = 0; // Nobody knows yet.
                heard.sure = heard.sure && names.steady();
            }
            s.now = Some(heard);
        }
        let mut glanced = false;
        if second.is_none() && now >= shown {
            s.alone = self.alone.now();
            if s.alone {
                s.now = None;
                return;
            }
            glanced = self.glanced(s, now, place);
        }
        for i in now + 1..list.count {
            if i == live && !list.at(i).holds() {
                break;
            }
            if list.at(i).chord == NO_CHORD {
                continue;
            }
            // Another third on the same root is mostly a slip, so it only counts when it's clear.
            let next = Heard {
                sure: list.sure_next(now, i),
                to: 0,
                ..list.heard(i)
            };
            let slip = |now: &Heard| {
                let clear = next.sure
                    && now.sure
                    && next.chord.third != Third::None
                    && now.chord.third != Third::None;
                next.chord.root == now.chord.root && !clear
            };
            if s.now.as_ref().is_some_and(slip) {
                continue;
            }
            s.next = Some(next);
            return;
        }
        let Some(guess) = names.past.known() else {
            return;
        };
        // A glance can see the chord that was to come before the filter does. Then it's no longer next.
        let came = |now: Heard| guess.chord % 12 == usize::from(now.chord.root);
        if !(glanced && s.now.is_some_and(came)) {
            let next = guess.heard(&self.clock);
            s.next = Some(Heard {
                from: next.from.max(place + LATE_BY),
                ..next
            });
        }
    }

    /// Puts the chord of the last strike in place of the one before, until the filter has made up its
    /// mind. It says whether it did.
    fn glanced(&self, s: &mut State, now: usize, place: Nanos) -> bool {
        let Some(seen) = self.glance.seen else {
            return false;
        };
        let struck = seen.began as i64 * SECOND / EAR_RATE as i64;
        if !self.glance.believed() || place < struck || place - struck > GLANCE_LASTS {
            return false;
        }
        let list = &self.names.now;
        let chord: &Stretch = &seen.chord;
        if let Some(sounds) = s.now {
            if usize::from(sounds.chord.root) == chord.chord % 12 || sounds.from > struck - EARLIER
            {
                return false;
            }
            if s.past.len() == MOST_HEARD {
                s.past.remove(0);
            }
            s.past.push(Heard {
                to: struck,
                ..list.heard(now)
            });
        }
        let mut heard = Heard {
            from: struck,
            ..chord.named()
        };
        let limits = &list.limits;
        heard.sure = chord.sure_root(limits.root)
            && list.clear(list.count - 1, limits.lately, limits.longer);
        if !chord.sure_third(limits.third) {
            heard.chord.third = Third::None;
        }
        s.now = Some(heard);
        true
    }

    /// For how much of the sound a person who heard it saw no chord.
    pub fn silent(&self) -> Nanos {
        let second = self.second.as_ref().filter(|second| second.on);
        let list = &second.map_or(&self.names, |second| &second.names).now;
        let stretches = (list.first()..list.count).map(|i| list.at(i));
        stretches
            .filter(|s| s.chord == NO_CHORD)
            .map(Stretch::frames)
            .sum::<i64>()
            * FRAME_TIME
    }
}
