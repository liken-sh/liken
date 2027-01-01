//! What every pattern has in common when a person writes it as text: the tempo, the
//! meter, the swing, and the bars. A line of a drum or of a bass has one character
//! for each step of the bar, and the grid says when each step is. The module `form` has
//! what the programs play in the larger circles of a song.

pub mod form;
mod label;

pub use label::{Label, Listed, check_labels, describe, files_below};

use clock::log::quoted;

/// The resolution of every time in a pattern.
pub const TICKS_PER_QUARTER_NOTE: i64 = 480;

/// What the lines have said so far.
#[derive(Clone, Debug, PartialEq)]
pub struct Grid {
    /// 0 before its line.
    pub tempo: i64,
    pub beats: i64,
    pub unit: i64,
    /// Where the second note of each pair of `swing_note` ticks is, in percent of
    /// the pair.
    pub swing: f64,
    pub swing_note: i64,
    /// The bars that the lines are in now.
    pub bars: Vec<i64>,
    /// The highest bar so far.
    pub last: i64,
}

impl Default for Grid {
    /// A grid in 4/4 that doesn't swing.
    fn default() -> Self {
        Self {
            tempo: 0,
            beats: 4,
            unit: 4,
            swing: 50.0,
            swing_note: TICKS_PER_QUARTER_NOTE / 2,
            bars: Vec::new(),
            last: 0,
        }
    }
}

impl Grid {
    /// Whether a line that begins with the word is a setting of the grid.
    pub fn is_setting(word: &str) -> bool {
        matches!(word, "tempo" | "meter" | "swing")
    }

    /// Reads the rest of a line that begins with the word of a setting.
    pub fn set(&mut self, word: &str, rest: &[&str]) -> Result<(), String> {
        let text = rest.join(" ");
        match word {
            "tempo" => self.set_tempo(&text),
            "meter" => self.set_meter(&text),
            _ => self.set_swing(&text),
        }
    }

    fn set_tempo(&mut self, text: &str) -> Result<(), String> {
        self.tempo = text
            .parse()
            .ok()
            .filter(|tempo| (20..=300).contains(tempo))
            .ok_or_else(|| {
                format!(
                    "tempo is {}, want quarter notes in a minute, from 20 to 300",
                    quoted(text)
                )
            })?;
        Ok(())
    }

    fn set_meter(&mut self, text: &str) -> Result<(), String> {
        let wrong = || format!("meter is {}, want one such as 3/4", quoted(text));
        let (beats, unit) = text.split_once('/').ok_or_else(wrong)?;
        self.beats = beats
            .parse()
            .ok()
            .filter(|beats| (1..=32).contains(beats))
            .ok_or_else(wrong)?;
        self.unit = unit
            .parse()
            .ok()
            .filter(|unit| [1, 2, 4, 8, 16].contains(unit))
            .ok_or_else(wrong)?;
        Ok(())
    }

    fn set_swing(&mut self, text: &str) -> Result<(), String> {
        let read = || {
            let (note, rest) = number(text)?;
            let note = note.parse().ok().filter(|note| [8, 16].contains(note))?;
            let (whole, rest) = number(rest.trim_start())?;
            let (part, rest) = match rest.strip_prefix('.') {
                Some(fraction) => fraction.split_at(digits(fraction).len()),
                None => ("", rest),
            };
            let percent = format!("{whole}.{part}0").parse().ok()?;
            // A % after the number changes nothing, and anything else is a mistake.
            (matches!(rest.trim_start(), "" | "%") && (50.0..=75.0).contains(&percent))
                .then_some((note, percent))
        };
        let (note, percent): (i64, f64) = read().ok_or_else(|| {
            format!(
                "swing is {}, want 8 or 16 for the notes that swing, and 50 to 75 percent, such as: swing 8 62",
                quoted(text)
            )
        })?;
        (self.swing_note, self.swing) = (4 * TICKS_PER_QUARTER_NOTE / note, percent);
        Ok(())
    }

    /// Reads the numbers after the word bar or bars.
    pub fn set_bars(&mut self, words: &[&str]) -> Result<(), String> {
        self.bars.clear();
        for word in words {
            let bar = word
                .parse()
                .ok()
                .filter(|bar| (1..=64).contains(bar))
                .ok_or_else(|| {
                    format!("the bar is {}, want a number from 1 to 64", quoted(word))
                })?;
            self.bars.push(bar);
            self.last = self.last.max(bar);
        }
        if self.bars.is_empty() {
            Err("bars has no number".into())
        } else {
            Ok(())
        }
    }

    /// The length of one bar, in ticks.
    pub fn bar_length(&self) -> i64 {
        4 * TICKS_PER_QUARTER_NOTE * self.beats / self.unit
    }

    /// Returns the length of one step of a line with that many steps. The name is the
    /// one of the line, for the error.
    pub fn step(&self, name: &str, steps: usize) -> Result<i64, String> {
        if self.bars.is_empty() {
            return Err(format!("{name} comes before the first line with bars"));
        }
        if self.tempo == 0 {
            return Err(format!("{name} comes before the tempo"));
        }
        let length = self.bar_length().checked_div(steps as i64).unwrap_or(0);
        if length * steps as i64 != self.bar_length() {
            return Err(format!(
                "{name} has {steps} steps, which don't divide a bar of {}/{}",
                self.beats, self.unit
            ));
        }
        Ok(length)
    }

    /// Moves the notes of a straight line, whose steps halve the note that swings,
    /// or halve it again. A line of triplets has its own swing, and stays as it is.
    pub fn swung(&self, at: i64, step: i64) -> i64 {
        let steps = self.swing_note / step;
        if self.swing_note % step != 0 || steps & (steps - 1) != 0 {
            return at;
        }
        let pair = 2 * self.swing_note;
        let middle = pair as f64 * self.swing / 100.0;
        let (half, place) = (self.swing_note as f64, (at % pair) as f64);
        let moved = if place <= half {
            place * (middle / half)
        } else {
            middle + (place - half) * (pair as f64 - middle) / half
        };
        at / pair * pair + moved.round() as i64
    }
}

/// Returns a text without the byte order mark that some editors put before it, and that nobody
/// sees.
pub fn without_mark(text: &str) -> &str {
    text.strip_prefix('\u{feff}').unwrap_or(text)
}

/// The whole number that a text begins with, and what comes after it.
fn number(text: &str) -> Option<(&str, &str)> {
    let found = digits(text);
    (!found.is_empty()).then(|| text.split_at(found.len()))
}

fn digits(text: &str) -> &str {
    let end = text.find(|each: char| !each.is_ascii_digit());
    &text[..end.unwrap_or(text.len())]
}
