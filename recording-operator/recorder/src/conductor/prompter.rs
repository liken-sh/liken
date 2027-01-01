//! Tells the followers ahead of time which chords the bars have.
//!
//! The ticks go first. A message follows a tick, and only when the next tick is
//! far enough away. On a MIDI cable it takes 8 ms, so two long messages never
//! come close together.

use std::time::Duration;

use crate::conductor::bars::{Bars, Place};
use crate::conductor::chords::{Loop, LoopBar};

/// How long a MIDI cable needs for one message, with a tick or two in it.
const ON_THE_CABLE: Duration = Duration::from_millis(9);

/// What the followers of one run know about its bars.
#[derive(Debug, Default)]
pub struct Prompter {
    /// The bar that plays and the ones after it, by the last bits of their
    /// numbers.
    said: [Option<LoopBar>; 4],
    /// The last bar that the followers can know by now.
    horizon: i32,
    /// This bar is said again, for a follower that began in the meantime.
    again: Option<i32>,
    /// The ticks since the last long message.
    ticks: u32,
}

impl Prompter {
    /// There is another loop. When the bar that plays had none, the next two are
    /// said right after it, and not at its last beat.
    pub fn hurry(&mut self, bar: i32) {
        if bar > 0 && self.said(bar).is_none() {
            self.horizon = self.horizon.max(bar + 2);
        }
    }

    /// What to say after the tick at `place`, when the next one comes after `rest`.
    /// `bars` has taken that tick already.
    pub fn next(
        &mut self,
        chords: &Loop,
        run: &str,
        bars: &Bars,
        place: &Place,
        rest: Duration,
        is_stopping: bool,
    ) -> Option<LoopBar> {
        self.ticks = self.ticks.saturating_add(1);
        if bars.begins_bar() {
            // The meter and the number of the next bar went out with this tick.
            self.ticks = 0;
            return None;
        }
        let meter = bars.playing();
        if place.beat + 1 == bars.beats() && bars.leads_to_a_bar() {
            if place.tick == 0 {
                self.look_ahead(place.bar + 1);
            } else if place.tick == meter.ticks() / 2 {
                self.look_ahead(place.bar + 2);
            }
        }
        let tick = bars.tick_length();
        let gap = ON_THE_CABLE.div_duration_f64(tick).ceil() as u32;
        if self.ticks < gap || bars.ticks_left() < gap || rest < ON_THE_CABLE.min(tick / 2) {
            return None;
        }
        let last = if is_stopping { place.bar } else { self.horizon };
        for bar in place.bar.max(1)..=(place.bar + 2) {
            if bar > last.max(place.bar) {
                break;
            }
            let beats = if bar == place.bar {
                meter.beats
            } else {
                bars.wished().beats
            };
            let now = chords.at(run, bar, beats);
            let is_known = self.said(bar) == now;
            let is_again = self.again == Some(bar);
            if is_again {
                self.again = None;
            }
            if is_known && (!is_again || now.is_none()) {
                continue;
            }
            self.said[bar as usize % 4] = now;
            self.ticks = 0;
            // One without a length takes back what was said.
            return Some(now.unwrap_or(LoopBar {
                bar,
                ..LoopBar::default()
            }));
        }
        None
    }

    fn said(&self, bar: i32) -> Option<LoopBar> {
        self.said[bar as usize % 4].filter(|said| said.bar == bar)
    }

    fn look_ahead(&mut self, bar: i32) {
        self.horizon = self.horizon.max(bar);
        self.again = Some(bar);
    }
}
