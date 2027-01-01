//! The field in which somebody types a name of a song, a session, or a layer. No field opens
//! while anything runs or waits, so the space bar can type in it. It never outlives the person
//! who typed: nothing is saved unless they press enter.
//!
//! Somebody can type a password by mistake. So the kernel sends the characters only while a
//! field is open, and nothing that was typed goes into a log.

use recording::{Layer, Song};
use screen_contract::{Header, Page, Row};

use super::{SongEdit, layer_name, named_after};
use crate::facts::Facts;
use crate::keys::{BACKSPACE, ENTER, ESC, KeyPress, N, NextField, that_type};
use crate::pages::{Actions, Open, Pages, STILL_TYPING, action, hint};
use crate::song::{layer_in, take_in};
use crate::time::{Span, Time};

/// The limit of `layers[].name` in the CRD.
const LONGEST_NAME: usize = 63;

/// How long a field stays open without a key.
const NOBODY_TYPES: Span = Span::seconds(30);

/// An open field.
#[derive(Clone, Debug, Default)]
pub struct NameField {
    /// The layer in an open song, and otherwise the uid of a song or of a session in the list.
    pub(crate) row: String,
    text: String,
    /// When somebody pressed the last key, and which keyboard it was ([`Facts::keyboard`]).
    used: Time,
    keyboard: i64,
}

impl NameField {
    /// The time until the field closes by itself.
    pub(crate) fn due(&self, now: Time) -> Span {
        self.used + NOBODY_TYPES - now
    }

    /// Puts the keys of the field at the foot, and says what the space bar does, because it
    /// records on every other page.
    pub(super) fn draw_page(&self, page: &mut Page) {
        page.header = Some(self.header());
        page.foot.clear();
        hint(page, true, "enter", "save");
        hint(page, !self.text.is_empty(), "backspace", "erase");
        hint(page, true, "esc", "cancel");
    }

    fn header(&self) -> Header {
        Header {
            state: "Naming".into(),
            fact: Some("The space bar types. It doesn't record".into()),
            ..Header::default()
        }
    }
}

impl Pages {
    pub(super) fn open_field(&mut self, f: &Facts, row: String, text: String) {
        self.field = Some(NameField {
            row,
            text,
            used: f.now,
            keyboard: f.keyboard,
        });
    }

    /// Returns the field that N opens now.
    pub(crate) fn next_name(&self, f: &Facts) -> Option<NextField> {
        if self.field.is_some() || !self.actions(f).contains_key("n") {
            return None;
        }
        let page = match &self.song {
            Some(song) => self.field_id(&song.lit),
            None => {
                let list = self.choices(f);
                self.field_id(&list[self.chosen(&list)].uid)
            }
        };
        Some(NextField {
            by: &[N],
            page,
            keys: that_type(),
        })
    }

    /// Does what a key does in the field.
    pub(crate) fn type_key(&mut self, f: &Facts, k: &KeyPress) {
        let Some(field) = &mut self.field else {
            return;
        };
        field.used = f.now;
        match k.code {
            ENTER => {
                let NameField { row, text, .. } = std::mem::take(field);
                self.field = None;
                self.save_name(f, &row, text.trim());
            }
            ESC => self.field = None,
            BACKSPACE => {
                field.text.pop();
            }
            _ => field.text.extend(
                k.letter()
                    .filter(|_| field.text.chars().count() < LONGEST_NAME),
            ),
        }
    }

    /// Gives a row its new name. Without one, the row gets back the one that it has by itself.
    fn save_name(&mut self, f: &Facts, row: &str, name: &str) {
        if let Some(opened) = &mut self.song {
            let song = opened.view();
            let Some(layer) = layer_in(&song, row) else {
                return;
            };
            let name = if name.is_empty() {
                automatic_name(f, &song, layer)
            } else {
                name.to_owned()
            };
            if !name.is_empty() && name != layer.name {
                opened.edit(
                    f,
                    SongEdit::NameLayer {
                        layer: row.to_owned(),
                        name,
                    },
                );
            }
            return;
        }
        let Some(chosen) = self.choices(f).into_iter().find(|choice| choice.uid == row) else {
            return;
        };
        let title = SongEdit::Title(name.to_owned());
        if let Some(song) = chosen.song {
            if song.spec.title != name {
                // The song stays closed, so this is a change that a closed song still has.
                let mut held = self.take_up(f, song);
                held.edit(f, title);
                self.leaving.push(held);
            }
        } else if let Some(session) = chosen.session.filter(|_| !name.is_empty()) {
            self.open_session(f, &session);
            self.opened_mut().edit(f, title);
        }
    }

    /// Closes the field when nobody types any more, or when its keyboard or its row is gone.
    pub(crate) fn check_field(&mut self, f: &Facts) {
        let Some(field) = &self.field else {
            return;
        };
        let why = if f.keyboard_lost {
            // The page says that it is gone.
            ""
        } else if f.keyboard != field.keyboard {
            "Name not saved: the keyboard was disconnected"
        } else if !self.has_row(f, &field.row) {
            "Name not saved: the page changed"
        } else if f.now - field.used >= NOBODY_TYPES {
            "Name not saved: nothing was typed for 30 seconds"
        } else {
            return;
        };
        self.drop_field(f, why);
    }

    pub(crate) fn drop_field(&mut self, f: &Facts, why: &str) {
        self.field = None;
        self.numb_until = f.now + STILL_TYPING;
        self.pad_closed = false;
        if !why.is_empty() {
            self.complain(f, why);
        }
    }

    fn has_row(&self, f: &Facts, row: &str) -> bool {
        match &self.song {
            Some(song) => {
                song.run.is_none()
                    && song.pending.is_none()
                    && layer_in(&song.heard_song(), row).is_some()
            }
            None => {
                self.open == Open::Songs && self.choices(f).iter().any(|choice| choice.uid == row)
            }
        }
    }

    /// Opens the field for the lit layer. A name from its input isn't worth correcting, so the
    /// field is empty then.
    pub(super) fn name_layer_action(&self, actions: &mut Actions) {
        let opened = self.opened();
        if opened.run.is_some() {
            return;
        }
        let song = opened.heard_song();
        let Some(lit) = layer_in(&song, &opened.lit) else {
            return;
        };
        let (id, name) = (lit.id.clone(), lit.name.clone());
        let inputs = take_in(&song, &lit.take).map(|take| take.inputs.clone());
        let open = action(move |p: &mut Self, f: &Facts, _| {
            let is_automatic =
                inputs.is_some_and(|inputs| named_after(&name, &f.input_of(&inputs)));
            p.open_field(f, id, if is_automatic { String::new() } else { name });
        });
        actions.insert("n", open);
    }

    /// Shows the field in the row of its name.
    pub(super) fn draw_typing(&self, row: &mut Row, id: &str) {
        let Some(field) = self.field.as_ref().filter(|field| field.row == id) else {
            return;
        };
        if field.text != row.name {
            row.print.insert(0, format!("now {}", row.name));
        }
        row.name.clone_from(&field.text);
        (row.typing, row.lit) = (true, true);
        row.caps.clear();
    }
}

/// The name that a layer gets from its input.
fn automatic_name(f: &Facts, song: &Song, layer: &Layer) -> String {
    take_in(song, &layer.take)
        .map(|take| layer_name(song, &f.input_of(&take.inputs), &layer.id))
        .unwrap_or_default()
}
