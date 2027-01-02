//! What the bus says about each Play. The position comes from the recorder, and the audience, which
//! has the work and the people, from the operator. A Play of a playback pod that has no clock has its
//! position in its status.

use std::collections::HashMap;
use std::sync::{Mutex, MutexGuard, PoisonError};

use progress::watched::{Credits, watched};
use progress::{Audience, Recorded};
use progress_clock::Version;

use super::item::Aliases;
use super::work;

/// One Play, as far as the messages said.
#[derive(Clone, Debug, Default)]
pub struct Play {
    /// Tells two Plays of the same name apart.
    id: u64,
    uid: String,
    attempt: i64,
    has_audience: bool,
    /// Counts the positions, so a write knows whether a newer one came during it.
    revision: u64,
    item: i64,
    pub position: i64,
    duration: i64,
    pub people: Vec<String>,
    pub aliases: Aliases,
    pub season: i64,
    pub episode: i64,
    credits: Vec<Credits>,
    pub version: Option<Version>,
    /// Whether this is its last position.
    pub is_final: bool,
    /// Whether the operator has let it go, and only its last position is left to write.
    is_released: bool,
    /// Whether Jellyfin lacks the position.
    is_pending: bool,
}

impl Play {
    pub fn is_watched(&self) -> bool {
        watched(self.position, self.duration, &self.credits)
    }
}

/// How a line of the log names a Play. Its own name is made from the title.
impl std::fmt::Display for Play {
    fn fmt(&self, text: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        if self.aliases.is_empty() {
            return text.write_str(UNKNOWN);
        }
        write!(
            text,
            "the Play of {}",
            work::named(&self.aliases, self.season, self.episode)
        )
    }
}

const UNKNOWN: &str = "a Play with no audience yet";

/// A position, whichever message has it.
#[derive(Clone, Debug, Default)]
pub struct Position<'a> {
    pub version: Option<Version>,
    pub uid: &'a str,
    pub attempt: i64,
    pub item: i64,
    pub position: i64,
    pub duration: i64,
    pub is_final: bool,
}

impl<'a> Position<'a> {
    pub fn recorded(record: &'a Recorded, version: Version, position: i64, duration: i64) -> Self {
        Position {
            version: Some(version),
            uid: &record.play_uid,
            attempt: record.attempt,
            item: record.item,
            position,
            duration,
            is_final: record.ended,
        }
    }
}

/// Every Play, by its name.
#[derive(Default)]
pub struct Plays(Mutex<Held>);

#[derive(Default)]
struct Held {
    plays: HashMap<String, Play>,
    made: u64,
}

impl Held {
    /// Returns the Play of a message. Any message can be the first one.
    fn of(&mut self, name: &str) -> &mut Play {
        let made = &mut self.made;
        self.plays.entry(name.to_string()).or_insert_with(|| {
            *made += 1;
            Play {
                id: *made,
                ..Play::default()
            }
        })
    }
}

impl Plays {
    fn held(&self) -> MutexGuard<'_, Held> {
        self.0.lock().unwrap_or_else(PoisonError::into_inner)
    }

    /// Returns how a line of the log names the Play.
    pub fn named(&self, name: &str) -> String {
        self.held()
            .plays
            .get(name)
            .map_or_else(|| UNKNOWN.to_string(), Play::to_string)
    }

    /// Takes the end of a status. The playback pod clears it before the operator sends the last
    /// position, so the audience stays.
    pub fn status_cleared(&self, name: &str) {
        if let Some(play) = self.held().plays.get_mut(name)
            && play.version.is_none()
            && !play.is_final
        {
            play.is_pending = false;
        }
    }

    /// Takes a position, and returns whether Jellyfin lacks it now.
    pub fn at(&self, name: &str, at: &Position) -> bool {
        let mut held = self.held();
        let play = held.of(name);
        if play.has_audience && (play.uid != at.uid || play.attempt != at.attempt) {
            return false;
        }
        if at.version < play.version {
            return false;
        }
        if at.version.is_some() && at.version == play.version {
            // The recorder can close a Play at the position that it has already.
            play.is_final |= at.is_final;
            return play.is_pending && at.is_final;
        }
        let stands_still =
            play.revision != 0 && play.position == at.position && play.item == at.item;
        if at.version.is_none() && !at.is_final && stands_still {
            return false;
        }
        (play.uid, play.attempt) = (at.uid.to_string(), at.attempt);
        (play.item, play.position, play.duration) = (at.item, at.position, at.duration);
        (play.version, play.is_final, play.is_pending) = (at.version, at.is_final, true);
        play.revision += 1;
        true
    }

    /// Takes who watches what, and returns whether the last position was there before.
    pub fn watched_by(&self, name: &str, audience: Audience) -> bool {
        let mut held = self.held();
        let play = held.of(name);
        let is_same = play.uid == audience.play_uid;
        if is_same && play.attempt > audience.attempt {
            return false;
        }
        if !is_same || play.attempt != audience.attempt {
            held.plays.remove(name);
        }
        let play = held.of(name);
        let has_waited = !play.has_audience && play.is_final && play.is_pending;
        (play.uid, play.attempt, play.has_audience) = (audience.play_uid, audience.attempt, true);
        (play.people, play.aliases) = (audience.people, audience.aliases);
        (play.season, play.episode, play.credits) =
            (audience.season, audience.episode, audience.credits);
        has_waited
    }

    /// Lets a Play go. One whose last position isn't in Jellyfin yet stays until it is.
    pub fn forget(&self, name: &str) {
        let mut held = self.held();
        match held.plays.get_mut(name) {
            Some(play) if play.is_final && play.is_pending && !play.people.is_empty() => {
                play.is_released = true
            }
            _ => drop(held.plays.remove(name)),
        }
    }

    /// Returns the names of the Plays whose position Jellyfin lacks, in their order.
    pub fn moved(&self) -> Vec<String> {
        let held = self.held();
        let moved = held
            .plays
            .iter()
            .filter(|(_, play)| play.is_pending && !play.people.is_empty());
        let mut names: Vec<String> = moved.map(|(name, _)| name.clone()).collect();
        names.sort_unstable();
        names
    }

    /// Returns a Play whose position Jellyfin lacks. Without people there is nobody to write for.
    pub fn to_write(&self, name: &str) -> Option<Play> {
        let held = self.held();
        held.plays
            .get(name)
            .filter(|play| play.is_pending && !play.people.is_empty())
            .cloned()
    }

    /// Whether a position is still the newest one that the Play has.
    pub fn is_current(&self, name: &str, play: &Play) -> bool {
        let held = self.held();
        held.plays
            .get(name)
            .is_some_and(|now| now.id == play.id && now.revision == play.revision && now.is_pending)
    }

    /// Notes that this position is done. A newer one that came meanwhile stays.
    pub fn written(&self, name: &str, play: &Play) {
        let mut held = self.held();
        if let Some(now) = held.plays.get_mut(name)
            && now.id == play.id
            && now.revision == play.revision
        {
            now.is_pending = false;
            if now.is_released {
                held.plays.remove(name);
            }
        }
    }
}
