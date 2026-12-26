//! The behavior of one level meter, in dBFS and seconds.
//!
//! A meter rises to a new peak at once and falls at a fixed rate, so a
//! short drum hit stays visible. The screen
//! computes the fall, and draws it at its own rate.

/// The lowest level shown as a number.
pub const FLOOR: f64 = -60.0;

/// How fast a meter falls, in dB per second. It is the return time of a
/// type I peak programme meter in IEC 60268-10, 20 dB in 1.5 seconds, a
/// speed that people who mix are used to.
const FALL: f64 = 20.0 / 1.5;

/// How long the mark of the highest peak stays before it falls, in seconds.
pub(crate) const HOLD: f64 = 2.0;

/// The level at which a track clips. A converter that runs out of range
/// repeats its highest value, which is 0 dBFS or a hair below it.
pub const CLIP: f64 = -0.1;

/// How long a clip is shown as happening now, in seconds. It is long enough
/// to see for someone who looks up from an instrument.
pub(crate) const CLIP_SHOWN: f64 = 10.0;

/// A track whose level stays below this is noise and no signal. A working
/// microphone in a quiet room is above it.
pub const SIGNAL: f64 = -80.0;

/// How long a track has to be below [`SIGNAL`] before the screen says so,
/// in seconds.
const SILENCE: f64 = 10.0;

/// What a meter shows beside its bar.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Mark {
    /// Nothing measures the track.
    Unmeasured,
    /// The highest peak of the last moments, in whole dB.
    Peak(i32),
    /// The highest peak of the last moments is below [`FLOOR`], so it has no
    /// place on the scale.
    BelowScale,
    /// Only noise for [`SILENCE`] seconds.
    NoSignal,
    /// The track clipped within the last [`CLIP_SHOWN`] seconds.
    Clipping,
}

/// What a meter shows at one instant.
#[derive(Debug, Clone, Copy, PartialEq)]
pub struct Reading {
    /// The bar and the peak mark, from 0 at -70 dBFS to 1 at 0 dBFS.
    pub level: f32,
    pub hold: f32,
    pub mark: Mark,
    /// The track clipped at some time in this session.
    pub clipped: bool,
}

#[derive(Debug, Clone, Default)]
pub struct Meter {
    heard: Option<Heard>,
    /// When the track last clipped.
    clipped_at: Option<f64>,
}

#[derive(Debug, Clone)]
struct Heard {
    /// The peak of the last line. The bar falls to it and not below it,
    /// because `control` doesn't repeat a level that hasn't changed.
    peak: f64,
    /// Where the bar was at second `since`, when it started to fall.
    from: f64,
    since: f64,
    held: f64,
    held_at: f64,
    /// The last second at which the track had a signal, or the first one at
    /// which it was measured.
    signal_at: f64,
}

impl Heard {
    fn new(peak: f64, at: f64) -> Self {
        Self {
            peak,
            from: peak,
            since: at,
            held: peak,
            held_at: at,
            signal_at: at,
        }
    }

    fn level(&self, at: f64) -> f64 {
        self.peak.max(self.from - FALL * (at - self.since))
    }

    fn hold(&self, at: f64) -> f64 {
        let falling = (at - self.held_at - HOLD).max(0.0);
        self.level(at).max(self.held - FALL * falling)
    }

    fn silent(&self, at: f64) -> bool {
        self.peak < SIGNAL && at >= self.signal_at + SILENCE
    }

    fn hear(&mut self, peak: f64, at: f64) {
        let level = self.level(at);
        let hold = self.hold(at);
        if self.peak >= SIGNAL || peak >= SIGNAL {
            self.signal_at = at;
        }
        // A peak that changes nothing leaves the fall's start alone, so the
        // bar doesn't depend on how often a line arrives.
        self.from = level.max(peak);
        self.since = at;
        if peak >= hold {
            self.held = peak;
            self.held_at = at;
        }
        self.peak = peak;
    }
}

impl Reading {
    /// The timestamped stream has every peak. Its mark is a sliding
    /// maximum, independent of the return speed of the bar.
    pub(crate) fn peak(&mut self, peak: Option<f64>) {
        if self.mark == Mark::Unmeasured {
            return;
        }
        let db = peak.unwrap_or(f64::NEG_INFINITY);
        self.hold = along(db);
        if matches!(self.mark, Mark::Peak(_) | Mark::BelowScale) {
            self.mark = if db < FLOOR {
                Mark::BelowScale
            } else {
                Mark::Peak(db.round() as i32)
            };
        }
    }
}

impl Meter {
    /// Takes the peak from a line that arrived at second `at`. A line with
    /// no peak empties the meter and keeps the memory of a clip.
    pub fn hear(&mut self, peak: Option<f64>, at: f64) {
        let Some(peak) = peak else {
            self.heard = None;
            return;
        };
        if peak >= CLIP {
            self.clipped_at = Some(at);
        }
        match &mut self.heard {
            Some(heard) => heard.hear(peak, at),
            None => self.heard = Some(Heard::new(peak, at)),
        }
    }

    pub fn read(&self, at: f64) -> Reading {
        let clipped = self.clipped_at.is_some();
        let Some(heard) = &self.heard else {
            return Reading {
                level: 0.0,
                hold: 0.0,
                mark: Mark::Unmeasured,
                clipped,
            };
        };
        let mark = if self.clipped_at.is_some_and(|since| at < since + CLIP_SHOWN) {
            Mark::Clipping
        } else if heard.silent(at) {
            Mark::NoSignal
        } else if heard.hold(at) < FLOOR {
            Mark::BelowScale
        } else {
            Mark::Peak(heard.hold(at).round() as i32)
        };
        Reading {
            level: along(heard.level(at)),
            hold: along(heard.hold(at)),
            mark,
            clipped,
        }
    }

    /// The next second at which the reading changes if no line arrives:
    /// `at` while something falls, and otherwise the end of a wait.
    pub fn next_change(&self, at: f64) -> Option<f64> {
        let heard = self.heard.as_ref()?;
        let visible = |level: f64, rest: f64| level > rest.max(-70.0);

        let bar = visible(heard.level(at), heard.peak).then_some(at);
        let hold = visible(heard.hold(at), heard.peak).then_some((heard.held_at + HOLD).max(at));
        let clip = self.clipped_at.map(|since| since + CLIP_SHOWN);
        let silence = (heard.peak < SIGNAL).then_some(heard.signal_at + SILENCE);

        [bar, hold]
            .into_iter()
            .chain([clip, silence].map(|end| end.filter(|end| *end > at)))
            .flatten()
            .min_by(f64::total_cmp)
    }
}

/// The place of a level on the scale, from 0 at -70 dBFS to 1 at 0 dBFS.
pub fn along(level: f64) -> f32 {
    let points = [
        (-70.0, 0.0),
        (-60.0, 0.025),
        (-50.0, 0.075),
        (-40.0, 0.15),
        (-30.0, 0.30),
        (-20.0, 0.50),
        (0.0, 1.0),
    ];
    for [(low, bottom), (high, top)] in points.array_windows() {
        if level <= *high {
            return (bottom + (top - bottom) * (level - low).max(0.0) / (high - low)) as f32;
        }
    }
    1.0
}

#[cfg(test)]
mod tests {
    use super::*;

    fn meter(lines: &[(f64, f64)]) -> Meter {
        let mut meter = Meter::default();
        for (at, peak) in lines {
            meter.hear(Some(*peak), *at);
        }
        meter
    }

    #[test]
    fn the_scale_runs_from_the_floor_to_full_scale() {
        let cases = [
            (-144.5, 0.0),
            (-70.0, 0.0),
            (-60.0, 0.025),
            (-30.0, 0.3),
            (-25.0, 0.4),
            (0.0, 1.0),
            (3.0, 1.0),
        ];
        for (level, want) in cases {
            assert_eq!(along(level), want, "{level} dBFS");
        }
    }

    #[test]
    fn a_meter_rises_at_once() {
        let meter = meter(&[(0.0, -60.0), (1.0, -12.0)]);
        assert_eq!(meter.read(1.0).level, along(-12.0));
    }

    #[test]
    fn a_meter_falls_20_db_in_a_second_and_a_half() {
        let meter = meter(&[(0.0, -10.0), (1.0, -60.0)]);
        assert_eq!(meter.read(1.0).level, along(-10.0));
        assert_eq!(meter.read(2.5).level, along(-30.0));
        assert_eq!(meter.read(9.0).level, along(-60.0));
    }

    #[test]
    fn a_steady_level_holds_still_between_two_lines() {
        let meter = meter(&[(0.0, -12.0)]);
        assert_eq!(meter.read(1.0).level, along(-12.0));
        assert_eq!(meter.next_change(1.0), None);
    }

    #[test]
    fn the_peak_mark_stays_and_then_falls() {
        let meter = meter(&[(0.0, -10.0), (0.1, -60.0)]);
        assert_eq!(meter.read(1.9).hold, along(-10.0));
        assert_eq!(meter.read(1.9).mark, Mark::Peak(-10));
        assert_eq!(meter.read(3.5).hold, along(-30.0));
    }

    #[test]
    fn a_clip_is_shown_for_a_while_and_remembered_after_it() {
        let meter = meter(&[(0.0, 0.0), (0.1, -20.0)]);
        assert_eq!(meter.read(9.9).mark, Mark::Clipping);
        assert_eq!(meter.read(10.0).mark, Mark::Peak(-20));
        assert!(meter.read(10.0).clipped);
    }

    #[test]
    fn a_track_with_only_noise_has_no_signal_after_ten_seconds() {
        let meter = meter(&[(0.0, -144.5), (5.0, -95.0)]);
        assert_eq!(meter.read(9.9).mark, Mark::BelowScale);
        assert_eq!(meter.read(10.0).mark, Mark::NoSignal);
    }

    #[test]
    fn a_track_that_goes_quiet_has_a_signal_until_ten_seconds_later() {
        let meter = meter(&[(0.0, -20.0), (30.0, -100.0)]);
        assert_eq!(meter.next_change(38.0), Some(40.0));
        assert_ne!(meter.read(39.9).mark, Mark::NoSignal);
        assert_eq!(meter.read(40.0).mark, Mark::NoSignal);
    }

    #[test]
    fn no_number_is_below_the_scale() {
        let cases = [
            (-59.6, Mark::Peak(-60)),
            (-60.0, Mark::Peak(-60)),
            (-60.1, Mark::BelowScale),
            (-144.5, Mark::BelowScale),
        ];
        for (peak, want) in cases {
            assert_eq!(meter(&[(0.0, peak)]).read(0.0).mark, want, "{peak} dBFS");
        }
    }

    #[test]
    fn a_quiet_room_is_a_signal() {
        let meter = meter(&[(0.0, -72.0)]);
        assert_eq!(meter.read(60.0).mark, Mark::BelowScale);
    }

    #[test]
    fn a_track_that_nothing_measures_reads_as_unmeasured() {
        let mut meter = meter(&[(0.0, -0.05)]);
        meter.hear(None, 1.0);

        let reading = meter.read(1.0);
        assert_eq!((reading.level, reading.mark), (0.0, Mark::Unmeasured));
        assert!(reading.clipped, "the meter forgot the clip");
        assert_eq!(meter.next_change(1.0), None);
    }

    #[test]
    fn the_next_change_is_now_while_a_bar_falls_and_then_the_end_of_the_hold() {
        let meter = meter(&[(0.0, -10.0), (0.1, -12.0)]);
        assert_eq!(meter.next_change(0.1), Some(0.1));
        assert_eq!(meter.next_change(1.0), Some(2.0));
        assert_eq!(meter.next_change(2.05), Some(2.05));
        assert_eq!(meter.next_change(3.0), None);
    }

    #[test]
    fn a_fall_below_the_scale_needs_no_frames() {
        let meter = meter(&[(0.0, -70.0), (0.1, -79.0)]);
        assert_eq!(meter.next_change(0.1), None);
    }

    #[test]
    fn the_end_of_a_clip_and_of_the_wait_for_a_signal_are_changes() {
        let clipped = meter(&[(0.0, 0.0)]);
        assert_eq!(clipped.next_change(5.0), Some(10.0));
        assert_eq!(clipped.next_change(10.0), None);

        let dead = meter(&[(0.0, -144.5)]);
        assert_eq!(dead.next_change(5.0), Some(10.0));
        assert_eq!(dead.next_change(10.0), None);
    }
}
