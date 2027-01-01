//! The part of the loop that is about the pages. It hands them what is new and the keys, and
//! carries out what they decide. Nothing here waits for a request.

use super::Control;
use crate::effects::Effect;
use crate::keys::KeyPress;
use crate::room::song_room::Wanted;
use crate::time::Time;

impl Control {
    /// Hands the pages what is new, and the key that somebody pressed.
    pub(super) fn turn_pages(&mut self, key: Option<&KeyPress>) {
        let now = self.now.now();
        self.hear_mutes(now);
        self.hear_layers(now);
        let facts = self.facts(now);
        self.room.hear(&facts, &mut self.pages);
        if let Some(key) = key {
            // A person has to see that the key works, also on a dark screen.
            self.shown.darkness.light_up();
            let facts = self.facts(now);
            let effects = self.pages.press(&facts, key);
            self.carry_out(effects);
        }
        let facts = self.facts(now);
        let is_reachable = self.session.is_reachable;
        self.room.go_on(&facts, &mut self.pages, is_reachable);
        let facts = self.facts(now);
        let effects = self.pages.tick(&facts);
        self.carry_out(effects);
        if self.layers.in_use().is_none()
            && let Some(known) = &mut self.layers.known
        {
            known.inputs.clear();
        }

        self.send_writes(now);
        let facts = self.facts(now);
        let (codes, field) = (self.pages.keys(&facts), self.pages.next_field(&facts));
        self.keys.want(&self.pages.id(), codes, field);
        let dues = [
            self.pages.due(&facts),
            facts.clock.heard().next_beat(now),
            self.pages.clock.due(now),
            self.pages.saving.due(now),
            self.pages.end_due(&facts),
            self.clock.writes.due(now),
        ];
        let next = dues.into_iter().flatten().min();
        self.next_turn = next.map(|left| self.now.until(now + left));
        self.find_sounds();
    }

    /// Takes the keys that still wait when `control` ends. Only the space bar of the live view
    /// counts then, because it can be the end of a session. The [`Presser`] starts none any
    /// more.
    ///
    /// [`Presser`]: crate::room::press::Presser
    pub(super) fn press_last(&mut self) {
        while let Some(key) = self.keys.next() {
            let facts = self.facts(self.now.now());
            let effects = self.pages.press(&facts, &key);
            let is_space = |effect: &Effect| matches!(effect, Effect::PressRoom);
            if effects.iter().any(is_space) {
                self.press();
            }
        }
    }

    fn hear_mutes(&mut self, now: Time) {
        let faults = self.mixers.mutes.as_ref().map(|mutes| mutes.take());
        for fault in faults.into_iter().flatten() {
            let facts = self.facts(now);
            self.pages.complain(&facts, fault.message);
        }
    }

    /// Does what the pages decided, in that order. The player gets a load before the run that
    /// needs it.
    pub(super) fn carry_out(&mut self, effects: Vec<Effect>) {
        for effect in effects {
            let kit = self.layers.kit.as_ref();
            match effect {
                Effect::PressRoom => self.press(),
                Effect::FlipPart { name } => self.flip_part(name),
                Effect::MuteInputs {
                    mixer,
                    inputs,
                    muted,
                } => {
                    if let Some(mutes) = &self.mixers.mutes {
                        mutes.press(&mixer, &inputs, muted);
                    }
                }
                Effect::WriteClock { fields, quiet } => self.write_clock(fields, quiet),
                Effect::WriteSequencer { name, uid, fields } => {
                    self.write_sequencer(&name, &uid, fields);
                }
                Effect::StartRecording { name, song, until } => {
                    self.room.want(Wanted { name, song, until });
                }
                Effect::StopRecording { name, uid } => self.room.stop(name, uid),
                Effect::WriteSong(wanted) => {
                    if let Some(kit) = kit {
                        kit.songs.write(wanted);
                    }
                }
                Effect::Load(song) => {
                    if let Some(kit) = kit {
                        kit.player.load(&song);
                    }
                }
                Effect::Mix(mix) => {
                    if let Some(kit) = kit {
                        kit.player.mix(&mix);
                    }
                }
                Effect::Command(command) => {
                    if let Some(kit) = kit {
                        kit.player.play(command);
                    }
                }
                Effect::UnloadPlayer => {
                    if let Some(kit) = kit {
                        kit.player.unload();
                    }
                }
            }
        }
    }
}
