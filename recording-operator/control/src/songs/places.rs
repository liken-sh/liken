//! The keys that move through a song, and its sections.

use std::sync::Arc;

use recording::{Section, Song};

use super::{OpenedSong, SongEdit};
use crate::facts::Facts;
use crate::numbers::{frames_in, real, whole};
use crate::pages::{Actions, Pages, action};
use crate::song::{bars, length, places};
use crate::time::Span;

/// How much later than the music somebody presses a key.
const JUMP_LATE: Span = Span::millis(300);

/// In seconds. Two sections are never closer, and one that close to the start is at the start.
const SECTIONS_APART: f64 = 0.8;

/// The names that the key F gives, one after the other. The last step takes the name away.
const SECTION_NAMES: [&str; 7] = ["", "verse", "chorus", "bridge", "solo", "intro", "outro"];

/// The name after another one. There is none for a name that somebody wrote with kubectl, which
/// the key must not replace.
pub(super) fn next_section_name(name: &str) -> Option<&'static str> {
    let at = SECTION_NAMES.iter().position(|known| *known == name)?;
    Some(SECTION_NAMES[(at + 1) % SECTION_NAMES.len()])
}

/// A length such as 0:47 or 1:12:40. A second counts when it is over.
pub(crate) fn playing_time(seconds: f64) -> String {
    let whole = whole(seconds.max(0.0));
    let (hours, minutes, seconds) = (whole / 3600, whole / 60 % 60, whole % 60);
    if hours > 0 {
        format!("{hours}:{minutes:02}:{seconds:02}")
    } else {
        format!("{minutes}:{seconds:02}")
    }
}

/// A place that the arrows go to, in frames.
#[derive(Clone, Debug, PartialEq)]
pub(super) struct Stop {
    pub at: i64,
    pub label: String,
    is_end: bool,
}

/// The start, the sections, and the end of a song. A section at the start has the place of the
/// start, and one after the end isn't there.
pub(super) fn stops_of(song: &Song) -> Vec<Stop> {
    let (rate, length) = (song.spec.sample_rate, length(song));
    let shown = places(&song.spec)
        .iter()
        .filter(|section| length == 0 || section.at < length - rate / 2);
    let mut stops: Vec<_> = shown
        .map(|section| Stop {
            at: section.at,
            label: label_of(section).to_owned(),
            is_end: false,
        })
        .collect();
    stops.sort_by_key(|stop| stop.at);
    if length == 0 && stops.is_empty() {
        return stops;
    }
    if stops.first().is_none_or(|first| first.at >= rate / 10) {
        stops.insert(
            0,
            Stop {
                at: 0,
                label: "start".into(),
                is_end: false,
            },
        );
    }
    if length > 0 {
        stops.push(Stop {
            at: length,
            label: playing_time(real(length) / real(rate)),
            is_end: true,
        });
    }
    stops
}

fn label_of(section: &Section) -> &str {
    if section.name.is_empty() {
        &section.letter
    } else {
        &section.name
    }
}

pub(super) fn is_near(one: i64, other: i64, apart: i64) -> bool {
    (one - other).abs() < apart
}

/// A to Z, and AA after that.
fn section_letter(number: i64) -> String {
    let last = u8::try_from((number - 1) % 26).unwrap_or_default();
    let letter = char::from(b'A' + last);
    if number > 26 {
        format!("{}{letter}", section_letter((number - 1) / 26))
    } else {
        letter.into()
    }
}

fn highest_letter(song: &Song) -> i64 {
    let number = |section: &Section| {
        section.letter.chars().fold(0_i64, |number, letter| {
            let value = i64::from(u32::from(letter)) - i64::from(u32::from('A')) + 1;
            number.wrapping_mul(26).wrapping_add(value)
        })
    };
    places(&song.spec)
        .iter()
        .map(number)
        .max()
        .unwrap_or(0)
        .max(0)
}

impl OpenedSong {
    /// The section that the keys change. While somebody listens there is none, because the place
    /// moves on.
    pub(super) fn section_here<'a>(&self, song: &'a Song) -> Option<&'a Section> {
        if self.run.is_some() {
            return None;
        }
        places(&song.spec)
            .iter()
            .find(|section| is_near(section.at, self.place, song.spec.sample_rate / 10))
    }
}

impl Pages {
    /// Moves the place, and puts a section there. On a section, the same key gives it the next
    /// name, and removes it with shift.
    pub(super) fn place_actions(&self, f: &Facts, actions: &mut Actions) {
        let opened = self.opened();
        let song = opened.view();
        let length = length(&song);
        if length > 0 {
            for (key, right) in [("left", false), ("right", true)] {
                let song = Arc::clone(&song);
                actions.insert(
                    key,
                    action(move |p: &mut Self, f, k| p.move_place(f, &song, k.shift, right)),
                );
            }
            let here = opened.section_here(&song).cloned();
            let works = if opened.run.is_some() {
                // Near a section, the key would change nothing.
                opened.place_of_section(f, &song).is_ok()
            } else {
                opened.place < length - song.spec.sample_rate / 10 || here.is_some()
            };
            if works {
                let song = Arc::clone(&song);
                let change = action(move |p: &mut Self, f, k| match here {
                    None if k.shift => {}
                    None => p.put_section(&f.when(k), &song),
                    Some(here) => p.opened_mut().change_section(f, &song, here, k.shift),
                });
                actions.insert("f", change);
            }
        }
        if opened.run.is_some() || opened.place > 0 {
            actions.insert("home", action(|p: &mut Self, f, _| p.go_to(f, 0)));
        }
    }

    fn go_to(&mut self, f: &Facts, place: i64) {
        if self.opened().run.is_some() {
            self.jump(f, place);
        } else {
            self.opened_mut().place = place;
        }
    }

    /// Goes by a bar, or by a second in a song without bars, and with shift to the next section.
    /// While the song plays, it goes on from there.
    fn move_place(&mut self, f: &Facts, song: &Song, to_section: bool, right: bool) {
        if to_section {
            if let Some(stop) = self.stop_beside(f, song, right) {
                self.go_to(f, stop);
            }
            return;
        }
        let opened = self.opened();
        let (rate, mut last) = (song.spec.sample_rate, length(song));
        let (mut now, mut late) = (opened.place, 0);
        if opened.run.is_some() {
            now = opened.position(f).max(0);
            late = frames_in(JUMP_LATE, rate);
            last -= rate;
        }
        let to = match bars(song) {
            Some(bars) if right => bars.line(bars.after(now)),
            Some(bars) => {
                late = late.min((bars.line(1) - bars.line(0)) / 4);
                bars.line(bars.before(now - late))
            }
            None if right => now + rate,
            None => now - rate,
        };
        self.go_to(f, last.min(to).max(0));
    }

    /// The place that shift → goes to now, and with `right` false the one of shift ←.
    pub(super) fn stop_beside(&self, f: &Facts, song: &Song, right: bool) -> Option<i64> {
        let opened = self.opened();
        let (rate, runs) = (song.spec.sample_rate, opened.run.is_some());
        let now = if runs {
            opened.position(f).max(0)
        } else {
            opened.place
        };
        let stops = stops_of(song);
        let found = if right {
            stops.iter().find(|stop| stop.at > now + rate / 10)
        } else {
            // While the song plays, a second time goes to the section before this one.
            let before = now - if runs { rate } else { rate / 10 };
            stops.iter().rfind(|stop| stop.at < before)
        };
        found
            .filter(|stop| !(runs && stop.is_end))
            .map(|stop| stop.at)
    }

    /// Puts a section at the place. Near another one, it goes there.
    fn put_section(&mut self, f: &Facts, song: &Song) {
        let opened = self.opened_mut();
        let at = match opened.place_of_section(f, song) {
            Ok(at) => at,
            Err(beside) => {
                opened.place = beside;
                return;
            }
        };
        opened.place = at;
        opened.letters = opened.letters.max(highest_letter(song)) + 1;
        let letter = section_letter(opened.letters);
        opened.edit(
            f,
            SongEdit::AddSection(Section {
                letter,
                at,
                ..Section::default()
            }),
        );
    }
}

impl OpenedSong {
    /// Where a key puts a section now, on the nearest bar line. While the song plays, somebody
    /// presses the key a little late. The error is the place of a section that is there already.
    fn place_of_section(&self, f: &Facts, song: &Song) -> Result<i64, i64> {
        let (rate, length, bars) = (song.spec.sample_rate, length(song), bars(song));
        let (mut at, mut apart, mut step) =
            (self.place, whole(SECTIONS_APART * real(rate)), rate / 10);
        if let Some(bars) = &bars {
            step = bars.line(1);
            apart = apart.min(step / 2);
        }
        if self.run.is_some() {
            at = (self.position(f) - frames_in(JUMP_LATE, rate).min(step / 4)).max(0);
        }
        if let Some(bars) = &bars {
            at = bars.line(bars.nearest(at).0);
        }
        if at > length - rate / 2 {
            at = (length - rate * 6 / 10) / step * step;
        }
        if at < apart {
            at = 0;
        }
        let mut there = places(&song.spec).iter().map(|section| section.at);
        there
            .find(|beside| is_near(*beside, at, apart))
            .map_or(Ok(at), Err)
    }

    fn change_section(&mut self, f: &Facts, song: &Song, here: Section, removes: bool) {
        if removes {
            self.letters = self.letters.max(highest_letter(song));
            self.edit(
                f,
                SongEdit::RemoveSection {
                    letter: here.letter,
                },
            );
        } else if let Some(name) = next_section_name(&here.name) {
            self.edit(
                f,
                SongEdit::NameSection {
                    letter: here.letter,
                    name: name.into(),
                },
            );
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_letters_of_the_sections() {
        for (number, letter) in [(1, "A"), (26, "Z"), (27, "AA"), (52, "AZ"), (53, "BA")] {
            assert_eq!(section_letter(number), letter);
            let mut song = Song::default();
            song.spec.sections = vec![Section {
                letter: letter.into(),
                ..Section::default()
            }];
            assert_eq!(highest_letter(&song), number);
        }
    }
}
