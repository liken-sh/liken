//! A layer that somebody deletes. The Song keeps it with its takes ([`Layer::deleted`]), and
//! the page keeps its row until the next key, so the same key brings it back.

use recording::{Layer, Song};

use super::opened::LIT_CLICK;
use super::{OpenedSong, SongEdit};
use crate::pages::{Actions, Pages, action};
use crate::song::{layer_in, length};

/// A layer that the key Delete hid.
#[derive(Clone, Debug, PartialEq)]
pub(super) struct RemovedLayer {
    id: String,
    /// Where the next take began before that.
    place: i64,
}

impl Pages {
    /// Deletes the lit layer, or brings back the one that is still there.
    pub(super) fn delete_action(&self, actions: &mut Actions) {
        let song = self.opened();
        if let Some(gone) = song.removed.clone() {
            let bring_back = action(move |p: &mut Self, f, _| {
                let song = p.opened_mut();
                song.edit(
                    f,
                    SongEdit::Delete {
                        layer: gone.id.clone(),
                        deleted: false,
                    },
                );
                if song.run.is_none() {
                    song.place = gone.place;
                }
                song.removed = None;
                song.returning = Some(gone);
            });
            actions.insert("delete", bring_back);
            return;
        }
        if layer_in(&song.heard_song(), &song.lit).is_none() {
            return;
        }
        let id = song.lit.clone();
        let delete = action(move |p: &mut Self, f, _| {
            let song = p.opened_mut();
            song.removed = Some(RemovedLayer {
                id: id.clone(),
                place: song.place,
            });
            song.returning = None;
            song.edit(
                f,
                SongEdit::Delete {
                    layer: id,
                    deleted: true,
                },
            );
            song.place = song.place.min(length(&song.view()));
        });
        actions.insert("delete", delete);
    }
}

impl OpenedSong {
    /// The layers that have a row: those of [`Self::heard_song`], and the one that somebody
    /// just deleted in its old place.
    pub(crate) fn shown_layers(&self) -> Vec<Layer> {
        let Some(removed) = &self.removed else {
            return self.heard_song().spec.layers.clone();
        };
        self.view()
            .spec
            .layers
            .iter()
            .filter(|layer| !layer.deleted || layer.id == removed.id)
            .cloned()
            .collect()
    }

    pub(super) fn has_removed(&self) -> bool {
        self.removed.is_some()
    }

    /// Takes the row of the deleted layer away, and lights the layer that is there now, or the
    /// last one.
    pub(crate) fn forget_removed(&mut self) {
        if let Some(removed) = self.removed.take() {
            self.lit = self.beside(&removed.id);
        }
    }

    /// The row that a layer leaves to somebody who had it lit.
    fn beside(&self, id: &str) -> String {
        let song = self.view();
        let layers = &song.spec.layers;
        let at = layers
            .iter()
            .position(|layer| layer.id == id)
            .unwrap_or(layers.len());
        let is_there = |layer: &&Layer| !layer.deleted;
        let found = layers[at..]
            .iter()
            .find(is_there)
            .or_else(|| layers[..at].iter().rfind(is_there));
        found.map_or(LIT_CLICK, |layer| &layer.id).to_owned()
    }

    /// Follows a layer that kubectl deleted or brought back. `before` is the song as the page
    /// had it until now.
    pub(super) fn settle_rows(&mut self, before: &Song) {
        let now = self.heard_song();
        self.check_returning(&now);
        let stands = self.run.is_none();
        if let Some(removed) = self
            .removed
            .take_if(|removed| layer_in(&now, &removed.id).is_some())
            && stands
        {
            // Also after a write that the API server refused.
            self.place = removed.place.min(length(&now));
        }
        if now.spec.layers.len() < before.spec.layers.len() && stands {
            self.place = self.place.min(length(&now));
        }
        let is_hidden =
            layer_in(&now, &self.lit).is_none() && layer_in(&self.view(), &self.lit).is_some();
        if is_hidden && self.removed.is_none() && self.playing().is_none() {
            self.lit = self.beside(&self.lit);
        }
    }

    /// Shows the row of a deleted layer again when the API server didn't bring the layer back.
    /// Otherwise somebody who tries again deletes the next one.
    fn check_returning(&mut self, now: &Song) {
        let Some(gone) = &self.returning else {
            return;
        };
        if layer_in(now, &gone.id).is_none() {
            let shows = self.lit == gone.id && layer_in(&self.view(), &gone.id).is_some();
            let gone = self.returning.take();
            if shows {
                self.removed = gone;
            }
        } else if self.waiting.is_empty() {
            self.returning = None;
        }
    }
}
