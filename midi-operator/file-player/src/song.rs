use std::collections::HashMap;

use clock::TICKS_PER_QUARTER_NOTE;
use midifile::{Meter, Pedal, Song as File};

/// Channel 10, where General MIDI has the drums.
pub const DRUM_CHANNEL: u8 = 9;

/// How far the Bar Marker of a clock counts.
const MOST_BARS: i64 = 8190;

/// How many notes a part can begin in one tick of the clock. An older synthesizer has 64
/// voices.
const MOST_TOGETHER: usize = 64;

/// How many notes a part can have in a second. A MIDI cable carries 3,125 bytes, and a
/// note with its end has 6. So half of the cable is left for the clock and the other
/// players.
const MOST_IN_A_SECOND: i64 = 250;
/// What the clock has at least, for that limit. The file can say a tempo that is much
/// slower.
const USUAL_TEMPO: i64 = 120;

/// What one Sequencer plays of a file, in the bars of a clock.
#[derive(Clone, Debug, Default)]
pub struct Song {
    pub path: String,
    pub beats: i64,
    pub unit: i64,
    pub quarter_notes_per_minute: i64,

    pub notes: Vec<Note>,
    /// The index of the first note of each bar, and the end of the last one.
    pub first: Vec<u32>,

    /// The channels of the file, from 1 to 16.
    pub channels: Vec<usize>,
    /// What a person should know of how it plays, or nothing.
    pub remark: String,
}

/// Begins at a tick of its bar, and at the part of the next tick after it, in 1/65536.
/// Its length is in ticks.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct Note {
    pub tick: u16,
    pub after: u16,
    pub length: i32,
    pub key: u8,
    pub velocity: u8,
}

impl Song {
    /// Whether the file has nothing for the channel of the Sequencer.
    pub fn is_silent(&self) -> bool {
        self.channels.is_empty()
    }

    pub fn bars(&self) -> usize {
        self.first.len() - 1
    }

    /// Where the notes of a bar are.
    pub fn bar(&self, number: usize) -> std::ops::Range<usize> {
        self.first[number] as usize..self.first[number + 1] as usize
    }

    /// Whether somebody hears no difference between the two.
    pub fn plays_as(&self, other: &Self) -> bool {
        let about = |song: &Self| (song.beats, song.unit, song.quarter_notes_per_minute);
        about(self) == about(other)
            && self.remark == other.remark
            && self.notes == other.notes
            && self.first == other.first
    }

    /// The song without its notes, which take memory.
    pub fn without_notes(self) -> Self {
        Self {
            notes: Vec::new(),
            first: Vec::new(),
            ..self
        }
    }

    /// Returns what a Sequencer on a channel, from 1 to 16, plays of a file. `named` is
    /// whether the file's name says that it's drums.
    pub fn arrange(file: &File, channel: u8, named: bool) -> Result<Self, String> {
        if file.notes.is_empty() {
            return Err("the file has no notes".into());
        }
        let (bars, main) = bars_of(file)?;
        let is_drums = channel - 1 == DRUM_CHANNEL;
        let mut song = Self {
            beats: main.beats,
            unit: main.unit,
            quarter_notes_per_minute: (tempo_of(file).round() as i64).min(999),
            ..Self::default()
        };
        if bars
            .iter()
            .any(|bar| bar.length % length_of(file, main) != 0)
        {
            song.remark =
                "Bars of another meter get rests at their end, so that the next bar begins with the clock's".into();
        }
        let count = bars.last().map_or(0, |last| last.number + last.takes);
        song.fill(file, &bars, count, part_of(file, is_drums, named));
        if is_half(file, main) {
            song.join_bars();
        } else if song.beats == song.unit {
            // 2/2 has the bars of 4/4, which is what a clock says.
            (song.beats, song.unit) = (4, 4);
        }
        if song.is_silent() {
            let drums = DRUM_CHANNEL + 1;
            song.remark = if is_drums {
                format!(
                    "Silent, because the file has no drums on channel {drums}. If all of it is drums, put the word drums into its name or its folder"
                )
            } else {
                format!(
                    "Silent, because the file has only drums. A Sequencer on channel {drums} plays them"
                )
            };
        }
        song.check_limits()?;
        Ok(song)
    }

    /// Makes one bar of 4/4 from each two.
    fn join_bars(&mut self) {
        const HALF: u16 = 2 * TICKS_PER_QUARTER_NOTE as u16;
        for number in (1..self.bars()).step_by(2) {
            let bar = self.bar(number);
            self.notes[bar]
                .iter_mut()
                .for_each(|note| note.tick += HALF);
        }
        let last = self.first.last().copied().unwrap_or_default();
        let is_odd = self.bars() % 2 == 1;
        self.first = self
            .first
            .iter()
            .copied()
            .step_by(2)
            .chain(is_odd.then_some(last))
            .collect();
        (self.beats, self.unit) = (4, 4);
    }

    /// Puts the notes of the part into their bars.
    fn fill(&mut self, file: &File, bars: &[Bar], count: i64, part: [bool; 16]) {
        const TICKS: i64 = TICKS_PER_QUARTER_NOTE;
        let mut pedals: [Vec<Pedal>; 16] = Default::default();
        for each in &file.pedals {
            // Only the moves count, so that a search finds the next one up.
            let moves = &mut pedals[usize::from(each.channel)];
            if each.down != moves.last().is_some_and(|last| last.down) {
                moves.push(*each);
            }
        }
        let mut all: Vec<(i64, Note)> = Vec::new();
        let mut heard = [false; 16];
        let (division, mut here) = (file.ticks_per_quarter_note, 0);
        let longest = count * 4 * TICKS * self.beats / self.unit;
        let length = length_of(
            file,
            Meter {
                at: 0,
                beats: self.beats,
                unit: self.unit,
            },
        );
        for each in file
            .notes
            .iter()
            .filter(|note| part[usize::from(note.channel)])
        {
            heard[usize::from(each.channel)] = true;
            while bars
                .get(here + 1)
                .is_some_and(|next| next.start <= each.start)
            {
                here += 1;
            }
            let bar = &bars[here];
            let mut end = each.start + each.length;
            if each.open {
                // Only a mistake leaves a note on, so it ends with its bar.
                end = end.min(bar.start + bar.length);
            }
            end = held(&pedals[usize::from(each.channel)], end, file.length);
            let from = each.start - bar.start + bar.shift;
            let begins = from % length * TICKS;
            let (tick, after) = (begins / division, ((begins % division) << 16) / division);
            // It ends with the first tick after its end, and sounds for a tick or more.
            let stops = (begins + (end - each.start) * TICKS + division - 1) / division;
            let least = tick + if after > 0 { 2 } else { 1 };
            let note = Note {
                tick: tick as u16,
                after: after as u16,
                length: (stops.max(least) - tick).min(longest) as i32,
                key: each.key,
                velocity: each.velocity,
            };
            all.push((bar.number + from / length, note));
        }
        // On a MIDI cable, each note of a chord takes a millisecond. The low ones go first:
        // they are the bass of a chord, and the kick and the snare of the drums.
        all.sort_by_key(|(bar, note)| {
            (
                *bar,
                note.tick,
                note.after,
                note.key,
                u8::MAX - note.velocity,
            )
        });
        // Two channels of one part can have the same note.
        all.dedup_by_key(|(bar, note)| (*bar, note.tick, note.after, note.key));
        self.notes = all.iter().map(|(_, note)| *note).collect();
        self.first = vec![0; count as usize + 1];
        for (bar, _) in &all {
            self.first[*bar as usize + 1] += 1;
        }
        for number in 0..count as usize {
            self.first[number + 1] += self.first[number];
        }
        self.channels = (1..=16).filter(|channel| heard[channel - 1]).collect();
    }

    /// Returns why the notes are too many, if they are.
    fn check_limits(&self) -> Result<(), String> {
        let tempo = self.quarter_notes_per_minute.max(USUAL_TEMPO);
        let most = MOST_IN_A_SECOND * 60 * 4 * self.beats / self.unit / tempo;
        for number in 0..self.bars() {
            let notes = &self.notes[self.bar(number)];
            if notes.len() as i64 > most.max(1) {
                return Err(format!(
                    "bar {} has {} notes, and a MIDI cable can't carry more than {most} beside the clock",
                    number + 1,
                    notes.len()
                ));
            }
            if notes
                .chunk_by(|a, b| a.tick == b.tick)
                .any(|together| together.len() > MOST_TOGETHER)
            {
                return Err(format!(
                    "bar {} has more than {MOST_TOGETHER} notes in one tick of the clock, which no synthesizer can play",
                    number + 1
                ));
            }
        }
        Ok(())
    }
}

/// Whether the bars of a meter are half a bar of 4/4, as in the 2/4 of a march. Clocks and
/// drum patterns are in 4/4, so two of these bars become one.
fn is_half(file: &File, meter: Meter) -> bool {
    length_of(file, meter) == 2 * file.ticks_per_quarter_note
}

/// Returns the channels of the file that a Sequencer plays, from 0 to 15. On the channel
/// of the drums, that's the drums, and on any other one everything else. So one Sequencer
/// beside our drums plays a whole song, and nobody has to know which channels a file has. A
/// file with one part can have its drums on another channel, as some DAWs write them, when
/// its name says so. Otherwise a piano would play the drum kit.
fn part_of(file: &File, is_drums: bool, named: bool) -> [bool; 16] {
    let mut part = [false; 16];
    file.notes
        .iter()
        .for_each(|note| part[usize::from(note.channel)] = true);
    let is_one = part.iter().filter(|has| **has).count() == 1;
    for (channel, has) in part.iter_mut().enumerate() {
        let drums = channel == usize::from(DRUM_CHANNEL) || named && is_one;
        *has = *has && drums == is_drums;
    }
    part
}

/// One of the file, in its ticks.
struct Bar {
    start: i64,
    length: i64,
    meter: Meter,
    /// The bar of the clock that it begins in, from 0.
    number: i64,
    /// How many it fills.
    takes: i64,
    /// How much later its notes are, for a pickup.
    shift: i64,
}

fn length_of(file: &File, meter: Meter) -> i64 {
    file.ticks_per_quarter_note * 4 * meter.beats / meter.unit
}

/// Returns the bars of the file, and the meter that most of them have. A clock has one
/// meter, so each bar of the file begins with one of the clock. A shorter one gets rests at
/// its end, or before it when it's a pickup.
fn bars_of(file: &File) -> Result<(Vec<Bar>, Meter), String> {
    let mut bars = cut(file)?;
    // Many files begin with a bar that only selects sounds. The music begins with the clock,
    // for all parts of the file alike.
    let empty = bars
        .iter()
        .skip(1)
        .take_while(|next| next.start <= file.notes[0].start)
        .count();
    bars.drain(..empty);
    let mut count: HashMap<i64, usize> = HashMap::new();
    let is_whole = |bar: &&Bar| bar.length == length_of(file, bar.meter);
    bars.iter()
        .filter(is_whole)
        .for_each(|bar| *count.entry(bar.length).or_default() += 1);
    let (mut main, mut most) = (bars[0].meter, 0);
    for bar in bars.iter().filter(is_whole) {
        if count[&bar.length] > most {
            (main, most) = (bar.meter, count[&bar.length]);
        }
    }
    if main.beats > 127 || 4 * TICKS_PER_QUARTER_NOTE * main.beats % main.unit != 0 {
        return Err(format!(
            "a MIDI clock can't count a bar of {}/{}",
            main.beats, main.unit
        ));
    }

    let length = length_of(file, main);
    // The pickup before half bars is the end of the first two.
    let mut number = i64::from(is_half(file, main) && bars[0].length < length);
    let (mut other, mut others, total) = (main, 0, bars.len());
    for (index, bar) in bars.iter_mut().enumerate() {
        (bar.number, bar.takes) = (number, (bar.length + length - 1) / length);
        number += bar.takes;
        if number > MOST_BARS {
            return Err(too_long());
        }
        if bar.length % length == 0 {
            continue;
        }
        if index == 0 && bar.length < length {
            bar.shift = length - bar.length;
        } else if index < total - 1 || bar.length > length {
            others += 1;
            other = bar.meter;
        }
    }
    if 8 * others > total {
        if length_of(file, other) == length {
            return Err("the file has bars of several lengths, and a clock has one meter".into());
        }
        return Err(format!(
            "{others} of the {total} bars aren't in {}/{}, such as the ones in {}/{}, and a clock has one meter",
            main.beats, main.unit, other.beats, other.unit
        ));
    }
    Ok((bars, main))
}

fn too_long() -> String {
    format!("the file has more than the {MOST_BARS} bars that a MIDI clock can count")
}

/// Returns the bars as the file has them, without the clock.
fn cut(file: &File) -> Result<Vec<Bar>, String> {
    let mut meters = vec![Meter {
        at: 0,
        beats: 4,
        unit: 4,
    }];
    for next in &file.meters {
        match meters.last_mut() {
            Some(last) if next.at == last.at => *last = *next,
            Some(last) if (next.beats, next.unit) == (last.beats, last.unit) => {}
            _ => meters.push(*next),
        }
    }
    let mut bars = Vec::new();
    let last = file.notes.last().map_or(0, |note| note.start);
    for (index, &meter) in meters.iter().enumerate() {
        let (length, ticks) = (length_of(file, meter), file.ticks_per_quarter_note);
        if meter.beats == 0 || length == 0 || ticks * 4 * meter.beats % meter.unit != 0 {
            return Err(format!(
                "the file has the meter {}/{}, which its {ticks} ticks in a quarter note can't count",
                meter.beats, meter.unit
            ));
        }
        let end = match meters.get(index + 1) {
            Some(next) => next.at,
            None => {
                // A program can put the end of the last note a little after the last bar, so
                // the end of the file counts only when it's at the end of a bar.
                let is_whole = (file.length - meter.at) % length == 0;
                let end = if is_whole {
                    file.length.max(last + 1)
                } else {
                    last + 1
                };
                if end <= meter.at {
                    break; // Nothing comes after this change.
                }
                end + (length - (end - meter.at) % length) % length
            }
        };
        if (end - meter.at) / length > MOST_BARS {
            return Err(too_long());
        }
        let mut start = meter.at;
        while start < end {
            bars.push(Bar {
                start,
                length: length.min(end - start),
                meter,
                number: 0,
                takes: 0,
                shift: 0,
            });
            start += length;
        }
        if bars.len() as i64 > MOST_BARS {
            return Err(too_long());
        }
    }
    Ok(bars)
}

/// Returns the tempo that the file has for the longest time.
fn tempo_of(file: &File) -> f64 {
    let mut lasts: HashMap<u64, i64> = HashMap::new();
    let (mut best, mut at, mut now) = (120.0_f64, 0, 120.0_f64);
    let ends = file
        .tempos
        .iter()
        .map(|tempo| (tempo.at, Some(tempo.quarter_notes_per_minute)));
    for (until, next) in ends.chain([(file.length, None)]) {
        let so_far = lasts.entry(now.to_bits()).or_default();
        *so_far += until - at;
        if *so_far > lasts.get(&best.to_bits()).copied().unwrap_or_default() {
            best = now;
        }
        at = until;
        now = next.unwrap_or(now);
    }
    if lasts.get(&best.to_bits()).copied().unwrap_or_default() == 0 {
        now
    } else {
        best
    }
}

/// Returns when a note ends whose key goes up at a time. While the sustain pedal is down,
/// that's when the pedal goes up. The moves of the pedal alternate. One that goes down when
/// the key goes up is for the next notes.
fn held(moves: &[Pedal], up: i64, end: i64) -> i64 {
    let next = moves.partition_point(|pedal| pedal.at < up);
    if next == 0 || !moves[next - 1].down {
        return up;
    }
    moves.get(next).map_or(up.max(end), |pedal| pedal.at)
}

#[cfg(test)]
mod tests;
