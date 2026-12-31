/// What the sender of a clock says about one bar of a chord loop. The page
/// docs/content/docs/reference/clock-messages.md describes the message. One with a
/// length of 0 takes back what was said about the bar.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub struct LoopBar {
    /// Its number, as in the Bar Marker.
    pub bar: i64,
    /// The place of the bar in the loop, from 1.
    pub place: i64,
    /// The bars of the loop.
    pub length: i64,
    /// How often the loop went around before, from 0 to 127 and then again.
    pub round: i64,
    /// Somebody teaches the loop, and `chords` has what was heard so far.
    pub taught: bool,
    /// The ones that aren't there have a beat of 0, and are the last.
    pub chords: [LoopChord; 2],
}

/// A chord that begins at a beat of its bar, which counts from 1.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub struct LoopChord {
    pub beat: u8,
    /// The root and the bass in half steps above C, and the third, the fifth, and
    /// the seventh in half steps above the root, or 0. A sender can write numbers
    /// there that no chord has, so these are the ones of the message.
    pub numbers: [u8; 5],
}

pub(crate) const LOOP_MESSAGE_SIZE: usize = 24;

/// Begins the message: a SysEx without a maker, two letters, and the version.
const BEGINNING: [u8; 5] = [0xF0, 0x7D, b'l', b'k', 1];

impl LoopBar {
    /// Returns the bytes that a sender writes.
    pub fn message(&self) -> Vec<u8> {
        let mut message = BEGINNING.to_vec();
        message.extend([(self.bar & 0x7F) as u8, (self.bar >> 7 & 0x7F) as u8]);
        message.extend([
            self.place as u8,
            self.length as u8,
            self.round as u8,
            u8::from(self.taught),
        ]);
        for chord in self.chords {
            message.push(chord.beat);
            message.extend(chord.numbers);
        }
        message.push(0xF7);
        message
    }

    /// Reads a whole SysEx message, and returns nothing for any other one.
    pub fn read(message: &[u8]) -> Option<Self> {
        let message: &[u8; LOOP_MESSAGE_SIZE] = message.try_into().ok()?;
        let said = message.strip_prefix(&BEGINNING)?;
        let mut bar = Self {
            bar: i64::from(said[0]) | i64::from(said[1]) << 7,
            place: said[2].into(),
            length: said[3].into(),
            round: said[4].into(),
            taught: said[5] == 1,
            ..Self::default()
        };
        if bar.place > bar.length || bar.place == 0 && bar.length > 0 {
            return None;
        }
        for (chord, bytes) in bar.chords.iter_mut().zip(said[6..].as_chunks::<6>().0) {
            if bytes[1] > 11 || bytes[2] > 11 {
                return None;
            }
            chord.beat = bytes[0];
            chord.numbers.copy_from_slice(&bytes[1..]);
        }
        Some(bar)
    }

    /// Returns the bar of a pattern, from 0, that this bar of a loop plays. A
    /// pattern leads back to its first bar in its last one, so the loop ends with
    /// that, whatever its length is. What doesn't fit is at the beginning, and
    /// plays the first bars of the pattern. A loop that is shorter than the pattern
    /// goes around until it is as long, and that counts as one loop.
    pub fn pattern_bar(&self, bars: i64) -> i64 {
        // Only a power of 2 fits into the 128 rounds that the message can count.
        let mut rounds = 1;
        while rounds * self.length < bars && rounds < 128 {
            rounds *= 2;
        }
        let bar = self.round % rounds * self.length + self.place - 1;
        let first = rounds * self.length % bars;
        if bar >= first {
            (bar - first) % bars
        } else {
            bar
        }
    }
}

/// What the sender said about the bar that plays and the next ones, by the last
/// bits of their numbers.
#[derive(Default)]
pub(crate) struct Loops([LoopBar; 4]);

impl Loops {
    pub fn add(&mut self, bar: LoopBar) {
        self.0[bar.bar as usize % 4] = bar;
    }

    pub fn at(&self, bar: i64) -> Option<&LoopBar> {
        let said = &self.0[bar.max(0) as usize % 4];
        (bar >= 1 && said.bar == bar && said.length > 0).then_some(said)
    }
}
