//! A row that one message has whole: a play outside this cluster, or a mark from a screen.
//!
//! The newest message wins. At the same second, the one that says more does: an end over a play that
//! goes on, and then the later position. So two writers that disagree never replace each other in
//! turn, and a message that arrives again writes nothing.

use std::cmp::Ordering;
use std::time::SystemTime;

use progress::OutsidePlay;
use progress_clock::Version;
use sqlite_client::{Cursor, Error, Row, Written};

use super::history::History;
use super::plays::{self, Again, RUNNING};
use crate::catalog::table::Statement;
use crate::cells;

const FINISHED: &str = "Finished";

impl History {
    /// Writes the row of a message where the message wins. The name of a write that changed nothing
    /// is everything that the copy held when the row was read.
    pub fn write_outside(
        &self,
        play: &str,
        message: &OutsidePlay,
        now: SystemTime,
    ) -> Result<Written, Error> {
        let (order, seen) = self.compare(play, message, now)?;
        if order != Ordering::Less {
            return Ok(seen.unchanged());
        }
        Ok(self.apply(&rows(play, message, Again::Leave))?.1)
    }

    /// Writes the row of a message again, because it may not stay as it is. `wrote` says that this
    /// delivery of the message wrote the row, and only then does it write the people once more.
    /// Otherwise one of them can have been forgotten since, so the row keeps the people that it has.
    pub fn write_outside_again(
        &self,
        play: &str,
        message: &OutsidePlay,
        wrote: bool,
        named: &[Row],
        now: SystemTime,
    ) -> Result<Written, Error> {
        let (order, _) = self.compare(play, message, now)?;
        let mut statements = self.deleted_again(named)?;
        if order == Ordering::Less || order == Ordering::Equal && wrote {
            statements.extend(rows(play, message, Again::Write));
        } else {
            statements.push(plays::touch(play));
            statements.extend(
                [
                    "UPDATE play_people SET person = person WHERE play = ?",
                    "UPDATE play_aliases SET id = id WHERE play = ?",
                ]
                .map(|sql| Statement::new(sql, cells![play.to_owned()])),
            );
        }
        Ok(self.apply(&statements)?.1)
    }

    // The order of the row and the message: Less where the message wins, or where there is no row.
    fn compare(
        &self,
        play: &str,
        message: &OutsidePlay,
        now: SystemTime,
    ) -> Result<(Ordering, Cursor), Error> {
        let (held, seen) = self.first(
            "SELECT recorded, ended, position, position_version FROM plays WHERE play = ? LIMIT 1",
            cells![play.to_owned()],
            |row| {
                Ok(Held {
                    at: row.get(0)?,
                    ended: row.get::<_, i64>(1)? != 0,
                    position: row.get(2)?,
                    version: row.get(3)?,
                })
            },
        )?;
        let version = &message.position_version;
        if !version.is_empty() && Version::accept(version, milliseconds(now)).is_none() {
            return Err(Error::other(
                "the version of the position is not valid, or in the future",
            ));
        }
        Ok((
            held.map_or(Ordering::Less, |held| held.order(message)),
            seen,
        ))
    }
}

/// The time as versions have it.
pub fn milliseconds(at: SystemTime) -> u64 {
    at.duration_since(SystemTime::UNIX_EPOCH)
        .map_or(0, |since| {
            u64::try_from(since.as_millis()).unwrap_or(u64::MAX)
        })
}

struct Held {
    at: i64,
    ended: bool,
    position: i64,
    version: String,
}

impl Held {
    fn order(&self, message: &OutsidePlay) -> Ordering {
        if !self.version.is_empty() && !message.position_version.is_empty() {
            return self.version.cmp(&message.position_version);
        }
        let by_time = self.at.cmp(&message.at);
        if by_time != Ordering::Equal {
            return by_time;
        }
        // One of the two has a version, and it wins.
        if !self.version.is_empty() {
            return Ordering::Greater;
        }
        if !message.position_version.is_empty() {
            return Ordering::Less;
        }
        (self.ended, self.position).cmp(&(message.ended, message.position))
    }
}

fn rows(play: &str, message: &OutsidePlay, again: Again) -> Vec<Statement> {
    let (phase, ended) = if message.ended {
        (FINISHED, message.at)
    } else {
        (RUNNING, 0)
    };
    let mut statements = vec![
        plays::start(play, message.at),
        // No Library of this cluster played it.
        Statement::new(
            "UPDATE plays SET player = ?, library = '', season = ?, episode = ?, position = ?,
             duration = ?, phase = ?, recorded = ?, ended = ?, position_version = ? WHERE play = ?",
            cells![
                message.player.clone(),
                message.season,
                message.episode,
                message.position,
                message.duration,
                phase.to_owned(),
                message.at,
                ended,
                message.position_version.clone(),
                play.to_owned()
            ],
        ),
    ];
    statements.extend(plays::who(play, &message.people, &message.aliases, again));
    statements
}
