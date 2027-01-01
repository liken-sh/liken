//! Which frame each tick belongs to, and which bar and beat it is in.

use std::time::Duration;

use crate::conductor::contract::Tempo;

/// The beats of a clock that runs, from the count-in on.
#[derive(Debug)]
pub struct Bars {
    rate: u32,
    playing: Tempo,
    /// The next tick is the first one on this clock, so it says the tempo.
    is_new: bool,
    /// What the coming bar has. The followers know its meter already.
    coming: Tempo,
    wished: Tempo,
    /// The frame of the last tick at which the tempo changed. The ticks count
    /// from there, so that their fractions of a frame never add up.
    origin: u64,
    since: u64,
    bar: i32,
    /// The next tick in the bar.
    tick: u32,
    /// The count-in goes on until somebody says which beat is the first one of the
    /// bar 1.
    listening: Option<Listening>,
}

/// A count-in without an end. Each beat is a bar of its own, with the number 0.
#[derive(Clone, Copy, Debug)]
struct Listening {
    /// The beat of the next tick, from 1.
    beat: u32,
    /// The beat with which the bar 1 begins, once somebody said it.
    enter: Option<u32>,
}

/// Where a tick is.
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Place {
    pub frame: u64,
    pub bar: i32,
    /// Both from 0.
    pub beat: u32,
    pub tick: u32,
    /// The tempo and the meter from here on, when they or the clock are new.
    pub changed: Option<Tempo>,
    /// The beat of a count-in without an end, from 1.
    pub listening: Option<u32>,
}

impl Place {
    /// Whether a bar begins here.
    pub fn is_line(&self) -> bool {
        (self.beat, self.tick) == (0, 0)
    }
}

impl Bars {
    /// The first tick of the count-in, which is the bar 0, is at `frame`.
    pub fn new(tempo: Tempo, rate: u32, frame: u64) -> Self {
        Self {
            rate,
            playing: tempo,
            is_new: true,
            coming: tempo,
            wished: tempo,
            origin: frame,
            since: 0,
            bar: 0,
            tick: 0,
            listening: None,
        }
    }

    /// Makes the count-in one without an end. No tick is out yet.
    pub fn listen(&mut self) {
        self.listening = Some(Listening {
            beat: 1,
            enter: None,
        });
    }

    pub fn is_listening(&self) -> bool {
        self.listening.is_some()
    }

    /// Ends such a count-in: the bar 1 begins at this beat of it, or a whole number of
    /// bars later when the chords of that bar can't go out a beat before. The first
    /// beat that somebody says counts.
    pub fn enter(&mut self, beat: u32) {
        let (bar, is_in_beat) = (u32::from(self.wished.beats), self.tick > 0);
        if let Some(listening) = &mut self.listening {
            let first = listening.beat + 1 + u32::from(is_in_beat);
            let missing = first.saturating_sub(beat).div_ceil(bar);
            listening.enter.get_or_insert(beat + missing * bar);
        }
    }

    /// Whether the bar after the one that plays has a number of its own.
    pub fn leads_to_a_bar(&self) -> bool {
        self.listening
            .is_none_or(|listening| listening.enter == Some(listening.beat + 1))
    }

    /// The beats of the bar that the next tick is in.
    pub fn beats(&self) -> u32 {
        match self.listening {
            Some(_) => 1,
            None => self.playing.beats.into(),
        }
    }

    /// Changes the tempo at the next beat. With another meter, both change at
    /// the next bar whose meter the followers don't know yet.
    pub fn wish(&mut self, tempo: Tempo) {
        self.wished = tempo;
    }

    /// Counts on from a tick on another clock, whose frame is `frame` there. The
    /// next tick has to begin a beat.
    pub fn move_to(&mut self, rate: u32, frame: u64) {
        (self.rate, self.origin, self.since) = (rate, frame, 0);
        self.is_new = true;
    }

    /// The frame of the next tick.
    pub fn next(&self) -> u64 {
        let ticks = 60.0 * f64::from(self.rate) / self.playing.beats_per_minute;
        let length = ticks / f64::from(self.playing.ticks());
        self.origin + (self.since as f64 * length).round_ties_even() as u64
    }

    /// Whether the next tick begins a bar.
    pub fn begins_bar(&self) -> bool {
        self.tick == 0
    }

    /// The bar that the next tick is in.
    pub fn bar(&self) -> i32 {
        self.bar
    }

    /// The tempo that plays.
    pub fn playing(&self) -> Tempo {
        self.playing
    }

    /// The tempo and the meter of the next bar, unless somebody changes them.
    pub fn wished(&self) -> Tempo {
        self.wished
    }

    pub fn tick_length(&self) -> Duration {
        let ticks = self.playing.beats_per_minute * f64::from(self.playing.ticks());
        Duration::from_secs_f64(60.0 / ticks)
    }

    /// How many ticks of the bar are left.
    pub fn ticks_left(&self) -> u32 {
        self.playing.ticks() * self.beats() - self.tick
    }

    pub fn begins_beat(&self) -> bool {
        self.tick.is_multiple_of(self.playing.ticks())
    }

    /// Takes the next tick.
    pub fn step(&mut self) -> Place {
        let frame = self.next();
        let mut changed = None;
        if self.begins_beat() {
            let meter = if self.tick == 0 {
                self.coming
            } else {
                self.playing
            };
            let tempo = if self.wished.meter() == meter.meter() {
                self.wished
            } else {
                meter
            };
            if tempo != self.playing || self.is_new {
                self.is_new = false;
                (self.playing, self.origin, self.since) = (tempo, frame, 0);
                changed = Some(tempo);
            }
        }
        let place = Place {
            frame,
            bar: self.bar,
            beat: self.tick / self.playing.ticks(),
            tick: self.tick % self.playing.ticks(),
            changed,
            listening: self.listening.map(|listening| listening.beat),
        };
        self.since += 1;
        self.tick += 1;
        if self.tick == self.playing.ticks() * self.beats() {
            self.tick = 0;
            self.end_bar();
        }
        place
    }

    fn end_bar(&mut self) {
        let is_last = self.leads_to_a_bar();
        match &mut self.listening {
            Some(listening) if !is_last => {
                listening.beat = listening.beat.saturating_add(1);
                return;
            }
            // The meter is another one from the bar 1 on, also when it has one beat.
            Some(_) => (self.listening, self.is_new) = (None, true),
            None => {}
        }
        self.bar = self.bar.saturating_add(1);
    }

    /// The number and the meter of the bar that begins at the next tick. From
    /// here on, only its tempo can change.
    pub fn announce(&mut self) -> (i32, (u8, u8)) {
        self.coming = self.wished;
        let beats = if self.is_listening() {
            1
        } else {
            self.coming.beats
        };
        (self.bar, (beats, self.coming.unit))
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn tempo(beats_per_minute: f64, beats: u8, unit: u8) -> Tempo {
        Tempo {
            beats_per_minute,
            beats,
            unit,
        }
    }

    /// Takes some ticks, with the announcements between the bars.
    fn run(bars: &mut Bars, ticks: u32) -> Vec<Place> {
        (0..ticks)
            .map(|_| {
                let place = bars.step();
                if bars.begins_bar() {
                    bars.announce();
                }
                place
            })
            .collect()
    }

    #[test]
    fn a_tick_is_at_the_nearest_frame_also_after_a_thousand_bars() {
        let mut bars = Bars::new(tempo(97.0, 4, 4), 48_000, 1_000);
        let places = run(&mut bars, 96 * 1_000);
        assert_eq!(places[0].changed, Some(tempo(97.0, 4, 4)));
        assert!(places[1..].iter().all(|place| place.changed.is_none()));
        for (number, place) in places.iter().enumerate() {
            let exact = 1_000.0 + number as f64 * 60.0 * 48_000.0 / 97.0 / 24.0;
            assert!((place.frame as f64 - exact).abs() <= 0.5, "tick {number}");
            assert_eq!(place.bar, number as i32 / 96);
            assert_eq!((place.beat * 24 + place.tick) as usize, number % 96);
        }
    }

    #[test]
    fn eighths_count_in_six_eight() {
        let mut bars = Bars::new(tempo(180.0, 6, 8), 48_000, 0);
        let places = run(&mut bars, 73);
        // 180 eighths in a minute are 90 quarter notes: a bar takes 2 seconds.
        assert_eq!((places[72].frame, places[72].bar), (96_000, 1));
        assert_eq!((places[13].beat, places[13].tick), (1, 1));
    }

    #[test]
    fn another_tempo_counts_from_the_next_beat() {
        let mut bars = Bars::new(tempo(120.0, 4, 4), 48_000, 0);
        run(&mut bars, 30);
        bars.wish(tempo(60.0, 4, 4));
        let places = run(&mut bars, 24);
        let changes: Vec<_> = places.iter().filter(|p| p.changed.is_some()).collect();
        assert_eq!(changes.len(), 1);
        assert_eq!((changes[0].beat, changes[0].tick), (2, 0));
        assert_eq!(changes[0].frame, 48_000);
        assert_eq!(places[23].frame, 48_000 + 5 * 2_000);
    }

    #[test]
    fn another_meter_and_its_tempo_wait_for_a_bar_that_is_not_announced() {
        let mut bars = Bars::new(tempo(120.0, 4, 4), 48_000, 0);
        run(&mut bars, 96);
        // The bar 1 is announced in 4/4 already, and its first tick isn't out.
        bars.wish(tempo(180.0, 6, 8));
        let places = run(&mut bars, 96 + 72);
        assert!(places[..96].iter().all(|place| place.changed.is_none()));
        assert_eq!(places[96].changed, Some(tempo(180.0, 6, 8)));
        assert_eq!((places[96].bar, places[96].frame), (2, 192_000));
        assert_eq!((places[167].bar, places[167].beat), (2, 5));
        assert_eq!((bars.begins_bar(), bars.next()), (true, 288_000));
    }

    #[test]
    fn an_announced_meter_stays_when_the_wish_changes_again() {
        let mut bars = Bars::new(tempo(120.0, 4, 4), 48_000, 0);
        run(&mut bars, 10);
        bars.wish(tempo(90.0, 3, 4));
        run(&mut bars, 86);
        bars.wish(tempo(120.0, 2, 4));
        let places = run(&mut bars, 73);
        assert_eq!(places[0].changed, Some(tempo(90.0, 3, 4)));
        assert_eq!(places[72].changed, Some(tempo(120.0, 2, 4)));
        assert_eq!(places[72].bar, 2);
    }
}
