use clock::{MILLISECOND, Notes, Part, Song, Time, log};
use grid::form::{Chance, Named};

use crate::Pattern;
use crate::drums::{DRUMS_CHANNEL, Drums};
use crate::forms::Forms;
use crate::hand::{Hand, SETTLING};
use crate::notation::{Point, Step, lead_to};

/// A chord as the clock's loop message has it: the root and the bass in half steps above
/// C, and the third, the fifth, and the seventh in half steps above the root, or 0.
pub type Harmony = [u8; 5];

/// How long after an eighth a chord can come and still count from that eighth. For a
/// chord that somebody rolls up, its first key counts.
const LATE: Time = 60 * MILLISECOND;

/// How long after an eighth the bass still corrects its note, when no key of a roll came
/// in the meantime. After that, the next eighth has the chord.
const TOO_LATE: Time = LATE + SETTLING;

/// How short the rest of a note is, at most, that isn't worth a correction after a slow
/// roll.
const STRAY: Time = 60 * MILLISECOND;

/// The name of the input that has the drums.
pub(crate) const DRUMS: &str = "drums";

/// The Control Change that selects a form, as for the drums.
const FORM_CONTROLLER: u8 = 3;

/// A note of the bass up to so many ticks after a stroke of the drums is on the same step.
const SAME_STEP: i64 = 2;

/// The inputs that the bass has beside the clock.
#[derive(Clone, Copy, Debug)]
pub struct Ears {
    pub keyboard: bool,
    /// The channel of the keyboard, from 1 to 16, or nothing for all but the drums' one.
    pub chords: Option<u8>,
    /// The channel of the drums, from 1 to 16.
    pub drums: u8,
}

impl Ears {
    /// Without a keyboard. On an input that has drums, they're on channel 10.
    pub const NONE: Self = Self {
        keyboard: false,
        chords: None,
        drums: DRUMS_CHANNEL,
    };
}

/// Plays one pattern at a time, on a clock and under a chord, with a form or without one.
pub struct Player {
    patterns: Vec<Pattern>,
    by_program: [Option<usize>; 129],
    chosen: usize, // from the next bar on

    forms: Forms,
    form_number: usize,     // from the next bar on, and 0 is the pattern's default
    playing: Option<usize>, // the form of this bar, or nothing for the pattern alone
    drums: Drums,
    /// The tick of this bar at which the bass heard that the drums fill. The next bar begins
    /// louder then.
    filled: Option<i64>,

    hand: Hand,
    deaf: bool,             // There is no keyboard.
    chord: Option<Harmony>, // since the last eighth, or of now in a loop
    eighth: Option<Time>,   // when that eighth was

    bar: Vec<Point>,
    next: usize,  // the first point of the bar that is left
    sounds: bool, // The note below sounds.
    owed: bool,   // It doesn't, because nobody had played a chord.
    note: Point,  // the last note that began
    key: u8,      // its key

    unswept: bool, // A note began since the last All Notes Off.
    delayed: bool, // It was due in an earlier bar.
    rests: bool,   // A note was left out since the last tick.

    announced: Option<(usize, i64, i64, Option<usize>, &'static str)>,
}

impl Player {
    /// Starts with the first pattern, which has the lowest program, and with its default form.
    /// Without forms, each pattern plays as it is.
    pub fn new(
        patterns: Vec<Pattern>,
        forms: Vec<Named>,
        ears: Ears,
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
            drums: Drums::new(ears.drums),
            filled: None,
            hand: Hand::new(ears.chords.map(|channel| channel - 1)),
            deaf: !ears.keyboard,
            chord: None,
            eighth: None,
            next: 0,
            sounds: false,
            owed: false,
            note: Point::default(),
            key: 0,
            unswept: false,
            delayed: false,
            rests: false,
            announced: None,
        })
    }

    fn pattern(&self) -> &Pattern {
        &self.patterns[self.chosen]
    }

    fn fits(&self, song: &Song) -> bool {
        self.pattern().beats == song.beats && self.pattern().unit == song.unit
    }

    /// What's left of this bar.
    fn points(&self) -> &[Point] {
        &self.bar[self.next..]
    }

    /// The next point, when it belongs to the last tick.
    fn owed_point(&self, song: &Song) -> Option<&Point> {
        self.points()
            .first()
            .filter(|point| point.tick < song.position)
    }

    /// Sends All Notes Off when the last note of the bar has ended. A synthesizer that
    /// plays one note at a time, with legato, strikes no note anew while it takes an
    /// earlier one for held. So one end that gets lost on the way would silence the bass
    /// for good. In the rest after the note, the message delays nothing. Where a note was left
    /// out, others play, so it waits for the next tick.
    fn sweep(&mut self, notes: &mut Notes) {
        if std::mem::take(&mut self.rests) {
            return;
        }
        let has_notes = self.points().iter().any(|point| point.step.is_some());
        if self.unswept && !self.sounds && (self.delayed || !has_notes) {
            notes.end_all();
            (self.unswept, self.delayed) = (false, false);
        }
    }

    /// Returns the chord of the clock's loop at a tick of this bar, if it's known, or
    /// nothing when the bar is in no loop, and then the bass follows the hand.
    fn looped(song: &Song, position: i64) -> Option<Option<Harmony>> {
        let bar = song.loop_bar()?;
        // What somebody has taught so far would come too late.
        Some(if bar.taught {
            None
        } else {
            song.chord_at(position)
        })
    }

    /// Passes the next point.
    fn reach(&mut self, song: &Song, notes: &mut Notes) {
        let point = self.bar[self.next];
        self.next += 1;
        if point.eighth {
            self.eighth = Some(song.at(point.after));
        }
        if let Some(chord) = Self::looped(song, point.tick) {
            self.chord = chord;
        } else if point.eighth {
            self.chord = self.hand.guess(song.now);
        }
        let left_out = point.step.is_some() && self.leaves_out(song, &point);
        self.rests |= left_out;
        if point.step.is_some() && !left_out {
            self.silence(notes);
            self.note = point;
            self.begin(song, notes);
        } else if point.eighth {
            self.change(song, notes);
        }
    }

    /// Says whether a chord that is complete then still counts from the last eighth. A
    /// slow roll counts until the next tick, which can be the first one that tells how
    /// long the note still is.
    fn correctable(&self, song: &Song, complete: Time) -> bool {
        self.eighth.is_some_and(|eighth| {
            self.hand.first - eighth <= LATE
                && (song.now - eighth <= TOO_LATE
                    || self.hand.rolls()
                        && song.now - complete <= SETTLING.max(song.at(1 << 16) - song.at(0)))
        })
    }

    /// Takes a chord that came a little after its eighth, and plays the right note in
    /// place of the one that sounds. When that one is nearly over, the next step is the
    /// first one in the chord. `last` is the last tick.
    fn correct(&mut self, song: &Song, notes: &mut Notes, last: i64) {
        let complete = self.hand.complete();
        if !complete
            .is_some_and(|complete| song.now >= complete && self.correctable(song, complete))
        {
            return;
        }
        // The chord stays with the hand then. After the late ticks of a stall, which come
        // at once, the note only seems to be over, and the next tick takes the chord.
        if self.too_short(song, last) {
            return;
        }
        self.chord = self.hand.chord(song.now);
        self.change(song, notes);
    }

    /// Says whether the rest of the note isn't worth a late correction.
    fn too_short(&self, song: &Song, last: i64) -> bool {
        self.eighth
            .is_none_or(|eighth| song.now - eighth > TOO_LATE)
            && self.rest(song, last) < STRAY
    }

    /// The time to the end of the note. It is new with each tick, so an uneven one delays
    /// a correction by no more than itself.
    fn rest(&self, song: &Song, last: i64) -> Time {
        song.at((self.note.end - last) << 16) - song.now
    }

    /// Goes to the note of the same step in the chord. A step that has the same note there
    /// plays on.
    fn change(&mut self, song: &Song, notes: &mut Notes) {
        let wrong = || {
            self.chord
                .is_none_or(|chord| self.key_in(song, chord) != self.key)
        };
        if self.owed || self.sounds && wrong() {
            self.silence(notes);
            self.begin(song, notes);
        }
    }

    fn begin(&mut self, song: &Song, notes: &mut Notes) {
        self.owed = self.chord.is_none();
        if let Some(chord) = self.chord {
            (self.key, self.sounds, self.unswept) = (self.key_in(song, chord), true, true);
            notes.begin(self.key, self.note.velocity);
        }
    }

    /// The key of the last note in a chord. One that leads goes to the chord of the note
    /// after it, when the bass has another note there.
    fn key_in(&self, song: &Song, chord: Harmony) -> u8 {
        let Some(step) = self.note.step else {
            return 0;
        };
        let next = self.next_chord(song, self.note.tick).unwrap_or(chord);
        if self.note.leads && next[1] != chord[1] {
            lead_to(next)
        } else if step == Step::NextRoot {
            step.key(next)
        } else if self.note.own && step != Step::Octave && self.arrives(song, chord) {
            Step::Root.key(chord)
        } else {
            step.key(chord)
        }
    }

    /// Says whether the loop goes to a chord in the middle of the bar, with the last note or
    /// while it sounds. A part is for any chords, so it can have its fifth there, and then
    /// nobody would hear the change.
    fn arrives(&self, song: &Song, chord: Harmony) -> bool {
        let before = song.chord_at((self.note.tick - 1).max(0));
        before.is_some_and(|before| before[1] != chord[1])
    }

    /// The chord of the note after the one at a tick, as far as the loop says it. Several notes
    /// in a row can lead to the same one.
    fn next_chord(&self, song: &Song, tick: i64) -> Option<Harmony> {
        let mut notes = self.points().iter().filter(|point| point.step.is_some());
        match notes.find(|point| !point.step.is_some_and(Step::is_ahead) && !point.leads) {
            Some(point) => song.chord_at(point.tick),
            None => song.chord_after(tick),
        }
    }

    fn silence(&mut self, notes: &mut Notes) {
        if self.sounds {
            notes.end(self.key);
        }
        (self.sounds, self.owed) = (false, false);
    }

    /// Says whether the bass leaves a note out, because the drums fill. It plays what its own form
    /// has, and what leads to another chord. Only now does the clock say what comes next, so
    /// this is decided when the note is due.
    fn leaves_out(&self, song: &Song, point: &Point) -> bool {
        let after = |heard| point.tick > heard + SAME_STEP;
        if !self.filled.is_some_and(after) || point.own || point.step.is_some_and(Step::is_ahead) {
            return false;
        }
        // A note can be both the root, say, and the approach to another chord.
        let next = self.next_chord(song, point.tick);
        let leads = matches!((self.chord, next), (Some(here), Some(next)) if here[1] != next[1]);
        !(point.leads && leads)
    }

    /// Logs what plays, once for each change. It doesn't log the chords.
    fn announce(&mut self, song: &Song) {
        let bar = song.loop_bar();
        let line = if !self.fits(song) {
            "Silent, because the pattern has another meter than the clock"
        } else if bar.is_some_and(|bar| bar.taught) {
            "Silent while somebody teaches the chord loop"
        } else if bar.is_some() {
            "Playing the chord loop of the clock"
        } else if self.chord.is_some() {
            "Playing"
        } else if song.bar_number < 1 {
            "Ready"
        } else if self.deaf {
            "Silent until the clock has a chord loop, because no keyboard is in spec.hears"
        } else {
            "Silent until somebody plays a chord"
        };
        let news = Some((self.chosen, song.beats, song.unit, self.playing, line));
        if news == self.announced {
            return;
        }
        self.announced = news;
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

    /// When the next point after the last tick is, or when a chord is complete that came a
    /// little late.
    fn due(&self, song: &Song) -> Option<Time> {
        let point = self.owed_point(song).map(|point| song.at(point.after));
        if song.loop_bar().is_some() {
            return point;
        }
        let complete = self.hand.complete().filter(|&complete| {
            self.correctable(song, complete) && !self.too_short(song, song.position - 1)
        });
        point.into_iter().chain(complete).min()
    }

    fn wake(&mut self, song: &Song, notes: &mut Notes) {
        while self
            .owed_point(song)
            .is_some_and(|point| song.at(point.after) <= song.now)
        {
            self.reach(song, notes);
        }
        if song.loop_bar().is_none() {
            self.correct(song, notes, song.position - 1);
        }
        notes.send();
    }

    fn overdue(&mut self, song: &Song, notes: &mut Notes) {
        while self.owed_point(song).is_some() {
            self.reach(song, notes);
        }
    }

    /// The clock says where in the pattern the bar is, as for the drums.
    fn bar(&mut self, song: &Song, notes: &mut Notes) {
        self.silence(notes);
        (self.next, self.delayed) = (0, self.unswept);
        self.bar.clear();
        let hard = self.filled.take().is_some();
        self.playing = None;
        if song.bar_number >= 1 && self.fits(song) {
            self.playing = self.forms.playing(self.form_number, self.chosen, song);
            if self.playing.is_none() {
                self.bar
                    .extend_from_slice(self.patterns[self.chosen].bar(song));
            }
        }
        match self.playing {
            Some(form) => {
                self.forms
                    .play(form, &self.patterns, self.chosen, song, hard, &mut self.bar);
            }
            None => self.forms.rest(),
        }
        self.drums.bar(song);
    }

    fn tick(&mut self, song: &Song, notes: &mut Notes) {
        if self.note.end <= song.position {
            self.silence(notes);
        }
        while self
            .points()
            .first()
            .is_some_and(|point| point.tick == song.position && point.after == 0)
        {
            self.reach(song, notes);
        }
        // The clock can correct its loop at any tick, and the hand is a little late.
        if let Some(chord) = Self::looped(song, song.position) {
            self.chord = chord;
            if chord.is_none() || self.rest(song, song.position) >= STRAY {
                self.change(song, notes);
            }
        } else {
            self.correct(song, notes, song.position);
        }
        self.sweep(notes);
        notes.send();
        if song.position == 0 {
            self.announce(song);
        }
    }

    /// Ends the note, and forgets the chord if nobody holds it. A clock that stands still
    /// can say so more than once.
    fn stop(&mut self, song: &Song, notes: &mut Notes) {
        self.silence(notes);
        self.next = self.bar.len();
        self.sweep(notes);
        notes.send();
        self.forms.forget();
        self.drums.forget();
        self.filled = None;
        if song.running {
            self.hand.forget();
            (self.chord, self.eighth) = (None, None);
        }
    }

    /// The bass ignores a number that has no pattern.
    fn program(&mut self, number: usize) {
        let chosen = self.by_program[number].unwrap_or(self.chosen);
        if chosen != self.chosen {
            self.drums.expect_another();
        }
        self.chosen = chosen;
    }

    /// Takes the number of a form, from the next bar on, as the drums do.
    fn control(&mut self, controller: u8, value: u8) {
        let number = usize::from(value);
        if controller == FORM_CONTROLLER && (number == 0 || self.forms.has(number)) {
            self.form_number = number;
        }
    }

    /// The bass listens to the drums also while it plays no form, so that it knows their groove
    /// when it does.
    fn hear(&mut self, song: &Song, _notes: &mut Notes, from: &str, at: Time, byte: u8) {
        if from != DRUMS {
            self.hand.receive(at, byte);
        } else if let Some(heard) = self.drums.receive(song, at, byte)
            && self.playing.is_some()
        {
            self.filled = Some(heard);
        }
    }
}
