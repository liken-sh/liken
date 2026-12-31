//! The tunes of the image, so that it plays something without any files. Both are older
//! than any copyright.

use std::fs;
use std::path::Path;

use clock::error_text;
use clock::log::quoted;
use midifile::{File, Note};

const TICKS_PER_QUARTER_NOTE: i64 = 480;

/// Has a part for each channel. A note is its name, its octave, and how many quarter notes
/// it's long.
struct Tune {
    file: &'static str,
    quarter_notes_per_minute: f64,
    beats: i64,
    parts: &'static [&'static str],
}

const TUNES: [Tune; 2] = [
    // The last movement of the ninth symphony of Ludwig van Beethoven, 1824.
    Tune {
        file: "classical/ode-to-joy.mid",
        quarter_notes_per_minute: 108.0,
        beats: 4,
        parts: &[
            "E4:1 E4:1 F4:1 G4:1  G4:1 F4:1 E4:1 D4:1  C4:1 C4:1 D4:1 E4:1  E4:1.5 D4:.5 D4:2
             E4:1 E4:1 F4:1 G4:1  G4:1 F4:1 E4:1 D4:1  C4:1 C4:1 D4:1 E4:1  D4:1.5 C4:.5 C4:2
             D4:1 D4:1 E4:1 C4:1  D4:1 E4:.5 F4:.5 E4:1 C4:1  D4:1 E4:.5 F4:.5 E4:1 D4:1  C4:1 D4:1 G3:2
             E4:1 E4:1 F4:1 G4:1  G4:1 F4:1 E4:1 D4:1  C4:1 C4:1 D4:1 E4:1  D4:1.5 C4:.5 C4:2",
            "C3:4 G2:4 A2:4 G2:4  C3:4 G2:4 A2:4 G2:2 C3:2
             G2:4 G2:2 C3:2 G2:2 E3:2 A2:2 G2:2  C3:4 G2:4 A2:4 G2:2 C3:2",
        ],
    },
    // The minuet in G of Christian Petzold, before 1725.
    Tune {
        file: "classical/minuet-in-g.mid",
        quarter_notes_per_minute: 120.0,
        beats: 3,
        parts: &[
            "D5:1 G4:.5 A4:.5 B4:.5 C5:.5  D5:1 G4:1 G4:1  E5:1 C5:.5 D5:.5 E5:.5 F#5:.5  G5:1 G4:1 G4:1
             C5:1 D5:.5 C5:.5 B4:.5 A4:.5  B4:1 C5:.5 B4:.5 A4:.5 G4:.5  F#4:1 G4:.5 A4:.5 B4:.5 G4:.5  A4:3",
            "G3:2 A3:1  B3:3  C4:3  B3:3  A3:3  G3:3  D4:1 B3:1 G3:1  D4:1 D3:.5 C4:.5 B3:.5 A3:.5",
        ],
    },
];

/// Writes the tunes below a directory.
pub fn write(directory: &Path) -> Result<(), String> {
    for tune in &TUNES {
        let file = tune
            .midi()
            .map_err(|error| format!("{}: {error}", tune.file))?;
        let target = directory.join(tune.file);
        let written = fs::create_dir_all(target.parent().unwrap_or(directory))
            .and_then(|()| fs::write(&target, file.bytes()));
        written.map_err(|error| format!("writing {}: {}", target.display(), error_text(&error)))?;
    }
    Ok(())
}

impl Tune {
    fn midi(&self) -> Result<File, String> {
        let mut file = File {
            ticks_per_quarter_note: TICKS_PER_QUARTER_NOTE,
            quarter_notes_per_minute: self.quarter_notes_per_minute,
            beats: self.beats,
            unit: 4,
            ..File::default()
        };
        for (channel, part) in self.parts.iter().enumerate() {
            let mut at = 0;
            for word in part.split_whitespace() {
                let note = || {
                    let (name, length) = word.split_once(':')?;
                    Some((key_of(name)?, length.parse::<f64>().ok()?))
                };
                let (key, quarters) = note().ok_or_else(|| {
                    format!("{} isn't a note, want one such as F#4:1.5", quoted(word))
                })?;
                let ticks = (quarters * TICKS_PER_QUARTER_NOTE as f64) as i64;
                let velocity = if at % (self.beats * TICKS_PER_QUARTER_NOTE) == 0 {
                    92
                } else {
                    76
                };
                // A short rest keeps two notes of one key apart.
                let length = ticks * 7 / 8;
                file.notes.push(Note {
                    start: at,
                    length,
                    channel: channel as u8,
                    key,
                    velocity,
                    open: false,
                });
                at += ticks;
            }
            if channel > 0 && at != file.length {
                return Err(format!(
                    "the parts end at {} and {at} ticks, want one end",
                    file.length
                ));
            }
            file.length = at;
        }
        Ok(file)
    }
}

/// Reads a name such as F#4. C4 is the middle one, 60.
fn key_of(name: &str) -> Option<u8> {
    let octave = name
        .chars()
        .next_back()?
        .to_digit(10)
        .filter(|octave| *octave <= 8)? as u8;
    let step = match &name[..name.len() - 1] {
        "C" => 0,
        "D" => 2,
        "E" => 4,
        "F" => 5,
        "F#" => 6,
        "G" => 7,
        "A" => 9,
        "B" => 11,
        _ => return None,
    };
    Some(12 * (octave + 1) + step)
}

#[cfg(test)]
mod tests;
