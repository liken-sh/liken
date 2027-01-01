use std::fmt::Write;

use super::{Change, Circle, Form, Picks, Place, Turn};

/// A row of the picture has at least so many bars.
const SHORTEST_ROW: i64 = 8;

/// Stands for a turn that the program leaves to a partner.
const LEFT: char = '-';

/// Writes one letter for each bar until the form begins again, and says what each letter
/// means. Without a loop, the program counts the bars of the song, and that's the same as a
/// loop of one bar.
pub fn show(name: &str, form: &Form, length: Option<i64>) -> String {
    let mut picture = match length {
        None => format!("{name} without a loop"),
        Some(1) => format!("{name} on a loop of 1 bar"),
        Some(length) => format!("{name} on a loop of {length} bars"),
    };
    if form.is_plain() {
        picture.push_str(": the pattern, and nothing else\n");
        return picture;
    }
    let length = length.unwrap_or(1);
    let bars = letters(form, length);
    let _ = writeln!(picture, ", {} bars until it begins again\n", bars.len());
    let mut row = length;
    while row < SHORTEST_ROW {
        row *= 2;
    }
    for (bar, letter) in (1..).zip(bars.chars()) {
        if bar % row == 1 {
            let end = if bar == 1 { "" } else { "\n" };
            let _ = write!(picture, "{end}{bar:>4}  ");
        } else if (Place { bar, length }).bar_of(4) == 1 {
            picture.push(' ');
        }
        picture.push(letter);
    }
    picture.push_str("\n\n  .  the pattern\n");
    for (circle, [play, change]) in form.circles.iter().zip(form.names()) {
        let [plays, changes] = &circle.texts;
        if let Some(letter) = play {
            let _ = writeln!(picture, "  {letter}  each {} bars: {plays}", circle.bars);
        }
        if let Some(letter) = change {
            let _ = writeln!(
                picture,
                "  {letter}  after each {} bars: {changes}",
                circle.bars
            );
        }
    }
    if bars.contains(LEFT) {
        let _ = writeln!(picture, "  {LEFT}  a turn for somebody else");
    }
    picture
}

/// Writes one letter for each bar on a loop of some bars, until the form begins again. A
/// capital is what a bar plays, and a small letter is what has changed.
pub fn letters(form: &Form, length: i64) -> String {
    let begins_again = |&bar: &i64| bar % length == 0 && Place { bar, length }.ends(form.longest);
    let last = (1..).find(begins_again).unwrap_or(length);
    let (names, picks) = (form.names(), Picks::new(form));
    let letter = |bar| {
        let at = Place { bar, length };
        let changed = || {
            let change = form.changes(at).last()?;
            let has = |circle: &Circle| circle.changes.last() == Some(change);
            names[form.circles.iter().rposition(has)?][1]
        };
        match form.turn(at, &picks) {
            Turn::Plays(_) => form.index_of(at).and_then(|index| names[index][0]),
            Turn::Left => Some(LEFT),
            Turn::Groove => changed(),
        }
    };
    (1..=last).map(|bar| letter(bar).unwrap_or('.')).collect()
}

impl Form {
    /// The letters of each circle, for what it plays and for what it changes: the first
    /// one of the name that no shorter circle has.
    fn names(&self) -> Vec<[Option<char>; 2]> {
        let mut taken = Vec::new();
        let mut free = |name: &str| {
            let mut letters = name
                .chars()
                .chain('a'..='z')
                .filter(char::is_ascii_lowercase);
            let letter = letters.find(|letter| !taken.contains(letter));
            taken.extend(letter);
            letter
        };
        let part = |index: usize| &self.parts[index].name[..];
        self.circles
            .iter()
            .map(|circle| {
                let play = circle.play.as_ref().and_then(|play| play.choices.first());
                let play = play.map(|parts| part(parts[0]));
                let change = circle.changes.last().map(|change| match change {
                    Change::Time(to) | Change::Pattern(to) => to,
                    Change::Bar { part: index, .. } | Change::Add(index) => part(*index),
                    Change::NoGhosts => "no",
                });
                let play = play.and_then(&mut free);
                [
                    play.map(|letter| letter.to_ascii_uppercase()),
                    change.and_then(&mut free),
                ]
            })
            .collect()
    }
}
