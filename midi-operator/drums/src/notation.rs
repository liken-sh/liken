//! Reads a drum pattern that a person wrote as text, and the parts of a form. The README
//! of the drums describes the text of a pattern.

use std::collections::HashMap;

use clock::log::{quoted, quoted_letter};
use grid::form::{Change, Form, Part};
use grid::{Grid, TICKS_PER_QUARTER_NOTE, without_mark};
use midifile::{File, Note};

/// Channel 10, as General MIDI has it.
const DRUM_CHANNEL: u8 = 9;

/// Makes 126 of a 9, and 14 of a 1.
pub(crate) const VELOCITY_STEP: u8 = 14;
/// A flam is a soft stroke this long before the loud one.
const FLAM_MILLISECONDS: f64 = 25.0;
const FLAM_VELOCITY: u8 = 45;
const FLAM: char = 'f';

/// The keys of the hi-hat, which is one pair of cymbals: closed, with the foot, and open.
pub(crate) const HAT: u8 = 42;
pub(crate) const PEDAL: u8 = 44;
pub(crate) const OPEN: u8 = 46;
pub(crate) const CRASH: u8 = 49;
pub(crate) const SNARE: u8 = 38;
pub(crate) const RIDE: u8 = 51;

/// The lengths of the notes, in ticks. They keep the end of a short note off the next
/// sixteenth, where it would take time on the cable from a note that people hear.
pub(crate) const SHORT: i64 = 100; // a little less than a sixteenth
const LONG: i64 = 460; // a little less than a quarter note
pub(crate) const RINGS: i64 = 940; // a little less than a half note

/// Returns the key of a drum in the General MIDI drum map, and the length of its note.
pub(crate) fn voice(name: &str) -> Option<(u8, i64)> {
    Some(match name {
        "kick" => (36, SHORT),
        "rim" => (37, SHORT), // the stick across the snare
        "snare" => (SNARE, SHORT),
        "clap" => (39, SHORT), // the hand clap
        "floor-tom" => (41, SHORT),
        "low-tom" => (45, SHORT),
        "mid-tom" => (47, SHORT),
        "high-tom" => (50, SHORT),
        "hat" => (HAT, SHORT),
        "pedal" => (PEDAL, SHORT), // the hi-hat closed with the foot
        "open" => (OPEN, LONG),    // the open hi-hat, which hat and pedal end
        "crash" => (CRASH, RINGS),
        "ride" => (RIDE, RINGS),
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

/// The swing of a pattern that is written in triplets: the second eighth is the third one of
/// them.
const TRIPLETS: f64 = 200.0 / 3.0;

/// What the lines have said so far.
pub(crate) struct Sheet {
    pub feel: Feel,
    /// The key of the drum that keeps the time.
    pub time: u8,
    pub fill: Option<Fill>,
    pub form: Option<String>,
    pub strokes: Vec<Stroke>,
    /// Whether the pattern has a line with its swing.
    swings: bool,
}

/// The time of a pattern: its grid, its swing, and the drums that are late or early.
#[derive(Clone, Default)]
pub(crate) struct Feel {
    pub grid: Grid,
    shift: HashMap<String, f64>, // milliseconds by voice, and early is negative
}

/// The bar of a pattern that is a fill, and the one that plays in its place under a form.
/// Both count from 0.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(crate) struct Fill {
    pub bar: usize,
    pub instead: usize,
}

pub(crate) struct Stroke {
    /// Its time counts from the beginning of the pattern.
    pub note: Note,
    /// Where it's written in its bar, without its swing and its lateness.
    pub place: i64,
}

/// Makes a MIDI file of a pattern. An error names its line.
pub fn parse(text: &str) -> Result<File, String> {
    Ok(read(text)?.file())
}

/// Reads a pattern. An error names its line.
pub(crate) fn read(text: &str) -> Result<Sheet, String> {
    let mut sheet = Sheet {
        feel: Feel::default(),
        time: HAT,
        fill: None,
        form: None,
        strokes: Vec::new(),
        swings: false,
    };
    for (index, line) in without_mark(text).split('\n').enumerate() {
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
        feel: Feel { grid, .. },
        fill,
        strokes,
        ..
    } = &mut sheet;
    if grid.tempo == 0 {
        return Err("the pattern has no tempo, want a line such as: tempo 104".into());
    }
    if strokes.is_empty() {
        return Err("the pattern has no notes".into());
    }
    if let Some(Fill { bar, instead }) = fill
        && *bar.max(instead) >= grid.last as usize
    {
        return Err(format!(
            "fill is \"{}, else {}\", and the last bar of the pattern is {}",
            *bar + 1,
            *instead + 1,
            grid.last
        ));
    }
    let length = grid.last * grid.bar_length();
    for Stroke { note, .. } in &mut *strokes {
        note.length = note.length.min(length - note.start);
    }
    strokes.sort_by_key(|stroke| (stroke.note.start, stroke.note.key));
    // The pattern is written, so this is for the parts of a form. A straight pattern can have a
    // fill in triplets.
    let strokes = &sheet.strokes;
    let is_shuffle = strokes.iter().any(Stroke::is_of_triplets)
        && !strokes.iter().any(Stroke::is_straight_off_beat);
    if !sheet.swings && is_shuffle {
        sheet.feel.grid.swing = TRIPLETS;
    }
    Ok(sheet)
}

impl Stroke {
    /// Whether only a line of triplets has a step there.
    fn is_of_triplets(&self) -> bool {
        self.place % (TICKS_PER_QUARTER_NOTE / 8) != 0
    }

    /// Whether only a line of eighths or sixteenths has a step there.
    fn is_straight_off_beat(&self) -> bool {
        let in_beat = self.place % TICKS_PER_QUARTER_NOTE;
        in_beat != 0 && in_beat % (TICKS_PER_QUARTER_NOTE / 4) == 0
    }
}

impl Sheet {
    /// The MIDI file with the notes, in the order of the strokes.
    pub fn file(&self) -> File {
        let grid = &self.feel.grid;
        File {
            ticks_per_quarter_note: TICKS_PER_QUARTER_NOTE,
            quarter_notes_per_minute: grid.tempo as f64,
            beats: grid.beats,
            unit: grid.unit,
            length: grid.last * grid.bar_length(),
            notes: self.strokes.iter().map(|stroke| stroke.note).collect(),
        }
    }

    fn read(&mut self, word: &str, rest: &[&str]) -> Result<(), String> {
        let is_ours = matches!(word, "late" | "early" | "time" | "fill" | "form");
        if is_ours || Grid::is_setting(word) {
            if !self.strokes.is_empty() {
                return Err(format!("{word} has to come before the first drum"));
            }
            return match word {
                "swing" => {
                    self.swings = true;
                    self.feel.grid.set(word, rest)
                }
                "late" => self.feel.set_shift(rest, 1.0),
                "early" => self.feel.set_shift(rest, -1.0),
                "time" => self.set_time(&rest.join(" ")),
                "fill" => self.set_fill(rest),
                "form" => self.set_form(&rest.join(" ")),
                _ => self.feel.grid.set(word, rest),
            };
        }
        if word == "bar" || word == "bars" {
            return self.feel.grid.set_bars(rest);
        }
        let bars = &self.feel.grid.bars;
        self.feel
            .strokes(word, &rest.concat(), bars, &mut self.strokes)
    }

    fn set_time(&mut self, drum: &str) -> Result<(), String> {
        let (key, _) = voice(drum).ok_or_else(|| {
            format!(
                "time is {}, want the drum that keeps the time, such as: time ride",
                quoted(drum)
            )
        })?;
        self.time = key;
        Ok(())
    }

    fn set_fill(&mut self, words: &[&str]) -> Result<(), String> {
        let text = words.join(" ");
        let read = || {
            let (bar, instead) = text.split_once(", else ")?;
            let number = |text: &str| text.parse::<usize>().ok()?.checked_sub(1);
            let (bar, instead) = (number(bar)?, number(instead)?);
            (bar != instead).then_some(Fill { bar, instead })
        };
        let wrong = || {
            format!(
                "fill is {}, want the bar with the fill and another one to play in its place, such as: fill 4, else 2",
                quoted(&text)
            )
        };
        self.fill = Some(read().ok_or_else(wrong)?);
        Ok(())
    }

    /// Whether there is such a form is checked when the forms are there.
    fn set_form(&mut self, name: &str) -> Result<(), String> {
        if name.is_empty() {
            return Err("form has no name, want a line such as: form plain".into());
        }
        self.form = Some(name.to_owned());
        Ok(())
    }
}

/// Checks what only the drums know about a form: the names of the drums and the lines of
/// the parts.
pub(crate) fn check(form: &Form) -> Result<(), String> {
    for (line, change) in form.all_changes() {
        if let Change::Time(drum) = change
            && voice(drum).is_none()
        {
            return Err(format!(
                "line {line}: there's no drum named {}",
                quoted(drum)
            ));
        }
    }
    let (beats, unit) = form.meter.unwrap_or((4, 4));
    let feel = Feel::straight(120, beats, unit);
    form.parts
        .iter()
        .try_for_each(|part| feel.part(part).map(drop))
}

impl Feel {
    /// The time of a pattern that doesn't swing.
    pub fn straight(tempo: i64, beats: i64, unit: i64) -> Self {
        let grid = Grid {
            tempo,
            beats,
            unit,
            bars: vec![1],
            ..Grid::default()
        };
        Self {
            grid,
            shift: HashMap::new(),
        }
    }

    /// Makes the strokes of a part, as the pattern would have them in its first bar.
    pub fn part(&self, part: &Part) -> Result<Vec<Stroke>, String> {
        for drum in &part.only {
            if voice(drum).is_none() {
                return Err(format!(
                    "line {}: there's no drum named {}",
                    part.line,
                    quoted(drum)
                ));
            }
        }
        let mut strokes = Vec::new();
        for line in &part.lines {
            let failed = |error: String| format!("line {}: {error}", line.number);
            if !part.only.is_empty() && !part.only.contains(&line.name) {
                return Err(failed(format!(
                    "{} isn't in the part {}, which has only {}",
                    line.name,
                    part.name,
                    part.only.join(", ")
                )));
            }
            let first = strokes.len();
            self.strokes(&line.name, &line.steps, &[1], &mut strokes)
                .map_err(failed)?;
            if strokes[first..]
                .iter()
                .any(|stroke| stroke.place < part.from)
            {
                return Err(failed(format!(
                    "{} has a stroke before the part {} begins, want dots there",
                    line.name, part.name
                )));
            }
        }
        Ok(strokes)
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
    fn strokes(
        &self,
        name: &str,
        line: &str,
        bars: &[i64],
        to: &mut Vec<Stroke>,
    ) -> Result<(), String> {
        let (key, length) = voice(name)
            .ok_or_else(|| format!("there's no drum or setting named {}", quoted(name)))?;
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
            let place = index as i64 * step;
            let at = (self.grid.swung(place, step) + shift).max(0);
            for bar in bars {
                let begin = (bar - 1) * self.grid.bar_length();
                let start = begin + at;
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
                        start: (start - before).max(begin),
                        length: before / 2,
                        velocity: FLAM_VELOCITY,
                        ..note
                    };
                    to.push(Stroke { note: soft, place });
                }
                to.push(Stroke { note, place });
            }
        }
        Ok(())
    }

    fn ticks(&self, milliseconds: f64) -> i64 {
        (milliseconds * self.grid.tempo as f64 * TICKS_PER_QUARTER_NOTE as f64 / 60_000.0).round()
            as i64
    }
}
