//! Reads a drum pattern that a person wrote as text, and makes the notes of a MIDI
//! file from it. The README of the drums describes the text.

use std::collections::HashMap;

use clock::log::{quoted, quoted_letter};
use grid::{Grid, TICKS_PER_QUARTER_NOTE};
use midifile::{File, Note};

/// Channel 10, as General MIDI has it.
const DRUM_CHANNEL: u8 = 9;

/// Makes 126 of a 9, and 14 of a 1.
const VELOCITY_STEP: u8 = 14;
/// A flam is a soft stroke this long before the loud one.
const FLAM_MILLISECONDS: f64 = 25.0;
const FLAM_VELOCITY: u8 = 45;
const FLAM: char = 'f';

/// The lengths of the notes, in ticks. They keep the end of a short note off the next
/// sixteenth, where it would take time on the cable from a note that people hear.
const SHORT: i64 = 100; // a little less than a sixteenth
const LONG: i64 = 460; // a little less than a quarter note
const RINGS: i64 = 940; // a little less than a half note

/// Returns the key of a drum in the General MIDI drum map, and the length of its note.
fn voice(name: &str) -> Option<(u8, i64)> {
    Some(match name {
        "kick" => (36, SHORT),
        "rim" => (37, SHORT), // the stick across the snare
        "snare" => (38, SHORT),
        "clap" => (39, SHORT), // the hand clap
        "floor-tom" => (41, SHORT),
        "low-tom" => (45, SHORT),
        "mid-tom" => (47, SHORT),
        "high-tom" => (50, SHORT),
        "hat" => (42, SHORT),
        "pedal" => (44, SHORT), // the hi-hat closed with the foot
        "open" => (46, LONG),   // the open hi-hat, which hat and pedal end
        "crash" => (49, RINGS),
        "ride" => (51, RINGS),
        "bell" => (53, RINGS), // the middle of the ride
        "splash" => (55, RINGS),
        "tambourine" => (54, SHORT),
        "cowbell" => (56, SHORT),
        "high-bongo" => (60, SHORT),
        "low-bongo" => (61, SHORT),
        "mute-conga" => (62, SHORT),
        "open-conga" => (63, SHORT),
        "low-conga" => (64, SHORT),
        "high-timbal" => (65, SHORT),
        "low-timbal" => (66, SHORT),
        "shaker" => (70, SHORT), // maracas, which more kits have
        "guiro" => (73, SHORT),
        "long-guiro" => (74, LONG),
        "claves" => (75, SHORT),
        _ => return None,
    })
}

/// What the lines have said so far.
#[derive(Default)]
struct Sheet {
    grid: Grid,
    shift: HashMap<String, f64>, // milliseconds by voice, and early is negative
    notes: Vec<Note>,
}

/// Makes the MIDI file. An error names its line.
pub fn parse(text: &str) -> Result<File, String> {
    let mut sheet = Sheet::default();
    for (index, line) in text.split('\n').enumerate() {
        let words: Vec<&str> = line
            .split('#')
            .next()
            .unwrap_or_default()
            .split_whitespace()
            .collect();
        if let [word, rest @ ..] = &words[..] {
            sheet
                .read(word, rest)
                .map_err(|error| format!("line {}: {error}", index + 1))?;
        }
    }
    let Sheet {
        grid, mut notes, ..
    } = sheet;
    if grid.tempo == 0 {
        return Err("the pattern has no tempo, want a line such as: tempo 104".into());
    }
    if notes.is_empty() {
        return Err("the pattern has no notes".into());
    }
    let length = grid.last * grid.bar_length();
    notes
        .iter_mut()
        .for_each(|note| note.length = note.length.min(length - note.start));
    notes.sort_by_key(|note| (note.start, note.key));
    Ok(File {
        ticks_per_quarter_note: TICKS_PER_QUARTER_NOTE,
        quarter_notes_per_minute: grid.tempo as f64,
        beats: grid.beats,
        unit: grid.unit,
        length,
        notes,
    })
}

impl Sheet {
    fn read(&mut self, word: &str, rest: &[&str]) -> Result<(), String> {
        let shifts = matches!(word, "late" | "early");
        if shifts || Grid::is_setting(word) {
            if !self.notes.is_empty() {
                return Err(format!("{word} has to come before the first drum"));
            }
            return if shifts {
                self.set_shift(rest, if word == "late" { 1.0 } else { -1.0 })
            } else {
                self.grid.set(word, rest)
            };
        }
        if word == "bar" || word == "bars" {
            return self.grid.set_bars(rest);
        }
        let drum = voice(word)
            .ok_or_else(|| format!("there's no drum or setting named {}", quoted(word)))?;
        self.strokes(word, drum, &rest.concat())
    }

    fn set_shift(&mut self, words: &[&str], sign: f64) -> Result<(), String> {
        if let [drum, shift] = words
            && voice(drum).is_some()
            && let Some(shift) = shift
                .parse()
                .ok()
                .filter(|shift| (0.0..=40.0).contains(shift))
        {
            self.shift.insert((*drum).to_owned(), sign * shift);
            return Ok(());
        }
        Err(format!(
            "found {}, want a drum and 0 to 40 milliseconds, such as: late snare 8",
            quoted(&words.join(" "))
        ))
    }

    /// Adds one line of a drum: one character for each step, all of one length, that
    /// fill the bar.
    fn strokes(&mut self, name: &str, (key, length): (u8, i64), line: &str) -> Result<(), String> {
        let step = self.grid.step(name, line.len())?;
        for (index, stroke) in line.char_indices() {
            let velocity = match stroke {
                '.' => continue,
                '1'..='9' => (stroke as u8 - b'0') * VELOCITY_STEP,
                FLAM => 9 * VELOCITY_STEP,
                _ => {
                    return Err(format!(
                        "{name} has the step {}, want 1 to 9, f for a flam, or a dot",
                        quoted_letter(stroke)
                    ));
                }
            };
            if stroke == FLAM && index == 0 {
                return Err(format!(
                    "{name} has a flam on the first step, and its soft stroke would be before the bar"
                ));
            }
            // An early stroke stays in its bar, because another pattern may play the bar
            // before.
            let shift = self.ticks(self.shift.get(name).copied().unwrap_or_default());
            let at = (self.grid.swung(index as i64 * step, step) + shift).max(0);
            for bar in &self.grid.bars {
                let start = (bar - 1) * self.grid.bar_length() + at;
                let note = Note {
                    start,
                    length,
                    channel: DRUM_CHANNEL,
                    key,
                    velocity,
                    open: false,
                };
                if stroke == FLAM {
                    let before = self.ticks(FLAM_MILLISECONDS);
                    let soft = Note {
                        start: start - before,
                        length: before / 2,
                        velocity: FLAM_VELOCITY,
                        ..note
                    };
                    self.notes.push(soft);
                }
                self.notes.push(note);
            }
        }
        Ok(())
    }

    fn ticks(&self, milliseconds: f64) -> i64 {
        (milliseconds * self.grid.tempo as f64 * TICKS_PER_QUARTER_NOTE as f64 / 60_000.0).round()
            as i64
    }
}
