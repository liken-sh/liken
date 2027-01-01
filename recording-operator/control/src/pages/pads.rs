//! The pads on the page: a picture of them as they lie, with what a hit of each one does now,
//! and their names beside the keys for an older screen.

use recording::{PadKey, Recorder};
use screen_contract::{Hint, Pads, Page, Square};

use super::{Actions, Pages, text};
use crate::facts::Facts;
use crate::keys::NAMES;
use crate::recorder::{OnScreen, mapped, rows_of};

/// The signs of keys in a hint, and what `spec.pads` calls them.
const SIGNS: [(&str, &str); 5] = [
    ("←", "left"),
    ("→", "right"),
    ("↑", "up"),
    ("↓", "down"),
    ("−", "-"),
];

/// The name in `spec.pads` of a key in a hint.
fn key_of(shown: &str) -> String {
    let sign = SIGNS.iter().find(|(sign, _)| *sign == shown);
    sign.map_or_else(|| shown.to_lowercase(), |(_, key)| (*key).to_owned())
}

/// The other way around.
fn sign_of(key: &str) -> &str {
    let sign = SIGNS.iter().find(|(_, name)| *name == key);
    sign.map_or(key, |(sign, _)| sign)
}

/// The pads of the keys in a hint, such as pad 5. The number is the label that is printed on it.
/// A pad without a label is note 40. Two keys with one pad each are pads 1, 2, and otherwise the
/// text names the key, as in ← pad 1. A pad has no shift, so it never does what such a key does.
fn pad_words(pads: &[PadKey], shown: &str) -> String {
    let keys: Vec<&str> = shown.split_whitespace().collect();
    if keys.contains(&"shift") {
        return String::new();
    }
    let mut words = Vec::new();
    // The kind and the name of each key that has one pad.
    let mut singles: Vec<(&str, String)> = Vec::new();
    for shown in &keys {
        let key = key_of(shown);
        let of_key = pads.iter().filter(|pad| pad.key == key);
        let (labeled, plain): (Vec<_>, Vec<_>) = of_key.partition(|pad| !pad.label.is_empty());
        let labels: Vec<_> = labeled.iter().map(|pad| pad.label.clone()).collect();
        let notes: Vec<_> = plain.iter().map(|pad| pad.note.to_string()).collect();
        let found: Vec<_> = [("pad", &labels), ("note", &notes)]
            .into_iter()
            .filter(|(_, names)| !names.is_empty())
            .collect();
        if found.is_empty() {
            continue;
        }
        if let [(kind, names)] = &found[..]
            && let [name] = &names[..]
        {
            singles.push((kind, name.clone()));
        }
        let mut text = found
            .iter()
            .map(|(kind, names)| format!("{kind} {}", names.join(" or ")))
            .collect::<Vec<_>>()
            .join(" or ");
        if keys.len() > 1 {
            text = format!("{shown} {text}");
        }
        words.push(text);
    }
    match &singles[..] {
        [(kind, one), (other_kind, other)] if keys.len() == 2 && kind == other_kind => {
            format!("{kind}s {one}, {other}")
        }
        _ => words.join(", "),
    }
}

/// The pads beside a hint. The usual pads have backspace, which does the same as L on the live
/// view, and the page names only the L.
fn beside(pads: &[PadKey], keys: &str) -> Option<String> {
    let found = text(pad_words(pads, keys));
    let is_l = keys == "l";
    found.or_else(|| text(pad_words(pads, "backspace")).filter(|_| is_l))
}

fn pads_of(recorder: Option<&Recorder>) -> Vec<PadKey> {
    let pads = recorder.and_then(|recorder| recorder.spec.reads_pads());
    pads.map(mapped).unwrap_or_default()
}

/// [`beside`] for all pads of a Recorder.
pub(super) fn pads_beside(recorder: Option<&Recorder>, keys: &str) -> Option<String> {
    beside(&pads_of(recorder), keys)
}

impl Pages {
    /// Names the pad beside each hint and the space bar, and draws all of them. There is none
    /// while no pad works.
    pub(super) fn show_pads(&self, f: &Facts, page: &mut Page) {
        if f.pads_lost {
            return;
        }
        let recorder = f.recorder.as_deref();
        page.pads = self.draw_pads(f, &page.foot);
        if self.field.is_some() {
            // Nobody types with a pad.
            return;
        }
        let pads = pads_of(recorder);
        page.pad = text(pad_words(&pads, "space"));
        self.name_pads(&pads, &mut page.foot);
    }

    fn name_pads(&self, pads: &[PadKey], foot: &mut [Hint]) {
        for hint in foot {
            if hint.keys == "enter" && self.chords.is_some() {
                // The pad opens the songs all the same.
                continue;
            }
            hint.pad = beside(pads, &hint.keys);
        }
    }

    /// The picture of the pads. There is none when no pad with a key has a place in it.
    fn draw_pads(&self, f: &Facts, foot: &[Hint]) -> Option<Pads> {
        let spec = f.recorder.as_ref()?.spec.reads_pads()?;
        let notes = rows_of(spec);
        let (inside, outside): (Vec<_>, Vec<_>) = mapped(spec)
            .into_iter()
            .partition(|pad| notes.iter().flatten().any(|note| *note == pad.note));
        if inside.is_empty() {
            return None;
        }
        let actions = self.actions(f);
        let square = |note: &i64| {
            let pad = inside.iter().find(|pad| pad.note == *note);
            pad.map(|pad| self.square(f, pad, &actions))
                .unwrap_or_default()
        };
        let rows: Vec<Vec<_>> = notes
            .iter()
            .map(|row| row.iter().map(square).collect())
            .collect();
        let has = |key: &str| {
            let mut squares = rows.iter().flatten();
            squares.any(|square| !square.does.is_empty() && square.key == key)
        };
        // Most people go through the patterns one way, so [ is only in the list of all keys
        // while a pad has the other one.
        let is_there =
            |hint: &&Hint| hint.keys == "[ ]" && has("]") || hint.keys.split(' ').all(&has);
        let mut others: Vec<_> = foot
            .iter()
            .filter(|hint| !is_there(hint))
            .cloned()
            .collect();
        if self.field.is_none() {
            self.name_pads(&outside, &mut others);
        }
        Some(Pads { rows, others })
    }

    fn square(&self, f: &Facts, pad: &PadKey, actions: &Actions) -> Square {
        let (key, does) = (&*pad.key, self.pad_word(f, &pad.key, actions));
        let is_open_bar = self.chords.is_some();
        let types = self.field.is_some()
            || is_open_bar && key != "space" && self.bar_word(f, key).is_none();
        let shown = match key {
            _ if types || does.is_empty() => "",
            "backspace" if self.is_live_view() => "l",
            key => sign_of(key),
        };
        Square {
            ends: !does.is_empty() && self.ends_recording(f, key),
            does,
            key: shown.to_owned(),
            label: pad.label.clone(),
        }
    }

    /// What a hit of a pad with this key does now, in the words of its square. It's empty for a
    /// pad that does nothing, and a hit of that one changes nothing ([`Pages::press`]).
    pub(super) fn pad_word(&self, f: &Facts, key: &str, actions: &Actions) -> String {
        if self.field.is_some() {
            // The pad for space closes the field first. Nobody types with the others.
            if key != "space" {
                return String::new();
            }
            let closed = Self {
                field: None,
                ..self.clone()
            };
            return closed.pad_word(f, key, &closed.actions(f));
        }
        if let Some(word) = self.bar_word(f, key) {
            return word.into();
        }
        if let Some(words) = self.part_word(f, key) {
            return words;
        }
        if !actions.contains_key(key) {
            return String::new();
        }
        self.word(f, key).pad
    }

    /// What the key does to a part of the song that plays, and none for a key that has no part
    /// now.
    fn part_word(&self, f: &Facts, key: &str) -> Option<String> {
        let (code, _) = NAMES.iter().find(|(_, name)| *name == key)?;
        let part = self.part_on(f, *code)?;
        let play = f.recorder.as_ref()?.spec.play_along.as_ref();
        let is_out = play.is_some_and(|play| play.without.contains(part));
        Some(if is_out {
            format!("bring {part} back")
        } else {
            format!("take {part} out")
        })
    }

    /// Whether the key ends a session, or a take of a song.
    fn ends_recording(&self, f: &Facts, key: &str) -> bool {
        match &self.song {
            _ if self.help && key == "esc" => false,
            Some(song) => match key {
                "space" => song.is_taking() && self.word(f, key).pad == "stop",
                "esc" => self.saves_room(f),
                _ => false,
            },
            None => key == "space" && self.is_on_live_view() && f.room.active().is_some(),
        }
    }
}

#[cfg(test)]
mod tests;
