//! What the pages know now.

use std::sync::atomic::Ordering;

use screen_contract::State;

use super::Control;
use super::layers::sounds_of;
use crate::facts::{Facts, Level, RoomState, SavedFiles, SavedRoom};
use crate::inputs::InputRow;
use crate::player::FilesClock;
use crate::room::hearing::{LEVELS_CONTACT, RecorderState};
use crate::room::picture::draw;
use crate::time::Time;

impl From<&RecorderState> for SavedFiles {
    fn from(said: &RecorderState) -> Self {
        Self {
            capturing: said.capturing,
            sample_rate: said.sample_rate,
            frames: said.frames,
            clock: said.clock.map(|clock| FilesClock {
                id: clock.id,
                cookie: clock.cookie,
                position: clock.position,
                nanoseconds: clock.nanoseconds,
                frame: clock.frame,
            }),
        }
    }
}

impl Control {
    /// Collects what is true now.
    pub(super) fn facts(&mut self, now: Time) -> Facts {
        let moment = self.moment(now);
        let session = &self.session;
        let heard = &session.heard;
        let room = SavedRoom {
            state: match draw(&session.sight, heard, &moment).state {
                State::Starting => RoomState::Starting,
                State::Recording => RoomState::Recording,
                _ => RoomState::Other,
            },
            blocked: session.recorder.is_none() || !session.sight.blocked.is_empty(),
            shown: session.shown.clone(),
            saved: heard.current(now).map(SavedFiles::from),
        };
        let clock = self.clock_now(now);
        let mut facts = Facts {
            now,
            began: self.now.began(),
            recorder: self.session.recorder.clone(),
            parts: self.parts_by_key(),
            keyboard_lost: moment.keyboard_lost,
            keyboard: self.keyboard.found.load(Ordering::Relaxed),
            pressing: self.session.is_pressing(now),
            pads_lost: moment.pads_lost,
            dark: self.shown.is_dark,
            song: self.mixers.song_wished(),
            splits: self.splitter.splits(),
            clock,
            played: self.live.keys_now(now),
            chords: self.chords_now(now),
            room,
            ..self.layers.known.clone().unwrap_or_else(|| Facts {
                no_songs: true,
                ..Facts::default()
            })
        };
        let Some(kit) = self.layers.in_use() else {
            return facts;
        };
        if let Some(saved) = facts.room.saved.filter(|saved| saved.sample_rate > 0) {
            facts.sample_rate = saved.sample_rate;
        }
        self.mixers.wish_rows(&mut facts.inputs);
        self.mixers.wish_playback(&mut facts.layers_at);
        (facts.levels, facts.levels_at) = self.levels_of(&facts.inputs, now);
        facts.pitches = self.tuner.pitches(now);
        facts.player = kit.heard.state.clone().filter(|_| kit.heard.connected);
        facts.player_at = kit.heard.heard_at;
        facts.no_player = self.no_player(kit, now);
        if let Some(song) = &self.pages.song {
            facts.unwritten = kit.songs.trouble(&song.name);
            facts.hearing = kit.chords.hearing(&song.name);
            if let Some(session) = &song.session {
                let uid = &session.metadata.uid;
                match kit.sounds.take(uid) {
                    Ok(found) => {
                        facts.sounds = sounds_of(uid, &found);
                        facts.sound_delay = found.delay;
                    }
                    Err(why) => facts.no_sounds = why,
                }
            }
        }
        facts
    }

    /// Returns the newest levels of the recorder, and those of the mixer when nobody records.
    fn levels_of(&self, rows: &[InputRow], now: Time) -> (Vec<Level>, Time) {
        let session = &self.session;
        if now - session.levels_at <= LEVELS_CONTACT {
            return (session.levels.clone(), session.levels_at);
        }
        let live = &self.live;
        let names = rows.iter().flat_map(InputRow::names);
        let level = |name: String| {
            let peak = live.meters.peak_of(&live.view, &name, now)?;
            Some(Level { name, peak })
        };
        (names.filter_map(level).collect(), live.meters.heard_at())
    }
}
