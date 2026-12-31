//! A take, from the key to its end.

use recording::{Layer, Song, TakeRecording};

use super::ears::PLAYED_RISE;
use super::run::{PlayedNote, Run};
use crate::effects::Effect;
use crate::facts::{Facts, Level};
use crate::numbers::{frames_in, real};
use crate::pages::{ENDED_ALONE, Pages};
use crate::player::{Command, Do, Doing, Rates};
use crate::session;
use crate::song::{count_in, layer_in, pieces, take_in};
use crate::songs::{LIT_NEW, OpenedSong, last_number, layer_ids, layers_of_takes, new_id};
use crate::time::{Span, Time};

/// How long a take waits for the recorder. After that it would start when nobody expects it.
const TAKE_EXPIRES: Span = Span::seconds(20);

/// How long nobody has to play after the end of the song before a take ends by itself.
const ENDS_ALONE: Span = Span::seconds(4);

/// How far two notes can be from each other in time and still be the same one.
const NOTE_APART: Span = Span::millis(150);

impl Pages {
    /// Begins a take of a layer from the place, or one of a new layer without an id.
    pub(crate) fn record(&mut self, f: &Facts, layer: &str) {
        self.attempt(f, layer, None);
    }

    /// Is [`Self::record`]. `lit` has the row that was lit before an attempt that somebody starts
    /// over.
    fn attempt(&mut self, f: &Facts, layer: &str, lit: Option<String>) {
        if !self.can_record(f) {
            return;
        }
        if self.opened().session.is_some() {
            self.opened_mut().begins = f.now;
            return;
        }
        let id = format!("r{}", self.number(f));
        let heard = self.heard.clone();
        let opened = self.opened_mut();
        let song = opened.heard_song();
        let mut run = Run {
            take: true,
            id,
            at: opened.place,
            sent: f.now,
            layer: layer.to_owned(),
            lit: lit.unwrap_or_else(|| opened.lit.clone()),
            number: 1,
            first: song.spec.layers.is_empty(),
            ..Run::default()
        };
        if let Some(held) = layer_in(&song, layer) {
            run.before.clone_from(&held.take);
            run.number = last_number(&song, layer) + 1;
            run.chosen = opened.chosen.contains(layer);
            if let Some(take) = take_in(&song, &held.take) {
                run.inputs.clone_from(&take.inputs);
                run.rows = f.rows_of_tracks(&take.inputs);
            }
            run.base = opened.base_of(&song, held, run.at);
            layer.clone_into(&mut opened.lit);
        } else {
            let view = opened.view();
            run.fresh = true;
            run.layer = new_id(
                'l',
                layer_ids(&view.spec).chain(layers_of_takes(&song.spec)),
            );
            run.rows = Some(heard)
                .filter(|heard| !heard.is_empty())
                .into_iter()
                .collect();
            LIT_NEW.clone_into(&mut opened.lit);
        }
        let others = song
            .spec
            .layers
            .iter()
            .filter(|other| other.id != run.layer);
        run.over = others
            .flat_map(|other| pieces(&song, other))
            .map(|piece| piece.end)
            .max()
            .unwrap_or(0)
            .max(0);
        opened.run = None;
        if self.can_begin(f) {
            self.begin(f, run);
            return;
        }
        let saves = self.saves_room(f);
        let opened = self.opened_mut();
        opened.pending = Some(run);
        if !saves && f.now - opened.asked >= TAKE_EXPIRES {
            let name = f
                .recorder
                .as_ref()
                .map(|recorder| session::name_of(recorder, f.now))
                .unwrap_or_default();
            opened.asked = f.now;
            opened.asked_name.clone_from(&name);
            let song = opened.name.clone();
            self.request(Effect::StartRecording {
                name,
                song,
                until: f.now + TAKE_EXPIRES,
            });
        }
    }

    /// Begins the take that somebody asked for on the list, as soon as the layers of the session
    /// are there. It comes in time or never, as every take.
    pub(crate) fn begin_late(&mut self, f: &Facts) {
        let opened = self.opened();
        let begins = opened.begins;
        if begins.is_never() {
            return;
        }
        let why = if opened.session.is_none() {
            self.opened_mut().begins = Time::NEVER;
            self.record(f, "");
            return;
        } else if self.is_deaf(f) {
            // The page says why.
            self.opened_mut().begins = Time::NEVER;
            return;
        } else if !f.no_sounds.is_empty() {
            &*f.no_sounds
        } else if !self.can_record(f) {
            "Take canceled: can't record right now"
        } else if f.now - begins >= TAKE_EXPIRES {
            "Take canceled: couldn't tell which inputs have sound"
        } else {
            return;
        };
        self.opened_mut().begins = Time::NEVER;
        self.complain(f, why);
    }

    /// Is false while another session is being recorded. The recorder of this song goes on also
    /// while no new session could start.
    pub(crate) fn can_record(&self, f: &Facts) -> bool {
        f.room.keeps_for(&self.opened().name).is_some() || f.room.is_free()
    }

    /// Whether the room is being saved and the player can play.
    fn can_begin(&self, f: &Facts) -> bool {
        let plays = f
            .player
            .as_ref()
            .is_some_and(|player| player.state != Doing::Failed);
        self.saves_room(f) && f.room.clock().is_some() && plays
    }

    fn begin(&mut self, f: &Facts, mut run: Run) {
        let opened = self.opened_mut();
        let song = opened.heard_song();
        let (from, beat_one) = count_in(&song, run.at);
        run.counted = song.spec.click.is_some() && from < run.at;
        run.inside = from >= run.at;
        (run.from_place, run.where_now, run.beat_one) = (from, from, beat_one);
        (run.sent, run.said) = (f.now, f.now);
        if let Some(shown) = &f.room.shown {
            let held = &shown.metadata;
            run.room = TakeRecording {
                name: held.name.clone(),
                uid: held.uid.clone(),
                ..TakeRecording::default()
            };
        }
        run.placing.rates = Rates {
            files: f.room.saved.map_or(0, |saved| saved.sample_rate),
            song: song.spec.sample_rate,
            late: f.late().unwrap_or_default(),
        };
        let command = Command {
            r#do: Do::Take,
            from: Some(from),
            at: Some(run.at),
            beat_one: Some(beat_one),
            silent: if run.fresh {
                String::new()
            } else {
                run.layer.clone()
            },
            ..Command::stop(&run.id)
        };
        let (layer, soloed) = (run.layer.clone(), run.soloed);
        (opened.pending, opened.run, opened.last) = (None, Some(run), None);
        if opened.has_solo(&song) && !soloed {
            // The solo of the layer that somebody replaces isn't one of them.
            opened.joined.insert(layer);
        }
        self.request(Effect::Command(command));
    }

    /// Begins a pending take, or takes it back.
    pub(super) fn wait(&mut self, f: &Facts) {
        if self.can_begin(f) {
            if let Some(run) = self.opened_mut().pending.take() {
                self.begin(f, run);
            }
        } else if self
            .opened()
            .pending
            .as_ref()
            .is_some_and(|run| f.now - run.sent >= TAKE_EXPIRES)
        {
            self.cancel();
            self.complain(
                f,
                "Take canceled: the recorder or player wasn't ready in time",
            );
        }
    }

    /// Takes a pending take back.
    pub(crate) fn cancel(&mut self) {
        let opened = self.opened_mut();
        if let Some(run) = opened.pending.take() {
            opened.lit = run.lit;
        }
    }

    /// Takes the reason why a [`Effect::StartRecording`] made nothing.
    pub fn recording_failed(&mut self, f: &Facts, why: &str) {
        if let Some(opened) = &mut self.song {
            opened.asked = Time::NEVER;
            self.cancel();
        }
        self.complain(f, why);
    }

    /// Follows a take while it runs.
    pub(super) fn follow_take(&mut self, f: &Facts, levels: &[Level], lasted: Span) {
        let clicks = self
            .opened()
            .view()
            .spec
            .click
            .as_ref()
            .is_some_and(|click| !click.muted);
        let run = self.run_mut();
        if !f
            .room
            .active()
            .is_some_and(|shown| shown.metadata.uid == run.room.uid)
        {
            let (stop, end) = (run.stop(), run.where_now);
            self.request(stop);
            self.finish(f, end);
            self.complain(f, "The recording stopped during your take");
            return;
        }
        if let Some(player) = f
            .player
            .as_ref()
            .filter(|player| player.run == run.id && !run.alone)
        {
            run.placing.anchors.clone_from(&player.anchors);
        }
        if let Some(clock) = f.room.clock() {
            run.placing.hear_clock(clock);
            if clock.frame != run.frame {
                (run.frame, run.frame_at) = (clock.frame, f.now);
            }
        }
        run.inside = run.inside || run.where_now >= run.at;
        run.clicked = run.clicked || run.inside && clicks;
        let inside = run.inside;
        if !levels.is_empty() {
            self.hear_take(f, levels, lasted);
        }
        if inside {
            self.write_take(f);
            self.end_alone(f);
        }
    }

    fn hear_take(&mut self, f: &Facts, levels: &[Level], lasted: Span) {
        let layers = self.opened().notes_here(f);
        let Some(run) = self.song.as_mut().and_then(|song| song.run.as_mut()) else {
            return;
        };
        let ears = &self.ears;
        run.measured = true;
        run.who_heard.lines += 1;
        let place = run.where_now;
        if !run.inside {
            run.lead.hear(ears, levels, place);
        }
        let heard = if run.inside {
            &mut run.tally
        } else {
            &mut run.early
        };
        heard.hear(ears, levels, lasted, place);
        for (track, hertz) in &f.pitches {
            heard.hear_note(track, *hertz, &layers);
            run.notes.push(PlayedNote {
                place,
                track: track.clone(),
                hertz: *hertz,
            });
        }
        for level in levels {
            if f.clock.is_by_sequencer(&level.name) {
                if ears.rises(level) {
                    heard.of(&level.name).program_up += lasted;
                }
            } else if level.peak >= ears.quiet(&level.name) + PLAYED_RISE / 2.0
                && !f.is_backing(&level.name)
            {
                run.loud_at = f.now;
            }
        }
    }

    /// Ends a take over other layers when the song is over and nobody plays. Without levels,
    /// nobody knows that.
    fn end_alone(&mut self, f: &Facts) {
        let rate = self.opened().rate();
        let run = self.run_mut();
        let past = Span::from_seconds(real(run.where_now - run.over.max(run.at)) / real(rate));
        if run.over == 0
            || !f.levels_known()
            || past < ENDS_ALONE
            || f.now - run.loud_at < ENDS_ALONE
        {
            return;
        }
        let (stop, end) = (run.stop(), run.where_now);
        self.request(stop);
        self.finish(f, end);
        self.deaf_until = f.now + ENDED_ALONE;
    }

    /// Keeps what somebody played, and counts in again for the same layer.
    pub(crate) fn start_over(&mut self, f: &Facts) {
        let run = self.run_mut();
        let (at, layer, lit) = (run.at, run.layer.clone(), run.lit.clone());
        let ids = self.stop_take(f);
        let opened = self.opened_mut();
        opened.cuts.extend(ids.into_iter().map(|id| (id, at)));
        let exists = layer_in(&opened.view(), &layer).is_some();
        self.attempt(f, if exists { &layer } else { "" }, Some(lit));
    }
}

impl OpenedSong {
    /// The take that a new one from this place is laid over. At the start there is none, because
    /// the new one replaces everything. An attempt that somebody started over here doesn't
    /// count, but the one under it does.
    fn base_of(&self, song: &Song, layer: &Layer, at: i64) -> String {
        match take_in(song, &layer.take) {
            Some(take) if at > 0 && !take.thrown_away => {
                let is_cut = self.cuts.get(&take.id) == Some(&at);
                if is_cut {
                    take.over.clone()
                } else {
                    take.id.clone()
                }
            }
            _ => String::new(),
        }
    }

    /// The pitches of the layers that play at the place of the take. A microphone that hears the
    /// loudspeakers has those.
    fn notes_here(&self, f: &Facts) -> Vec<f64> {
        let Some(run) = self.run.as_ref().filter(|_| !f.pitches.is_empty()) else {
            return Vec::new();
        };
        let song = self.heard_song();
        let apart = frames_in(NOTE_APART, song.spec.sample_rate);
        let near = run.where_now - apart..=run.where_now + apart;
        let heard = song
            .spec
            .layers
            .iter()
            .filter(|layer| self.hears(&song, layer));
        let notes = heard
            .filter_map(|layer| self.notes.get(&layer.take))
            .flatten();
        notes
            .filter(|note| near.contains(&note.place))
            .map(|note| note.hertz)
            .collect()
    }
}
