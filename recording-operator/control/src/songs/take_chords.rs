//! The chords of the takes of a song. Right after a take, `control` asks the chord finder about
//! its sound, and writes the answer to the status of the Song. Each take is heard once. The keys
//! and the player wait for none of it, and without a chord finder nothing is missing but the
//! chords.

#[cfg(test)]
mod tests;

use std::collections::BTreeSet;
use std::sync::{Arc, Mutex, MutexGuard, PoisonError};
use std::time::Duration;

use recording::{Song, Take, TakeChord, TakeChords};
use serde::Deserialize;
use serde_json::json;
use tokio::time::{Instant, sleep, timeout};

use crate::cluster::Cluster;
use crate::feeds::http::{Client, Task, query, status_words};
use crate::feeds::{Log, Tell, read_first};
use crate::numbers::{real, whole};
use crate::requests::{KEYS, PRESS_TIME};
use crate::song::{chords_of, end_of, kept_layers, played_to, recording_in, take_in};

/// How long the finder has. It needs 2 to 5 seconds for a minute of a take.
const ANSWER_TIME: Duration = Duration::from_secs(540);

/// The limit of the connection. It is longer, because without headers a finder that works looks
/// like one that is away.
const HEADERS_TIME: Duration = Duration::from_secs(600);

/// The wait after a failure. No event says when a file is whole or when the API server answers
/// again.
const FIRST_RETRY: Duration = Duration::from_secs(2);
const LONGEST_RETRY: Duration = Duration::from_secs(30);

/// How often `control` asks about a take whose sound the finder can't read yet. A session that
/// broke off never has it, and the other takes wait meanwhile.
const MOST_ASKED: u32 = 8;

/// How often a take can take longer than [`ANSWER_TIME`]. The finder begins again each time, so
/// a third try would hardly end sooner.
const MOST_SLOW: u32 = 2;

/// A take whose chords nobody knows.
#[derive(Clone, Debug, PartialEq)]
pub struct Unheard {
    pub song: String,
    pub uid: String,
    pub take: String,
    pub question: Question,
}

/// A stretch of some tracks of one session, which together are one sound.
#[derive(Clone, Debug, PartialEq)]
pub struct Question {
    /// The uid of the Recording.
    pub recording: String,
    pub tracks: Vec<String>,
    pub sample_rate: i64,
    pub from: i64,
    pub frames: i64,
    /// Is missing for a sound without a tempo.
    pub beats: Option<Beats>,
}

/// A tempo that people played to. With it, a chord begins on a beat.
#[derive(Clone, Debug, PartialEq)]
pub struct Beats {
    /// A frame of the files on which a bar begins. It can be before the stretch.
    pub first: i64,
    /// How many frames a beat has.
    pub length: f64,
    /// How many beats a bar has.
    pub bar: i64,
}

impl Unheard {
    /// It has the tracks too, because somebody can give a take another input.
    fn key(&self) -> String {
        let tracks = self.question.tracks.join(" ");
        format!("{} {} {tracks}", self.uid, self.take)
    }
}

impl Question {
    /// Returns the fields of the request, in the order of their names.
    pub fn query(&self) -> String {
        let [rate, from, frames] =
            [self.sample_rate, self.from, self.frames].map(|number| number.to_string());
        let beats = self.beats.as_ref().map(|beats| {
            [
                ("beat", beats.first.to_string()),
                ("beatFrames", beats.length.to_string()),
                ("beats", beats.bar.to_string()),
            ]
        });
        let mut fields: Vec<(&str, &str)> = beats
            .iter()
            .flatten()
            .map(|(name, value)| (*name, &**value))
            .collect();
        fields.extend([
            ("frames", &*frames),
            ("from", &*from),
            ("rate", &*rate),
            ("recording", &*self.recording),
        ]);
        fields.extend(self.tracks.iter().map(|track| ("track", &**track)));
        query(&fields)
    }
}

/// Returns the takes that the chord finder can still hear: those whose session isn't in the
/// archive yet, because the finder has only the outbox. The ones of the first layer come first,
/// and of these the newest. `is_chord_track` says whether a track belongs to
/// `spec.chords.inputs`.
pub fn takes_to_hear<'a>(
    songs: impl IntoIterator<Item = &'a Song>,
    is_chord_track: impl Fn(&str) -> bool,
) -> Vec<Unheard> {
    let mut unheard = Vec::new();
    for song in songs {
        for layer in kept_layers(&song.spec) {
            let takes = song.spec.takes.iter().rev();
            let open = takes.filter(|take| {
                take.layer == layer.id && !take.thrown_away && chords_of(song, take).is_none()
            });
            unheard.extend(open.filter_map(|take| {
                Some(Unheard {
                    song: song.metadata.name.clone(),
                    uid: song.metadata.uid.clone(),
                    take: take.id.clone(),
                    question: question_about(song, take, &is_chord_track)?,
                })
            }));
        }
    }
    unheard
}

fn question_about(
    song: &Song,
    take: &Take,
    is_chord_track: impl Fn(&str) -> bool,
) -> Option<Question> {
    let files = recording_in(song, &take.recording.uid)
        .filter(|files| files.sample_rate > 0 && files.archive.is_none())?;
    let end = end_of(song, take).filter(|end| *end > take.from)?;
    let tracks: Vec<_> = take
        .inputs
        .iter()
        .filter(|name| is_chord_track(name))
        .cloned()
        .collect();
    if tracks.is_empty() {
        return None;
    }
    // After a break, the beats would be at other places. Only a session that became a song has
    // one.
    let grid =
        played_to(&song.spec).filter(|grid| take.breaks.is_empty() && grid.beats_per_minute > 0.0);
    let rate = real(files.sample_rate);
    let beats = grid
        .zip(song.spec.click.as_ref())
        .map(|(grid, click)| Beats {
            first: take.from - whole(real(take.at) * rate / real(song.spec.sample_rate)),
            length: rate * 60.0 / grid.beats_per_minute,
            bar: click.beats,
        });
    Some(Question {
        recording: take.recording.uid.clone(),
        tracks,
        sample_rate: files.sample_rate,
        from: take.from,
        frames: end - take.from,
        beats,
    })
}

/// Asks about one take at a time. It ends when it is dropped.
pub struct ChordAsker {
    asker: Arc<Asker>,
    asking: Option<Task>,
}

struct Asker {
    client: Client,
    cluster: Cluster,
    namespace: String,
    changed: Tell,
    log: Log,
    state: Mutex<State>,
}

#[derive(Default)]
struct State {
    /// The finder's.
    address: String,
    /// The takes that are written or that this finder can't hear, until the watch shows them or
    /// the address changes.
    done: BTreeSet<String>,
    unheard: Vec<Unheard>,
    /// The take that it asks about.
    asked: Option<Unheard>,
}

impl ChordAsker {
    pub fn new(
        client: &Client,
        cluster: Cluster,
        namespace: &str,
        changed: Tell,
        log: Log,
    ) -> Self {
        Self {
            asker: Arc::new(Asker {
                client: client.patient(HEADERS_TIME),
                cluster,
                namespace: namespace.to_owned(),
                changed,
                log,
                state: Mutex::default(),
            }),
            asking: None,
        }
    }

    /// Goes on with the first take that isn't done, at an address that is empty without a chord
    /// finder. It returns at once.
    pub fn ask(&mut self, address: &str, unheard: Vec<Unheard>) {
        let mut state = self.asker.state();
        if address != state.address {
            self.asking = None;
            *state = State {
                address: address.to_owned(),
                ..State::default()
            };
        }
        if address.is_empty() {
            return;
        }
        let keys: BTreeSet<_> = unheard.iter().map(Unheard::key).collect();
        state.done.retain(|key| keys.contains(key));
        let next = unheard
            .iter()
            .find(|each| !state.done.contains(&each.key()));
        let next = next.filter(|_| state.asked.is_none()).cloned();
        state.unheard = unheard;
        // A take whose session is in the archive by now isn't wanted any more. The finder may
        // have its sound already, so `control` still waits for the answer.
        let Some(take) = next else {
            return;
        };
        state.asked = Some(take.clone());
        drop(state);
        let (asker, address) = (Arc::clone(&self.asker), address.to_owned());
        self.asking = Some(Task(tokio::spawn(async move {
            asker.hear(&address, &take).await;
        })));
    }

    /// Returns the takes of a Song that still get their chords.
    pub fn hearing(&self, song: &str) -> BTreeSet<String> {
        let state = self.asker.state();
        let open = state.unheard.iter();
        open.filter(|each| !state.done.contains(&each.key()))
            .chain(&state.asked)
            .filter(|each| each.song == song)
            .map(|each| each.take.clone())
            .collect()
    }
}

/// Why a step didn't work.
struct Fault {
    why: String,
    kind: Kind,
}

#[derive(PartialEq)]
enum Kind {
    /// The finder or the API server can't be reached.
    Away,
    /// The finder says that it can't yet, or the take isn't in the Song yet.
    NotYet,
    /// The finder didn't finish.
    Slow,
    /// It will never work.
    Final,
}

impl Fault {
    fn new(kind: Kind, why: impl Into<String>) -> Self {
        Self {
            why: why.into(),
            kind,
        }
    }
}

impl Asker {
    fn state(&self) -> MutexGuard<'_, State> {
        self.state.lock().unwrap_or_else(PoisonError::into_inner)
    }

    /// Gets the chords of a take and writes them.
    async fn hear(&self, address: &str, take: &Unheard) {
        let result = match self.chords_of(address, take).await {
            Ok(chords) => self.write(take, chords).await,
            Err(why) => Err(why),
        };
        if let Err(why) = result {
            let (song, take) = (&take.song, &take.take);
            (self.log)(format!(
                "the Song {song} has no chords for the take {take}: {why}"
            ));
        }
        let mut state = self.state();
        // The end of a task can cross with a new address, which has other answers.
        if state.address == address && state.asked.as_ref() == Some(take) {
            state.done.insert(take.key());
            state.asked = None;
        }
        drop(state);
        (self.changed)();
    }

    async fn chords_of(&self, address: &str, take: &Unheard) -> Result<Vec<TakeChord>, String> {
        let (mut refused, mut slow) = (0, 0);
        let mut delay = FIRST_RETRY;
        loop {
            let answered = timeout(ANSWER_TIME, self.request(address, take)).await;
            let too_late = || Fault::new(Kind::Slow, "the chord finder didn't finish in time");
            let fault = match answered.unwrap_or_else(|_| Err(too_late())) {
                Ok(chords) => return Ok(chords),
                Err(fault) => fault,
            };
            refused += u32::from(fault.kind != Kind::Away);
            slow += u32::from(fault.kind == Kind::Slow);
            if fault.kind == Kind::Final || refused >= MOST_ASKED || slow >= MOST_SLOW {
                return Err(fault.why);
            }
            pause(&mut delay).await;
        }
    }

    /// Asks once.
    async fn request(&self, address: &str, take: &Unheard) -> Result<Vec<TakeChord>, Fault> {
        #[derive(Default, Deserialize)]
        #[serde(default)]
        struct Said {
            chords: Vec<TakeChord>,
        }
        let path = format!("/chords?{}", take.question.query());
        let answer = self.client.get(address, &path).await;
        let mut answer = answer.map_err(|failure| Fault::new(Kind::Away, failure.to_string()))?;
        let status = answer.status.as_u16();
        if status != 200 {
            let said = answer.said().await;
            let (words, said) = (status_words(answer.status), String::from_utf8_lossy(&said));
            let why = format!("the chord finder answered with {words}: {}", said.trim());
            return Err(if status == 503 {
                Fault::new(Kind::NotYet, why)
            } else {
                Fault::new(
                    Kind::Final,
                    format!("the chord finder can't hear it: {why}"),
                )
            });
        }
        let said: Said = read_first(&answer.whole().await).map_err(|why| {
            let why = format!("the answer of the chord finder was cut off: {why}");
            Fault::new(Kind::NotYet, why)
        })?;
        Ok(said.chords)
    }

    /// Adds the chords to the status of the Song, beside what the operator writes there. The
    /// entries of takes that somebody removed go.
    ///
    /// It tries for as long as the API server is away. When the server refuses the chords, or
    /// when the take doesn't come, the other takes have their turn.
    async fn write(&self, take: &Unheard, chords: Vec<TakeChord>) -> Result<(), String> {
        let heard = TakeChords {
            take: take.take.clone(),
            inputs: take.question.tracks.clone(),
            chords,
            ..TakeChords::default()
        };
        let mut missing = 0;
        let mut delay = FIRST_RETRY;
        loop {
            let fault = match self.write_once(take, &heard).await {
                Ok(()) => return Ok(()),
                Err(fault) => fault,
            };
            missing += u32::from(fault.kind == Kind::NotYet);
            if fault.kind == Kind::Final || missing >= MOST_ASKED {
                return Err(fault.why);
            }
            pause(&mut delay).await;
        }
    }

    async fn write_once(&self, take: &Unheard, heard: &TakeChords) -> Result<(), Fault> {
        let cluster = self.cluster.until(Instant::now() + PRESS_TIME);
        let fault = |failure: crate::cluster::Failure| {
            let is_final = failure.refused() && failure.status() != 429;
            let kind = if is_final { Kind::Final } else { Kind::Away };
            Fault::new(kind, failure.without_names().to_string())
        };
        loop {
            let song: Song = match cluster.get(&self.namespace, &take.song).await {
                Ok(song) => song,
                Err(failure) if failure.not_found() => return Ok(()),
                Err(failure) => return Err(fault(failure)),
            };
            if song.metadata.uid != take.uid {
                return Ok(());
            }
            if take_in(&song, &take.take).is_none() {
                // The writer of the Song hasn't written it yet.
                return Err(Fault::new(Kind::NotYet, "the take isn't in the Song yet"));
            }
            let kept = song.status.chords.iter();
            let kept =
                kept.filter(|held| held.take != take.take && take_in(&song, &held.take).is_some());
            let next: Vec<_> = kept.chain([heard]).collect();
            let patch = json!({
                "metadata": {"resourceVersion": song.metadata.resource_version},
                "status": {"chords": next},
            });
            let written = cluster.patch_status::<Song>(&self.namespace, &take.song, &patch, KEYS);
            match written.await {
                Ok(_) => return Ok(()),
                // Somebody wrote the Song in between.
                Err(failure) if failure.conflict() => {}
                Err(failure) => return Err(fault(failure)),
            }
        }
    }
}

/// Waits before the next try, each time longer.
async fn pause(delay: &mut Duration) {
    sleep(*delay).await;
    *delay = LONGEST_RETRY.min(2 * *delay);
}
