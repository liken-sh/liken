use std::rc::Rc;

use clock::{Notes, Part, Song, Time, log};

use crate::Pattern;
use crate::library::Hit;

/// Plays one pattern at a time on a clock.
pub struct Player {
    patterns: Vec<Pattern>,
    by_program: [Option<usize>; 129],
    chosen: usize, // from the next bar on

    bar: Rc<[Hit]>,
    next: usize,      // the first hit of the bar that is left
    ends: [u64; 128], // the tick at which each note ends, or 0 for one that doesn't sound

    announced: Option<(usize, i64, i64)>,
}

impl Player {
    /// Starts with the first pattern, which has the lowest program.
    pub fn new(patterns: Vec<Pattern>) -> Self {
        let mut by_program = [None; 129];
        for (index, pattern) in patterns.iter().enumerate() {
            by_program[pattern.label.program] = Some(index);
        }
        Self {
            patterns,
            by_program,
            chosen: 0,
            bar: Rc::new([]),
            next: 0,
            ends: [0; 128],
            announced: None,
        }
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
    }

    /// Ends a note if it sounds.
    fn end(&mut self, note: u8, notes: &mut Notes) {
        if std::mem::take(&mut self.ends[usize::from(note)]) != 0 {
            notes.end(note);
        }
    }

    /// Logs what plays, once for each change.
    fn announce(&mut self, song: &Song) {
        let news = Some((self.chosen, song.beats, song.unit));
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
        log::info(
            line,
            &[
                ("pattern", &pattern.label.path()),
                ("program", &pattern.label.program),
                (
                    "patternMeter",
                    &format!("{}/{}", pattern.beats, pattern.unit),
                ),
                ("clockMeter", &format!("{}/{}", song.beats, song.unit)),
            ],
        );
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

    /// The clock says where in the pattern the bar is, so everybody plays a fill at
    /// the same place, also after a late start.
    fn bar(&mut self, song: &Song, _notes: &mut Notes) {
        self.next = 0;
        self.bar = if song.bar_number >= 1 && self.fits(song) {
            let bars = &self.pattern().bars;
            bars[song.pattern_bar(bars.len() as i64) as usize].clone()
        } else {
            Rc::default()
        };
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
        self.next = self.bar.len();
        (0..128).for_each(|note| self.end(note, notes));
        notes.send();
    }

    /// Like any instrument, the drums ignore a number that has no pattern.
    fn program(&mut self, number: usize) {
        self.chosen = self.by_program[number].unwrap_or(self.chosen);
    }
}
