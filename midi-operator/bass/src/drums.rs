//! What the bass hears of the drums. It compares each last bar of 4 with the bars before it, and
//! says when the drums fill.

use clock::{Song, TICKS_PER_QUARTER_NOTE, Time};
use grid::form::Place;

use crate::messages::Messages;

/// The softest stroke that can be a part of a fill, a 4 in the notation.
const LOUD: u8 = 56;

/// The softest stroke of the groove that the bass remembers, between a 3 and a 4. Chance makes a
/// 4 a little softer or louder, and it isn't new when it's loud again.
const KNOWN: u8 = 49;

/// Two strokes are at the same place when they're at most this many ticks apart. A snare can be
/// late by a tick or two, and every stroke comes a few milliseconds after the drums played it. Two
/// sixteenths are 6 ticks apart, and with the most swing 3.
const SAME: i64 = 2;

const BEAT: i64 = TICKS_PER_QUARTER_NOTE;

/// The drums have channel 10 on almost every instrument.
pub const DRUMS_CHANNEL: u8 = 10;

/// How many bars without a fill the bass remembers.
const GROOVE: usize = 8;

/// A fill that the bass hears only in the last eighth of the bar is a small lift to the next one, or
/// a soft turn. It's too late to leave room for it, and the bass plays on as if nothing happened.
const TOO_LATE: i64 = BEAT / 2;

/// The drums that count, one bit for each. What keeps the time doesn't, such as a hi-hat, a ride,
/// or a cowbell, because its change is no fill. All toms are one drum.
const KICK: u8 = 1;
const SNARE: u8 = 2;
const TOM: u8 = 4;
const CRASH: u8 = 8;

fn drum(key: u8) -> u8 {
    match key {
        35 | 36 => KICK,
        38 | 40 => SNARE,
        41 | 43 | 45 | 47 | 48 | 50 => TOM,
        49 | 57 => CRASH,
        _ => 0,
    }
}

/// The drums at each tick of a bar. No meter of a form is longer than 10 quarter notes.
type Strokes = [u8; 10 * TICKS_PER_QUARTER_NOTE as usize];

const SILENT: Strokes = [0; 10 * TICKS_PER_QUARTER_NOTE as usize];

pub struct Drums {
    channel: u8, // from 0
    messages: Messages,

    bar: Strokes,
    came: bool,         // The drums played something in this bar.
    ends: bool,         // It's the last one of 4.
    fresh: Option<i64>, // the tick of the last stroke that is new
    fill: bool,
    other: bool, // The drums play something else from this bar on.

    /// Strokes of the next bar that came before its first tick, and the loud ones of them.
    early: [u8; 2],
    early_came: bool,

    groove: [Strokes; GROOVE],
    bars: usize, // how many of them it knows
    next: usize, // the place of the next one
    /// The last bar of 4 that had no fill. A pattern has something of its own there.
    end: Option<Strokes>,
    /// The one before that. A small turn of a form is no fill, but it can lack what the groove has.
    end_before: Option<Strokes>,
    forgets: bool,
}

impl Drums {
    /// The channel is from 1 to 16.
    pub fn new(channel: u8) -> Self {
        Self {
            channel: channel - 1,
            messages: Messages::default(),
            bar: SILENT,
            came: false,
            ends: false,
            fresh: None,
            fill: false,
            other: false,
            early: [0; 2],
            early_came: false,
            groove: [SILENT; GROOVE],
            bars: 0,
            next: 0,
            end: None,
            end_before: None,
            forgets: false,
        }
    }

    /// Forgets the groove, because the song stops.
    pub fn forget(&mut self) {
        self.forget_groove();
        (self.bar, self.came, self.fill) = (SILENT, false, false);
        (self.early, self.early_came) = ([0; 2], false);
    }

    /// The next bar is the first one that it knows.
    fn forget_groove(&mut self) {
        (self.bars, self.next) = (0, 0);
        (self.end, self.end_before) = (None, None);
    }

    /// Forgets the groove at the next bar, because the drums most likely get another pattern
    /// there, as the bass does.
    pub fn expect_another(&mut self) {
        self.forgets = true;
    }

    /// Begins the bar in `bar_number`.
    pub fn bar(&mut self, song: &Song) {
        self.remember();
        (self.bar, self.came) = (SILENT, std::mem::take(&mut self.early_came));
        (self.fresh, self.fill, self.other) = (None, false, false);
        self.ends = song.bar_number >= 1 && Place::of(song).ends(4);
        let [known, loud] = std::mem::take(&mut self.early);
        for drum in [KICK, SNARE, TOM, CRASH]
            .iter()
            .filter(|drum| known & *drum != 0)
        {
            self.stroke(0, *drum, loud & drum != 0);
        }
    }

    /// Learns the bar that is over.
    fn remember(&mut self) {
        // After a rest, such as a mute, the drums can play anything.
        if !self.came || self.other {
            self.forget_groove();
        }
        // A fill isn't a part of the groove.
        if self.came && !self.fill {
            // The bar before shows that the drums played this one from its beginning.
            if self.ends && self.bars > 0 {
                self.end_before = self.end.replace(self.bar);
            }
            self.groove[self.next] = self.bar;
            self.next = (self.next + 1) % GROOVE;
            self.bars = (self.bars + 1).min(GROOVE);
        }
        if std::mem::take(&mut self.forgets) {
            self.forget_groove();
        }
    }

    /// Takes one byte of the drums. When the bass knows with it that the drums fill, and there is
    /// still time to leave room, it returns the tick of the bar.
    pub fn receive(&mut self, song: &Song, at: Time, byte: u8) -> Option<i64> {
        let [status, key, velocity] = self.messages.receive(byte)?;
        if status != 0x90 | self.channel || velocity == 0 {
            return None;
        }
        let (drum, tick) = (drum(key), tick_of(song, at));
        let Some(tick) = tick else {
            self.early_came = true;
            self.early[0] |= if velocity >= KNOWN { drum } else { 0 };
            self.early[1] |= if velocity >= LOUD { drum } else { 0 };
            return None;
        };
        self.came = true;
        if drum == 0 || velocity < KNOWN {
            return None;
        }
        let in_time = tick + SAME < bar_ticks(song) - TOO_LATE;
        (self.stroke(tick, drum, velocity >= LOUD) && in_time).then_some(tick)
    }

    /// Says whether a fill begins with the stroke.
    fn stroke(&mut self, tick: i64, drum: u8, loud: bool) -> bool {
        let Some(here) = self.bar.get_mut(tick as usize) else {
            return false;
        };
        *here |= drum;
        if !loud || self.fill || self.other || self.knows(tick, drum) {
            return false;
        }
        let apart = self.fresh.map(|fresh| tick - fresh);
        match apart {
            Some(apart) if apart <= SAME => return false, // Two drums at once are one place.
            // A late stroke after one in time can be a little more than a beat away.
            Some(apart) if apart <= BEAT + SAME => {}
            _ => {
                self.fresh = Some(tick);
                return false;
            }
        }
        // Anywhere else than at the end of 4 bars, it's another groove.
        (self.fill, self.other) = (self.ends, !self.ends);
        self.fill
    }

    /// Says whether the groove has the drum at a place. The bass takes everything for known until
    /// it has heard the end of 4 bars.
    fn knows(&self, tick: i64, drum: u8) -> bool {
        let Some(end) = &self.end else {
            return true;
        };
        let near = (tick - SAME).max(0) as usize..=(tick + SAME) as usize;
        let mut bars = self.groove[..self.bars]
            .iter()
            .chain([end])
            .chain(&self.end_before);
        bars.any(|bar| {
            let strokes = bar.iter().take(near.end() + 1).skip(*near.start());
            strokes.fold(0, |all, each| all | each) & drum != 0
        })
    }
}

/// The tick of the bar that plays at which a stroke came, or nothing for one of the next bar. A
/// stroke can come just before its tick, because the drums and the bass get each tick on cables
/// of their own.
fn tick_of(song: &Song, at: Time) -> Option<i64> {
    if !song.running {
        return None;
    }
    let passed = at - song.at(0);
    // The clock can be late for the bass only, so no more than one tick is missing.
    let missing = i64::from(2 * passed >= song.interval);
    let tick = (song.position - 1 + missing).max(0);
    (tick < bar_ticks(song)).then_some(tick)
}

/// The length of the bar, or 0 in a meter that the clock doesn't say.
fn bar_ticks(song: &Song) -> i64 {
    (4 * BEAT * song.beats).checked_div(song.unit).unwrap_or(0)
}
