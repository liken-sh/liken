//! The song that is open. The keys change it at once, and the API server gets the same changes
//! a moment later. So the page shows the newest Song that anybody saw, with every change on it
//! that isn't written yet.

use std::collections::{BTreeMap, BTreeSet};
use std::sync::Arc;

use recording::{Click, Metadata, Object, Recording, Song, SongSpec};

use super::SongEdit;
use super::deleted::RemovedLayer;
use super::sound::LayerWave;
use super::typed::Text;
use crate::effects::Effect;
use crate::facts::Facts;
use crate::numbers::frames_in;
use crate::pages::{Open, Pages};
use crate::player::{Load, Mix};
use crate::session::born_at;
use crate::song::kept_layers;
use crate::take::{HeardRows, LONGEST_LINE, PlayedNote, Run};
use crate::time::{Span, Time};

/// How long a key counts when nothing can be written.
pub(super) const EDIT_TIME: Span = Span::seconds(5);

/// The row of the click, and the one of the layer that somebody records.
pub(crate) const LIT_CLICK: &str = "click";
pub(crate) const LIT_NEW: &str = "new";

/// How long the lines of the player can have the place from before a jump.
const JUMP_TIME: Span = Span::millis(200);

/// The rate of a song when nobody knows the one of the inputs.
const USUAL_RATE: i64 = 48_000;

/// A change that no answer has yet.
#[derive(Clone, Debug)]
pub(super) struct LateEdit {
    pub change: SongEdit,
    pub take: bool,
    /// It's missing for a take.
    pub until: Time,
    /// What the song had in the place of what somebody typed, as far as this program knows.
    /// Anything else there is from somebody else.
    pub over: Vec<Text>,
}

#[derive(Clone, Debug, Default)]
pub struct OpenedSong {
    pub(crate) name: String,
    /// What the player knows the song by. It never changes while the song is open, also when
    /// the Song gets its uid.
    pub(super) key: String,
    pub(crate) base: Arc<Song>,
    /// The Song exists, and the watch had it. `fresh` is a new song without a take. Nobody
    /// needs it, so nothing is written.
    pub(super) known: bool,
    pub(super) seen: bool,
    pub(crate) fresh: bool,
    /// The session whose inputs with sound aren't known yet. `silent` means that none has any.
    pub(crate) session: Option<Arc<Recording>>,
    pub(crate) silent: bool,

    pub(super) waiting: Vec<LateEdit>,
    /// How many of them are on their way, and the id of that write.
    pub(super) sent: usize,
    pub(super) writing: i64,
    pub(super) retry_at: Time,

    /// [`LIT_CLICK`], [`LIT_NEW`], or the id of a layer.
    pub(crate) lit: String,
    /// Where the next take begins.
    pub(crate) place: i64,
    /// The layer that somebody just deleted. Its row stays until the next key.
    pub(super) removed: Option<RemovedLayer>,
    /// The layer that somebody brought back, until the API server has that.
    pub(super) returning: Option<RemovedLayer>,

    pub(crate) run: Option<Run>,
    /// A take that waits for the recorder and the player.
    pub(crate) pending: Option<Run>,
    /// The take that just ended. The player knows its place better a moment later.
    pub(crate) last: Option<Run>,
    /// When somebody asked for a take of a session whose layers nobody knows yet.
    pub(crate) begins: Time,
    /// When a Recording was asked for, and its name.
    pub(crate) asked: Time,
    pub(crate) asked_name: String,

    /// The layers that are heard beside a solo, because somebody just played them.
    pub(crate) joined: BTreeSet<String>,
    /// The take that X threw away, by its layer.
    pub(crate) undo: BTreeMap<String, String>,
    /// The rows that somebody played in a take, the first one first. A take from before this
    /// program started has none, and no `halves`.
    pub(crate) played: BTreeMap<String, HeardRows>,
    /// The layers whose inputs a key said.
    pub(crate) chosen: BTreeSet<String>,
    /// The takes that one attempt became.
    pub(crate) halves: BTreeMap<String, Vec<String>>,
    /// The pitches of the takes that were played here.
    pub(crate) notes: BTreeMap<String, Vec<PlayedNote>>,
    /// The place of each take that somebody started over.
    pub(crate) cuts: BTreeMap<String, i64>,
    /// The number of the last section. The letter of one that somebody removed isn't given
    /// again while the song is open.
    pub(super) letters: i64,
    pub(super) taps: Vec<Time>,

    pub(super) load: Option<Load>,
    pub(super) mix: Option<Mix>,
    pub(super) waves: BTreeMap<String, LayerWave>,
    pub(super) newest: i64,
}

/// A song with the click of the last one.
pub(super) fn fresh_song(f: &Facts, name: &str) -> Song {
    Song {
        spec: SongSpec {
            click: Some(usual_click(f)),
            ..empty_song(f, name).spec
        },
        ..empty_song(f, name)
    }
}

/// The click of the last song, or the usual one.
pub(super) fn usual_click(f: &Facts) -> Click {
    let mut latest = Time::NEVER;
    let mut click = Click {
        beats_per_minute: 100.0,
        beats: 4,
        unit: 4,
        count_in_bars: 1,
        ..Click::default()
    };
    for song in &f.songs {
        let born = born_at(&song.metadata);
        if let Some(held) = song.spec.click.as_ref().filter(|_| born >= latest) {
            (latest, click) = (born, held.clone());
        }
    }
    click.muted = false;
    click
}

pub(super) fn empty_song(f: &Facts, name: &str) -> Song {
    let (recorder, namespace) = f
        .recorder
        .as_ref()
        .map(|recorder| {
            (
                recorder.metadata.name.clone(),
                recorder.metadata.namespace.clone(),
            )
        })
        .unwrap_or_default();
    Song {
        api_version: format!("{}/{}", Song::GROUP, Song::VERSION),
        kind: Song::KIND.into(),
        metadata: Metadata {
            name: name.into(),
            namespace,
            ..Metadata::default()
        },
        spec: SongSpec {
            recorder,
            sample_rate: if f.sample_rate > 0 {
                f.sample_rate
            } else {
                USUAL_RATE
            },
            ..SongSpec::default()
        },
        ..Song::default()
    }
}

impl Pages {
    /// The open song. Only the keys and the parts of the page of a song ask for it.
    pub(crate) fn opened(&self) -> &OpenedSong {
        self.song.as_ref().expect("a song is open")
    }

    pub(crate) fn opened_mut(&mut self) -> &mut OpenedSong {
        self.song.as_mut().expect("a song is open")
    }

    /// Opens a song with its last layer lit.
    pub(crate) fn open_song(&mut self, f: &Facts, song: Arc<Song>) {
        self.leave_clock(f);
        (self.open, self.help) = (Open::Song, false);
        self.song = Some(self.take_up(f, song));
        self.heard.clear();
    }

    /// Returns a song that can be changed. When it has changes from before that aren't written yet,
    /// it goes on with them. Two lists of them could be written in the wrong order.
    pub(super) fn take_up(&mut self, f: &Facts, song: Arc<Song>) -> OpenedSong {
        let Metadata { name, uid, .. } = &song.metadata;
        let known = !uid.is_empty();
        let closed = self.leaving.iter().position(|closed| closed.is_song(&song));
        let closed = closed.map(|at| self.leaving.remove(at));
        let opened = OpenedSong {
            name: name.clone(),
            key: if known { uid.clone() } else { name.clone() },
            known,
            fresh: !known,
            newest: self.number(f),
            base: song,
            ..OpenedSong::default()
        };
        let opened = match closed {
            Some(closed) => closed.open_again(opened),
            None => opened,
        };
        OpenedSong {
            lit: kept_layers(&opened.view().spec)
                .last()
                .map_or(LIT_CLICK, |layer| &layer.id)
                .to_owned(),
            ..opened
        }
    }

    /// Opens the song of a Recording that is running, because `control` started again in the
    /// middle of it.
    pub(crate) fn restore(&mut self, f: &Facts) {
        let Some(held) = f.room.active() else {
            return;
        };
        let (name, uid) = (&held.metadata.name, &held.metadata.uid);
        if !self.unwanted.is_empty() && *name == self.unwanted {
            self.ended.clone_from(uid);
            self.unwanted.clear();
            self.request(Effect::StopRecording {
                name: name.clone(),
                uid: uid.clone(),
            });
        }
        if self.song.is_some() || held.spec.song.is_empty() || *uid == self.ended || f.no_songs {
            // Without the Songs, nobody knows whether this one has takes already.
            return;
        }
        let known = f
            .songs
            .iter()
            .find(|song| song.metadata.name == held.spec.song);
        let song = known
            .cloned()
            .unwrap_or_else(|| Arc::new(fresh_song(f, &held.spec.song)));
        self.open_song(f, song);
    }
}

impl OpenedSong {
    /// Whether a change isn't in the Song yet.
    pub(crate) fn has_unwritten(&self) -> bool {
        !self.waiting.is_empty()
    }

    pub(crate) fn rate(&self) -> i64 {
        self.base.spec.sample_rate
    }

    /// The take that somebody plays now.
    pub(crate) fn take_now(&self) -> Option<&Run> {
        self.run.as_ref().filter(|run| run.take)
    }

    pub(crate) fn is_taking(&self) -> bool {
        self.take_now().is_some()
    }

    /// The take that runs or waits.
    pub(crate) fn playing(&self) -> Option<&Run> {
        self.pending.as_ref().or_else(|| self.take_now())
    }

    /// The song as the keys left it.
    pub(crate) fn view(&self) -> Arc<Song> {
        if self.waiting.is_empty() {
            return Arc::clone(&self.base);
        }
        let mut song = Song::clone(&self.base);
        for late in &self.waiting {
            late.change.apply(&mut song.spec);
        }
        Arc::new(song)
    }

    /// The song without its deleted layers and without the take that somebody plays now. The
    /// layer plays its take from before, and a new layer isn't there yet.
    pub(crate) fn heard_song(&self) -> Arc<Song> {
        let song = self.view();
        let taking = self.take_now();
        if taking.is_none() && !song.spec.layers.iter().any(|layer| layer.deleted) {
            return song;
        }
        let mut song = Arc::unwrap_or_clone(song);
        let layers = &mut song.spec.layers;
        if let Some(run) = taking {
            if run.fresh {
                layers.retain(|layer| layer.id != run.layer);
            } else if let Some(layer) = layers.iter_mut().find(|layer| layer.id == run.layer) {
                // The end of the take brings back a layer that somebody deleted.
                layer.take.clone_from(&run.before);
                layer.deleted = false;
            }
        }
        layers.retain(|layer| !layer.deleted);
        Arc::new(song)
    }

    /// The place that people hear now.
    pub(crate) fn position(&self, f: &Facts) -> i64 {
        let Some(run) = &self.run else {
            return self.place;
        };
        if run.alone {
            return run.where_now;
        }
        let since = f.now - run.jumped;
        if since < JUMP_TIME {
            return run.at + frames_in(since, self.rate());
        }
        if let Some(player) = f
            .player
            .as_ref()
            .filter(|player| run.begun && player.run == run.id)
            && let Some(at) = player.at
        {
            let later = (f.now - f.player_at).max(Span::ZERO).min(LONGEST_LINE);
            return at + frames_in(later, self.rate());
        }
        run.where_now
    }

    /// Changes the song. Without a take, a new song has nothing worth writing. A change of an
    /// old session waits until its inputs are known ([`Self::next_write`]), because the Song
    /// would have no layers.
    pub(crate) fn edit(&mut self, f: &Facts, change: SongEdit) {
        if self.fresh {
            change.apply(&mut Arc::make_mut(&mut self.base).spec);
            return;
        }
        let over = change.typed().map_or_else(Vec::new, |typed| {
            // Somebody else can have changed it while an older change of this page still waits.
            vec![
                typed.in_song(&self.view().spec),
                typed.in_song(&self.base.spec),
            ]
        });
        self.waiting.push(LateEdit {
            take: false,
            until: f.now + EDIT_TIME,
            over,
            change,
        });
    }

    pub(crate) fn edit_take(&mut self, change: SongEdit) {
        self.fresh = false;
        self.waiting.push(LateEdit {
            change,
            take: true,
            until: Time::NEVER,
            over: Vec::new(),
        });
    }
}
