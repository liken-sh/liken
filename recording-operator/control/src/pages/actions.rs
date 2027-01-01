use std::collections::BTreeMap;

use super::Pages;
use crate::facts::Facts;
use crate::keys::{FIRST_DIGIT, KeyPress, LEFT, NAMES, NextField, RIGHT, that_type};
use crate::live_view::is_main_key;
use crate::songs::OpenedSong;

/// What a key does now.
pub(crate) type Action = Box<dyn FnOnce(&mut Pages, &Facts, &KeyPress)>;

/// What each key does now, by its name.
pub(crate) type Actions = BTreeMap<&'static str, Action>;

pub(crate) fn action(does: impl FnOnce(&mut Pages, &Facts, &KeyPress) + 'static) -> Action {
    Box::new(does)
}

/// How many rows have a digit: ten without shift, and ten with it.
const DIGITS: usize = 20;

impl Pages {
    /// What each key does now. In an open field, every key types.
    pub(crate) fn actions(&self, f: &Facts) -> Actions {
        if self.field.is_some() {
            Actions::new()
        } else if self.song.is_some() {
            self.song_actions(f, self.help)
        } else if self.open == super::Open::Songs {
            self.songs_actions(f)
        } else {
            self.main_actions(f)
        }
    }

    /// The keys that do something now, for the kernel.
    pub fn keys(&self, f: &Facts) -> Vec<u16> {
        if self.field.is_some() {
            return that_type();
        }
        let actions = self.actions(f);
        let does_something = |(_, name): &&(u16, &str)| {
            !matches!(*name, "digit" | "space") && actions.contains_key(name)
        };
        let mut codes: Vec<u16> = NAMES
            .iter()
            .filter(does_something)
            .map(|(code, _)| *code)
            .collect();
        if self.chords.is_some() {
            codes.extend(that_type());
            codes.extend([LEFT, RIGHT]);
        }
        codes.extend(
            self.digits(f)
                .iter()
                .filter_map(|row| Some(FIRST_DIGIT + u16::try_from(row % 10).ok()?)),
        );
        if self.is_live_view() {
            codes.extend(self.parts_on(f).into_keys());
        }
        codes.sort_unstable();
        codes.dedup();
        codes
    }

    /// The field that a key opens now, for somebody who types faster than the loop of control.
    pub fn next_field(&self, f: &Facts) -> Option<NextField> {
        if f.now < self.numb_until {
            return None;
        }
        self.next_name(f).or_else(|| self.next_bar(f))
    }

    /// The names of the actions, for the tests.
    pub fn action_names(&self, f: &Facts) -> Vec<&'static str> {
        self.actions(f).into_keys().collect()
    }

    /// The rows that a digit can mute, from 0 to 19. A layer that somebody just deleted has no
    /// number, and on the live view a row that nobody can mute.
    pub fn digits(&self, f: &Facts) -> Vec<usize> {
        let mut rows = if let Some(song) = &self.song {
            if self.is_deaf(f) || self.field.is_some() {
                Vec::new()
            } else {
                song.rows_with_digits()
            }
        } else if self.open == super::Open::Songs {
            Vec::new()
        } else {
            self.numbers_on(f)
        };
        rows.retain(|row| *row < DIGITS);
        rows
    }

    /// The part of a song that a key takes out or brings back now. The keys of the clock come
    /// first, and no letter is a part while the clock runs.
    pub(super) fn part_on<'a>(&self, f: &'a Facts, code: u16) -> Option<&'a String> {
        let part = f.parts.get(&code).filter(|part| !part.is_empty())?;
        let is_taken = is_main_key(crate::keys::name_of(code), f.clock.wanted.is_some());
        (self.is_live_view() && !is_taken && !self.clock_goes(f)).then_some(part)
    }

    /// The parts whose letters do something now.
    pub(crate) fn parts_on<'a>(&self, f: &'a Facts) -> BTreeMap<u16, &'a String> {
        f.parts
            .keys()
            .filter_map(|code| Some((*code, self.part_on(f, *code)?)))
            .collect()
    }
}

impl OpenedSong {
    fn rows_with_digits(&self) -> Vec<usize> {
        let layers = self.shown_layers();
        (0..layers.len())
            .filter(|index| !layers[*index].deleted)
            .collect()
    }
}
