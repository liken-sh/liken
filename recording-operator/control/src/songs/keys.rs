//! The keys of a song. Each one changes the song, moves through it, or begins and ends what
//! runs.

use recording::Song;

use super::{LIT_CLICK, LIT_NEW, SongEdit};
use crate::effects::Effect;
use crate::facts::Facts;
use crate::inputs::InputRow;
use crate::keys::KeyPress;
use crate::pages::{Actions, Open, Pages, TWICE_PRESSED, action};
use crate::player::Doing;
use crate::song::{layer_in, length, sounds};
use crate::time::Time;

/// Whether a song has anything to hear. A new song has its click.
fn can_be_heard(song: &Song) -> bool {
    if song.spec.layers.is_empty() {
        return song.spec.click.as_ref().is_some_and(|click| !click.muted);
    }
    length(song) > 0
}

impl Pages {
    /// Has only the keys that help now: few of them in a take, and none that could lose it.
    pub(crate) fn song_actions(&self, f: &Facts, help: bool) -> Actions {
        let mut actions = Actions::new();
        if self.field.is_some() {
            return actions;
        }
        let song = self.opened();
        actions.insert("/", action(|p: &mut Self, _, _| p.toggle_help()));
        if !song.begins.is_never() {
            actions.insert("space", action(|p: &mut Self, f, _| p.press_space(f)));
        } else if song.pending.is_some() {
            actions.insert("space", action(|p: &mut Self, f, _| p.press_space(f)));
            self.sound_actions(f, &mut actions);
        } else if self.is_deaf(f) {
            actions.insert("esc", action(|p: &mut Self, f, _| p.escape(f)));
        } else if song.is_taking() {
            actions.insert("space", action(|p: &mut Self, f, _| p.press_space(f)));
            actions.insert("backspace", action(|p: &mut Self, f, _| p.start_over(f)));
            self.light_actions(&mut actions);
            self.sound_actions(f, &mut actions);
        } else {
            actions.insert("esc", action(|p: &mut Self, f, _| p.escape(f)));
            self.light_actions(&mut actions);
            self.sound_actions(f, &mut actions);
            self.tempo_actions(&mut actions);
            self.place_actions(f, &mut actions);
            self.take_actions(f, &mut actions);
            self.delete_action(&mut actions);
            self.name_layer_action(&mut actions);
            if song.run.is_some() || song.session.is_none() && self.can_record(f) {
                actions.insert("space", action(|p: &mut Self, f, _| p.press_space(f)));
            }
            if song.run.is_some() || f.player.is_some() && can_be_heard(&song.heard_song()) {
                let listen = action(|p: &mut Self, f, _| {
                    let song = p.opened();
                    if song.run.is_some() {
                        p.stop_run(f);
                    } else {
                        p.listen(f, song.place);
                    }
                });
                actions.insert("enter", listen);
            }
        }
        if help {
            actions.insert("esc", action(|p: &mut Self, _, _| p.toggle_help()));
        }
        actions
    }

    /// Whether the player can't play. Then only a take that already runs goes on.
    pub(crate) fn is_deaf(&self, f: &Facts) -> bool {
        let fails = f.player.as_ref().map_or(!f.no_player.is_empty(), |player| {
            player.state == Doing::Failed
        });
        fails && !self.opened().is_taking()
    }

    fn press_space(&mut self, f: &Facts) {
        if f.now < self.deaf_until {
            return;
        }
        self.deaf_until = f.now + TWICE_PRESSED;
        let song = self.opened_mut();
        if !song.begins.is_never() {
            song.begins = Time::NEVER;
        } else if song.pending.is_some() {
            self.cancel();
        } else if song.run.is_some() {
            self.stop_run(f);
        } else {
            self.record(f, "");
        }
    }

    /// Stops saving the room first, and closes the song after that.
    fn escape(&mut self, f: &Facts) {
        if self.opened().run.is_some() {
            self.stop_run(f);
        }
        let shown = f.room.shown.as_ref().map(|shown| &shown.metadata);
        if let Some(held) = shown.filter(|_| self.saves_room(f)) {
            self.ended.clone_from(&held.uid);
            self.opened_mut().asked = Time::NEVER;
            self.request(Effect::StopRecording {
                name: held.name.clone(),
                uid: held.uid.clone(),
            });
            return;
        }
        let song = self.opened();
        if shown.map_or(!song.asked.is_never(), |shown| {
            shown.name != song.asked_name
        }) {
            self.unwanted = song.asked_name.clone();
        }
        self.close_song(f);
    }

    /// Leaves the song. What isn't written yet still will be.
    pub(crate) fn close_song(&mut self, f: &Facts) {
        if self.opened().run.is_some() {
            self.stop_run(f);
        }
        self.request(Effect::UnloadPlayer);
        self.leaving
            .extend(self.song.take().filter(|song| song.session.is_none()));
        self.open = Open::LiveView;
    }

    /// Whether the room is being saved for this song, and nobody ended that.
    pub(crate) fn saves_room(&self, f: &Facts) -> bool {
        f.room
            .keeps_for(&self.opened().name)
            .is_some_and(|held| held.metadata.uid != self.ended)
    }

    /// Moves the lit row through the click, the layers, and the row of a new take.
    fn light_actions(&self, actions: &mut Actions) {
        let song = self.opened();
        let mut rows = vec![LIT_CLICK.to_owned()];
        rows.extend(song.shown_layers().into_iter().map(|layer| layer.id));
        if song.take_now().is_some_and(|run| run.fresh) {
            rows.push(LIT_NEW.into());
        }
        if rows.len() < 2 {
            return;
        }
        // A layer that somebody just deleted has its row until this key.
        let at = rows.iter().position(|row| *row == song.lit).unwrap_or(0);
        for (key, next) in [
            ("up", at.saturating_sub(1)),
            ("down", (at + 1).min(rows.len() - 1)),
        ] {
            let next = rows[next].clone();
            let light = action(move |p: &mut Self, _, _| {
                let song = p.opened_mut();
                if !layer_in(&song.view(), &next).is_some_and(|held| held.deleted) {
                    song.lit = next;
                }
            });
            actions.insert(key, light);
        }
    }

    /// The input that somebody plays into a new layer.
    pub(super) fn new_row<'a>(&self, f: &'a Facts) -> Vec<&'a InputRow> {
        let names = match self.opened().playing() {
            Some(run) => run.played(f, run.inside).0,
            None => vec![self.heard.clone()],
        };
        names.iter().filter_map(|name| f.row(name)).collect()
    }

    /// The mutes, the solos, and the click. The row of a new layer has no sound yet that could
    /// be muted, so its mute is the one of its input on the mixer.
    fn sound_actions(&self, f: &Facts, actions: &mut Actions) {
        let opened = self.opened();
        let song = opened.heard_song();
        let shown = opened.shown_layers();
        if !self.digits(f).is_empty() {
            let mute = action(move |p: &mut Self, f: &Facts, k: &KeyPress| {
                if let Some(layer) = shown.into_iter().nth(k.row()) {
                    p.opened_mut().edit(
                        f,
                        SongEdit::Mute {
                            layer: layer.id,
                            muted: !layer.muted,
                        },
                    );
                }
            });
            actions.insert("digit", mute);
        }
        let clicks = song.spec.click.is_some() || opened.playing().is_none();
        if clicks {
            actions.insert("c", action(Self::press_click));
        }
        if opened.lit == LIT_CLICK && clicks {
            actions.insert("m", action(Self::press_click));
        } else if opened.lit == LIT_NEW {
            let rows: Vec<InputRow> = self.new_row(f).into_iter().cloned().collect();
            if !rows.is_empty() && rows.iter().all(InputRow::is_mutable) {
                let mute = action(move |p: &mut Self, f, _| {
                    for row in &rows {
                        p.mute_row(f, row);
                    }
                });
                actions.insert("m", mute);
            }
            actions.insert("s", action(|p: &mut Self, _, _| p.solo_new_layer()));
        } else if let Some(lit) = layer_in(&song, &opened.lit).filter(|lit| sounds(&song, lit)) {
            let (layer, muted, soloed) = (lit.id.clone(), !lit.muted, !lit.soloed);
            let mute = SongEdit::Mute {
                layer: layer.clone(),
                muted,
            };
            actions.insert(
                "m",
                action(move |p: &mut Self, f, _| p.opened_mut().edit(f, mute)),
            );
            let solo = action(move |p: &mut Self, f, _| {
                let song = p.opened_mut();
                if !(soloed && song.joined.remove(&layer)) {
                    song.edit(f, SongEdit::Solo { layer, soloed });
                }
            });
            actions.insert("s", solo);
        }
    }

    fn solo_new_layer(&mut self) {
        let song = self.opened_mut();
        let run = song
            .pending
            .as_mut()
            .or(song.run.as_mut().filter(|run| run.take));
        if let Some(run) = run
            && !song.joined.remove(&run.layer)
        {
            run.soloed = !run.soloed;
        }
    }
}
