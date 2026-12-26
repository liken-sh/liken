//! How loud the player is who has the tuner, as a bar that falls slower than
//! the sound.
use std::collections::VecDeque;

use super::{Canvas, LEFT, Lane, Place, Sheet};
use crate::{
    history::Sample,
    look::{self, mix, muted, text},
    meter::{FLOOR, along},
    studio::Status,
};

/// How a value falls after a peak: it stays for some seconds, and then loses
/// this many dB in each second.
struct Fall {
    stays: f64,
    rate: f64,
}

const BAR: Fall = Fall {
    stays: 0.05,
    rate: 30.,
};
const HIGHEST: Fall = Fall {
    stays: 1.2,
    rate: 12.,
};

/// After this many seconds even a peak at 0 dBFS has fallen to the end of the
/// scale.
const OVER: f64 = 8.;

/// The height of the bar, and the width of the tick at the highest level.
pub(super) const HEIGHT: f32 = 6.;
const TICK: f32 = 4.;

impl Fall {
    /// The level at `now` after these peaks.
    fn level(&self, peaks: &VecDeque<Sample>, now: f64) -> f64 {
        let recent = peaks.iter().rev().take_while(|peak| now - peak.at < OVER);
        recent
            .map(|peak| peak.peak - (now - peak.at - self.stays).max(0.) * self.rate)
            .fold(f64::NEG_INFINITY, f64::max)
    }
}

/// The parts of the bar from 0 to 1: its fill, and the place of the tick.
fn parts(peaks: &VecDeque<Sample>, now: f64) -> (f32, Option<f32>) {
    let highest = HIGHEST.level(peaks, now);
    let tick = (highest > FLOOR).then(|| along(highest));
    (along(BAR.level(peaks, now)), tick)
}

impl Sheet<'_> {
    /// Draws the bar across the left column, and only its track while nobody
    /// has the tuner.
    pub(super) fn level(&self, f: &mut Canvas, place: &Place, lane: &Lane, player: Option<&str>) {
        let (left, width) = (LEFT - 14., lane.number - LEFT + 14.);
        self.rect(f, left, place.bar, width, HEIGHT, look::RULE);
        let Some(sound) = player.and_then(|name| self.studio.history.tracks.get(name)) else {
            return;
        };
        let (fill, tick) = parts(&sound.detail, self.p.now);
        // After a session stops, the last level in it is still a saved one.
        let saved = self.p.status() == Status::Recording
            && sound.detail.back().is_some_and(|last| last.saved);
        let color = if saved {
            look::SAVED
        } else {
            mix(muted(), self.ground, 0.85)
        };
        self.rect(f, left, place.bar, width * fill, HEIGHT, color);
        if let Some(tick) = tick {
            let x = left + width * tick - TICK;
            self.rect(f, x, place.bar, TICK, HEIGHT, text());
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    /// One peak at second 10.
    fn after(peak: f64, seconds: f64) -> (f32, Option<f32>) {
        let peak = Sample {
            at: 10.,
            peak,
            saved: false,
            begins: true,
        };
        parts(&[peak].into(), 10. + seconds)
    }

    #[test]
    fn the_highest_level_stays_while_the_bar_falls() {
        assert_eq!(after(-20., 0.), (along(-20.), Some(along(-20.))));
        let near = |got: f32, level: f64| (got - along(level)).abs() < 0.001;
        for (seconds, bar, highest) in [
            (0.05, -20., -20.),
            (0.55, -35., -20.),
            (1.2, -54.5, -20.),
            (2.2, -84.5, -32.),
        ] {
            let (fill, tick) = after(-20., seconds);
            assert!(near(fill, bar), "{fill} after {seconds} s");
            assert!(near(tick.unwrap(), highest), "{tick:?} after {seconds} s");
        }
    }

    #[test]
    fn an_input_without_sound_has_an_empty_bar() {
        assert_eq!(parts(&VecDeque::new(), 10.), (0., None));
        assert_eq!(after(f64::NEG_INFINITY, 0.), (0., None));
        assert_eq!(after(-20., 5.), (0., None));
        assert_eq!(after(0., OVER), (0., None));
    }

    #[test]
    fn a_louder_sound_before_the_last_one_counts_until_it_fell() {
        let sample = |at: f64, peak: f64| Sample {
            at,
            peak,
            saved: false,
            begins: false,
        };
        let peaks: VecDeque<_> = [sample(10., -10.), sample(10.55, -40.)].into();
        assert_eq!(parts(&peaks, 10.55), (along(-25.), Some(along(-10.))));
        assert_eq!(parts(&peaks, 11.55).1, Some(along(-14.2)));
    }
}
