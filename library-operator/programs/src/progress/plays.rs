//! What the recorder writes about a Play of this cluster, as statements.
//!
//! A position and its version travel together, and the newest version wins, whatever order the
//! messages arrive in. The end of a Play belongs to the Play: a later position can correct the row of
//! a Play that ended, and never opens it again.

use progress::{Audience, LastStatus, Recorded, Report, position};
use progress_clock::Version;
use sqlite_client::rusqlite::{self, Row, types::Value};

use crate::catalog::table::Statement;
use crate::cells;

/// The phase of a Play that runs. The later ones come from the operator.
pub const RUNNING: &str = "Running";

/// Where a Play is, in seconds.
#[derive(Clone, Copy)]
pub struct Place {
    pub position: i64,
    pub duration: i64,
}

/// Makes the row of a Play where there is none.
pub fn start(play: &str, now: i64) -> Statement {
    Statement::new(
        "INSERT INTO plays (play, started, recorded) VALUES (?, ?, ?) ON CONFLICT (play) DO NOTHING",
        cells![play.to_owned(), now, now],
    )
}

/// Writes the row of a Play again as it is, so its contents are an edit that no older one replaces.
pub fn touch(play: &str) -> Statement {
    Statement::new(
        "UPDATE plays SET recorded = recorded WHERE play = ?",
        cells![play.to_owned()],
    )
}

/// A report with no version, from a sidecar that has no clock. Only the order of arrival orders such
/// reports, so one that comes after the end changes nothing.
pub fn unversioned(play: &str, item: i64, place: Place, now: i64) -> Vec<Statement> {
    vec![
        start(play, now),
        Statement::new(
            "UPDATE plays SET item = ?, position = ?, duration = ?, phase = ?, recorded = ?
             WHERE play = ? AND ended = 0 AND position_version = '' AND attempt = 0",
            cells![
                item,
                place.position,
                place.duration,
                RUNNING.to_owned(),
                now,
                play.to_owned()
            ],
        ),
    ]
}

/// The write of a position with a version, for a Play that runs, and for one that ended.
#[derive(Clone, Copy)]
enum Of {
    Running,
    Ended,
    Any,
}

fn versioned(play: &str, report: &Report, place: Place, of: Of) -> Statement {
    const UPDATE: &str = "UPDATE plays SET item = ?, position = ?, duration = ?, recorded = ?,
         position_version = ?, phase = CASE WHEN ended = 0 THEN 'Running' ELSE phase END
         WHERE play = ? AND position_version < ? AND play_uid = ? AND attempt = ?
         AND (pod_uid = ? OR ? = '')";
    let only = match of {
        Of::Running => " AND ended = 0",
        Of::Ended => " AND ended <> 0",
        Of::Any => "",
    };
    // The time of the observation, and not of its arrival.
    let observed = Version::parse(&report.position_version).map_or(0, |version| version.seconds());
    Statement::new(
        format!("{UPDATE}{only}"),
        cells![
            report.item,
            place.position,
            place.duration,
            observed,
            report.position_version.clone(),
            play.to_owned(),
            report.position_version.clone(),
            report.play_uid.clone(),
            report.attempt,
            report.pod.clone(),
            report.pod.clone()
        ],
    )
}

/// A report with a version while the Play runs.
pub fn live(play: &str, report: &Report, place: Place, now: i64) -> Vec<Statement> {
    let update = versioned(play, report, place, Of::Running);
    // With an attempt, the audience makes the row, because it says which pod is the right one.
    if report.attempt == 0 {
        vec![start(play, now), update]
    } else {
        vec![update]
    }
}

/// A report with a version that arrives after the end of its Play.
pub fn late(play: &str, report: &Report, place: Place) -> Vec<Statement> {
    vec![versioned(play, report, place, Of::Ended)]
}

// Gives the row to a pod. The row of the same attempt stays as it is.
const START_ATTEMPT: &str = "INSERT INTO plays (play, started, play_uid, attempt, pod_uid)
     VALUES (?, ?, ?, ?, ?)
     ON CONFLICT (play) DO UPDATE SET play_uid = excluded.play_uid, attempt = excluded.attempt,
     pod_uid = excluded.pod_uid
     WHERE (plays.play_uid = '' OR plays.play_uid = excluded.play_uid)
     AND (plays.attempt < excluded.attempt OR plays.attempt = excluded.attempt AND plays.pod_uid = ''
     AND (plays.play_uid <> excluded.play_uid OR excluded.pod_uid <> ''))";

/// What the operator knows about a Play. Only this can give a name that is used again to the new Play.
///
/// It leaves the time of the row alone. The operator publishes the audience on every pass, and a Play
/// that nobody watches would otherwise look recent.
pub fn audience(play: &str, audience: &Audience, now: i64) -> Vec<Statement> {
    let mut statements = archive(play, &audience.play_uid);
    statements.extend([
        Statement::new(
            START_ATTEMPT,
            cells![
                play.to_owned(),
                now,
                audience.play_uid.clone(),
                audience.attempt,
                audience.pod.clone()
            ],
        ),
        Statement::new(
            "UPDATE plays SET player = ?1, library = ?2, season = ?3, episode = ?4
             WHERE play = ?5 AND (player <> ?1 OR library <> ?2 OR season <> ?3 OR episode <> ?4)",
            cells![
                audience.player.clone(),
                audience.library.clone(),
                audience.season,
                audience.episode,
                play.to_owned()
            ],
        ),
    ]);
    statements.extend(who(play, &audience.people, &audience.aliases, Again::Leave));
    statements
}

// Moves the row of an earlier Play with this name to `name:uid`, with its people and aliases. A name
// in Kubernetes has no colon.
fn archive(play: &str, uid: &str) -> Vec<Statement> {
    const OLDER: &str = "WHERE play = ? AND ended <> 0 AND play_uid <> '' AND play_uid <> ?";
    [
        format!(
            "INSERT OR IGNORE INTO play_people (play, person)
             SELECT play || ':' || play_uid, person FROM plays JOIN play_people USING (play) {OLDER}"
        ),
        format!(
            "INSERT OR IGNORE INTO play_aliases (play, provider, id)
             SELECT play || ':' || play_uid, provider, id FROM plays JOIN play_aliases USING (play) {OLDER}"
        ),
        format!(
            "INSERT OR IGNORE INTO plays (play, player, library, started, ended, item, position,
             duration, phase, season, episode, recorded, position_version, play_uid, attempt, pod_uid)
             SELECT play || ':' || play_uid, player, library, started, ended, item, position,
             duration, phase, season, episode, recorded, position_version, play_uid, attempt, pod_uid
             FROM plays {OLDER}"
        ),
        format!("DELETE FROM plays {OLDER}"),
    ]
    .into_iter()
    .map(|sql| Statement::new(sql, cells![play.to_owned(), uid.to_owned()]))
    .collect()
}

/// What [`who`] does with a row that is right already.
#[derive(Clone, Copy, PartialEq, Eq)]
pub enum Again {
    /// Every row that is written goes to every node that has a copy.
    Leave,
    /// The rows may be damaged, so each has to be a new edit.
    Write,
}

/// The people and the aliases of a play, in place of those that it has.
pub fn who<'a>(
    play: &str,
    people: &[String],
    aliases: impl IntoIterator<Item = (&'a String, &'a String)>,
    again: Again,
) -> Vec<Statement> {
    let aliases: Vec<(&String, &String)> = aliases.into_iter().collect();
    let providers: Vec<&String> = aliases.iter().map(|(provider, _)| *provider).collect();
    let (on_person, on_alias) = match again {
        Again::Leave => (
            "DO NOTHING",
            "DO UPDATE SET id = excluded.id WHERE play_aliases.id <> excluded.id",
        ),
        Again::Write => (
            "DO UPDATE SET person = excluded.person",
            "DO UPDATE SET id = excluded.id",
        ),
    };
    let mut statements = vec![
        delete_others("play_people", "person", play, people),
        delete_others("play_aliases", "provider", play, providers),
    ];
    statements.extend(people.iter().map(|person| {
        Statement::new(
            format!("INSERT INTO play_people (play, person) VALUES (?, ?) ON CONFLICT (play, person) {on_person}"),
            cells![play.to_owned(), person.clone()],
        )
    }));
    statements.extend(aliases.iter().map(|(provider, id)| {
        Statement::new(
            format!("INSERT INTO play_aliases (play, provider, id) VALUES (?, ?, ?) ON CONFLICT (play, provider) {on_alias}"),
            cells![play.to_owned(), (*provider).clone(), (*id).clone()],
        )
    }));
    statements
}

// Deletes the rows of a play whose key is not one of those that it keeps.
fn delete_others<'a>(
    table: &str,
    column: &str,
    play: &str,
    kept: impl IntoIterator<Item = &'a String>,
) -> Statement {
    let mut params = cells![play.to_owned()];
    params.extend(kept.into_iter().cloned().map(Value::from));
    let places = vec!["?"; params.len() - 1].join(", ");
    Statement::new(
        format!("DELETE FROM {table} WHERE play = ? AND {column} NOT IN ({places})"),
        params,
    )
}

/// The last status of a Play, which ends its row. The statements can run again. `now` is in Unix
/// seconds.
pub fn last(play: &str, last: &LastStatus, place: Place, now: i64) -> Vec<Statement> {
    let says_nothing = last.position.is_empty() && place.position == 0;
    if !last.position_version.is_empty() || last.attempt > 0 || says_nothing {
        return last_of_attempt(play, last, place, now);
    }
    // From an older operator. It can set the position only while no report with a version, and no pod
    // with an attempt, has the row.
    vec![
        start(play, now),
        Statement::new(
            "UPDATE plays SET phase = ?, item = ?, position = ?, duration = ?, ended = ?, recorded = ?
             WHERE play = ? AND ended = 0 AND position_version = '' AND attempt = 0",
            cells![
                last.phase.clone(),
                last.item,
                place.position,
                place.duration,
                now,
                now,
                play.to_owned()
            ],
        ),
        Statement::new(
            "UPDATE plays SET ended = ?, phase = ?
             WHERE play = ? AND ended = 0 AND position_version <> '' AND attempt = 0",
            cells![now, last.phase.clone(), play.to_owned()],
        ),
    ]
}

fn last_of_attempt(play: &str, last: &LastStatus, place: Place, now: i64) -> Vec<Statement> {
    // After a restart of the recorder this can be the first word about a pod. It must not take the row
    // from the next Play with the name, whose audience moved this one to `name:uid`.
    let mut statements = vec![Statement::new(
        format!("{START_ATTEMPT} AND NOT EXISTS (SELECT 1 FROM plays WHERE play = ?)"),
        cells![
            play.to_owned(),
            now,
            last.play_uid.clone(),
            last.attempt,
            last.pod.clone(),
            format!("{play}:{}", last.play_uid)
        ],
    )];
    let observed = !last.position_version.is_empty()
        && !last.position.is_empty()
        && position::parse(&last.position).is_some();
    if observed {
        let report = Report {
            position_version: last.position_version.clone(),
            play_uid: last.play_uid.clone(),
            attempt: last.attempt,
            pod: last.pod.clone(),
            item: last.item,
            ..Report::default()
        };
        statements.push(versioned(play, &report, place, Of::Any));
    }
    statements.push(Statement::new(
        "UPDATE plays SET phase = ?, ended = ? WHERE play = ? AND ended = 0
         AND play_uid = ? AND attempt = ? AND (pod_uid = ? OR ? = '')",
        cells![
            last.phase.clone(),
            now,
            play.to_owned(),
            last.play_uid.clone(),
            last.attempt,
            last.pod.clone(),
            last.pod.clone()
        ],
    ));
    statements
}

/// Reads what the row of a Play says, as the message about it.
pub const SAVED: &str =
    "SELECT item, position, duration, position_version, ended, play_uid, attempt
     FROM plays WHERE play = ? LIMIT 1";

pub fn saved(row: &Row<'_>) -> rusqlite::Result<Recorded> {
    Ok(Recorded {
        item: row.get(0)?,
        position: position::format(row.get(1)?),
        duration: position::format(row.get(2)?),
        position_version: row.get(3)?,
        ended: row.get::<_, i64>(4)? != 0,
        play_uid: row.get(5)?,
        attempt: row.get(6)?,
        at: String::new(),
    })
}
