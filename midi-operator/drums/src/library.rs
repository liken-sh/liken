use std::fs;
use std::path::Path;
use std::rc::Rc;

use clock::log::quoted;
use clock::{Song, TICKS_PER_QUARTER_NOTE};
use grid::form::{self, Change, Form, Named};
use grid::{Label, Listed, check_labels, files_below};

use crate::notation::{self, Feel, Fill, HAT, Stroke};

/// A text of the image, or a person's own MIDI file, cut into bars.
#[derive(Clone)]
pub struct Pattern {
    pub label: Label,
    pub beats: i64,
    pub unit: i64,
    pub quarter_notes_per_minute: i64,
    pub bars: Vec<Rc<[Hit]>>,
    /// The form that it has by default, when it isn't the one of its style.
    pub form: Option<String>,
    /// The key of the drum that keeps the time.
    pub(crate) time: u8,
    pub(crate) fill: Option<Fill>,
    /// What the parts of a form take from the pattern.
    pub(crate) feel: Feel,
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
    /// The step that it's written on, in the grid's ticks, without its swing and lateness.
    pub place: i64,
}

impl Pattern {
    /// The notes of the bar that plays. The clock says where in the pattern it is, so
    /// everybody plays a fill at the same place, also after a late start.
    pub(crate) fn bar(&self, song: &Song) -> &[Hit] {
        &self.bars[song.pattern_bar(self.bars.len() as i64) as usize]
    }

    /// As [`bar`](Self::bar), but without the fill that the pattern has for itself. A form has
    /// its own.
    pub(crate) fn groove(&self, song: &Song) -> &[Hit] {
        let bar = song.pattern_bar(self.bars.len() as i64) as usize;
        let fill = self.fill.filter(|fill| fill.bar == bar);
        &self.bars[fill.map_or(bar, |fill| fill.instead)]
    }
}

impl Hit {
    /// `start` is the time in the bar, in parts of a quarter note.
    fn new(note: &midifile::Note, start: i64, division: i64, place: i64) -> Self {
        let at = start * TICKS_PER_QUARTER_NOTE;
        Self {
            tick: at / division,
            after: ((at % division) << 16) / division,
            length: ticks(note.length, division),
            note: note.key,
            velocity: note.velocity,
            place,
        }
    }

    /// Makes the notes of one bar from the strokes of a text.
    pub(crate) fn all(strokes: &[Stroke]) -> Vec<Self> {
        let hit = |stroke: &Stroke| {
            Self::new(
                &stroke.note,
                stroke.note.start,
                grid::TICKS_PER_QUARTER_NOTE,
                stroke.place,
            )
        };
        strokes.iter().map(hit).collect()
    }

    /// The order in which the notes of a bar are played.
    pub(crate) fn order(&self) -> (i64, i64, u8) {
        (self.tick, self.after, rank(self.note))
    }
}

/// Turns the length of a note into ticks of the clock.
pub(crate) fn ticks(length: i64, division: i64) -> i64 {
    (length * TICKS_PER_QUARTER_NOTE / division).max(1)
}

/// A person plays a note of a MIDI file a little before its step or after it. The steps of
/// sixteenths and of triplets are on this grid.
const STEP: i64 = grid::TICKS_PER_QUARTER_NOTE / 12;

/// Reads every file, in the order of the programs. When it can't use some, the error
/// names each of them.
pub fn load_patterns(directory: &Path) -> Result<Vec<Pattern>, String> {
    let shown = directory.display();
    let files = files_below(directory)
        .map_err(|error| format!("reading the patterns in {shown}: {error}"))?;
    // Somebody's MIDI file takes the place of our text with the same name.
    let is_replaced = |file: &String| {
        file.strip_suffix(TEXT)
            .is_some_and(|name| files.contains(&format!("{name}{MIDI_FILE}")))
    };
    let (mut patterns, mut failed) = (Vec::new(), Vec::new());
    for file in files.iter().filter(|file| !is_replaced(file)) {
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
            "{shown} has no patterns, want some such as rock/001-straight-eighths.txt"
        ));
    }
    let mut patterns: Vec<Pattern> = patterns.into_iter().map(|(_, pattern)| pattern).collect();
    patterns.sort_by_key(|pattern| pattern.label.program);
    Ok(patterns)
}

const TEXT: &str = ".txt";
const MIDI_FILE: &str = ".mid";

fn load_pattern(directory: &Path, path: &str) -> Result<Pattern, String> {
    let is_text = path.ends_with(TEXT);
    let label = Label::read(path, if is_text { TEXT } else { MIDI_FILE })?;
    let data = fs::read(directory.join(path)).map_err(|error| {
        format!(
            "{} {path}: {}",
            failed_call(&error),
            clock::error_text(&error)
        )
    })?;
    if is_text {
        read_text(label, &String::from_utf8_lossy(&data))
    } else {
        read_file(label, midifile::File::read(&data)?)
    }
}

/// Reads the text of a pattern. It plays as the MIDI file of its notes, where the next stroke
/// of a drum ends the one before it.
fn read_text(label: Label, text: &str) -> Result<Pattern, String> {
    let sheet = notation::read(text)?;
    let file = midifile::File::read(&sheet.file().bytes())?;
    let places = sheet.strokes.iter().map(|stroke| stroke.place);
    Ok(Pattern {
        form: sheet.form,
        time: sheet.time,
        fill: sheet.fill,
        bars: cut(&file, places),
        feel: sheet.feel,
        ..read_file(label, file)?
    })
}

/// Takes somebody's MIDI file, which says nothing about forms.
fn read_file(label: Label, file: midifile::File) -> Result<Pattern, String> {
    let first = file.notes.first().ok_or("the file has no notes")?;
    if 4 * TICKS_PER_QUARTER_NOTE * file.beats % file.unit != 0 {
        return Err(format!(
            "a MIDI clock can't count a bar of {}/{}",
            file.beats, file.unit
        ));
    }
    let other = |note: &&midifile::Note| note.channel != first.channel;
    if let Some(note) = file.notes.iter().find(other) {
        return Err(format!(
            "the file has notes on channels {} and {}, want only the drums",
            first.channel + 1,
            note.channel + 1
        ));
    }
    let places = file.notes.iter().map(|note| place(&file, note));
    let quarter_notes_per_minute = file.quarter_notes_per_minute.round() as i64;
    Ok(Pattern {
        label,
        beats: file.beats,
        unit: file.unit,
        quarter_notes_per_minute,
        bars: cut(&file, places),
        form: None,
        time: HAT,
        fill: None,
        feel: Feel::straight(quarter_notes_per_minute, file.beats, file.unit),
    })
}

/// Finds the step that a person meant, in the grid's ticks from the beginning of the bar. It's
/// the length of the bar for a beat 1 of the next one that came early.
fn place(file: &midifile::File, note: &midifile::Note) -> i64 {
    let grid = |ticks: i64| ticks * grid::TICKS_PER_QUARTER_NOTE / file.ticks_per_quarter_note;
    let (bar, at) = (
        grid(file.bar_length()),
        grid(note.start % file.bar_length()),
    );
    let milliseconds = |count: f64| {
        let ticks = grid::TICKS_PER_QUARTER_NOTE as f64 * file.quarter_notes_per_minute / 60_000.0;
        (count * ticks).ceil() as i64
    };
    let early = milliseconds(EARLIEST).clamp(STEP / 2, THIRTY_SECOND - 1);
    if bar - at > early {
        // A roll can have a stroke so near to the end that it rounds to beat 1.
        return ((at + STEP / 2) / STEP * STEP).min(bar - STEP);
    }
    let of_the_drum = || file.notes.iter().filter(|other| other.key == note.key);
    let is_of_a_roll = of_the_drum().any(|other| {
        let gap = grid(note.start - other.start);
        gap > 0 && gap < 2 * STEP
    });
    // A grace note has its stroke right after it.
    let next = (note.start / file.bar_length() + 1) % file.bars() * file.bar_length();
    let is_grace_note =
        of_the_drum().any(|other| (0..STEP / 2).contains(&grid(other.start - next)));
    if is_of_a_roll || is_grace_note {
        bar - STEP
    } else {
        bar
    }
}

/// How early people play, in milliseconds. A text can have a drum as early.
const EARLIEST: f64 = 40.0;
const THIRTY_SECOND: i64 = grid::TICKS_PER_QUARTER_NOTE / 8;

/// Cuts a file into bars. `places` has the step that each note is written on.
fn cut(file: &midifile::File, places: impl Iterator<Item = i64>) -> Vec<Rc<[Hit]>> {
    let (division, bar) = (file.ticks_per_quarter_note, file.bar_length());
    let mut bars = vec![Vec::new(); file.bars() as usize];
    for (note, place) in file.notes.iter().zip(places) {
        let hit = Hit::new(note, note.start % bar, division, place);
        bars[(note.start / bar) as usize].push(hit);
    }
    bars.iter_mut()
        .for_each(|hits| hits.sort_by_key(Hit::order));
    bars.into_iter().map(Rc::from).collect()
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

/// Checks that the patterns find their forms. An image without forms plays each pattern as it
/// is.
pub(crate) fn check_patterns(patterns: &[Pattern], forms: &[Named]) -> Result<(), String> {
    let names: Vec<&str> = forms.iter().map(|form| &form.name[..]).collect();
    for pattern in patterns.iter().filter(|_| !forms.is_empty()) {
        let Some(name) = &pattern.form else {
            continue;
        };
        if !names.contains(&&name[..]) {
            return Err(format!(
                "{}: form is {}, want {}",
                pattern.label.path(),
                quoted(name),
                form::either(&names)
            ));
        }
    }
    Ok(())
}

/// Checks that a form finds the patterns and the styles that it names.
pub(crate) fn check_form(patterns: &[Pattern], form: &Form) -> Result<(), String> {
    for (line, style) in form.all_defaults() {
        if !patterns.iter().any(|each| each.label.style == style) {
            let mut styles: Vec<&str> = Vec::new();
            for Pattern { label, .. } in patterns {
                if !styles.contains(&&label.style[..]) {
                    styles.push(&label.style);
                }
            }
            return Err(format!(
                "line {line}: no pattern has the style {}, want {}",
                quoted(style),
                form::either(&styles)
            ));
        }
    }
    for (line, change) in form.all_changes() {
        let Change::Pattern(name) = change else {
            continue;
        };
        let found = patterns.iter().find(|each| each.label.name == *name);
        let found = found
            .ok_or_else(|| format!("line {line}: there's no pattern named {}", quoted(name)))?;
        if let Some((beats, unit)) = form.meter
            && (found.beats, found.unit) != (beats, unit)
        {
            return Err(format!(
                "line {line}: the pattern {name} is in {}/{}, want one in {beats}/{unit}",
                found.beats, found.unit
            ));
        }
    }
    Ok(())
}

/// Writes the list that the operator shows in status.patterns and status.forms.
pub fn describe(patterns: &[Pattern], forms: &[Named]) -> String {
    let patterns = grid::describe(patterns.iter().map(|pattern| Listed {
        label: &pattern.label,
        beats: pattern.beats,
        unit: pattern.unit,
        quarter_notes_per_minute: pattern.quarter_notes_per_minute,
        form: pattern.form.as_deref(),
    }));
    patterns + &form::describe(forms)
}
