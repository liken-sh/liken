//! The words about the keys of a song: the line at the foot, and the whole list.

use recording::Song;
use screen_contract::Page;

use super::click::bars_words;
use super::places::next_section_name;
use super::rows::meter_words;
use super::{LIT_CLICK, LIT_NEW};
use crate::facts::Facts;
use crate::live_view::digit_caps;
use crate::numbers::written;
use crate::pages::{Actions, KeyWords, Pages, hint, words};
use crate::song::{bars, layer_in};

impl Pages {
    /// Has the keys that help most now. Every key has one place at the foot, so two keys with
    /// the same place never come together.
    pub(super) fn song_foot(&self, f: &Facts, page: &mut Page, song: &Song, actions: &Actions) {
        let opened = self.opened();
        let works = |key: &str| actions.contains_key(key);
        let listens = if opened.run.is_some() {
            "stop"
        } else {
            "listen"
        };
        let leaves = if self.saves_room(f) {
            "stop saving"
        } else {
            "close"
        };
        let click = song.spec.click.as_ref();
        if opened.playing().is_some() {
            hint(page, works("backspace"), "backspace", "start over");
            hint(page, works("m"), "m", "mute");
            hint(page, works("s"), "s", "solo");
            hint(page, works("c") && opened.lit != LIT_CLICK, "c", "click");
        } else if !works("-") {
            hint(page, works("esc"), "esc", leaves);
        } else if opened.lit == LIT_CLICK {
            hint(page, works("enter"), "enter", listens);
            hint(page, true, "− =", "tempo");
            hint(page, true, "b", "tap");
            if let Some(click) = click {
                match song.spec.grid.as_ref().filter(|_| works("g")) {
                    Some(grid) => hint(
                        page,
                        true,
                        "g",
                        &format!("back to {}", written(grid.beats_per_minute)),
                    ),
                    None => hint(page, true, "r", &meter_words(click)),
                }
                hint(
                    page,
                    true,
                    "k",
                    &format!("count-in: {}", bars_words(click.count_in_bars)),
                );
            } else {
                hint(page, true, "esc", leaves);
            }
        } else {
            hint(page, works("enter"), "enter", listens);
            hint(page, opened.has_removed(), "delete", "bring it back");
            if let Some(lit) = layer_in(song, &opened.lit) {
                hint(
                    page,
                    works("backspace"),
                    "backspace",
                    &format!("new take: {}", lit.name),
                );
            }
            hint(page, works("left"), "← →", "move");
            match opened.section_here(song) {
                Some(here) if here.name.is_empty() => hint(page, true, "f", "name the section"),
                Some(here) => hint(
                    page,
                    next_section_name(&here.name).is_some(),
                    "f",
                    "other name",
                ),
                None => hint(page, works("f"), "f", "section"),
            }
            hint(page, true, "esc", leaves);
        }
        hint(page, true, "/", "keys");
    }

    /// Says what each key does now.
    pub(super) fn song_help(&self, f: &Facts, song: &Song) -> Vec<KeyWords> {
        let opened = self.opened();
        let (step, section) = match bars(song) {
            Some(_) => ("a bar", "put a section at the nearest bar"),
            None => ("1 s", "put a section here"),
        };
        let (mut again, mut plays) = ("new take of the selected layer", "listen");
        if let Some(run) = &opened.run {
            (again, plays) = match (run.take, run.inside) {
                (true, true) => ("keep this take and start over", plays),
                (true, false) => ("start over", plays),
                _ => (again, "stop"),
            };
        }
        let (mute, solo) = match &*opened.lit {
            LIT_CLICK => ("mute the click, or hear it", "solo the selected layer"),
            LIT_NEW => ("mute its input at the mixer", "solo the new layer"),
            _ => (
                "mute the selected layer, or hear it",
                "solo the selected layer",
            ),
        };
        let mut list = vec![
            words("space", "space", self.space_words(song)),
            words("backspace", "backspace", again),
            words("enter", "enter", plays),
            words("left", "← →", format!("move by {step}, hold to go faster")),
            words("left", "shift ← →", "to the section before or after"),
            words("home", "home", "to the start"),
        ];
        if let Some(here) = opened.section_here(song) {
            if next_section_name(&here.name).is_some() {
                // A name from kubectl stays, so the key alone does nothing there.
                list.push(words("f", "f", "the next name for the section"));
            }
            list.push(words("f", "shift f", "remove the section"));
        } else {
            list.push(words("f", "f", section));
        }
        list.extend([
            words("up", "↑ ↓", "select another row"),
            words("c", "c", "mute the click, or hear it"),
            words("b", "b", "tap the tempo"),
            words("-", "− =", "the tempo. With shift, by 10"),
            words("r", "r", "beats of a bar: 4/4, 3/4, 6/8, 2/4"),
            words("k", "k", "count-in: 1 bar, 2 bars or off"),
            words("g", "g", "back to the tempo of the layers"),
            words(
                "digit",
                digit_caps(&self.digits(f)),
                "mute that layer, or hear it",
            ),
            words("m", "m", mute),
            words("s", "s", solo),
            words("n", "n", "name the selected layer"),
            words(
                "delete",
                "delete",
                if opened.has_removed() {
                    "bring the deleted layer back"
                } else {
                    "delete the selected layer"
                },
            ),
            words("t", "t", "its next take"),
            words("x", "x", "throw its take away, or bring it back"),
            words("i", "i", "its other input"),
            words(
                "esc",
                "esc",
                if self.saves_room(f) {
                    "stop saving the room"
                } else {
                    "close the song"
                },
            ),
        ]);
        list
    }
}
