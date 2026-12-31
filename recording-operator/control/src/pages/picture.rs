//! The page as the screen gets it (`screen/README.md`, The page and its keys).

use screen_contract::{Hint, Page, PageName};

use super::pads::pad_words;
use super::{Actions, Open, Pages};
use crate::facts::Facts;
use crate::take::LOST_PATIENCE;

pub(crate) fn empty_page(name: PageName) -> Page {
    Page {
        name,
        header: None,
        taking: false,
        rows: Vec::new(),
        chart: None,
        count: None,
        tempo: None,
        clock: None,
        r#loop: None,
        pad: None,
        foot: Vec::new(),
        help: None,
    }
}

/// A text that is absent when it's empty.
pub(crate) fn text(text: String) -> Option<String> {
    Some(text).filter(|text| !text.is_empty())
}

/// Adds a hint to the foot for a key that works.
pub(crate) fn hint(page: &mut Page, works: bool, keys: &str, does: &str) {
    if works {
        page.foot.push(Hint {
            keys: keys.into(),
            does: does.into(),
            pad: None,
        });
    }
}

/// What the help says about a key.
pub(crate) struct KeyWords {
    /// Its name in [`Actions`], or empty for one that isn't there.
    key: &'static str,
    /// What the help prints.
    shown: String,
    does: String,
}

pub(crate) fn words(
    key: &'static str,
    shown: impl Into<String>,
    does: impl Into<String>,
) -> KeyWords {
    KeyWords {
        key,
        shown: shown.into(),
        does: does.into(),
    }
}

/// Puts the list of the keys that work now in the place of the rows.
pub(crate) fn explain(page: &mut Page, f: &Facts, actions: &Actions, list: &[KeyWords]) {
    let works = |words: &&KeyWords| words.key.is_empty() || actions.contains_key(words.key);
    let draw = |words: &KeyWords| Hint {
        keys: words.shown.clone(),
        does: words.does.clone(),
        pad: text(pad_words(f.recorder.as_deref(), &words.shown)),
    };
    page.help = Some(list.iter().filter(works).map(draw).collect());
    page.foot.clear();
    hint(page, true, "esc", "close");
    hint(page, true, "/", "close");
}

impl Pages {
    /// Returns the page, and the message for the foot. An empty message leaves the one of the
    /// room. There is no page when no key but the space bar does anything and nobody finds
    /// chords.
    pub fn draw(&mut self, f: &Facts) -> (Option<Page>, String) {
        let message = self.message(f);
        let mut page = if self.song.is_some() {
            Some(self.draw_song(f))
        } else if self.open == Open::Songs {
            Some(self.draw_songs(f))
        } else {
            self.draw_main(f)
        };
        if let Some(page) = page.as_mut().filter(|_| self.field.is_none()) {
            // Nobody types with a pad.
            self.show_pads(f, page);
        }
        (page, message)
    }

    fn message(&self, f: &Facts) -> String {
        let complaint = if self.complains(f.now) {
            &self.complaint
        } else {
            &f.unwritten
        };
        let Some(song) = &self.song else {
            return complaint.clone();
        };
        if self.is_deaf(f) {
            return format!("You can't hear the layers. {}", why_deaf(f));
        }
        let alone = song.take_now().filter(|run| run.alone);
        if alone.is_some_and(|run| f.player.is_some() || f.now - run.said >= LOST_PATIENCE) {
            return format!(
                "Still recording, but you can't hear the layers. {}",
                why_deaf(f)
            );
        }
        if !complaint.is_empty() {
            return complaint.clone();
        }
        if song.session.is_some() && !f.no_sounds.is_empty() {
            return f.no_sounds.clone();
        }
        if song.silent && song.fresh && !song.base.spec.title.is_empty() {
            return "Nothing was heard in this session. Its name is saved with your next take"
                .into();
        }
        String::new()
    }
}

fn why_deaf(f: &Facts) -> &str {
    match &f.player {
        Some(player) if !player.message.is_empty() => &player.message,
        _ if !f.no_player.is_empty() => &f.no_player,
        _ => "The player isn't responding",
    }
}
