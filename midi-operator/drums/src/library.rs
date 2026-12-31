use std::fs;
use std::path::Path;
use std::rc::Rc;

use clock::TICKS_PER_QUARTER_NOTE;
use grid::{Label, Listed, check_labels, files_below};

/// One MIDI file of the image, cut into bars.
#[derive(Clone)]
pub struct Pattern {
    pub label: Label,
    pub beats: i64,
    pub unit: i64,
    pub quarter_notes_per_minute: i64,
    pub bars: Vec<Rc<[Hit]>>,
}

/// One note. Its time is a tick of the clock in the bar, and the part of the next
/// tick that has to pass after it, in 1/65536.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct Hit {
    pub tick: i64,
    pub after: i64,
    pub length: i64,
    pub note: u8,
    pub velocity: u8,
}

/// Reads every file, in the order of the programs. When it can't use some, the error
/// names each of them.
pub fn load_patterns(directory: &Path) -> Result<Vec<Pattern>, String> {
    let shown = directory.display();
    let files = files_below(directory)
        .map_err(|error| format!("reading the MIDI files in {shown}: {error}"))?;
    let (mut patterns, mut failed) = (Vec::new(), Vec::new());
    for file in &files {
        match load_pattern(directory, file) {
            Ok(pattern) => {
                patterns.push((file, pattern));
                let labels = patterns
                    .iter()
                    .map(|(file, pattern)| (file.as_str(), &pattern.label));
                failed.extend(
                    check_labels(labels)
                        .into_iter()
                        .filter(|error| error.starts_with(&format!("{file}: "))),
                );
            }
            Err(error) => failed.push(format!("{file}: {error}")),
        }
    }
    if !failed.is_empty() {
        return Err(format!(
            "the drums can't use these files in {shown}:\n{}",
            failed.join("\n")
        ));
    }
    if patterns.is_empty() {
        return Err(format!(
            "{shown} has no MIDI files, want some such as rock/001-straight-eighths.mid"
        ));
    }
    let mut patterns: Vec<Pattern> = patterns.into_iter().map(|(_, pattern)| pattern).collect();
    patterns.sort_by_key(|pattern| pattern.label.program);
    Ok(patterns)
}

fn load_pattern(directory: &Path, path: &str) -> Result<Pattern, String> {
    let label = Label::read(path, ".mid")?;
    let data = fs::read(directory.join(path)).map_err(|error| {
        format!(
            "{} {path}: {}",
            failed_call(&error),
            clock::error_text(&error)
        )
    })?;
    let file = midifile::File::read(&data)?;
    let first = file.notes.first().ok_or("the file has no notes")?;
    if 4 * TICKS_PER_QUARTER_NOTE * file.beats % file.unit != 0 {
        return Err(format!(
            "a MIDI clock can't count a bar of {}/{}",
            file.beats, file.unit
        ));
    }
    let (division, bar) = (file.ticks_per_quarter_note, file.bar_length());
    let mut bars = vec![Vec::new(); file.bars() as usize];
    for note in &file.notes {
        if note.channel != first.channel {
            return Err(format!(
                "the file has notes on channels {} and {}, want only the drums",
                first.channel + 1,
                note.channel + 1
            ));
        }
        let at = note.start % bar * TICKS_PER_QUARTER_NOTE;
        bars[(note.start / bar) as usize].push(Hit {
            tick: at / division,
            after: ((at % division) << 16) / division,
            length: (note.length * TICKS_PER_QUARTER_NOTE / division).max(1),
            note: note.key,
            velocity: note.velocity,
        });
    }
    for hits in &mut bars {
        hits.sort_by_key(|hit| (hit.tick, hit.after, rank(hit.note)));
    }
    Ok(Pattern {
        label,
        beats: file.beats,
        unit: file.unit,
        quarter_notes_per_minute: file.quarter_notes_per_minute.round() as i64,
        bars: bars.into_iter().map(Rc::from).collect(),
    })
}

/// Only a directory opens and can't be read.
fn failed_call(error: &std::io::Error) -> &'static str {
    if error.kind() == std::io::ErrorKind::IsADirectory {
        "read"
    } else {
        "open"
    }
}

/// Puts the notes of one beat in the order in which people hear a late one. Each note
/// takes time on a MIDI cable, so the last ones sound a few milliseconds after the
/// first.
fn rank(note: u8) -> u8 {
    match note {
        35 | 36 => 0,                          // kicks
        37..=40 => 1,                          // rim, snares, and hand clap
        42 | 44 | 46 => 3,                     // hi-hats
        49 | 51 | 52 | 53 | 55 | 57 | 59 => 4, // crashes, rides, and splash
        _ => 2,                                // toms and percussion
    }
}

/// Writes the list that the operator shows in status.patterns.
pub fn describe(patterns: &[Pattern]) -> String {
    grid::describe(patterns.iter().map(|pattern| Listed {
        label: &pattern.label,
        beats: pattern.beats,
        unit: pattern.unit,
        quarter_notes_per_minute: pattern.quarter_notes_per_minute,
    }))
}
