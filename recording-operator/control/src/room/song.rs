//! The song that somebody plays along to. A song that can't be split has no other effect on a
//! picture than its own message.

use recording::{Conditions, PlayAlong, Recorder, Recording, Studio};
use screen_contract::{Heard, Line, PlayAlongPart, PlayAlongState, State};

use super::levels::is_sound;
use super::loudness::{SILENCE, tenth};
use super::trouble::some_text;
use crate::live_view::MAIN_KEYS;
use crate::reasons::{PLAY_ALONG_CAPTURED, PLAY_ALONG_READY, is_ordinary};
use crate::recorder::OnScreen;
use crate::time::{Span, Time};

/// How long the splitter can say nothing before the screen says so. A new pod takes a moment
/// until it answers.
const PATIENCE: Span = Span::seconds(10);

const CANT_HEAR: &str = "Can't play the song";
/// A splitter that nobody tells the parts plays the whole song, so this doesn't say that nobody
/// hears it.
const NO_SPLITTER: &str = "The splitter isn't responding";

/// The order of the parts on the screen. Any others follow in the order of the model.
const ORDER: [&str; 6] = ["vocals", "guitar", "drums", "bass", "piano", "other"];

/// How long a song can be late before the screen no longer says that it's heard in a second.
/// The splitter rounds the delay.
const OVERDUE: f64 = 1.0;

/// What the splitter said last.
#[derive(Clone, Debug)]
pub struct Said<'a> {
    pub state: &'a str,
    pub message: &'a str,
    /// How many seconds after the backing track the song is heard.
    pub delay: Option<f64>,
    pub parts: Vec<PlayAlongPart>,
    /// The peaks since the last line of what is left of the song.
    pub heard: Option<[f64; 2]>,
}

fn state_of(word: &str) -> PlayAlongState {
    match word {
        "loading" => PlayAlongState::Loading,
        "silent" => PlayAlongState::Silent,
        "starting" => PlayAlongState::Starting,
        "playing" => PlayAlongState::Playing,
        "late" => PlayAlongState::Late,
        "direct" => PlayAlongState::Direct,
        "failed" => PlayAlongState::Failed,
        _ => PlayAlongState::Other,
    }
}

/// What control knows about when the song began to come in. The splitter says that the song
/// starts, and not since when.
#[derive(Clone, Copy, Debug, Default)]
struct Wait {
    /// It's absent while the splitter doesn't answer.
    state: Option<PlayAlongState>,
    /// It's never when the song was already coming in as control connected.
    since: Time,
}

impl Wait {
    /// Takes the state that the splitter is in now.
    fn follow(&mut self, state: Option<PlayAlongState>, now: Time) {
        use PlayAlongState::{Late, Starting};

        if state == self.state {
            return;
        }
        self.since = match (self.state, state) {
            // A slow machine doesn't change when the song came in.
            (Some(Starting), Some(Late)) | (Some(Late), Some(Starting)) => self.since,
            (_, Some(Late)) | (None, _) => Time::NEVER,
            _ => now,
        };
        self.state = state;
    }

    /// Returns in how many seconds the song is heard that comes in after this delay. The song
    /// goes on in a pause, so a pause doesn't stop the wait.
    fn left(&self, delay: Option<f64>, now: Time) -> Option<f64> {
        if self.state != Some(PlayAlongState::Starting) || self.since.is_never() {
            return None;
        }
        let left = delay? - (now - self.since).as_seconds();
        if left <= -OVERDUE {
            return Some(0.0);
        }
        Some(tenth(left).max(0.1))
    }
}

/// What control knows about the splitter of one Recorder.
#[derive(Clone, Debug, Default)]
pub struct Song {
    wait: Wait,
    /// When the splitter was last heard of.
    since: Time,
    /// There is a song.
    plays: bool,
}

impl Song {
    /// Starts to follow a splitter.
    pub fn follow(&mut self, now: Time) {
        self.since = now;
    }

    /// Notes when the splitter said something. `state` is the word that it says now.
    pub fn hear(&mut self, state: Option<&str>, now: Time) {
        if state.is_some() {
            self.since = now;
        }
        let state = state.filter(|state| !state.is_empty()).map(state_of);
        self.wait.follow(state, now);
    }

    /// Says whether a song plays. It keeps a lit screen on, as any other sound does that isn't
    /// an instrument's. `peaks` are those of the whole song.
    pub fn sounds(&mut self, peaks: Option<&[f64]>) -> bool {
        let before = self.plays;
        let sounds = |peaks: &[f64]| peaks.iter().any(|peak| is_sound(*peak, before));
        self.plays = peaks.is_some_and(sounds);
        self.plays
    }

    /// Adds the song to a line that has the inputs, or that can have them in a moment. The
    /// screen keeps a place for the parts under the inputs, so its rows would move if a line
    /// with inputs had no song. An unknown picture without a session has no inputs, and nobody
    /// knows what it's about.
    ///
    /// `follows` says whether something follows the splitter now.
    pub fn draw(
        &self,
        line: &mut Line,
        sight: Room<'_>,
        follows: bool,
        said: Option<&Said<'_>>,
        now: Time,
    ) {
        let recorder = sight.recorder;
        let Some(play) = recorder.and_then(|recorder| recorder.spec.plays_along()) else {
            return;
        };
        if line.state == State::Unknown && line.tracks.is_empty() {
            return;
        }
        let mut drawn = screen_contract::PlayAlong {
            tracks: tracks_of(sight.studio, play),
            state: PlayAlongState::Loading,
            ..screen_contract::PlayAlong::default()
        };
        if let Some(said) = said {
            let state = state_of(said.state);
            drawn.state = state;
            drawn.delay = said.delay;
            drawn.left = self.wait.left(said.delay, now);
            drawn.parts = in_order(said.parts.clone());
            if state == PlayAlongState::Failed {
                drawn.message = failure(said.message);
            } else {
                drawn.heard = said.heard.map(|[left, right]| Heard {
                    left: audible(left),
                    right: audible(right),
                });
            }
            drawn.saved = state != PlayAlongState::Direct
                && sight.reachable
                && matches!(line.state, State::Recording | State::Interrupted)
                && is_saved(sight.shown);
        } else if let Some(recorder) = recorder {
            drawn.parts = in_order(known_parts(recorder, play));
            if let Some(why) = self.why_silent(recorder, follows, now) {
                (drawn.state, drawn.message) = (PlayAlongState::Failed, Some(why));
            }
        }
        line.play_along = Some(drawn);
    }

    /// Returns why there is no song when no splitter answers, unless it can still come.
    fn why_silent(&self, recorder: &Recorder, follows: bool, now: Time) -> Option<String> {
        if follows {
            // The condition can be about the keys alone then.
            return (now - self.since >= PATIENCE).then(|| NO_SPLITTER.into());
        }
        let ready = recorder.status.conditions.named(PLAY_ALONG_READY)?;
        (ready.status == "False" && !is_ordinary(&ready.reason))
            .then(|| format!("{CANT_HEAR}. {}", ready.message))
    }
}

/// What the picture of a song depends on beside the splitter.
#[derive(Clone, Copy, Debug)]
pub struct Room<'a> {
    pub recorder: Option<&'a Recorder>,
    pub studio: Option<&'a Studio>,
    /// The session that the screen is about.
    pub shown: Option<&'a Recording>,
    /// The watches have the present state of the API server.
    pub reachable: bool,
}

fn tracks_of(studio: Option<&Studio>, play: &PlayAlong) -> Vec<String> {
    let mut tracks = studio
        .into_iter()
        .flat_map(|from| &from.spec.backing_tracks);
    let named = tracks.find(|track| track.name == play.backing_track);
    named
        .map(|track| track.channels.clone())
        .unwrap_or_default()
}

/// Returns the parts while no splitter answers. The status keeps the ones of the last splitter
/// with this model, and the spec has what the next one gets.
fn known_parts(recorder: &Recorder, play: &PlayAlong) -> Vec<PlayAlongPart> {
    let known = recorder
        .status
        .play_along
        .iter()
        .flat_map(|held| &held.parts);
    known
        .map(|part| PlayAlongPart {
            name: part.name.clone(),
            key: part.key.clone(),
            out: play.without.contains(&part.name),
        })
        .collect()
}

fn in_order(mut parts: Vec<PlayAlongPart>) -> Vec<PlayAlongPart> {
    for part in &mut parts {
        // The key of the live view keeps its meaning.
        if MAIN_KEYS.contains(&&*part.key) {
            part.key.clear();
        }
        part.key = part.key.to_uppercase();
    }
    let place = |part: &PlayAlongPart| {
        let at = ORDER.iter().position(|name| *name == part.name);
        at.unwrap_or(ORDER.len())
    };
    parts.sort_by_key(place);
    parts
}

/// Returns what the screen says about the message of a splitter that failed. The screen shows
/// it as it is, so it has to say that the song doesn't play. The splitter sends either a
/// sentence, or an error that starts lowercase.
fn failure(said: &str) -> Option<String> {
    let first = said.chars().next()?;
    let between = if first.is_uppercase() { ". " } else { ": " };
    some_text(&format!("{CANT_HEAR}{between}{said}"))
}

/// Returns a level in tenths of a decibel, and nothing for silence.
fn audible(level: f64) -> Option<f64> {
    (level > SILENCE).then(|| tenth(level))
}

/// Says whether the second recorder of a session saves the song.
fn is_saved(session: Option<&Recording>) -> bool {
    let Some(session) = session.filter(|session| session.active()) else {
        return false;
    };
    let saves = session.status.conditions.named(PLAY_ALONG_CAPTURED);
    saves.is_some_and(recording::Condition::is_true)
}
