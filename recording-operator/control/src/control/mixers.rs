//! The Mixers of the cluster, and the keys that mute their inputs. A Recorder needs them for
//! the songs in layers and for a song that people play along to.
//!
//! The watch is apart from the ones that the space bar needs, so [`super::session`] doesn't
//! depend on it. Without it only the mutes are missing, for example in a cluster whose CRDs or
//! roles are older than this program.

use recording::Mixer;

use super::session::follow;
use super::{Control, Copies};
use crate::cluster::{Absent, Options, Seen, Selection, Watch};
use crate::inputs::mutes::Mutes;
use crate::inputs::{InputRow, InputTrack, Playback, SongSwitch};
use crate::recorder::OnScreen;

#[derive(Default)]
pub(super) struct Rack {
    /// They stay when the Recorder needs no Mixer any more, because one can still wait for its
    /// result.
    pub mutes: Option<Mutes>,
    watch: Option<Watch<Mixer>>,
    /// The Mixers as the watch showed them last.
    known: Copies<Mixer>,
    /// What they say about the two ways to hear a song.
    pub song: SongSwitch,
}

impl Rack {
    pub fn mixers(&self) -> &[Mixer] {
        &self.known.list
    }

    /// Adds the mutes that a key asked for and that the mixer hasn't confirmed yet.
    fn wish(&self, track: &mut InputTrack) {
        let muted = self
            .mutes
            .as_ref()
            .and_then(|mutes| mutes.wanted(&track.mixer, &track.input));
        if muted.is_some() {
            track.wanted = muted;
        }
    }

    pub fn wish_rows(&self, rows: &mut [InputRow]) {
        let tracks = rows.iter_mut().flat_map(|row| &mut row.tracks);
        tracks.for_each(|track| self.wish(track));
    }

    pub fn wish_playback(&self, playback: &mut Playback) {
        let tracks = playback.channels.iter_mut().flatten();
        tracks.for_each(|track| self.wish(track));
    }

    /// Returns the two ways to hear a song with the mutes that a key asked for.
    pub fn song_wished(&self) -> SongSwitch {
        let mut song = self.song.clone();
        song.phone
            .tracks
            .iter_mut()
            .for_each(|track| self.wish(track));
        self.wish_playback(&mut song.playback);
        song
    }
}

impl Control {
    /// Starts and ends the watch, and takes what it shows. This runs with every look, also when
    /// nothing changed, because a mute without a result has a time limit.
    pub(super) fn look_mixers(&mut self) {
        let recorder = self.session.recorder.as_deref();
        let is_wanted = recorder.is_some_and(|recorder| {
            recorder.spec.plays_layers().is_some() || recorder.spec.plays_along().is_some()
        });
        let rack = &mut self.mixers;
        if !is_wanted {
            rack.watch = None;
            rack.known = Copies::default();
        } else if rack.watch.is_none() {
            let changed = self.wakes.tell_cluster();
            if rack.mutes.is_none() {
                rack.mutes = Some(Mutes::start(
                    self.cluster.clone(),
                    self.now.clone(),
                    &self.underway,
                    self.wakes.tell_cluster(),
                    self.log.clone(),
                ));
            }
            let options = Options {
                absent: Absent::Missing,
                ..Options::default()
            };
            let everywhere = Selection::everywhere();
            rack.watch = Some(follow(
                &self.cluster,
                everywhere,
                options,
                &changed,
                &self.log,
            ));
        }
        if let Some(watch) = &rack.watch
            && watch.seen() != Seen::Unknown
        {
            rack.known.look(watch);
        }
        if let Some(mutes) = &rack.mutes {
            mutes.look(&rack.known.list);
        }
        rack.song.look(
            recorder.and_then(|recorder| recorder.spec.plays_along()),
            self.session.studio(),
            &rack.known.list,
        );
    }
}
