//! What the recorder does with each message: a topic and a payload come in, and the messages to publish
//! come out.

use std::collections::{BTreeSet, HashMap};
use std::time::{Duration, SystemTime};

use progress::mark::{Kind, Work};
use progress::recommendation::Act;
use progress::topics::PlayKind;
use progress::topics::{Topic, Topics};
use progress::{
    Audience, LastStatus, Mark, Message, OutsidePlay, PlaybackTopics, Press, Recorded, Report,
    position,
};
use progress_clock::Version;
use sqlite_client::{Error, Row, Stop, Until, Written};

use super::attempts::Attempts;
use super::history::History;
use super::outside::milliseconds;
use super::plays::{self, Place};
use super::press;
use crate::catalog::days::{at_seconds, day_of, seconds};
use crate::catalog::table::Statement;
use crate::cells;
use crate::clock::Clock;
use crate::log::Log;
use crate::opaque::hashed;

/// How long the bus keeps a mark after the press. It is longer than a restart of the jellyfin role,
/// which reads the same message to send the mark to Jellyfin.
const MARK_RETENTION: Duration = Duration::from_secs(24 * 60 * 60);

/// How long one message can take, so a disk that hangs or nodes that are away do not stop the recorder
/// for good.
pub const LIMIT: Duration = Duration::from_secs(30);

/// A retained message to publish. An empty payload clears the topic.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Answer {
    pub topic: String,
    pub payload: Vec<u8>,
}

pub struct Recorder {
    pub namespace: String,
    pub topics: Topics,
    pub playback: PlaybackTopics,
    pub history: History,
    pub log: Log,
    pub clock: Clock,
    pub stop: Stop,
    pub limit: Duration,
    pub attempts: Attempts,
    /// The marks to clear, and when. They are only in memory: after a restart the bus sends each mark
    /// again.
    pub clears: BTreeSet<(SystemTime, String)>,
}

impl Recorder {
    /// Every topic that the recorder listens to, as filters.
    pub fn filters(topics: &Topics, playback: &PlaybackTopics) -> [String; 7] {
        use progress::topics::EVERY;
        [
            playback.status(EVERY),
            topics.audience(EVERY),
            topics.last_status(EVERY),
            topics.outside(EVERY),
            topics.mark(EVERY),
            topics.recommendation(EVERY),
            topics.forget(EVERY),
        ]
    }

    /// Records one message. An empty payload is a topic that somebody cleared. It changes no row,
    /// because the rows are the history.
    pub fn receive(&mut self, topic: &str, payload: &[u8]) -> Option<Answer> {
        if let Some(play) = self.playback.read_status(topic) {
            return self.report(play, payload);
        }
        // A copy, because the name borrows from the topic and not from the recorder.
        let topics = self.topics.clone();
        match topics.read(topic)? {
            Topic::Play { name, kind } => match kind {
                PlayKind::Audience => self.audience(name, payload),
                PlayKind::Outside => self.outside(name, payload),
                PlayKind::Mark => self.mark(name, payload),
                PlayKind::Final => self.last(name, payload),
                PlayKind::MarkSent | PlayKind::Recorded => None,
            },
            Topic::Recommendation(name) => self.recommendation(name, payload),
            Topic::Forget(person) => self.forget(person, payload),
        }
    }

    /// When the next mark has to be cleared.
    pub fn next_clear(&self) -> Option<SystemTime> {
        self.clears.first().map(|(at, _)| *at)
    }

    /// The marks to clear now.
    pub fn clear_marks(&mut self) -> Vec<Answer> {
        let now = self.clock.now();
        let mut answers = Vec::new();
        while let Some((at, topic)) = self.clears.pop_first() {
            if at > now {
                self.clears.insert((at, topic));
                break;
            }
            answers.push(cleared(topic));
        }
        answers
    }

    fn now(&self) -> i64 {
        seconds(self.clock.now())
    }

    fn until(&self) -> Until {
        self.stop.within(self.limit)
    }

    fn named(&self, play: &str) -> String {
        format!("the Play {}/{}", self.namespace, hashed(play))
    }

    /// Reads a payload, and writes a line for one that is not the message of its topic.
    fn read<M: Message>(&self, what: &str, kind: &str, play: &str, payload: &[u8]) -> Option<M> {
        if payload.is_empty() {
            return None;
        }
        M::read(payload)
            .inspect_err(|error| {
                let play = self.named(play);
                self.log
                    .line(&format!("the {what} of {play} reads as no {kind}: {error}"));
            })
            .ok()
    }

    // A position that reads as no time counts as 0, so the rest of the message is recorded.
    fn seconds(&self, play: &str, value: &str) -> i64 {
        position::parse(value).unwrap_or_else(|| {
            let play = self.named(play);
            self.log.line(&format!(
                "the position {value:?} of {play} reads as no time"
            ));
            0
        })
    }

    fn place(&self, play: &str, position: &str, duration: &str) -> Place {
        Place {
            position: self.seconds(play, position),
            duration: self.seconds(play, duration),
        }
    }

    fn is_acceptable(&self, version: &str) -> bool {
        Version::accept(version, milliseconds(self.clock.now())).is_some()
    }

    fn report(&mut self, play: &str, payload: &[u8]) -> Option<Answer> {
        let report: Report = self.read("status", "report", play, payload)?;
        if report.position_version.is_empty() {
            return (report.attempt <= 0)
                .then(|| self.save_unversioned(play, &report))
                .flatten();
        }
        let readable = !report.position.is_empty()
            && position::parse(&report.position).is_some()
            && self.is_acceptable(&report.position_version);
        if !readable || !self.attempts.accepts(play, &report) {
            return None;
        }
        self.save(play, report)
    }

    fn save_unversioned(&self, play: &str, report: &Report) -> Option<Answer> {
        let place = self.place(play, &report.position, &report.duration);
        let statements = plays::unversioned(play, report.item, place, self.now());
        match self.history.apply(&statements) {
            Ok((0, _)) => None,
            Ok(_) => Some(self.recorded(
                play,
                Recorded {
                    item: report.item,
                    position: position::format(place.position),
                    ..Recorded::default()
                },
            )),
            Err(error) => {
                let play = self.named(play);
                self.log
                    .line(&format!("could not record the position of {play}: {error}"));
                None
            }
        }
    }

    fn save(&self, play: &str, mut report: Report) -> Option<Answer> {
        let place = self.place(play, &report.position, &report.duration);
        // An older operator gives the sidecar no attempt, and the pod of its report says nothing.
        if report.attempt == 0 {
            report.pod.clear();
            report.play_uid.clear();
        }
        let failed = |error: Error| {
            let play = self.named(play);
            self.log
                .line(&format!("could not save the position of {play}: {error}"));
        };
        // A position comes every second, so this is one transaction, and no wait for another node.
        let statements = plays::live(play, &report, place, self.now());
        let (changed, _) = self.history.apply(&statements).map_err(failed).ok()?;
        if changed > 0 {
            return Some(self.recorded(
                play,
                Recorded {
                    position_version: report.position_version,
                    play_uid: report.play_uid,
                    attempt: report.attempt,
                    duration: report.duration,
                    item: report.item,
                    position: report.position,
                    ..Recorded::default()
                },
            ));
        }
        let late = plays::late(play, &report, place);
        let (_, written) = self.history.apply(&late).map_err(failed).ok()?;
        self.acknowledge(play, &written, late)
    }

    fn audience(&mut self, play: &str, payload: &[u8]) -> Option<Answer> {
        if payload.is_empty() {
            self.attempts.forget(play);
            return None;
        }
        let audience: Audience = self.read("audience", "audience", play, payload)?;
        if self.attempts.is_over(play, &audience) {
            return None;
        }
        let statements = plays::audience(play, &audience, self.now());
        if let Err(error) = self.history.apply(&statements) {
            let play = self.named(play);
            self.log
                .line(&format!("could not record the audience of {play}: {error}"));
            return None;
        }
        let waited = self.attempts.confirm(play, &audience)?;
        self.save(play, waited)
    }

    /// Nothing is published about it, because no Play of this cluster has the row.
    fn outside(&self, play: &str, payload: &[u8]) -> Option<Answer> {
        let outside: OutsidePlay = self.read("outside play", "play", play, payload)?;
        let now = self.clock.now();
        if let Err(error) = self.history.write_outside(play, &outside, now) {
            let play = self.named(play);
            self.log.line(&format!(
                "could not record the outside play of {play}: {error}"
            ));
        }
        None
    }

    fn last(&self, play: &str, payload: &[u8]) -> Option<Answer> {
        let last: LastStatus = self.read("final status", "status", play, payload)?;
        let place = self.place(play, &last.position, &last.duration);
        let written =
            if last.position_version.is_empty() || self.is_acceptable(&last.position_version) {
                let statements = plays::last(play, &last, place, self.now());
                self.history
                    .apply(&statements)
                    .map(|(_, written)| (written, statements))
            } else {
                Err(Error::other(
                    "the version of the position is not valid, or in the future",
                ))
            };
        match written {
            Ok((written, statements)) => self.acknowledge(play, &written, statements),
            Err(error) => {
                let play = self.named(play);
                self.log.line(&format!(
                    "could not record the final status of {play}: {error}"
                ));
                None
            }
        }
    }

    /// Says what the row of a Play holds. The operator deletes the Play once it reads that the row has
    /// ended, and nothing sends the last position again then. So the recorder says that only when
    /// other nodes have the row.
    fn acknowledge(
        &self,
        play: &str,
        written: &Written,
        mut statements: Vec<Statement>,
    ) -> Option<Answer> {
        let unread = |error: Error| {
            let play = self.named(play);
            self.log.line(&format!(
                "could not read the saved position of {play}: {error}"
            ));
        };
        let mut saved = self.saved(play).map_err(unread).ok()?;
        if saved.ended {
            statements.push(plays::touch(play));
            let own = |row: &Row| row.table == "plays" && row.key == [play];
            let safe = self
                .history
                .until_durable(written, &statements, &own, &self.until());
            if let Err(error) = safe {
                let play = self.named(play);
                self.log.line(&format!("did not say that {play} has ended, because its row may not be on another node yet: {error}"));
                return None;
            }
            // The row can have changed in the wait.
            saved = self.saved(play).map_err(unread).ok()?;
        }
        Some(self.recorded(play, saved))
    }

    fn saved(&self, play: &str) -> Result<Recorded, Error> {
        let (saved, _) = self
            .history
            .first(plays::SAVED, cells![play.to_owned()], plays::saved)?;
        saved.ok_or_else(|| Error::other("the store has no row of it"))
    }

    fn recorded(&self, play: &str, mut recorded: Recorded) -> Answer {
        recorded.at = time_text(self.now());
        Answer {
            topic: self.topics.recorded(play),
            payload: recorded.payload(),
        }
    }

    /// Writes a mark, which is one row or one for each episode. The mark stays on the bus when a row
    /// fails, and the next delivery writes those that are missing.
    fn mark(&mut self, name: &str, payload: &[u8]) -> Option<Answer> {
        if payload.is_empty() {
            return None;
        }
        let topic = self.topics.mark(name);
        // Nothing will ever record a message that is no mark, and the broker would keep it for good.
        let mark = match Mark::read(payload) {
            Ok(mark) => mark,
            Err(error) => {
                self.log.line(&format!(
                    "the mark {name} reads as no mark, and the recorder cleared it: {error}"
                ));
                return Some(cleared(topic));
            }
        };
        let works = mark.works(name);
        let mut wrote = HashMap::new();
        let mut written = Written::default();
        for work in &works {
            let now = self.clock.now();
            match self.history.write_outside(&work.row, &mark.play(work), now) {
                Ok(one) => {
                    wrote.insert(work.row.as_str(), one.changed());
                    written = written.and(one);
                }
                Err(error) => {
                    self.log
                        .line(&format!("could not record the mark {}: {error}", work.row));
                    return None;
                }
            }
        }
        if let Err(error) = self.mark_until_durable(&mark, &works, &wrote, &written) {
            self.log.line(&format!(
                "kept the mark {name}, because its rows may not be on another node yet: {error}"
            ));
            return None;
        }
        self.log.line(&line_of(name, &mark, &works));

        // No clock reaches a time that the program cannot hold, so such a mark is cleared at once.
        match at_seconds(mark.at).checked_add(MARK_RETENTION) {
            Some(clear) if clear > self.clock.now() => {
                self.clears.insert((clear, topic));
                None
            }
            _ => Some(cleared(topic)),
        }
    }

    fn mark_until_durable(
        &self,
        mark: &Mark,
        works: &[Work],
        wrote: &HashMap<&str, bool>,
        written: &Written,
    ) -> Result<(), Error> {
        let again = |named: &[Row]| {
            let mut written = Written::default();
            for work in works {
                let of_the_work: Vec<Row> = named
                    .iter()
                    .filter(|row| is_of_play(row, &work.row))
                    .cloned()
                    .collect();
                written = written.and(self.history.write_outside_again(
                    &work.row,
                    &mark.play(work),
                    wrote.get(work.row.as_str()).copied().unwrap_or(false),
                    &of_the_work,
                    self.clock.now(),
                )?);
            }
            Ok(written)
        };
        let own = |row: &Row| works.iter().any(|work| is_of_play(row, &work.row));
        self.history
            .store
            .until_durable(written, &own, again, &self.until())
    }

    fn recommendation(&self, name: &str, payload: &[u8]) -> Option<Answer> {
        if payload.is_empty() {
            return None;
        }
        let topic = self.topics.recommendation(name);
        let press = match Press::read(payload) {
            Ok(press) => press,
            Err(error) => {
                self.log.line(&format!("the recommendation {name} names nothing to record, and the recorder cleared it: {error}"));
                return Some(cleared(topic));
            }
        };
        let written = match self.history.apply(&press::rows(name, &press)) {
            Ok((_, written)) => written,
            Err(error) => {
                self.log.line(&format!(
                    "could not record the recommendation {name}: {error}"
                ));
                return None;
            }
        };
        let again = press::rows_again(name, &press, written.changed());
        let own = |row: &Row| press::owns(name, &press, row);
        if let Err(error) = self
            .history
            .until_durable(&written, &again, &own, &self.until())
        {
            self.log.line(&format!("kept the recommendation {name}, because its rows may not be on another node yet: {error}"));
            return None;
        }
        let (done, pairs) = match &press.act {
            Act::Recommend { .. } => ("recommended", press.pairs(name).len()),
            Act::Withdraw { rows } => ("withdrawn", rows.len()),
        };
        self.log.line(&format!(
            "recorded {name}, pressed at {}, pairs of people {done}: {pairs}",
            time_text(press.at)
        ));
        Some(cleared(topic))
    }

    /// Takes a person out of the store, and says so once no other node can bring the person back. The
    /// operator clears its request then, and the recorder clears the answer.
    fn forget(&self, person: &str, payload: &[u8]) -> Option<Answer> {
        let topic = self.topics.forgotten(person);
        if payload.is_empty() {
            return Some(cleared(topic));
        }
        if let Err(error) = self.history.forget(person, &self.until()) {
            self.log
                .line(&format!("could not forget {person}: {error}"));
            return None;
        }
        Some(Answer {
            topic,
            payload: format!("{{\"at\":\"{}\"}}", time_text(self.now())).into_bytes(),
        })
    }
}

fn cleared(topic: String) -> Answer {
    Answer {
        topic,
        payload: Vec::new(),
    }
}

/// Whether a row is that of a play, or one of its people or aliases.
fn is_of_play(row: &Row, play: &str) -> bool {
    matches!(row.table.as_str(), "plays" | "play_people" | "play_aliases")
        && row.key.first().is_some_and(|first| first == play)
}

/// The line about a mark. It names nobody and no title.
fn line_of(name: &str, mark: &Mark, works: &[Work]) -> String {
    let (people, pressed) = (mark.people.len(), time_text(mark.at));
    if mark.episodes.is_empty() {
        return format!(
            "recorded the mark {name} as {} at {} of {} for {people} people, pressed at {pressed}",
            mark.mark.word(),
            mark.position,
            mark.duration,
        );
    }
    // A list has a row for each of its episodes.
    let (first, last) = (&works[0], &works[works.len() - 1]);
    let watched = works
        .iter()
        .filter(|work| work.mark == Kind::Watched)
        .count();
    format!(
        "recorded the mark {name} on {} episodes, {watched} watched and {} cleared, s{}e{} to s{}e{}, for {people} people, pressed at {pressed}",
        works.len(),
        works.len() - watched,
        first.season,
        first.episode,
        last.season,
        last.episode,
    )
}

/// A Unix second as `2026-03-02T04:30:00Z`.
fn time_text(second: i64) -> String {
    let of_day = second.rem_euclid(24 * 60 * 60);
    format!(
        "{}T{:02}:{:02}:{:02}Z",
        day_of(at_seconds(second)),
        of_day / 3600,
        of_day / 60 % 60,
        of_day % 60
    )
}
