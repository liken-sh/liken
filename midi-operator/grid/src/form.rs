//! A form says what a program does in the larger circles of a song, such as a fill every
//! 8 bars. The pattern stays the groove. This module reads the text of a form, and says what
//! it has for a bar. What a part plays is up to the program. The guide
//! docs/content/docs/guides/write-a-form.md describes the text.

mod chance;
mod library;
mod picture;
mod place;
mod read;

pub use chance::{Chance, Dice, Picks};
pub use library::{Check, Named, describe, load, show_command};
pub use picture::{letters, show};
pub use place::Place;
pub use read::either;

/// The text of one form.
#[derive(Clone, Debug)]
pub struct Form {
    /// The styles whose patterns have this form when nobody chose one.
    pub default_for: Vec<String>,
    /// Nothing for a form without circles, which fits every meter.
    pub meter: Option<(i64, i64)>,
    /// How much softer or louder a note can be, in MIDI's numbers.
    pub strength: u8,
    /// How many of the ghost notes are played, in percent.
    pub ghosts: u8,
    pub parts: Vec<Part>,
    circles: Vec<Circle>, // from the shortest to the longest
    default_lines: Vec<usize>,
    longest: i64,
}

/// Some notes of the program's own notation, for one bar.
#[derive(Clone, Debug)]
pub struct Part {
    pub name: String,
    /// The line with its name.
    pub line: usize,
    /// Where it takes the place of the pattern, in the grid's ticks.
    pub from: i64,
    /// What it takes the place of, or nothing for everything.
    pub only: Vec<String>,
    pub lines: Vec<Line>,
}

/// One line of notes: the drum or the step, and its characters without the spaces.
#[derive(Clone, Debug)]
pub struct Line {
    pub number: usize,
    pub name: String,
    pub steps: String,
}

#[derive(Clone, Debug)]
struct Circle {
    bars: i64,
    play: Option<Play>,
    changes: Vec<Change>,
    then: Then,
    line: usize,
    texts: [String; 2], // what it plays and what it changes, for the picture
}

/// What the last bar of a circle has.
#[derive(Clone, Debug)]
struct Play {
    /// Each one is a part, or some that play at once.
    choices: Vec<Vec<usize>>,
    pick: Pick,
    /// The turn that this program takes, from 0, and how many turns there are.
    turn: (usize, usize),
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
enum Pick {
    /// Chance says which one, and it stays for the longest circle.
    One,
    /// One after the other. Chance can say which one is the first.
    InTurn { from_either: bool },
}

/// What all bars have after a circle, until it ends again.
#[derive(Clone, Debug, PartialEq, Eq)]
pub enum Change {
    /// Another drum keeps the time.
    Time(String),
    Pattern(String),
    /// A part in one bar of each 2 or 4, from 1, counted as the bars of a pattern.
    Bar {
        bar: i64,
        of: i64,
        part: usize,
    },
    /// A part on top of the pattern.
    Add(usize),
    NoGhosts,
}

/// What the next beat 1 has, after a turn that the program played.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub struct Then {
    /// How loud, from 1 to 9.
    pub crash: Option<u8>,
    pub hard: bool,
}

/// What a bar has beside the pattern and its changes.
#[derive(Debug, PartialEq, Eq)]
pub enum Turn<'a> {
    /// No circle ends here.
    Groove,
    /// The bar is somebody else's turn, and this program plays the pattern.
    Left,
    /// These parts, one after the other over the pattern.
    Plays(&'a [usize]),
}

impl Form {
    /// The changes of all circles, with their lines, for a program that checks the names in
    /// them.
    pub fn all_changes(&self) -> impl Iterator<Item = (usize, &Change)> {
        self.circles.iter().flat_map(|circle| {
            let changes = circle.changes.iter();
            changes.map(|change| (circle.line, change))
        })
    }

    /// The styles of `default_for` with their lines, for a program that knows its styles.
    pub fn all_defaults(&self) -> impl Iterator<Item = (usize, &str)> {
        let styles = self.default_for.iter().map(String::as_str);
        self.default_lines.iter().copied().zip(styles)
    }

    /// Whether the form changes nothing.
    pub fn is_plain(&self) -> bool {
        self.circles.is_empty()
    }

    /// Returns what to play in a bar.
    pub fn turn(&self, at: Place, picks: &Picks) -> Turn<'_> {
        let Some((index, play, count)) = self.playing(at) else {
            return Turn::Groove;
        };
        let (turn, turns) = play.turn;
        if count % turns != turn {
            return Turn::Left;
        }
        let pick = picks.of(index);
        let choice = match play.pick {
            Pick::One => pick,
            Pick::InTurn { .. } => pick + count / turns,
        };
        Turn::Plays(&play.choices[choice % play.choices.len()])
    }

    /// Returns what has changed in a bar. The changes of the longest circle are the last.
    pub fn changes(&self, at: Place) -> impl Iterator<Item = &Change> {
        let changed = move |circle: &&Circle| {
            !circle.changes.is_empty()
                && at
                    .before_in(self.longest)
                    .filter(|before| before.ends(circle.bars))
                    .count()
                    % 2
                    == 1
        };
        self.circles
            .iter()
            .filter(changed)
            .flat_map(|circle| &circle.changes)
    }

    /// Returns what comes after a bar, if the program played it. Of the circles that end
    /// there, the longest one counts that has something to say. One whose part wasn't
    /// played says nothing.
    pub fn then(&self, at: Place) -> Then {
        let playing = self.playing(at);
        let counts = |(index, circle): &(usize, &Circle)| {
            at.ends(circle.bars)
                && circle.then != Then::default()
                && match (&circle.play, playing) {
                    (None, _) => true,
                    (Some(_), Some((longest, play, count))) => {
                        *index == longest && count % play.turn.1 == play.turn.0
                    }
                    (Some(_), None) => false,
                }
        };
        let circles = self.circles.iter().enumerate();
        circles
            .rev()
            .find(counts)
            .map_or(Then::default(), |(_, circle)| circle.then)
    }

    /// Of the circles that play something, the longest one that ends in a bar, and how
    /// often that came before in the longest circle of all.
    fn playing(&self, at: Place) -> Option<(usize, &Play, usize)> {
        let index = self.index_of(at)?;
        let count = at
            .before_in(self.longest)
            .filter(|&before| self.index_of(before) == Some(index))
            .count();
        Some((index, self.circles[index].play.as_ref()?, count))
    }

    fn index_of(&self, at: Place) -> Option<usize> {
        let ends = |circle: &Circle| circle.play.is_some() && at.ends(circle.bars);
        self.circles.iter().rposition(ends)
    }
}
