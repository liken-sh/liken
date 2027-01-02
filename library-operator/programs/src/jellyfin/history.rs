//! What Jellyfin has of each person's progress, sent to the recorder as one play for each item. The
//! recorder writes a play only where it is newer than its row. So the same reading twice changes
//! nothing, because each play has the same version both times.

use std::collections::HashMap;
use std::sync::Arc;
use std::time::{Duration, SystemTime, UNIX_EPOCH};

use progress::{Message, OutsidePlay, Topics};
use progress_clock::Version;

use super::api::{Failure, List};
use super::bus::{Bus, ROOM};
use super::date;
use super::item::{self, Aliases, Item, Kind, User};
use super::limit::Limit;
use super::outbound::Outbound;
use super::webhook::{PLAYER, position, row};

/// The time between two plays, so the recorder gets no thousands of them at once.
const PACE: Duration = Duration::from_millis(1);

/// The time of an item that has no date, such as one that a person marked by hand. It is before
/// every real play.
const NO_DATE: Duration = Duration::from_secs(1);

/// What one reading did.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct Counts {
    pub users: usize,
    pub published: usize,
    /// The items that are no work of the catalog.
    pub skipped: usize,
}

/// Which users to read.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub enum Whose {
    #[default]
    Everybody,
    These(Vec<User>),
}

/// What a reading left.
#[derive(Debug, Default)]
pub struct Left {
    pub counts: Counts,
    /// How many users' items Jellyfin didn't give.
    pub refused: usize,
    /// Whom to read again.
    pub unread: Option<Whose>,
    pub errors: Vec<String>,
}

pub struct History {
    out: Arc<Outbound>,
    bus: Arc<dyn Bus>,
    topics: Topics,
    /// Whether the same program also writes to Jellyfin.
    is_of_the_role: bool,
}

impl History {
    /// The reading of a program that writes nothing to Jellyfin.
    pub fn new(out: Arc<Outbound>, bus: Arc<dyn Bus>, topics: Topics) -> Self {
        History {
            out,
            bus,
            topics,
            is_of_the_role: false,
        }
    }

    /// The reading of the role. It leaves out the positions that the role wrote itself.
    pub fn of_the_role(out: Arc<Outbound>, bus: Arc<dyn Bus>, topics: Topics) -> Self {
        History {
            is_of_the_role: true,
            ..Self::new(out, bus, topics)
        }
    }

    /// Reads the items of each user and sends a play for each. A user whose items can't be read
    /// doesn't hold up the others. A play that the bus doesn't take ends the reading, because it
    /// takes none of the next ones either.
    pub fn send(&self, whose: &Whose, limit: &Limit, pause: &dyn Fn(Duration)) -> Left {
        let mut left = Left::default();
        let users = match whose {
            Whose::These(users) => users.clone(),
            Whose::Everybody => match self.out.api.users(limit) {
                Ok(users) => users,
                Err(error) => {
                    left.errors
                        .push(format!("reading the users of jellyfin: {error}"));
                    left.unread = Some(Whose::Everybody);
                    return left;
                }
            },
        };
        let mut unread = Vec::new();
        for user in users {
            left.counts.users += 1;
            let items = match self.items_of(&user.id, limit) {
                Ok(items) => items,
                Err(failure) => {
                    // Jellyfin has no such user anymore, so only the next list says who is there.
                    let is_gone = failure.is_not_found();
                    let error = String::from(failure);
                    self.out.log.line(&format!(
                        "could not read the items of the user {}: {error}",
                        user.name
                    ));
                    left.errors.push(error);
                    left.refused += 1;
                    if !is_gone {
                        unread.push(user);
                    }
                    continue;
                }
            };
            for item in items {
                match self.send_one(&user, &item, limit) {
                    Ok(Sent::Published) => {
                        left.counts.published += 1;
                        pause(PACE);
                    }
                    Ok(Sent::Skipped) => left.counts.skipped += 1,
                    Ok(Sent::OwnWrite) => {}
                    Err(error) => {
                        left.errors.push(format!(
                            "publishing a play of the user {}: {error}",
                            user.name
                        ));
                        return left;
                    }
                }
            }
        }
        left.unread = (!unread.is_empty()).then_some(Whose::These(unread));
        left
    }

    /// Returns the items that a user began or finished. One that they see again can be in both
    /// lists, and the newer one counts.
    ///
    /// Only the items of one person are in memory, and never a list as Jellyfin sends it.
    fn items_of(&self, user: &str, limit: &Limit) -> Result<Vec<Item>, Failure> {
        let mut items: Vec<Item> = Vec::new();
        let mut places: HashMap<String, usize> = HashMap::new();
        for list in [List::Resumable(user), List::Played(user)] {
            self.out
                .api
                .items(list, limit, &mut |item| match places.get(&item.id) {
                    Some(place) => {
                        if last_played(&item) >= last_played(&items[*place]) {
                            items[*place] = item;
                        }
                    }
                    None => {
                        places.insert(item.id.clone(), items.len());
                        items.push(item);
                    }
                })?;
        }
        Ok(items)
    }

    fn send_one(&self, user: &User, item: &Item, limit: &Limit) -> Result<Sent, String> {
        let log = &self.out.log;
        let (aliases, season, episode) = self.work_of(item, limit);
        if aliases.is_empty() {
            log.line(&format!(
                "the jellyfin item {} names no provider ids",
                item.id
            ));
            return Ok(Sent::Skipped);
        }
        let name = row(&user.id, &item.id);
        let at = last_played(item);
        let version = Version::historical(at, &name)
            .filter(|version| version.is_acceptable(self.out.millis()));
        let Some(version) = version else {
            let date = &item.user_data.last_played_date;
            log.line(&format!(
                "the jellyfin item {} carried an out-of-range date {date:?}",
                item.id
            ));
            return Ok(Sent::Skipped);
        };
        let duration = item::seconds(item.run_time_ticks);
        let ticks = item.user_data.playback_position_ticks;
        // An item stays played while somebody sees it again, and has a position then.
        let position = position(ticks, duration, item.user_data.played && ticks == 0);
        if self.is_of_the_role {
            // The Play that the role wrote it for has its own row.
            if self
                .out
                .echoes
                .has(&user.id, &item.id, position, self.out.clock.running())
            {
                return Ok(Sent::OwnWrite);
            }
            self.out.observe(version);
            self.out.deliveries.note(&user.id, &item.id, version);
        }
        let play = OutsidePlay {
            position_version: version.to_string(),
            player: PLAYER.to_string(),
            people: vec![user.name.clone()],
            aliases,
            season,
            episode,
            position,
            duration,
            ended: item.user_data.played,
            at: date::unix_seconds(at),
        };
        limit.left()?;
        self.bus
            .play(&self.topics.outside(&name), play.payload(), ROOM)?;
        Ok(Sent::Published)
    }

    /// Returns the ids of the work of an item, and the numbers of an episode. An episode has the ids
    /// of its series.
    fn work_of(&self, item: &Item, limit: &Limit) -> (Aliases, i64, i64) {
        match item.kind() {
            Kind::Episode => {
                let aliases = self.out.index.series_aliases(&item.series_id, limit);
                (aliases, item.parent_index_number, item.index_number)
            }
            _ => (item.aliases(), 0, 0),
        }
    }
}

enum Sent {
    Published,
    Skipped,
    OwnWrite,
}

fn last_played(item: &Item) -> SystemTime {
    date::read(&item.user_data.last_played_date).unwrap_or(UNIX_EPOCH + NO_DATE)
}
