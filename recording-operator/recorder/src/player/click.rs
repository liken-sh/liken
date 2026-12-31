//! The click: where it sounds, and what it sounds like.

use crate::player::contract::Click;

/// How long one click sounds, in seconds.
const LENGTH: f64 = 0.045;

/// The factor for a highest sample of about 0.25, which is -12 dBFS. An input
/// that was recorded with normal headroom is as loud.
const LEVEL: f64 = 0.21;

/// The frequencies of the first beat of a bar, of the others, and of the
/// fourth one in 6/8. The first is a fifth above the others.
const HERTZ: [f64; 3] = [1_568.0, 1_047.0, 1_245.0];

/// The three sounds of the click at one rate.
pub struct Sounds([Vec<f32>; 3]);

impl Sounds {
    /// Short and dry, like two pieces of wood. The first sample is the beat.
    pub fn new(rate: u32) -> Self {
        let rate = f64::from(rate);
        Self(HERTZ.map(|hertz| {
            (0..(rate * LENGTH) as usize)
                .map(|index| {
                    let time = index as f64 / rate;
                    let turn = std::f64::consts::TAU * hertz * time;
                    let attack = (time / 0.0004).min(1.0);
                    let body = turn.sin() * (-130.0 * time).exp();
                    let knock = 0.4 * (2.72 * turn).sin() * (-300.0 * time).exp();
                    (attack * (body + knock) * LEVEL) as f32
                })
                .collect()
        }))
    }

    pub fn get(&self, sound: usize) -> &[f32] {
        &self.0[sound]
    }

    /// The length of a click, in frames.
    pub fn frames(&self) -> u64 {
        self.0[0].len() as u64
    }
}

/// The beats of a song, counted from a place with the first beat of a bar.
#[derive(Clone, Copy, Debug)]
pub struct Beats {
    one: i64,
    beats: i64,
    /// The length of a beat in frames, with its fraction.
    pub length: f64,
}

impl Beats {
    pub fn new(click: &Click, rate: u32, one: i64) -> Self {
        Self {
            one,
            beats: i64::from(click.beats),
            // `Bars` in control/src/song/bars.rs has the same operations in the same
            // order, so that both round to the same frame.
            length: f64::from(rate) * 60.0 / click.beats_per_minute,
        }
    }

    /// The place of a beat, where 0 is the one on `one`.
    pub fn place(&self, number: i64) -> i64 {
        self.one + (number as f64 * self.length).round_ties_even() as i64
    }

    /// The first beat that isn't before a place.
    pub fn next(&self, place: i64) -> i64 {
        // The rounding can move a beat by half a frame, so this looks at the
        // beats around it too.
        let near = ((place - self.one) as f64 / self.length).floor() as i64;
        (near - 1..=near + 2)
            .find(|number| self.place(*number) >= place)
            .unwrap_or(near + 2)
    }

    /// Which of the sounds a beat has.
    pub fn sound(&self, number: i64) -> usize {
        match number.rem_euclid(self.beats) {
            0 => 0,
            3 if self.beats == 6 => 2,
            _ => 1,
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn beats(beats_per_minute: f64, beats: u32, unit: u32, one: i64) -> Beats {
        let click = Click {
            beats_per_minute,
            beats,
            unit,
            muted: false,
        };
        Beats::new(&click, 48_000, one)
    }

    #[test]
    fn a_beat_is_at_the_nearest_frame_and_the_error_never_adds_up() {
        let fast = beats(97.0, 4, 4, 100);
        // 60 * 48000 / 97 is 29690.72.
        assert_eq!(
            [-1, 0, 1, 2].map(|n| fast.place(n)),
            [-29_591, 100, 29_791, 59_481]
        );
        assert_eq!(fast.place(97_000), 100 + 60 * 48_000 * 1_000);
    }

    #[test]
    fn a_half_goes_to_the_even_frame() {
        let mut halves = beats(120.0, 4, 4, 0);
        halves.length = 12_000.5;
        assert_eq!(
            [1, 3, -1].map(|n| halves.place(n)),
            [12_000, 36_002, -12_000]
        );
    }

    #[test]
    fn the_next_beat_is_the_one_on_the_place_or_after_it() {
        for beats in [beats(97.0, 4, 4, 100), beats(480.0, 6, 8, -7)] {
            for number in -50..50 {
                let place = beats.place(number);
                assert_eq!(beats.next(place), number);
                assert_eq!(beats.next(place + 1), number + 1);
                assert_eq!(beats.next(place - 1), number);
            }
        }
    }

    #[test]
    fn each_bar_begins_with_the_high_click() {
        let sounds = |beats: Beats| (-6..7).map(|n| beats.sound(n)).collect::<Vec<_>>();
        assert_eq!(
            sounds(beats(96.0, 3, 4, 0)),
            [0, 1, 1, 0, 1, 1, 0, 1, 1, 0, 1, 1, 0]
        );
        assert_eq!(
            sounds(beats(96.0, 6, 8, 0)),
            [0, 1, 1, 2, 1, 1, 0, 1, 1, 2, 1, 1, 0]
        );
    }

    /// How often a sound crosses zero in its first 10 ms.
    fn turns(sound: &[f32]) -> usize {
        sound[..480]
            .windows(2)
            .filter(|pair| pair[0].signum() != pair[1].signum())
            .count()
    }

    #[test]
    fn the_first_beat_is_higher_than_the_fourth_and_that_one_than_the_rest() {
        let sounds = Sounds::new(48_000);
        assert_eq!(sounds.frames(), 2_160);
        let [first, other, fourth] = [0, 1, 2].map(|sound| turns(sounds.get(sound)));
        assert!(first > fourth && fourth > other, "{first} {fourth} {other}");
        for sound in 0..3 {
            assert!(sounds.get(sound)[2_159].abs() < 0.003);
        }
    }

    #[test]
    fn a_click_is_as_loud_as_an_input_with_headroom() {
        for rate in [44_100, 48_000, 96_000] {
            let sounds = Sounds::new(rate);
            for sound in 0..3 {
                let peak = sounds.get(sound).iter().fold(0f32, |m, s| m.max(s.abs()));
                assert!((0.21..0.27).contains(&peak), "{peak}");
            }
        }
    }
}
