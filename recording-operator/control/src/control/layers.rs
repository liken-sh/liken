//! What a song in layers needs beside the session. It starts with the first look at a Recorder
//! that has `spec.layers`. When somebody removes that, only the watch and the connection to the
//! player end, because a take can still be on its way to its Song.
//!
//! The watch of the Songs is apart from the ones that the space bar needs. Without it only the
//! pages of the songs are missing, for example in a cluster whose CRDs or roles are older than
//! this program.

use std::collections::{BTreeMap, BTreeSet};
use std::sync::Arc;

use recording::{Conditions, Recording, Song};

use super::Control;
use super::session::watch;
use crate::cluster::{Absent, Seen, Watch};
use crate::facts::{Facts, SoundSpan};
use crate::feeds::player::{Answer, Heard, Outcome, PlayerFeed};
use crate::feeds::sounds::{Found, Session, SoundFinder};
use crate::inputs::named::inputs_named;
use crate::inputs::{input_rows, mark_split, playback_at};
use crate::player::Do;
use crate::reasons::is_ordinary;
use crate::recorder::OnScreen;
use crate::session::born_at;
use crate::songs::open_sessions;
use crate::songs::take_chords::{ChordAsker, takes_to_hear};
use crate::songs::writer::SongWriter;
use crate::time::{Span, Time};

/// The condition of the Recorder that says whether it can play layers.
const LAYERS_READY: &str = "LayersReady";

/// How long the player can say nothing before the page says so. A new pod takes a moment until
/// it answers.
const PATIENCE: Span = Span::seconds(10);

/// It's empty until the Recorder asks for songs in layers.
#[derive(Default)]
pub(super) struct LayerSide {
    pub kit: Option<LayerKit>,
    /// What the pages know from the watches.
    pub known: Option<Facts>,
}

pub(super) struct LayerKit {
    pub songs: SongWriter,
    pub player: PlayerFeed,
    pub sounds: SoundFinder,
    pub chords: ChordAsker,
    /// It's missing while the Recorder doesn't ask for layers.
    pub watch: Option<Watch<Song>>,
    /// The watch showed the Songs at least once.
    is_seen: bool,
    /// The player's.
    pub address: String,
    /// What the player said last, and when it was last there.
    pub heard: Heard,
    heard_at: Time,
}

/// The sounds of a session, as the pages read them.
pub(super) type Sounds = Arc<BTreeMap<String, BTreeMap<String, SoundSpan>>>;

pub(super) fn sounds_of(uid: &str, found: &Found) -> Sounds {
    let span = |(name, span): (&String, &crate::feeds::sounds::Span)| {
        let span = SoundSpan {
            from: span.from,
            to: span.to,
            heard: span.heard,
        };
        (name.clone(), span)
    };
    let spans = found.spans.iter().map(span).collect();
    Arc::new(BTreeMap::from([(uid.to_owned(), spans)]))
}

impl LayerSide {
    /// The kit, while the Recorder asks for layers.
    pub fn in_use(&self) -> Option<&LayerKit> {
        self.kit.as_ref().filter(|kit| kit.watch.is_some())
    }

    pub fn address(&self) -> &str {
        self.kit.as_ref().map_or("", |kit| &kit.address)
    }
}

/// Returns what the page says about a command that did nothing.
fn fault_of(answer: &Answer) -> String {
    match answer.outcome {
        Outcome::Refused | Outcome::NotNow => format!("Can't play this: {}", answer.message),
        Outcome::NoSink => format!("You can't hear the layers. {}", answer.message),
        Outcome::Gone => "The player didn't respond. Try again".to_owned(),
        Outcome::Slow => "The song took too long to load. Try again".to_owned(),
        Outcome::Accepted | Outcome::Withdrawn => String::new(),
    }
}

impl Control {
    /// Starts and ends what the songs need, and collects what changes only with the watches.
    pub(super) fn look_layers(&mut self) {
        let recorder = self.session.recorder.clone();
        let recorder = recorder.filter(|recorder| recorder.spec.plays_layers().is_some());
        let Some(recorder) = recorder else {
            // The page that is open still needs the inputs, to end its take.
            let inputs = self.layers.known.take().map(|known| known.inputs);
            self.layers.known = Some(Facts {
                no_songs: true,
                inputs: inputs.unwrap_or_default(),
                ..Facts::default()
            });
            if let Some(kit) = &mut self.layers.kit
                && kit.watch.take().is_some()
            {
                kit.is_seen = false;
                kit.address.clear();
                kit.player.connect("");
                kit.chords.ask("", Vec::new());
            }
            return;
        };
        let mut kit = match self.layers.kit.take() {
            Some(kit) => kit,
            None => self.start_layers(),
        };
        if kit.watch.is_none() {
            kit.watch = Some(watch(
                &self.cluster,
                &self.namespace,
                Absent::Missing,
                &self.wakes.tell_cluster(),
                &self.log,
            ));
            kit.heard_at = self.now.now();
        }
        if let Some(watch) = &kit.watch {
            let seen = kit.songs.look(watch);
            kit.is_seen = seen == Seen::There || seen == Seen::Unknown && kit.is_seen;
        }
        kit.address.clone_from(&recorder.status.player_address);
        kit.player.connect(&kit.address);
        let known = self.known_songs(&kit);
        let songs = known.songs.iter().map(|song| &**song);
        let unheard = takes_to_hear(songs, |track| known.chord_tracks.contains(track));
        kit.chords.ask(&recorder.status.chords_address, unheard);
        self.layers.known = Some(known);
        self.layers.kit = Some(kit);
    }

    fn start_layers(&self) -> LayerKit {
        let (cluster, log) = (&self.cluster, &self.log);
        LayerKit {
            songs: SongWriter::new(
                cluster.clone(),
                &self.namespace,
                self.now.clone(),
                Arc::clone(&self.underway),
                self.wakes.tell_cluster(),
                log.clone(),
            ),
            player: PlayerFeed::start(
                self.programs.clone(),
                self.now.clone(),
                self.wakes.tell_programs(),
                log.clone(),
            ),
            sounds: SoundFinder::new(&self.programs, self.wakes.tell_programs(), log.clone()),
            chords: ChordAsker::new(
                &self.programs,
                cluster.clone(),
                &self.namespace,
                self.wakes.tell_cluster(),
                log.clone(),
            ),
            watch: None,
            is_seen: false,
            address: String::new(),
            heard: Heard::default(),
            heard_at: Time::NEVER,
        }
    }

    /// Returns the facts that only the watches change.
    fn known_songs(&self, kit: &LayerKit) -> Facts {
        let Some(recorder) = &self.session.recorder else {
            return Facts::default();
        };
        let (spec, studio) = (&recorder.spec, self.session.studio());
        let mounted = &spec.archive.claim_name;
        let all = kit.songs.all();
        // A Song without a uid is one that the API server doesn't have yet. The page that made
        // it knows it already.
        let is_ours = |song: &&Arc<Song>| {
            song.spec.recorder == recorder.metadata.name && !song.metadata.uid.is_empty()
        };
        let songs = all.iter().filter(is_ours).cloned().collect();
        // The player reads one archive.
        let is_here = |each: &&Arc<Recording>| {
            each.spec.studio == spec.studio && each.spec.archive.claim_name == *mounted
        };
        let sessions = self.session.recordings().iter().filter(is_here);
        let sessions: Vec<_> = sessions.cloned().collect();
        // The last one of the newest wins.
        let newest = sessions
            .iter()
            .filter(|each| each.status.sample_rate > 0)
            .max_by_key(|each| born_at(&each.metadata));
        let mixers = self.mixers.mixers();
        let snapshot = self.session.shown.as_ref();
        let snapshot = snapshot.and_then(|shown| shown.status.snapshot.as_ref());
        let next: Vec<_> = match snapshot {
            Some(taken) => taken.tracks.clone(),
            None => self.session.sight.tracks.iter().map(track_of).collect(),
        };
        let mut inputs = input_rows(&next, studio, mixers);
        mark_split(&mut inputs, studio, self.plays_along());
        let heard = studio.and_then(|studio| inputs_named(studio, spec.chord_inputs()).ok());
        let chord_tracks: BTreeSet<_> = heard
            .into_iter()
            .flat_map(|named| named.found)
            .flat_map(|input| input.channels)
            .map(|channel| channel.name)
            .collect();
        let playback = spec.plays_layers().map_or("", |layers| &layers.playback);
        Facts {
            no_songs: !kit.is_seen,
            mounted: mounted.clone(),
            songs,
            sample_rate: newest.map_or(0, |each| each.status.sample_rate),
            sessions: open_sessions(&sessions, &all),
            inputs,
            chord_tracks,
            layers_at: playback_at(studio, playback, mixers),
            ..Facts::default()
        }
    }

    /// Returns why nobody can hear the layers, and an empty text while the player answers or can
    /// still be on its way.
    pub(super) fn no_player(&self, kit: &LayerKit, now: Time) -> String {
        if kit.heard.connected {
            return String::new();
        }
        let conditions = self.session.recorder.as_ref();
        let ready = conditions.and_then(|held| held.status.conditions.named(LAYERS_READY));
        let ready = ready.filter(|_| kit.address.is_empty());
        if let Some(ready) = ready
            && ready.status == "False"
            && !is_ordinary(&ready.reason)
        {
            return ready.message.clone();
        }
        if now - kit.heard_at < PATIENCE {
            return String::new();
        }
        match ready {
            Some(ready) if !ready.message.is_empty() => ready.message.clone(),
            _ => "The player isn't responding".to_owned(),
        }
    }

    /// Hands the pages the results of the requests.
    pub(super) fn hear_layers(&mut self, now: Time) {
        let Some(kit) = &mut self.layers.kit else {
            return;
        };
        kit.heard = kit.player.take();
        if kit.heard.connected {
            kit.heard_at = now;
        }
        let answers = std::mem::take(&mut kit.heard.answers);
        for answer in kit.songs.take() {
            let facts = self.facts(now);
            let effects = self.pages.answer(&facts, &answer);
            self.carry_out(effects);
        }
        for answer in answers {
            let why = fault_of(&answer);
            if why.is_empty() {
                continue;
            }
            let run = &answer.command.run;
            if answer.command.r#do == Do::Stop {
                self.pages.stop_failed(run);
                continue;
            }
            let facts = self.facts(now);
            let effects = self.pages.refused(&facts, run, &why);
            self.carry_out(effects);
        }
    }

    /// Asks which inputs have sound in the session that is open.
    pub(super) fn find_sounds(&self) {
        let Some(kit) = &self.layers.kit else {
            return;
        };
        let song = self.pages.song.as_ref();
        let session = song.and_then(|song| song.session.as_deref());
        kit.sounds
            .find(&kit.address, session.map(files_of).as_ref());
    }
}

fn track_of(next: &crate::room::sight::NextTrack) -> recording::Track {
    recording::Track {
        number: next.number,
        name: next.name.clone(),
        ..recording::Track::default()
    }
}

/// Names the files of a session, and those with the notes of its Sequencers.
fn files_of(session: &Recording) -> Session {
    let (uid, status) = (&session.metadata.uid, &session.status);
    let pods = Some(&status.pods.second).filter(|pods| pods.started_at.is_some());
    Session {
        uid: uid.clone(),
        directory: status.archive.directory.clone(),
        pods: pods.map_or_else(String::new, |_| format!("{uid}-pods")),
        pods_directory: pods.map_or_else(String::new, |pods| pods.archive.directory.clone()),
    }
}
