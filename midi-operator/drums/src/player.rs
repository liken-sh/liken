use clock::{Notes, Part, Song, Time, log};
use grid::form::{Chance, Named};

use crate::Pattern;
use crate::forms::{Forms, foot};
use crate::library::Hit;
use crate::notation::{HAT, OPEN, PEDAL};

/// The Control Change that selects a form. MIDI gives it no other meaning.
const FORM_CONTROLLER: u8 = 3;

/// The grid's ticks in one of the clock.
const GRID_TICKS: i64 = grid::TICKS_PER_QUARTER_NOTE / clock::TICKS_PER_QUARTER_NOTE;

/// Plays one pattern at a time on a clock, with a form or without one.
pub struct Player {
    patterns: Vec<Pattern>,
    by_program: [Option<usize>; 129],
    chosen: usize, // from the next bar on

    forms: Forms,
    form_number: usize,     // from the next bar on, and 0 is the pattern's default
    playing: Option<usize>, // the form of this bar, or nothing for the pattern alone

    bar: Vec<Hit>,
    next: usize,       // the first hit of the bar that is left
    ends: [u64; 128],  // the tick at which each note ends, or 0 for one that doesn't sound
    began: u64,        // the tick at which the bar began
    open: Option<i64>, // the place of an open hi-hat that rings, in the grid's ticks from there

    announced: Option<(usize, i64, i64, Option<usize>)>,
}

impl Player {
    /// Starts with the first pattern, which has the lowest program, and with its default form.
    /// Without forms, each pattern plays as it is.
    pub fn new(
        patterns: Vec<Pattern>,
        forms: Vec<Named>,
        chance: Box<dyn Chance>,
    ) -> Result<Self, String> {
        let forms = Forms::new(forms, &patterns, chance)?;
        let bars = patterns.iter().flat_map(|pattern| &pattern.bars);
        let longest = bars.map(|bar| bar.len()).max().unwrap_or(0);
        let mut by_program = [None; 129];
        for (index, pattern) in patterns.iter().enumerate() {
            by_program[pattern.label.program] = Some(index);
        }
        Ok(Self {
            patterns,
            by_program,
            chosen: 0,
            // No bar needs more, because nothing may allocate while the music plays.
            bar: Vec::with_capacity(forms.most(longest)),
            forms,
            form_number: 0,
            playing: None,
            next: 0,
            ends: [0; 128],
            began: 0,
            open: None,
            announced: None,
        })
    }

    fn pattern(&self) -> &Pattern {
        &self.patterns[self.chosen]
    }

    fn fits(&self, song: &Song) -> bool {
        self.pattern().beats == song.beats && self.pattern().unit == song.unit
    }

    /// The next hit, when it belongs to the last tick.
    fn owed(&self, song: &Song) -> Option<&Hit> {
        self.bar
            .get(self.next)
            .filter(|hit| hit.tick < song.position)
    }

    /// Plays the next hit.
    fn strike(&mut self, song: &Song, notes: &mut Notes) {
        let hit = self.bar[self.next];
        self.next += 1;
        self.end(hit.note, notes);
        notes.begin(hit.note, hit.velocity);
        self.ends[usize::from(hit.note)] = song.ticks + hit.length as u64;
        match hit.note {
            OPEN => self.open = Some(hit.place),
            HAT | PEDAL => self.open = None,
            _ => {}
        }
    }

    /// Ends a note if it sounds.
    fn end(&mut self, note: u8, notes: &mut Notes) {
        if std::mem::take(&mut self.ends[usize::from(note)]) != 0 {
            notes.end(note);
        }
    }

    /// Logs what plays, once for each change.
    fn announce(&mut self, song: &Song) {
        let news = Some((self.chosen, song.beats, song.unit, self.playing));
        if news == self.announced {
            return;
        }
        self.announced = news;
        let line = if self.fits(song) {
            "Playing"
        } else {
            "Silent, because the pattern has another meter than the clock"
        };
        let pattern = self.pattern();
        let (path, form) = (pattern.label.path(), self.forms.name(self.playing));
        let pattern_meter = format!("{}/{}", pattern.beats, pattern.unit);
        let clock_meter = format!("{}/{}", song.beats, song.unit);
        let values: [(&str, &dyn ToString); 5] = [
            ("pattern", &path),
            ("program", &pattern.label.program),
            ("patternMeter", &pattern_meter),
            ("clockMeter", &clock_meter),
            ("form", &form),
        ];
        // Without forms in the image, there's nothing to say about them.
        let count = if self.forms.is_empty() { 4 } else { 5 };
        log::info(line, &values[..count]);
    }
}

impl Part for Player {
    fn quarter_notes_per_minute(&self) -> i64 {
        self.pattern().quarter_notes_per_minute
    }

    fn due(&self, song: &Song) -> Option<Time> {
        self.owed(song).map(|hit| song.at(hit.after))
    }

    fn wake(&mut self, song: &Song, notes: &mut Notes) {
        while self.due(song).is_some_and(|due| due <= song.now) {
            self.strike(song, notes);
        }
        notes.send();
    }

    fn overdue(&mut self, song: &Song, notes: &mut Notes) {
        while self.owed(song).is_some() {
            self.strike(song, notes);
        }
    }

    fn bar(&mut self, song: &Song, _notes: &mut Notes) {
        self.next = 0;
        self.bar.clear();
        let passed = (song.ticks - self.began) as i64 * GRID_TICKS;
        self.began = song.ticks;
        // It counts from the beginning of the new bar now.
        self.open = self.open.map(|place| place - passed);
        let had_form = self.playing.take().is_some();
        if song.bar_number < 1 || !self.fits(song) {
            self.forms.rest();
            return;
        }
        self.playing = self.forms.playing(self.form_number, self.chosen, song);
        let Some(form) = self.playing else {
            self.forms.rest();
            self.bar
                .extend_from_slice(self.patterns[self.chosen].bar(song));
            // The pattern doesn't know of a hi-hat that the form left open.
            let open = self.open.filter(|_| had_form);
            if let Some(foot) = open.and_then(|open| foot(open, song, &self.bar)) {
                self.bar.push(foot);
                self.bar.sort_unstable_by_key(|hit| (hit.order(), hit.note));
            }
            self.forms.hear(song, &self.bar);
            return;
        };
        self.forms.play(
            form,
            &self.patterns,
            self.chosen,
            song,
            self.open,
            &mut self.bar,
        );
    }

    fn tick(&mut self, song: &Song, notes: &mut Notes) {
        while self
            .bar
            .get(self.next)
            .is_some_and(|hit| hit.tick == song.position && hit.after == 0)
        {
            self.strike(song, notes);
        }
        // The ends come after the notes, because nobody hears a late one.
        for note in 0..128 {
            if self.ends[usize::from(note)] <= song.ticks {
                self.end(note, notes);
            }
        }
        notes.send();
        if song.position == 0 {
            self.announce(song);
        }
    }

    fn stop(&mut self, _song: &Song, notes: &mut Notes) {
        (self.next, self.open) = (self.bar.len(), None);
        self.forms.forget();
        (0..128).for_each(|note| self.end(note, notes));
        notes.send();
    }

    /// Like any instrument, the drums ignore a number that has no pattern.
    fn program(&mut self, number: usize) {
        self.chosen = self.by_program[number].unwrap_or(self.chosen);
    }

    /// Takes the number of a form, from the next bar on. The drums ignore one that they don't
    /// have, and every other controller.
    fn control(&mut self, controller: u8, value: u8) {
        let number = usize::from(value);
        if controller == FORM_CONTROLLER && (number == 0 || self.forms.has(number)) {
            self.form_number = number;
        }
    }
}
