//! The marks that a person sets in the media browser, on their way to Jellyfin: a title is watched,
//! or its progress is cleared.
//!
//! The broker has each mark for a day and sends it again with every subscription. A mark that goes
//! to Jellyfin twice would undo what a person changed there since. So the role keeps a message on
//! the bus for each mark that it sent. It also asks Jellyfin before each write, and leaves an item
//! whose last play is newer than the mark.
//!
//! The role sends the marks in its pass and not as they come. With a new subscription, the marks and
//! the messages about the sent ones come in any order, and by the next pass both are there.

use std::collections::BTreeMap;
use std::sync::{Arc, Mutex, MutexGuard, PoisonError};
use std::time::{Duration, SystemTime, UNIX_EPOCH};

use progress::mark::{Kind, Mark, Work};
use progress::{Message, Topics};
use progress_clock::Version;
use serde::{Deserialize, Serialize};

use super::bus::Bus;
use super::date;
use super::delivery::time_of;
use super::item::Aliases;
use super::limit::Limit;
use super::mark_targets::{self, Target};
use super::outbound::{Outbound, Write};
use super::work;

/// How long the broker has a mark. The recorder clears it then.
const RETENTION: Duration = Duration::from_secs(24 * 60 * 60);

/// The message about a mark that was sent: the time of the press.
#[derive(Default, Deserialize, Serialize)]
#[serde(default)]
struct Sent {
    at: i64,
}

pub struct Marks {
    out: Arc<Outbound>,
    bus: Arc<dyn Bus>,
    topics: Topics,
    held: Mutex<Held>,
}

#[derive(Default)]
struct Held {
    waiting: BTreeMap<String, (Mark, Version)>,
    /// The time of the press of each mark that was sent, and whether its message is on its way.
    sent: BTreeMap<String, (i64, bool)>,
}

impl Marks {
    pub fn new(out: Arc<Outbound>, bus: Arc<dyn Bus>, topics: Topics) -> Self {
        Marks {
            out,
            bus,
            topics,
            held: Mutex::default(),
        }
    }

    fn held(&self) -> MutexGuard<'_, Held> {
        self.held.lock().unwrap_or_else(PoisonError::into_inner)
    }

    fn line(&self, text: &str) {
        self.out.log.line(text);
    }

    /// Whether the broker still has a mark of this time.
    fn stands(&self, at: i64) -> bool {
        second(at)
            .and_then(|at| at.checked_add(RETENTION))
            .is_some_and(|end| end > self.out.clock.now())
    }

    /// Takes a mark for the next pass. An empty payload is the end of the mark.
    pub fn receive(&self, name: &str, payload: &[u8]) {
        if payload.is_empty() {
            return self.forget(name);
        }
        // The recorder clears what is no mark.
        let Ok(mark) = Mark::read(payload) else {
            return self.line(&format!(
                "the mark {name} reads as no mark, and the role sends nothing for it"
            ));
        };
        let version = match mark.position_version.as_str() {
            "" => second(mark.at)
                .and_then(|at| Version::historical(at, name))
                .filter(|version| version.is_acceptable(self.out.millis())),
            version => Version::accept(version, self.out.millis()),
        };
        let Some(version) = version else {
            return self.line(&format!("the mark {name} has an invalid position version"));
        };
        self.out.observe(version);
        let mut held = self.held();
        if !held.sent.contains_key(name) {
            held.waiting.insert(name.to_string(), (mark, version));
        }
    }

    /// Takes the message about a mark that was sent. The role that sent it can have been a pod
    /// before this one.
    pub fn receive_sent(&self, name: &str, payload: &[u8]) {
        if payload.is_empty() {
            self.held().sent.remove(name);
            return;
        }
        match serde_json::from_slice::<Sent>(payload) {
            Ok(sent) if self.stands(sent.at) => {
                let mut held = self.held();
                held.sent.insert(name.to_string(), (sent.at, true));
                held.waiting.remove(name);
            }
            // The mark can have ended while no role ran, and nobody else clears this.
            _ => drop(self.bus.keep(&self.topics.mark_sent(name), Vec::new())),
        }
    }

    /// Sends the messages about the sent marks again in each session. A broker that restarted has
    /// none of them, and the media browser sends its marks again.
    pub fn connected(&self) {
        let mut held = self.held();
        held.sent.retain(|_, (at, _)| self.stands(*at));
        held.sent
            .values_mut()
            .for_each(|(_, is_kept)| *is_kept = false);
        drop(held);
        self.keep_sent();
    }

    /// Sends each message that isn't on its way. The next pass goes on where the list of the client
    /// was full.
    fn keep_sent(&self) {
        let mut held = self.held();
        for (name, (at, is_kept)) in held.sent.iter_mut().filter(|(_, (_, is_kept))| !is_kept) {
            let payload = serde_json::to_vec(&Sent { at: *at }).unwrap_or_default();
            if !self.bus.keep(&self.topics.mark_sent(name), payload) {
                return;
            }
            *is_kept = true;
        }
    }

    fn forget(&self, name: &str) {
        let mut held = self.held();
        held.waiting.remove(name);
        let was_sent = held.sent.remove(name).is_some();
        drop(held);
        if was_sent {
            self.bus.keep(&self.topics.mark_sent(name), Vec::new());
        }
    }

    /// Sends every mark that waits, in the order of their names. One that fails waits for the next
    /// pass.
    pub fn send_all(&self, limit: &Limit) {
        let waiting = self.held().waiting.clone();
        for (name, (mark, version)) in waiting {
            if !self.stands(mark.at) {
                self.line(&format!("the mark {name} was pressed more than 24h0m0s ago, and the role sends nothing for it"));
                self.held().waiting.remove(&name);
            } else if self.send(&name, &mark, version, limit) {
                let mut held = self.held();
                held.sent.insert(name.clone(), (mark.at, false));
                held.waiting.remove(&name);
            }
        }
        self.keep_sent();
    }

    /// Sends a mark for each of its people, and returns whether it is done. A person or an episode
    /// that Jellyfin doesn't have is done. When something fails, the next pass sends the whole mark
    /// again, and finds its own date in each item that it wrote.
    fn send(&self, name: &str, mark: &Mark, version: Version, limit: &Limit) -> bool {
        if mark.people.is_empty() {
            self.line(&format!(
                "the mark {name} names nobody, and jellyfin keeps progress by person"
            ));
            return true;
        }
        let (targets, missing) = self.targets(&mark.aliases, mark.works(name), limit);
        let work = work::named(&mark.aliases, mark.season, mark.episode);
        if targets.is_empty() {
            self.line(&format!(
                "jellyfin holds no item for the mark {name} of {work}"
            ));
            return true;
        }
        // A mark of a list has one line for each person, and not one for each episode.
        let is_list = !mark.episodes.is_empty();
        let mut is_done = true;
        for person in &mark.people {
            let Some(user) = self.out.index.user_of(person, limit) else {
                self.line(&format!("jellyfin holds no user named {person}"));
                continue;
            };
            let to = To {
                mark: name,
                aliases: &mark.aliases,
                version,
                person,
                user: &user,
            };
            let (mut written, mut played, mut since) = (0, 0, 0);
            for target in &targets {
                match self.write(&to, target, limit) {
                    Ok((outcome, line)) => {
                        match outcome {
                            Outcome::Written => written += 1,
                            Outcome::Played => played += 1,
                            Outcome::Since => since += 1,
                        }
                        if let Some(line) = line.filter(|_| !is_list) {
                            self.line(&line);
                        }
                    }
                    Err(error) => {
                        is_done = false;
                        if let Some(line) = error {
                            self.line(&line);
                        }
                    }
                }
            }
            if is_list {
                self.line(&format!(
                    "wrote the mark {name} on {} episodes of {work} to jellyfin for person {person}: \
                     {written} written, {played} already played, {since} played since the press, {missing} not held",
                    mark.episodes.len(),
                ));
            }
        }
        is_done
    }

    /// Returns the items of a mark, and how many of its works Jellyfin doesn't have.
    fn targets(&self, aliases: &Aliases, works: Vec<Work>, limit: &Limit) -> (Vec<Target>, usize) {
        let (mut targets, mut missing) = (Vec::new(), 0);
        for work in works {
            match self
                .out
                .index
                .item_of(aliases, work.season, work.episode, limit)
            {
                Some(item) => {
                    let span = self.out.index.span_of(&item);
                    mark_targets::add(&mut targets, Target::new(item, work, span));
                }
                None => missing += 1,
            }
        }
        (targets, missing)
    }

    /// Writes one item for one person. The result has the line for the log, if there is one.
    fn write(
        &self,
        to: &To,
        target: &Target,
        limit: &Limit,
    ) -> Result<(Outcome, Option<String>), Option<String>> {
        let To {
            mark,
            aliases,
            version,
            person,
            user,
        } = *to;
        let Target { item, work, .. } = target;
        let named = work::named(aliases, work.season, work.episode);
        let delivery = self.out.deliveries.of(user, item);
        let turn = delivery.turn(limit).map_err(|_| None)?;
        if !turn.is_wanted(Some(version)) {
            return Ok((Outcome::Since, None));
        }
        let held = self.out.api.user_data(item, user, limit).map_err(|error| {
            Some(format!("could not read the progress of {person} in jellyfin before the mark {mark}: {error}"))
        })?;
        if !turn.is_wanted(Some(version)) || turn.is_superseded(&held.last_played_date, version) {
            turn.confirm(Some(version));
            let line = format!(
                "jellyfin holds a play of {named} by person {person} at {}, at or after the mark {mark}, and the role leaves it",
                held.last_played_date.trim(),
            );
            return Ok((Outcome::Since, Some(line)));
        }
        // Only the date would change. So a list over seasons that the person saw in Jellyfin costs
        // no writes.
        let is_end = work.mark == Kind::Watched && target.is_last_part();
        if is_end && held.played && held.playback_position_ticks == 0 {
            turn.confirm(Some(version));
            let line = format!(
                "jellyfin holds {named} as played by person {person}, and the mark {mark} changes nothing there"
            );
            return Ok((Outcome::Played, Some(line)));
        }
        let (position, played) = target.progress();
        // The date is that of the press, so the mark reads its own write back as no newer play.
        let pressed = time_of(version);
        let write = Write {
            item,
            position,
            played,
            at: pressed,
        };
        self.out
            .send(&turn, user, Some(version), &write, limit)
            .map_err(|error| {
                Some(format!(
                    "could not write the mark {mark} of {named} for {person} in jellyfin: {error}"
                ))
            })?;
        let line = format!(
            "wrote the mark {mark} of {named} to jellyfin for person {person}: item {item}, user {user}, \
             {} at {} of the file, pressed at {}",
            work.mark.word(),
            work::at(position),
            date::write(pressed),
        );
        Ok((Outcome::Written, Some(line)))
    }
}

/// For whom a mark is written.
#[derive(Clone, Copy)]
struct To<'a> {
    mark: &'a str,
    aliases: &'a Aliases,
    version: Version,
    person: &'a str,
    user: &'a str,
}

enum Outcome {
    Written,
    /// Jellyfin had it as played already.
    Played,
    /// The person played it after the press.
    Since,
}

/// The time of a Unix second.
fn second(at: i64) -> Option<SystemTime> {
    let length = Duration::from_secs(at.unsigned_abs());
    if at < 0 {
        UNIX_EPOCH.checked_sub(length)
    } else {
        UNIX_EPOCH.checked_add(length)
    }
}
