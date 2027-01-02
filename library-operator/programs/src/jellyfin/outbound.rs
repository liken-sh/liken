//! The progress of the Plays of the cluster, on its way to Jellyfin.

use std::sync::{Mutex, PoisonError};

use progress::{Audience, LastStatus, Message, Recorded, Report, position};
use progress_clock::Version;

use super::api::Api;
use super::date;
use super::delivery::{Deliveries, Turn, time_of};
use super::echoes::Echoes;
use super::index::Index;
use super::item::{Update, ticks};
use super::limit::Limit;
use super::plays::{Play, Plays, Position};
use super::work;
use crate::clock::Clock;
use crate::log::Log;

/// What every writer shares: the server, its index, and the order of the writes.
pub struct Outbound {
    pub api: Api,
    pub index: Index,
    pub echoes: Echoes,
    pub deliveries: Deliveries,
    pub clock: Clock,
    pub log: Log,
    versions: Mutex<progress_clock::Clock>,
    plays: Plays,
}

impl Outbound {
    pub fn new(api: Api, clock: Clock, log: Log, versions: progress_clock::Clock) -> Self {
        Outbound {
            index: Index::new(api.clone(), clock.clone(), log.clone()),
            api,
            echoes: Echoes::default(),
            deliveries: Deliveries::default(),
            clock,
            log,
            versions: Mutex::new(versions),
            plays: Plays::default(),
        }
    }

    /// This machine's time, in milliseconds since 1970.
    pub fn millis(&self) -> u64 {
        let since = self.clock.now().duration_since(std::time::UNIX_EPOCH);
        since.map_or(0, |since| since.as_millis() as u64)
    }

    /// Makes each later version of this role newer than one that it saw.
    pub fn observe(&self, version: Version) {
        self.versions
            .lock()
            .unwrap_or_else(PoisonError::into_inner)
            .observe(version);
    }

    /// The version of something that happened now.
    pub fn next_version(&self) -> Result<Version, String> {
        let next = self
            .versions
            .lock()
            .unwrap_or_else(PoisonError::into_inner)
            .next(self.millis());
        next.map_err(|error| format!("reading a random number: {error}"))
    }

    /// Takes what somebody did in Jellyfin. An older write that still waits is not sent any more.
    pub fn outside(&self, user: &str, item: &str, version: Version) {
        self.observe(version);
        self.deliveries.of(user, item).confirm(Some(version));
    }

    /// Takes the status of a playback pod. One with a version reaches the role through the
    /// recorder.
    pub fn status(&self, name: &str, payload: &[u8]) {
        if payload.is_empty() {
            return self.plays.status_cleared(name);
        }
        match Report::read(payload) {
            Ok(report) if report.position_version.is_empty() && report.attempt == 0 => {
                self.unversioned(name, report.item, &report.position, &report.duration, false);
            }
            Ok(_) => {}
            Err(error) => {
                let play = self.plays.named(name);
                self.log
                    .line(&format!("the status of {play} reads as no report: {error}"));
            }
        }
    }

    /// Takes the position that the recorder wrote, which can be a better one than the last that
    /// the operator saw.
    pub fn recorded(&self, name: &str, payload: &[u8], limit: &Limit) {
        let Ok(record) = Recorded::read(payload) else {
            return;
        };
        let Some(version) = Version::accept(&record.position_version, self.millis()) else {
            return;
        };
        self.observe(version);
        if record.position.is_empty() {
            return;
        }
        let (position, duration) = (
            self.seconds(name, &record.position),
            self.seconds(name, &record.duration),
        );
        let at = Position::recorded(&record, version, position, duration);
        if self.plays.at(name, &at) && record.ended {
            self.write(name, limit);
        }
    }

    pub fn audience(&self, name: &str, payload: &[u8], limit: &Limit) {
        if payload.is_empty() {
            return self.plays.forget(name);
        }
        match Audience::read(payload) {
            Ok(audience) => {
                if self.plays.watched_by(name, audience) {
                    self.write(name, limit);
                }
            }
            Err(error) => {
                let play = self.plays.named(name);
                self.log.line(&format!(
                    "the audience of {play} reads as no audience: {error}"
                ));
            }
        }
    }

    /// Takes the last status of a Play and writes at once, because the person goes on from there.
    pub fn last_status(&self, name: &str, payload: &[u8], limit: &Limit) {
        if payload.is_empty() {
            return self.plays.forget(name);
        }
        match LastStatus::read(payload) {
            Ok(last) if last.position_version.is_empty() && last.attempt == 0 => {
                if self.unversioned(name, last.item, &last.position, &last.duration, true) {
                    self.write(name, limit);
                }
            }
            Ok(_) => {}
            Err(error) => {
                let play = self.plays.named(name);
                self.log.line(&format!(
                    "the final status of {play} reads as no status: {error}"
                ));
            }
        }
    }

    fn unversioned(
        &self,
        name: &str,
        item: i64,
        position: &str,
        duration: &str,
        is_final: bool,
    ) -> bool {
        if position.is_empty() {
            return false;
        }
        let (position, duration) = (self.seconds(name, position), self.seconds(name, duration));
        self.plays.at(
            name,
            &Position {
                item,
                position,
                duration,
                is_final,
                ..Position::default()
            },
        )
    }

    /// Reads a position of a Play. One that is no time is the start.
    fn seconds(&self, name: &str, value: &str) -> i64 {
        position::parse(value).unwrap_or_else(|| {
            let play = self.plays.named(name);
            self.log.line(&format!(
                "the position {value:?} of {play} reads as no time"
            ));
            0
        })
    }

    /// Writes each position that Jellyfin lacks. A Play that stands still causes no request.
    pub fn write_all(&self, limit: &Limit) {
        for name in self.plays.moved() {
            self.write(&name, limit);
        }
    }

    /// Writes the position of a Play for each of its people. What fails stays for the next pass.
    /// The last position of a Play has a line in the log for each person, and the others have one
    /// only when they fail.
    fn write(&self, name: &str, limit: &Limit) {
        let Some(play) = self.plays.to_write(name) else {
            return;
        };
        let Some(item) = self
            .index
            .item_of(&play.aliases, play.season, play.episode, limit)
        else {
            self.log.line(&format!("jellyfin holds no item for {play}"));
            return self.plays.written(name, &play);
        };
        let at = play.version.map_or_else(|| self.clock.now(), time_of);
        // Only a cleared mark takes the played state away. Somebody who sees a film again begins
        // before its end, and has finished it nevertheless.
        let is_watched = play.is_watched();
        let write = Write {
            item: &item,
            position: play.position,
            played: is_watched.then_some(true),
            at,
        };
        let mut is_done = true;
        for person in &play.people {
            let Some(user) = self.index.user_of(person, limit) else {
                self.log
                    .line(&format!("jellyfin holds no user named {person}"));
                continue;
            };
            match self.write_for(name, &play, &user, &write, limit) {
                Ok(true) if play.is_final => self.log.line(&format!(
                    "wrote the final position {} of {play} to jellyfin for person {person}: item {item}, user {user}, {}",
                    work::at(play.position),
                    if is_watched { "played true" } else { "played left as it was" },
                )),
                Ok(_) => {}
                Err(error) => {
                    self.log.line(&format!("could not write the progress of {person} in jellyfin: {error}"));
                    is_done = false;
                }
            }
        }
        if is_done {
            self.plays.written(name, &play);
        }
    }

    /// Writes a position for one person, and returns false where something newer is in its place.
    fn write_for(
        &self,
        name: &str,
        play: &Play,
        user: &str,
        write: &Write,
        limit: &Limit,
    ) -> Result<bool, String> {
        let delivery = self.deliveries.of(user, write.item);
        let turn = delivery.turn(limit)?;
        // The last position can have been written while this thread waited for the index or for its
        // turn.
        if !self.plays.is_current(name, play) || !turn.is_wanted(play.version) {
            return Ok(false);
        }
        if let Some(version) = play.version
            && !turn.is_checked_for(name)
        {
            let held = self.api.user_data(write.item, user, limit)?;
            if turn.is_superseded(&held.last_played_date, version) {
                turn.confirm(play.version);
                return Ok(false);
            }
            if !turn.is_wanted(play.version) {
                return Ok(false);
            }
        }
        self.send(&turn, user, play.version, write, limit)?;
        if !play.is_final && play.version.is_some() {
            turn.check_for(Some(name));
        }
        Ok(true)
    }

    /// Writes the progress of one person in one item.
    pub fn send(
        &self,
        turn: &Turn,
        user: &str,
        version: Option<Version>,
        write: &Write,
        limit: &Limit,
    ) -> Result<(), String> {
        // After a failure, nobody knows what Jellyfin has.
        turn.check_for(None);
        let update = Update {
            playback_position_ticks: ticks(write.position),
            played: write.played,
            last_played_date: date::write(write.at),
        };
        self.api.update(write.item, user, &update, limit)?;
        turn.sent(version, write.at);
        self.echoes
            .remember(user, write.item, write.position, self.clock.running());
        Ok(())
    }
}

/// What a write gives an item.
pub struct Write<'a> {
    pub item: &'a str,
    /// In seconds.
    pub position: i64,
    /// None leaves the played state as it is.
    pub played: Option<bool>,
    pub at: std::time::SystemTime,
}
