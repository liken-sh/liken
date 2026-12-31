//! The keys that change the take of a layer: another one, none, or another input.

use std::collections::BTreeSet;
use std::sync::Arc;

use recording::{Layer, Song, Take};

use crate::facts::Facts;
use crate::pages::{Actions, Pages, action};
use crate::song::{layer_in, take_in};
use crate::songs::{OpenedSong, SongEdit, layer_name, named_after, takes_of};

/// The take after the chosen one. The ones that are thrown away come last, and are silent.
fn next_take(song: &Song, layer: &Layer) -> Option<String> {
    let mut takes = takes_of(song, &layer.id);
    takes.sort_by_key(|take| take.thrown_away);
    if takes.len() < 2 {
        return None;
    }
    let next = takes
        .iter()
        .position(|take| take.id == layer.take)
        .map_or(0, |at| (at + 1) % takes.len());
    Some(takes[next].id.clone())
}

fn is_same_set(one: &[String], other: &[String]) -> bool {
    one.len() == other.len()
        && one.iter().collect::<BTreeSet<_>>() == other.iter().collect::<BTreeSet<_>>()
}

impl Pages {
    /// Changes the take of the lit layer.
    pub(crate) fn take_actions(&self, f: &Facts, actions: &mut Actions) {
        let opened = self.opened();
        let song = opened.view();
        let Some(layer) = layer_in(&song, &opened.lit)
            .filter(|lit| !lit.deleted)
            .cloned()
        else {
            return;
        };
        if opened.run.is_some() || self.can_record(f) && opened.session.is_none() {
            let id = layer.id.clone();
            let again = action(move |p: &mut Self, f, _| {
                if p.opened().run.is_some() {
                    p.stop_run(f);
                }
                p.record(f, &id);
            });
            actions.insert("backspace", again);
        }
        if let Some(take) = next_take(&song, &layer) {
            let id = layer.id.clone();
            let next = action(move |p: &mut Self, f, _| {
                let opened = p.opened_mut();
                opened.undo.remove(&id);
                opened.edit(f, SongEdit::ChooseTake { layer: id, take });
            });
            actions.insert("t", next);
        }
        let Some(take) = take_in(&song, &layer.take).cloned() else {
            return;
        };
        if let Some(tracks) = opened.other_input(f, &take) {
            let (song, layer, take) = (Arc::clone(&song), layer.clone(), take.clone());
            actions.insert(
                "i",
                action(move |p: &mut Self, f, _| {
                    p.opened_mut()
                        .change_input(f, &song, &layer, &take, &tracks)
                }),
            );
        }
        actions.insert(
            "x",
            action(move |p: &mut Self, f, _| {
                p.opened_mut()
                    .throw_or_bring_back(f, &song, &layer.id, &take)
            }),
        );
    }
}

impl OpenedSong {
    /// Throws the chosen take away, and the layer plays the last one that is left. A second press
    /// brings back what the first one threw away.
    fn throw_or_bring_back(&mut self, f: &Facts, song: &Song, layer: &str, take: &Take) {
        let choose = |take: String| SongEdit::ChooseTake {
            layer: layer.to_owned(),
            take,
        };
        if let Some(take) = self.undo.remove(layer) {
            self.edit(
                f,
                SongEdit::All(vec![
                    SongEdit::ThrowAway {
                        take: take.clone(),
                        away: false,
                    },
                    choose(take),
                ]),
            );
            return;
        }
        if take.thrown_away {
            self.edit(
                f,
                SongEdit::ThrowAway {
                    take: take.id.clone(),
                    away: false,
                },
            );
            return;
        }
        self.undo.insert(layer.to_owned(), take.id.clone());
        let mut edits = vec![SongEdit::ThrowAway {
            take: take.id.clone(),
            away: true,
        }];
        let left = takes_of(song, layer)
            .into_iter()
            .rfind(|other| !other.thrown_away && other.id != take.id);
        edits.extend(left.map(|left| choose(left.id.clone())));
        self.edit(f, SongEdit::All(edits));
    }

    /// The tracks that the key I gives a take: first the ones that it got at its end, then each
    /// input that somebody played in it, then all of those together, and then every other one. So
    /// the key can always reach the right one.
    fn other_input(&self, f: &Facts, take: &Take) -> Option<Vec<String>> {
        let mut options: Vec<Vec<String>> = Vec::new();
        let mut add = |names: &[String]| {
            let tracks = f.tracks_of_rows(names);
            if !tracks.is_empty() && !options.iter().any(|held| is_same_set(held, &tracks)) {
                options.push(tracks);
            }
        };
        if let Some(heard) = self.played.get(&take.id) {
            let played = heard.all();
            if !played.is_empty() {
                add(&heard.take);
            }
            for name in &played {
                add(std::slice::from_ref(name));
            }
            if played.len() > 1 {
                add(&played);
            }
        }
        for row in f.inputs.iter().filter(|row| !row.backing) {
            add(std::slice::from_ref(&row.name));
        }
        let at = options
            .iter()
            .position(|held| is_same_set(held, &take.inputs));
        if options.is_empty() || at.is_some() && options.len() == 1 {
            return None;
        }
        let next = at.map_or(0, |at| (at + 1) % options.len());
        Some(options.swap_remove(next))
    }

    fn change_input(
        &mut self,
        f: &Facts,
        song: &Song,
        layer: &Layer,
        take: &Take,
        tracks: &[String],
    ) {
        self.chosen.insert(layer.id.clone());
        let halves = self
            .halves
            .get(&take.id)
            .cloned()
            .unwrap_or_else(|| vec![take.id.clone()]);
        let set = |take| SongEdit::SetInputs {
            take,
            inputs: tracks.to_vec(),
        };
        let mut edits: Vec<_> = halves.into_iter().map(set).collect();
        if named_after(&layer.name, &f.input_of(&take.inputs)) {
            let name = layer_name(song, &f.input_of(tracks), &layer.id);
            edits.push(SongEdit::NameLayer {
                layer: layer.id.clone(),
                name,
            });
        }
        self.edit(f, SongEdit::All(edits));
    }
}
