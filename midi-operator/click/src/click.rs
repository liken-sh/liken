use std::time::Duration;

/// The notes of the General MIDI drum map.
const HIGH_WOOD_BLOCK: u8 = 76;
const LOW_WOOD_BLOCK: u8 = 77;

/// How long the clock can send no tick before the click takes it for gone. A tick can
/// be half a second late, and is due up to 100 ms after the one before it, or later at a
/// tempo below 25 quarter notes a minute.
const SILENCE: Duration = Duration::from_millis(600);

/// How long the click then looks for ticks that waited while the machine was busy.
const GRACE: Duration = Duration::from_millis(10);

pub struct Click {
    /// The messages to send, each in a write of its own.
    pub messages: Vec<[u8; 3]>,
    channel: u8, // from 0 to 15, as in the messages

    message: Vec<u8>,    // the message that isn't complete yet
    ticks_per_beat: u32, // from the next bar on: 24 for a quarter note, 12 for an eighth
    every_beat: bool,    // the pattern: every-beat, or count-in
    next_pattern: bool,  // the same, from the next bar on

    beat: u32,        // the ticks in a beat of this bar
    playing: bool,    // between a Bar Marker and Stop
    begins: bool,     // The next tick begins a bar.
    count_in: bool,   // That bar, or this one, is in the count-in.
    tick: u32,        // the next tick, counted from the bar's first
    held: Option<u8>, // the note that sounds
    doubted: bool,    // The silence is over, and the last look for ticks isn't.
}

impl Click {
    /// The channel counts from 1 to 16.
    pub fn new(channel: u8) -> Self {
        Self {
            messages: Vec::with_capacity(256),
            channel: channel - 1,
            message: Vec::with_capacity(16),
            ticks_per_beat: 24,
            every_beat: false,
            next_pattern: false,
            beat: 24,
            playing: false,
            begins: false,
            count_in: false,
            tick: 0,
            held: None,
            doubted: false,
        }
    }

    /// How long to wait for the next byte. A clock that stands still can take forever.
    pub fn patience(&self) -> Option<Duration> {
        self.playing
            .then_some(if self.doubted { GRACE } else { SILENCE })
    }

    /// Says that no byte came for so long.
    pub fn nothing_came(&mut self) {
        if self.doubted {
            self.stop();
        }
        self.doubted = !self.doubted;
    }

    pub fn receive(&mut self, byte: u8) {
        self.doubted = false;
        match byte {
            0xF8 => self.timing_clock(),
            0xFC => self.stop(),
            0xF9..=0xFF => {} // Start and others. The Bar Marker says all that we need.
            // The end of a SysEx cuts another message short.
            0xF7 if self.message.first() != Some(&0xF0) => self.message.clear(),
            // The first byte of a message.
            0x80..=0xF6 => {
                self.message.clear();
                self.message.push(byte);
            }
            // The rest of it.
            _ if self.message.len() < 16 => {
                self.message.push(byte);
                self.read();
            }
            _ => {}
        }
    }

    /// Acts on a message once it's complete.
    fn read(&mut self) {
        match self.message[..] {
            // Program Change, from the next bar on. The kernel leaves out a first byte
            // that repeats.
            [0xC0..=0xCF, program] => {
                if program < 2 {
                    self.next_pattern = program == 1;
                }
                self.message.truncate(1);
            }
            // Time Signature: F0 7F id 03 02 length beats unit ... F7
            [0xF0, 0x7F, _, 3, 0x02 | 0x42, _, _, unit, ..] if self.message.ends_with(&[0xF7]) => {
                self.ticks_per_beat = 96_u32.checked_shr(unit.into()).unwrap_or(0).max(1);
            }
            // Bar Marker: F0 7F id 03 01 low high F7
            [0xF0, 0x7F, _, 3, 0x01, low, high, .., 0xF7] => {
                match u16::from(low) | u16::from(high) << 7 {
                    0x2000 => self.stop(), // The song stands still.
                    bar => (self.begins, self.count_in) = (true, bar == 0 || bar > 0x2000),
                }
            }
            _ => {}
        }
    }

    fn timing_clock(&mut self) {
        if self.begins {
            (self.begins, self.playing, self.tick) = (false, true, 0);
            (self.beat, self.every_beat) = (self.ticks_per_beat, self.next_pattern);
        }
        if !self.playing {
            return;
        }
        let in_beat = self.tick % self.beat;
        if self.tick == 0 {
            self.strike(HIGH_WOOD_BLOCK, 112);
        } else if in_beat == 0 {
            self.strike(LOW_WOOD_BLOCK, 88);
        } else if in_beat == self.beat / 2 {
            self.release();
        }
        self.tick += 1;
    }

    fn strike(&mut self, note: u8, velocity: u8) {
        self.release();
        if self.every_beat || self.count_in {
            self.messages.push([0x90 | self.channel, note, velocity]);
            self.held = Some(note);
        }
    }

    fn release(&mut self) {
        if let Some(note) = self.held.take() {
            self.messages.push([0x80 | self.channel, note, 0]);
        }
    }

    pub fn stop(&mut self) {
        self.release();
        (self.playing, self.begins) = (false, false);
    }
}
