//! Finds the strikes that a caller gets from [`super::Ear::strikes`].
//!
//! [`super::strikes`] is for the names of chords. It misses most of the strikes when somebody strums
//! steadily, and hears a metronome in a guitar whose last chord rings. Here each strike of a player
//! counts, and what is much weaker than the strikes before it doesn't.

use super::spectrum::EAR_RATE;

/// The length of a look: a hundredth of a second.
const LOOK: usize = EAR_RATE / 100;

// A strike is known after AFTER looks. The sound in them is compared with BEFORE looks, which end GAP
// looks earlier, because the strings of a strum don't all start at once.
const AFTER: usize = 3;
const GAP: usize = 1;
const BEFORE: usize = 3;
const LOOKS: usize = AFTER + GAP + BEFORE;

/// How many looks lie between two strikes at least. A strum across all strings is shorter.
const APART: u64 = 8;

/// By how much the high notes have to get louder: to twice the power, which is 3 dB. Noise and hum
/// change much less in so short a time.
const RISE: f64 = 2.0;

// How much weaker than the strongest strike of the last time another one can be, as a part of its
// power: 15 dB in what the strike adds to the high notes, and 14 dB in all that sounds. A metronome
// that a microphone hears beside a guitar is about 20 dB weaker. Its high notes are strong, and its low
// ones are weak, so one number alone isn't enough.
const WEAKEST_ADDED: f64 = 0.032;
const WEAKEST_SOUND: f64 = 0.04;

/// How much of the strongest strike stays from one look to the next. It falls by 1 dB in 4 s, so that
/// two bars after a last chord a metronome is still weak, and a softer verse counts some time later.
const STAYS: f64 = 0.999_424;

/// The power of nothing, about -130 dB. It's only here so that digital silence isn't 0.
const NOTHING: f64 = 1e-13;

/// How loud something is, as a power.
#[derive(Clone, Copy, Default)]
struct Loud {
    /// Each sample without the one before it, which makes high notes stronger.
    high: f64,
    sound: f64,
}

#[derive(Default)]
pub(super) struct Attacks {
    before: f64,
    in_look: usize,
    look: Loud,
    /// The last looks. Before the first sound there's silence.
    last: [Loud; LOOKS],
    looks: u64,
    strongest: Loud,
    /// The look after which the next strike can come.
    ready: u64,
}

impl Attacks {
    /// How many samples ago a strike was when [`Attacks::hear`] finds it.
    pub const AGO: u64 = (AFTER * LOOK) as u64;

    /// Takes the next sample, and says whether there was a strike.
    pub fn hear(&mut self, sample: f32) -> bool {
        let sample = f64::from(sample);
        self.look.high += (sample - self.before).powi(2) / LOOK as f64;
        self.look.sound += sample.powi(2) / LOOK as f64;
        self.before = sample;
        self.in_look += 1;
        if self.in_look < LOOK {
            return false;
        }
        self.last.rotate_left(1);
        self.last[LOOKS - 1] = std::mem::take(&mut self.look);
        self.in_look = 0;
        self.looks += 1;
        self.struck()
    }

    fn struck(&mut self) -> bool {
        let mean = |looks: &[Loud], of: fn(&Loud) -> f64| {
            looks.iter().map(of).sum::<f64>() / looks.len() as f64 + NOTHING
        };
        let after = &self.last[BEFORE + GAP..];
        let high = mean(after, |look| look.high);
        let sound = mean(after, |look| look.sound);
        let before = mean(&self.last[..BEFORE], |look| look.high);
        let added = high - before;
        self.strongest.high *= STAYS;
        self.strongest.sound *= STAYS;
        let strikes = self.looks >= self.ready
            && high >= RISE * before
            && added >= WEAKEST_ADDED * self.strongest.high
            && sound >= WEAKEST_SOUND * self.strongest.sound;
        if strikes {
            self.ready = self.looks + APART;
        }
        if self.looks < self.ready {
            // The strongest moment of a strum comes a little after it began.
            self.strongest.high = self.strongest.high.max(added);
            self.strongest.sound = self.strongest.sound.max(sound);
        }
        strikes
    }
}
