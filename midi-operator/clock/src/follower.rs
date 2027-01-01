use crate::loops::Loops;
use crate::{
    BAR_UNKNOWN, Event, Inputs, LoopBar, MILLISECOND, Message, NOT_RUNNING, Notes, Output, Reader,
    TICKS_PER_QUARTER_NOTE, Time, log,
};

/// How late the next tick can be before the clock is taken for gone. A sender that
/// stood still for less sends its late ticks. The slowest tempo that a part follows
/// is 5 quarter notes a minute.
const SILENCE: Time = 500 * MILLISECOND;

/// Limits how long the next tick is expected to take, so that a note doesn't sound
/// on for much longer after a slow clock is gone.
const LONGEST_TICK: Time = 100 * MILLISECOND;

/// How long the follower looks for ticks that came in a stall, after the silence is
/// over.
const GRACE: Time = 10 * MILLISECOND;

/// What plays on the clock. Each function gets where the song is, and the notes to
/// add to.
pub trait Part {
    /// Plays what was due before the tick that just came. The tempo rose, and the
    /// tick was there first.
    fn overdue(&mut self, song: &Song, notes: &mut Notes);
    /// Begins a bar. Its number and its meter are in the song.
    fn bar(&mut self, song: &Song, notes: &mut Notes);
    /// Plays what is due at the tick in `position`.
    fn tick(&mut self, song: &Song, notes: &mut Notes);
    /// When something is due before the next tick.
    fn due(&self, song: &Song) -> Option<Time>;
    /// Plays what is due by now.
    fn wake(&mut self, song: &Song, notes: &mut Notes);
    /// Ends every note.
    fn stop(&mut self, song: &Song, notes: &mut Notes);
    /// Selects a pattern, by a number from 1 to 128.
    fn program(&mut self, number: usize);
    /// Takes a Control Change on the part's channel.
    fn control(&mut self, _controller: u8, _value: u8) {}
    /// The tempo to expect until two ticks came.
    fn quarter_notes_per_minute(&self) -> i64;
    /// Takes a byte that came at a time from another input, which has this name. The part
    /// has to read its messages. A tick or a Start among them moves no song.
    fn hear(&mut self, _song: &Song, _notes: &mut Notes, _from: &str, _at: Time, _byte: u8) {}
}

/// Where the song is.
pub struct Song {
    /// The clock's meter.
    pub beats: i64,
    pub unit: i64,

    /// Ticks count, from a bar's first until Stop.
    pub running: bool,
    begins: bool, // The next tick begins a bar.
    /// The number of that bar, or of the one that plays.
    pub bar_number: i64,
    /// The next tick in the bar.
    pub position: i64,
    bar_ticks: i64,
    loops: Loops,

    /// When the bytes came that are read now.
    pub now: Time,
    last_tick: Option<Time>,
    /// The time between the last two ticks.
    pub interval: Time,
    /// The end of the last look for ticks, once the silence is over. Another input can wake the
    /// follower all the time, and it doesn't move this.
    last_look: Option<Time>,
    /// All ticks so far.
    pub ticks: u64,
}

impl Song {
    fn new() -> Self {
        Self {
            beats: 4,
            unit: 4,
            running: false,
            begins: false,
            bar_number: 0,
            position: 0,
            bar_ticks: 0,
            loops: Loops::default(),
            now: 0,
            last_tick: None,
            interval: 0,
            last_look: None,
            ticks: 0,
        }
    }

    /// The time after the last tick, by a part of a tick in 1/65536, if the next
    /// tick takes as long to come as the last one did.
    pub fn at(&self, after: i64) -> Time {
        self.last_tick.unwrap_or_default() + ((self.interval * after) >> 16)
    }

    /// When the next tick is too late.
    fn over(&self) -> Time {
        self.last_tick.unwrap_or_default() + self.interval.min(LONGEST_TICK) + SILENCE
    }

    /// What the sender said about the bar in `bar_number`, or nothing when that bar
    /// is in no loop. A correction can come at any time, also in the bar.
    pub fn loop_bar(&self) -> Option<&LoopBar> {
        self.loops.at(self.bar_number)
    }

    /// Which bar of a pattern plays in the bar in `bar_number`, from 0. Without a
    /// loop, the number of the bar says it. So all parts play the end of their
    /// patterns together, also one that began late.
    pub fn pattern_bar(&self, bars: i64) -> i64 {
        match self.loop_bar() {
            Some(bar) => bar.pattern_bar(bars),
            None => (self.bar_number - 1).max(0) % bars,
        }
    }

    /// The numbers of the loop's chord at a tick of the bar in `bar_number`, or
    /// nothing when there is none or nobody knows it yet.
    pub fn chord_at(&self, position: i64) -> Option<[u8; 5]> {
        let chords = &self.loop_bar()?.chords;
        chords
            .iter()
            .rfind(|each| each.beat != 0 && self.tick_of(each.beat) <= position)
            .map(|each| each.numbers)
    }

    /// The first chord that the loop says for after a tick of the bar in
    /// `bar_number`, in this bar or in the next one. It can be the chord that plays
    /// already.
    pub fn chord_after(&self, position: i64) -> Option<[u8; 5]> {
        let in_this_bar = self.loop_bar().into_iter().flat_map(|bar| &bar.chords);
        let later = in_this_bar
            .filter(|each| each.beat != 0)
            .find(|each| self.tick_of(each.beat) > position);
        later
            .or_else(|| {
                self.loops
                    .at(self.bar_number + 1)
                    .map(|next| &next.chords[0])
                    .filter(|first| first.beat != 0)
            })
            .map(|each| each.numbers)
    }

    fn tick_of(&self, beat: u8) -> i64 {
        if self.unit == 0 {
            return 0;
        }
        (i64::from(beat) - 1) * 4 * TICKS_PER_QUARTER_NOTE / self.unit
    }
}

/// Follows the clock, and calls its part.
pub struct Follower<P> {
    pub song: Song,
    pub notes: Notes,
    pub part: P,
    reader: Reader,
}

impl<P: Part> Follower<P> {
    /// The notes of the part go to `out`, on a channel from 1 to 16.
    pub fn new(part: P, out: Box<dyn Output>, channel: u8) -> Self {
        Self {
            song: Song::new(),
            notes: Notes::new(out, channel),
            part,
            reader: Reader::default(),
        }
    }

    /// Follows the clock until the program has to end, and leaves no note on.
    pub fn play(&mut self, inputs: &mut dyn Inputs) -> Result<(), String> {
        let played = self.follow(inputs);
        // Every note ends, also after a write that failed.
        self.notes.farewell();
        self.stop();
        played.and(self.notes.error.take().map_or(Ok(()), Err))
    }

    fn follow(&mut self, inputs: &mut dyn Inputs) -> Result<(), String> {
        let mut input = [0; 256];
        loop {
            let event = inputs.wait(self.deadline(), &mut input)?;
            let now = inputs.now();
            match event {
                Event::Ended => {
                    // What is due by now still counts, and a clock that is late is gone.
                    self.song.now = now;
                    self.wake();
                    return Ok(());
                }
                Event::Clock(length) => input[..length]
                    .iter()
                    .for_each(|&byte| self.receive(now, byte)),
                Event::Other(name, length) => {
                    for &byte in &input[..length] {
                        self.part.hear(&self.song, &mut self.notes, name, now, byte);
                    }
                    self.song.now = now;
                    if self.song.running {
                        self.wake();
                    }
                }
                Event::Deadline => {
                    self.song.now = now;
                    self.wake();
                }
            }
            if self.notes.error.is_some() && !inputs.ended() {
                return Err(self.notes.error.take().unwrap_or_default());
            }
        }
    }

    /// Takes one byte of the clock that came at a time.
    pub fn receive(&mut self, at: Time, byte: u8) {
        self.song.now = at;
        match self.reader.receive(byte) {
            Some(Message::Tick) => self.tick(),
            Some(Message::Start) => (self.song.begins, self.song.bar_number) = (true, 1),
            Some(Message::Stop) => self.stop(),
            Some(Message::BarMarker(bar)) => self.bar_marker(bar),
            Some(Message::Meter(beats, unit)) => (self.song.beats, self.song.unit) = (beats, unit),
            Some(Message::Loop(bar)) => self.song.loops.add(bar),
            Some(Message::Program(number)) => self.part.program(number),
            Some(Message::Control {
                channel,
                controller,
                value,
            }) if self.notes.is_on(channel) => self.part.control(controller, value),
            Some(Message::Control { .. }) | None => {}
        }
    }

    /// When something has to happen without a byte from the clock. A clock that
    /// stands still has no such time.
    fn deadline(&self) -> Option<Time> {
        if !self.song.running {
            return None;
        }
        if self.song.last_look.is_some() {
            return self.song.last_look;
        }
        let over = self.song.over();
        Some(self.part.due(&self.song).map_or(over, |due| due.min(over)))
    }

    fn wake(&mut self) {
        self.part.wake(&self.song, &mut self.notes);
        if !self.song.running || self.song.now < self.song.over() {
            return;
        }
        match self.song.last_look {
            None => self.song.last_look = Some(self.song.now + GRACE),
            Some(end) if end <= self.song.now => {
                log::warn("The clock stopped without a Stop", &[]);
                self.stop();
            }
            Some(_) => {}
        }
    }

    fn tick(&mut self) {
        let song = &mut self.song;
        song.interval = match song.last_tick.map(|last| song.now - last) {
            Some(interval) if interval < SILENCE => interval,
            // The clock stood still.
            _ => {
                60_000 * MILLISECOND
                    / (TICKS_PER_QUARTER_NOTE * self.part.quarter_notes_per_minute())
            }
        };
        (song.last_tick, song.last_look) = (Some(song.now), None);
        song.ticks += 1;
        self.part.overdue(&self.song, &mut self.notes);
        // A sender that sends no Bar Markers still counts its bars from Start on.
        if self.song.begins || self.song.running && self.song.position == self.song.bar_ticks {
            self.begin_bar();
        }
        if self.song.running {
            self.part.tick(&self.song, &mut self.notes);
            self.song.position += 1;
        }
    }

    fn begin_bar(&mut self) {
        let song = &mut self.song;
        if !song.begins {
            song.bar_number += 1;
        }
        (song.running, song.begins, song.position) = (true, false, 0);
        song.bar_ticks = if song.unit > 0 {
            4 * TICKS_PER_QUARTER_NOTE * song.beats / song.unit
        } else {
            0
        };
        self.part.bar(&self.song, &mut self.notes);
    }

    /// Waits for the next Bar Marker or Start.
    fn stop(&mut self) {
        self.part.stop(&self.song, &mut self.notes);
        (self.song.running, self.song.begins, self.song.last_look) = (false, false, None);
        self.song.loops = Loops::default(); // The next start has other bars with these numbers.
    }

    fn bar_marker(&mut self, bar: i64) {
        match bar {
            NOT_RUNNING => return self.stop(),
            BAR_UNKNOWN if !self.song.running => self.song.bar_number = 1,
            BAR_UNKNOWN => self.song.bar_number += 1,
            _ => self.song.bar_number = bar,
        }
        self.song.begins = true;
    }
}
