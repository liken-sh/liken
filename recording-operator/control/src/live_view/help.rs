use screen_contract::Page;

use super::digit_caps;
use crate::facts::Facts;
use crate::keys::LETTERS;
use crate::pages::{Actions, KeyWords, Pages, Word, hint, words};

impl Facts {
    /// What the hints call a row.
    fn row_word(&self) -> &'static str {
        if self.clock.sequencers.is_empty() {
            "input"
        } else {
            "row"
        }
    }
}

impl Pages {
    pub(super) fn main_foot(&self, f: &Facts, page: &mut Page, actions: &Actions) {
        let works = |key: &str| actions.contains_key(key);
        let word = |key: &str| self.main_word(f, key).foot;
        if works("b") {
            hint(page, true, "− =", "tempo");
            hint(page, true, "b", &word("b"));
            hint(page, true, "r", &word("r"));
        } else {
            hint(page, works("up"), "↑ ↓", f.row_word());
            // While the clock runs, only the list of all keys has room for it.
            hint(page, works("l") && self.can_teach(f), "l", &word("l"));
            hint(page, works("m"), "m", &word("m"));
        }
        hint(page, works("s"), "s", &word("s"));
        self.clock_foot(f, page, actions);
    }

    /// What the keys of the live view do now.
    pub(crate) fn main_word(&self, f: &Facts, key: &str) -> Word {
        match key {
            "space" if f.room.active().is_some() => "stop".into(),
            "space" => "record".into(),
            "enter" => "songs".into(),
            "up" => "row above".into(),
            "down" => "row below".into(),
            "m" | "digit" => "mute".into(),
            "s" => f.song.other_way().into(),
            "/" => "keys".into(),
            _ => self.clock_word(f, key),
        }
    }

    pub(super) fn main_help(&self, f: &Facts) -> Vec<KeyWords> {
        let row = f.row_word();
        let mut list = vec![
            words(
                "space",
                "space",
                if f.room.active().is_some() {
                    "stop"
                } else {
                    "record the room"
                },
            ),
            words("enter", "enter", "your songs and sessions"),
            words("up", "↑ ↓", format!("select another {row}")),
            words(
                "digit",
                digit_caps(&self.digits(f)),
                format!("mute that {row}, or hear it"),
            ),
            words("m", "m", format!("mute the selected {row}, or hear it")),
            words("s", "s", "hear the phone at once, or without its parts"),
        ];
        list.extend(self.clock_help(f));
        let parts = self.parts_on(f);
        let letters = LETTERS.iter().filter(|(_, code)| parts.contains_key(code));
        let letters: Vec<_> = letters
            .map(|(letter, _)| letter.to_uppercase().to_string())
            .collect();
        if !letters.is_empty() {
            list.push(words(
                "",
                letters.join(" "),
                "a part of the song that plays",
            ));
        }
        list
    }
}

#[cfg(test)]
mod tests {
    use recording::{Clock, Loop};

    use super::*;
    use crate::clock::CONDUCTOR_UNREACHABLE;
    use crate::keys::{J, KeyPress};

    /// Nobody sees the bars of this clock, so it waits for the end of the last one.
    #[test]
    fn the_foot_does_not_offer_a_loop_while_the_clock_stops() {
        let mut f = Facts::default();
        f.clock.ready.reason = CONDUCTOR_UNREACHABLE.into();
        f.clock.wanted = Some(Clock {
            start_at: "2026-12-28T20:01:00Z".into(),
            chord_loop: Some(Loop {
                bars: vec!["Am".into()],
                ..Loop::default()
            }),
            ..Clock::default()
        });
        let mut pages = Pages::default();
        let offers = |pages: &mut Pages| {
            let page = pages.draw(&f).0.unwrap();
            page.foot.iter().any(|hint| hint.keys == "l")
        };
        assert!(offers(&mut pages));
        let press = KeyPress {
            code: J,
            page: pages.id(),
            ..KeyPress::default()
        };
        pages.press(&f, &press);
        assert!(!offers(&mut pages));
    }
}
