//! What stays of an attempt: which inputs it has, and which stretches of the files.

use recording::{Grid, Layer, Song, SongSpec, Take};

use super::place::Stretch;
use super::run::Run;
use crate::facts::Facts;
use crate::numbers::frames_in;
use crate::pages::Pages;
use crate::song::{kept_layers, take_in};
use crate::songs::{OpenedSong, SongEdit, layer_name, new_id, take_ids};
use crate::time::Span;

/// What stays of a take after its last sound.
const DECAY: Span = Span::millis(100);

/// The rows of a take, and the ones that sounded beside it.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct HeardRows {
    pub take: Vec<String>,
    pub also: Vec<String>,
}

impl HeardRows {
    pub fn all(&self) -> Vec<String> {
        [&*self.take, &*self.also].concat()
    }
}

/// An attempt as it goes into the Song.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct KeptTake {
    /// The layer that it belongs to. `fresh` means that the attempt is what makes the layer.
    pub layer: Layer,
    pub fresh: bool,
    /// The name that the last write of this attempt gave the layer. Somebody can have given it
    /// another one since then.
    pub named: String,
    /// The attempt was written before. Somebody can have muted the layer since then.
    pub again: bool,
    /// They are more than one when a clock had a break. The layer plays the last one, which is
    /// over the others.
    pub takes: Vec<Take>,
    /// The tempo that the first layer of a song was played to. `no_tempo` means that it was
    /// played to none.
    pub grid: Option<Grid>,
    pub no_tempo: bool,
}

impl KeptTake {
    /// Writes the takes. It is made once when an attempt starts and again when it ends, so it
    /// replaces what it wrote before.
    pub fn apply(&self, spec: &mut SongSpec) {
        for take in &self.takes {
            match spec.takes.iter_mut().find(|held| held.id == take.id) {
                Some(held) => held.clone_from(take),
                None => spec.takes.push(take.clone()),
            }
        }
        if let Some(held) = spec.layers.iter_mut().find(|held| held.id == self.layer.id) {
            held.take.clone_from(&self.layer.take);
            // Somebody can have deleted the layer during the take, which must not be lost.
            held.deleted = false;
            if !self.again {
                // Somebody who just played a layer wants to hear it.
                held.muted = false;
            }
            if self.fresh {
                held.soloed = self.layer.soloed;
                if held.name == self.named {
                    held.name.clone_from(&self.layer.name);
                }
            }
        } else if self.fresh {
            spec.layers.push(self.layer.clone());
        }
        // The grid of a song whose other layers are all deleted is from those.
        let alone = kept_layers(spec).all(|layer| layer.id == self.layer.id);
        if self.grid.is_some() && (spec.grid.is_none() || alone) {
            spec.grid.clone_from(&self.grid);
        } else if self.no_tempo {
            spec.click = None;
            if alone {
                spec.grid = None;
            }
        }
    }
}

impl Run {
    /// The rows that somebody played in an attempt. The first list is the take, and the second
    /// one what sounded beside it. `inside` asks for what came after the place of the take, and
    /// otherwise it is what came before.
    pub(crate) fn played(&self, f: &Facts, inside: bool) -> (Vec<String>, Vec<String>) {
        let (rows, also) = self.who_heard.ask(&f.inputs, self.tally_of(inside), inside);
        if rows.is_empty() {
            return (self.rows.clone(), Vec::new());
        }
        let found = [&*rows, &*also].concat();
        let among = |names: &[String]| {
            self.rows
                .iter()
                .filter(|name| names.contains(name))
                .cloned()
                .collect::<Vec<_>>()
        };
        // A new take of a layer has its inputs, also when another one was louder. Somebody who
        // sings along this time is in it, unless a key said which inputs the layer has.
        let mine = among(&found);
        let keeps = !self.fresh && !mine.is_empty() && (self.chosen || among(&rows).is_empty());
        let rows = if keeps { mine } else { rows };
        let also = found
            .into_iter()
            .filter(|name| !rows.contains(name))
            .collect();
        (rows, also)
    }

    /// The inputs of a take with these rows. A layer whose input isn't in the Studio any more
    /// keeps its own, and somebody who plays while nobody measures gets the first input.
    pub(crate) fn tracks(&self, f: &Facts, rows: &[String]) -> Vec<String> {
        if !self.inputs.is_empty() && rows == self.rows {
            return self.inputs.clone();
        }
        let tracks = f.tracks_of_rows(rows);
        if tracks.is_empty() {
            return f
                .inputs
                .iter()
                .find(|row| !row.backing)
                .map(crate::inputs::InputRow::names)
                .unwrap_or_default();
        }
        tracks
    }

    /// The stretches of the files as takes, each one over the one before it.
    fn takes(&self, song: &Song, tracks: &[String], parts: &[Stretch], done: bool) -> Vec<Take> {
        let mut ids: Vec<String> = take_ids(&song.spec).map(str::to_owned).collect();
        let mut over = self.base.clone();
        let mut out = Vec::new();
        for ((index, part), number) in parts.iter().enumerate().zip(self.number..) {
            let id = self
                .ids
                .get(index)
                .cloned()
                .unwrap_or_else(|| new_id('t', ids.iter().map(String::as_str)));
            ids.push(id.clone());
            out.push(Take {
                id: id.clone(),
                number,
                layer: self.layer.clone(),
                inputs: tracks.to_vec(),
                recording: self.room.clone(),
                from: part.from,
                frames: (done || index + 1 < parts.len()).then_some(part.frames),
                at: part.at,
                over: std::mem::replace(&mut over, id),
                ..Take::default()
            });
        }
        out
    }
}

impl Pages {
    /// Puts the take into the song as soon as somebody played and its place is known, and again
    /// after each break of a clock and with each other input. A program that dies then loses
    /// nothing.
    pub(super) fn write_take(&mut self, f: &Facts) {
        let run = self.run_mut();
        if run.measured && !run.tally.has_sound() {
            return;
        }
        let end = run.where_now;
        let opened = self.opened_mut();
        let Some((kept, _)) = opened.keep(f, end, false) else {
            return;
        };
        if let Some(run) = &mut opened.run
            && (kept.takes.len() > run.ids.len() || kept.takes[0].inputs != run.wrote)
        {
            let edit = run.written(kept);
            opened.edit_take(edit);
        }
    }

    /// Ends a take at a place. A take that nobody played isn't one.
    pub(super) fn finish(&mut self, f: &Facts, end: i64) {
        self.finish_take(f, end);
    }

    /// Ends the take that runs because of a key, and returns the ids of what stays of it.
    pub(super) fn stop_take(&mut self, f: &Facts) -> Vec<String> {
        let stop = self.run_mut().stop();
        self.request(stop);
        let end = self.opened().position(f);
        self.finish_take(f, end)
    }

    fn finish_take(&mut self, f: &Facts, end: i64) -> Vec<String> {
        let opened = self.opened_mut();
        let kept = opened.keep(f, end, true);
        let Some(mut run) = opened.run.take() else {
            return Vec::new();
        };
        let Some((kept, heard)) = kept else {
            opened.lit = run.lit;
            opened.joined.remove(&run.layer);
            if run.inside {
                self.note = "nothing was heard, no take".into();
            }
            return run.ids;
        };
        let inputs = kept.takes[0].inputs.clone();
        let edit = run.written(kept);
        opened.edit_take(edit);
        opened.lit.clone_from(&run.layer);
        opened.undo.remove(&run.layer);
        let mut notes = run.notes.clone();
        notes.retain(|note| inputs.contains(&note.track));
        for id in &run.ids {
            opened.halves.insert(id.clone(), run.ids.clone());
            opened.played.insert(id.clone(), heard.clone());
            opened.notes.insert(id.clone(), notes.clone());
        }
        let ids = run.ids.clone();
        let is_placed = run.placing.is_sure() && run.placing.compared().is_some();
        opened.last = Some(run);
        if !is_placed {
            self.complain(f, "This take may be slightly out of time");
        } else if f.late().is_none() && !self.said_late {
            self.said_late = true;
            self.complain(
                f,
                "Layers may be slightly out of time until you measure the round trip",
            );
        }
        ids
    }
}

impl Run {
    /// Remembers what goes into the Song.
    fn written(&mut self, mut kept: KeptTake) -> SongEdit {
        kept.again = !self.ids.is_empty();
        kept.named = std::mem::replace(&mut self.named, kept.layer.name.clone());
        self.wrote.clone_from(&kept.takes[0].inputs);
        self.ids = kept.takes.iter().map(|take| take.id.clone()).collect();
        SongEdit::Keep(Box::new(kept))
    }
}

impl OpenedSong {
    /// Returns the attempt that runs as its takes, and what somebody played, and nothing when
    /// there is nothing to keep. `done` is false while somebody still plays.
    fn keep(&mut self, f: &Facts, mut end: i64, done: bool) -> Option<(KeptTake, HeardRows)> {
        let rate = self.rate();
        let song = self.view();
        let run = self.run.as_mut()?;
        let stopped = end <= run.at;
        let (rows, also) = run.played(f, !stopped);
        let tracks = run.tracks(f, &rows);
        let early = run
            .lead
            .began(&tracks, run.at.min(end), rate, run.at == 0 || stopped);
        let begin = early.unwrap_or(run.at);
        let heard = run.tally_of(!stopped);
        if tracks.is_empty()
            || stopped && early.is_none()
            || !stopped && run.measured && !heard.has_sound()
        {
            return None;
        }
        if done && run.measured {
            let decay = frames_in(DECAY, rate);
            let last = tracks
                .iter()
                .filter_map(|track| heard.get(track))
                .map(|track| track.last.saturating_add(decay))
                .max();
            if let Some(last) = last.filter(|last| *last > begin) {
                end = end.min(last);
            }
        }
        let said = f.player.as_deref().filter(|player| player.run == run.id);
        let parts = run.placing.stretches_or_guess(said, begin, end);
        let takes = run.takes(&song, &tracks, &parts, done);
        let layer = Layer {
            id: run.layer.clone(),
            soloed: run.soloed,
            name: layer_name(&song, &f.input_of(&tracks), &run.layer),
            take: takes.last()?.id.clone(),
            ..Layer::default()
        };
        let mut kept = KeptTake {
            layer,
            fresh: run.fresh,
            takes,
            ..KeptTake::default()
        };
        if run.first {
            let click = song
                .spec
                .click
                .as_ref()
                .filter(|_| run.counted || run.clicked);
            kept.grid = click.map(|click| Grid {
                beats_per_minute: click.beats_per_minute,
                ..Grid::default()
            });
            kept.no_tempo = done && kept.grid.is_none();
        }
        Some((kept, HeardRows { take: rows, also }))
    }

    /// Puts the last take at the place that the player knows after its end. It compared the
    /// clocks for longer then. A new load can come before `control` saw the end, and the state is
    /// another one than stopped then.
    pub(super) fn refine(&mut self, f: &Facts) {
        let ended = |run: &Run| {
            f.player
                .as_ref()
                .filter(|player| !run.alone && player.run == run.id && !player.plays())
        };
        let Some(player) = self.last.as_ref().and_then(ended) else {
            return;
        };
        let Some(mut run) = self.last.take() else {
            return;
        };
        run.placing.anchors.clone_from(&player.anchors);
        let song = self.view();
        let ends = run.ids.first().zip(run.ids.last());
        let Some((first, last)) =
            ends.and_then(|(first, last)| take_in(&song, first).zip(take_in(&song, last)))
        else {
            return;
        };
        let Some(frames) = last.frames else {
            return;
        };
        let rates = run.placing.rates;
        let parts = run
            .placing
            .stretches(first.at, last.at + frames * rates.song / rates.files.max(1));
        let is_there =
            |parts: &[Stretch]| parts[0].from == first.from && parts[parts.len() - 1].at == last.at;
        if parts.len() != run.ids.len() || is_there(&parts) {
            return;
        }
        for (take, part) in run.ids.into_iter().zip(parts) {
            self.edit_take(SongEdit::Place {
                take,
                from: part.from,
                frames: part.frames,
                at: part.at,
            });
        }
    }
}
