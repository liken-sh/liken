use std::collections::BTreeMap;
use std::rc::Rc;

use clock::TICKS_PER_QUARTER_NOTE;
use clock::log::{quoted, quoted_letter};
use grid::{Grid, Label};

use crate::player::Harmony;

/// Makes 126 of a 9, and 14 of a 1, as for the drums.
const VELOCITY_STEP: u8 = 14;

/// A note of the chord. The README describes each.
#[derive(Clone, Copy, Debug, PartialEq, Eq, PartialOrd, Ord)]
pub enum Step {
    Root,
    Third,
    Fifth,
    LowFifth,
    Seventh,
    Octave,
    Approach,
}

/// The open E string of a bass.
pub const LOWEST: u8 = 28;

impl Step {
    fn named(name: &str) -> Option<Self> {
        Some(match name {
            "root" => Self::Root,
            "third" => Self::Third,
            "fifth" => Self::Fifth,
            "low-fifth" => Self::LowFifth,
            "seventh" => Self::Seventh,
            "octave" => Self::Octave,
            "approach" => Self::Approach,
            _ => return None,
        })
    }

    /// The MIDI note of the step in a chord. The bass note has one place, in the lowest
    /// octave, and the rest is above it.
    pub fn key(self, [root, bass, third, fifth, seventh]: Harmony) -> u8 {
        let bottom = LOWEST + (bass + 12 - LOWEST % 12) % 12;
        // The first place above the bottom that is some half steps above the root.
        let above = |interval: u8| {
            let from_bottom = i32::from(root) + i32::from(interval) - i32::from(bottom) - 1 + 144;
            bottom + 1 + (from_bottom % 12) as u8
        };
        match self {
            Self::Third if third != 0 => above(third),
            Self::LowFifth if above(fifth) >= LOWEST + 12 => above(fifth) - 12,
            Self::Seventh if seventh != 0 => above(seventh),
            Self::Seventh | Self::Octave => bottom + 12,
            Self::Root => bottom,
            // The fifth is also what leads to a chord that nobody knows, and to the same
            // root.
            _ => above(fifth),
        }
    }
}

/// The note a half step below the root of a chord, or below its other bass note. The
/// lowest string has nothing below it, so there it's the note above.
pub fn lead_to(chord: Harmony) -> u8 {
    let to = Step::Root.key(chord);
    if to > LOWEST { to - 1 } else { LOWEST + 1 }
}

/// The line of one text, cut into bars.
#[derive(Clone)]
pub struct Pattern {
    pub label: Label,
    pub beats: i64,
    pub unit: i64,
    pub quarter_notes_per_minute: i64,
    pub bars: Vec<Rc<[Point]>>,
}

/// A place in the bar where the bass has something to do: a note begins, or an eighth,
/// where it takes the next chord. Its time is a tick of the clock, and the part of the
/// next tick that has to pass after it, in 1/65536.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub struct Point {
    pub tick: i64,
    pub after: i64,
    pub eighth: bool,
    pub step: Option<Step>,
    pub velocity: u8,
    /// The tick at which the note ends.
    pub end: i64,
    /// It leads to the chord of the next note, when that is another one.
    pub leads: bool,
}

/// What the lines have said so far.
#[derive(Default)]
struct Sheet {
    grid: Grid,
    notes: Vec<Note>,
}

/// Has the time of the grid.
#[derive(Clone)]
struct Note {
    start: i64,
    end: i64,
    step: Step,
    velocity: u8,
    name: String,
    leads: bool,
}

/// Finds the lines of another pattern.
type Texts<'a> = &'a dyn Fn(&str) -> Option<&'a str>;

/// Reads the text of a pattern. `texts` finds the lines of another one, for a text that
/// has a line such as "like texas-shuffle".
pub fn parse(label: Label, own: &str, texts: Texts) -> Result<Pattern, String> {
    let mut sheet = Sheet::default();
    sheet.lines(own, texts, false)?;
    let Grid {
        tempo, beats, unit, ..
    } = sheet.grid;
    if tempo == 0 {
        return Err("the pattern has no tempo, want a line such as: tempo 104".into());
    }
    if sheet.notes.is_empty() {
        return Err("the pattern has no notes".into());
    }
    if 4 * TICKS_PER_QUARTER_NOTE * beats % unit != 0 {
        return Err(format!("a MIDI clock can't count a bar of {beats}/{unit}"));
    }
    sheet.join();
    for pair in sheet.notes.windows(2) {
        if pair[1].start < pair[0].end {
            let bar = pair[1].start / sheet.grid.bar_length() + 1;
            return Err(format!(
                "{} begins in bar {bar} while {} sounds, and a bass plays one note at a time",
                pair[1].name, pair[0].name
            ));
        }
    }
    Ok(Pattern {
        label,
        beats,
        unit,
        quarter_notes_per_minute: tempo,
        bars: sheet.bars(),
    })
}

impl Sheet {
    /// Sorts the notes, and makes one of an approach and another step in the same place.
    /// That one leads to another chord, and is the other step before the same one.
    fn join(&mut self) {
        self.notes.sort_by_key(|note| (note.start, note.step));
        let mut joined: Vec<Note> = Vec::with_capacity(self.notes.len());
        for mut note in self.notes.drain(..) {
            note.leads = note.step == Step::Approach;
            match joined.last_mut() {
                Some(before)
                    if note.leads
                        && (before.start, before.end, before.velocity)
                            == (note.start, note.end, note.velocity) =>
                {
                    before.leads = true;
                }
                _ => joined.push(note),
            }
        }
        self.notes = joined;
    }

    /// Reads a text. `borrowed` is true for the lines of another pattern, whose tempo and
    /// swing don't count.
    fn lines(&mut self, text: &str, texts: Texts, borrowed: bool) -> Result<(), String> {
        for (index, line) in text.split('\n').enumerate() {
            let words: Vec<&str> = line
                .split('#')
                .next()
                .unwrap_or_default()
                .split_whitespace()
                .collect();
            if let [word, rest @ ..] = &words[..] {
                self.line(word, rest, texts, borrowed)
                    .map_err(|error| format!("line {}: {error}", index + 1))?;
            }
        }
        Ok(())
    }

    fn line(
        &mut self,
        word: &str,
        rest: &[&str],
        texts: Texts,
        borrowed: bool,
    ) -> Result<(), String> {
        if Grid::is_setting(word) {
            if borrowed {
                return self.check_borrowed(word, rest);
            }
            if !self.notes.is_empty() {
                return Err(format!("{word} has to come before the first note"));
            }
            return self.grid.set(word, rest);
        }
        match word {
            "bar" | "bars" => return self.grid.set_bars(rest),
            "like" => {
                let name = rest.join(" ");
                let lines = texts(&name)
                    .filter(|_| !borrowed)
                    .ok_or_else(|| format!("like {name} names no pattern with lines of its own"))?;
                if !self.notes.is_empty() {
                    return Err(
                        "like takes all lines of another pattern, so it can't come after a note"
                            .into(),
                    );
                }
                return self
                    .lines(lines, texts, true)
                    .map_err(|error| format!("like {name}: {error}"));
            }
            _ => {}
        }
        let step = Step::named(word)
            .ok_or_else(|| format!("there's no step or setting named {}", quoted(word)))?;
        self.steps(word, step, &rest.concat())
    }

    /// A borrowed line has the meter of its own pattern, and both have to be the same.
    fn check_borrowed(&self, word: &str, rest: &[&str]) -> Result<(), String> {
        let mut other = Grid::default();
        // The other pattern says itself what is wrong with its settings.
        let _ = other.set(word, rest);
        if word == "meter" && (other.beats, other.unit) != (self.grid.beats, self.grid.unit) {
            return Err(format!(
                "the meter is {}/{}, want {}/{} as in the pattern that borrows these lines",
                other.beats, other.unit, self.grid.beats, self.grid.unit
            ));
        }
        Ok(())
    }

    /// Adds one line: one character for each step of the bar.
    fn steps(&mut self, name: &str, step: Step, line: &str) -> Result<(), String> {
        let length = self.grid.step(name, line.len())?;
        let mut sounds = false;
        for (index, character) in line.char_indices() {
            match character {
                '.' => {
                    sounds = false;
                    continue;
                }
                '-' if sounds => continue,
                '-' => {
                    return Err(format!(
                        "{name} has a - in step {}, and no note before it to hold",
                        index + 1
                    ));
                }
                '1'..='9' => sounds = true,
                _ => {
                    return Err(format!(
                        "{name} has the step {}, want 1 to 9, - to hold a note, or a dot",
                        quoted_letter(character)
                    ));
                }
            }
            let holds = line[index + 1..]
                .bytes()
                .take_while(|&byte| byte == b'-')
                .count();
            let at = |steps: usize| self.grid.swung(steps as i64 * length, length);
            let (start, end) = (at(index), at(index + 1 + holds));
            let velocity = (character as u8 - b'0') * VELOCITY_STEP;
            for bar in &self.grid.bars {
                let bar = (bar - 1) * self.grid.bar_length();
                let name = name.to_owned();
                self.notes.push(Note {
                    start: bar + start,
                    end: bar + end,
                    step,
                    velocity,
                    name,
                    leads: false,
                });
            }
        }
        Ok(())
    }

    /// Puts the notes and the eighths of each bar in their order.
    fn bars(&self) -> Vec<Rc<[Point]>> {
        (0..self.grid.last).map(|number| self.bar(number)).collect()
    }

    fn bar(&self, number: i64) -> Rc<[Point]> {
        const EIGHTH: i64 = grid::TICKS_PER_QUARTER_NOTE / 2;
        const CLOCK_TICK: i64 = grid::TICKS_PER_QUARTER_NOTE / TICKS_PER_QUARTER_NOTE;
        let mut points = BTreeMap::new();
        let point = |ticks: i64| Point {
            tick: ticks / CLOCK_TICK,
            after: ((ticks % CLOCK_TICK) << 16) / CLOCK_TICK,
            ..Point::default()
        };
        let length = self.grid.bar_length();
        for ticks in (0..length).step_by(EIGHTH as usize) {
            let ticks = self.grid.swung(ticks, EIGHTH);
            points.entry(ticks).or_insert_with(|| point(ticks)).eighth = true;
        }
        let start = number * length;
        for note in self
            .notes
            .iter()
            .filter(|note| (start..start + length).contains(&note.start))
        {
            let here = points
                .entry(note.start - start)
                .or_insert_with(|| point(note.start - start));
            (here.step, here.velocity, here.leads) = (Some(note.step), note.velocity, note.leads);
            // A note ends a tick before the next one can begin. So its end takes no time
            // on the MIDI cable at the beat.
            here.end = ((note.end - start) / CLOCK_TICK - 1).max(here.tick + 1);
        }
        points.into_values().collect()
    }
}

#[cfg(test)]
mod tests;
