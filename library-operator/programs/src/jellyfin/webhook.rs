//! The events of Jellyfin, as its Webhook plugin posts them. Each one about a play outside the
//! cluster becomes one message, which the recorder writes to the store.

use std::sync::Arc;
use std::time::{Duration, SystemTime};

use progress::{Message, OutsidePlay, Topics};
use progress_clock::Version;
use serde::{Deserialize, Deserializer};

use super::bus::Bus;
use super::date;
use super::item::{self, Aliases, Kind};
use super::limit::{Limit, REQUEST};
use super::outbound::Outbound;
use super::work;

/// The name that the store has for a play in Jellyfin, where a Play has its Player.
pub const PLAYER: &str = "jellyfin";

/// The events that the role knows by their name. The plugin also posts `PlaybackStart`.
const PROGRESS: &str = "PlaybackProgress";
const STOP: &str = "PlaybackStop";
/// Jellyfin saved the progress of a person, without a play.
const SAVED: &str = "UserDataSaved";

/// The reason of a save that a person caused. Jellyfin gives another one to the writes of this
/// role, and those are no plays.
const TOGGLED: &str = "TogglePlayed";

/// One event. The plugin fills a template, so every value is a text, and one that it doesn't know
/// is empty.
#[derive(Debug, Default, Deserialize)]
#[serde(default, rename_all = "camelCase")]
struct Event {
    #[serde(deserialize_with = "null_is_empty")]
    utc_timestamp: String,
    #[serde(deserialize_with = "null_is_empty")]
    event: String,
    #[serde(deserialize_with = "null_is_empty")]
    user: String,
    #[serde(deserialize_with = "null_is_empty")]
    user_id: String,
    #[serde(deserialize_with = "null_is_empty")]
    item_id: String,
    #[serde(deserialize_with = "null_is_empty")]
    item_type: String,
    #[serde(deserialize_with = "null_is_empty")]
    series_id: String,
    #[serde(deserialize_with = "null_is_empty")]
    season: String,
    #[serde(deserialize_with = "null_is_empty")]
    episode: String,
    #[serde(deserialize_with = "null_is_empty")]
    position_ticks: String,
    #[serde(deserialize_with = "null_is_empty")]
    run_time_ticks: String,
    #[serde(deserialize_with = "null_is_empty")]
    played_to_completion: String,
    #[serde(deserialize_with = "null_is_empty")]
    save_reason: String,
    #[serde(deserialize_with = "null_is_empty")]
    played: String,
    #[serde(deserialize_with = "null_is_empty")]
    tmdb: String,
    #[serde(deserialize_with = "null_is_empty")]
    imdb: String,
    #[serde(deserialize_with = "null_is_empty")]
    tvdb: String,
}

fn null_is_empty<'de, D: Deserializer<'de>>(from: D) -> Result<String, D::Error> {
    Ok(Option::deserialize(from)?.unwrap_or_default())
}

impl Event {
    fn read(body: &[u8]) -> Result<Self, String> {
        // serde would also take a list, with the fields in their order.
        if body.trim_ascii_start().first() == Some(&b'[') {
            return Err("it is a list".to_string());
        }
        let text = String::from_utf8_lossy(body);
        let event: Option<Event> =
            serde_json::from_str(&text).map_err(|error| error.to_string())?;
        Ok(event.unwrap_or_default())
    }

    fn is(&self, name: &str) -> bool {
        self.event.eq_ignore_ascii_case(name)
    }

    /// Whether the event is about something that a person did.
    fn is_of_a_person(&self) -> bool {
        !self.is(SAVED) || self.save_reason.trim().eq_ignore_ascii_case(TOGGLED)
    }

    /// Returns the position and the duration in seconds. A work that a person marked as played is
    /// at its end, where Jellyfin has position 0.
    fn position(&self) -> (i64, i64) {
        let duration = item::seconds(number(&self.run_time_ticks));
        let is_marked = self.is(SAVED) && flag(&self.played);
        (
            position(number(&self.position_ticks), duration, is_marked),
            duration,
        )
    }
}

/// Returns a position in seconds, which is the end of a work that is played. Without a duration,
/// nothing says where the end is.
pub fn position(ticks: i64, duration: i64, is_played: bool) -> i64 {
    if is_played && duration > 0 {
        duration
    } else {
        item::seconds(ticks)
    }
}

/// Returns the name of the row for one person and one item. Every play of them moves the same row.
pub fn row(user: &str, item: &str) -> String {
    format!("{PLAYER}-{user}-{item}")
}

/// Reads an id as Jellyfin's API writes it, with 32 hexadecimal digits. The plugin writes the same
/// id with dashes, and two spellings would be two rows.
fn id(value: &str) -> String {
    let held = value.trim().to_lowercase();
    let digits = held.replace('-', "");
    let is_id = digits.len() == 32 && digits.bytes().all(|byte| byte.is_ascii_hexdigit());
    if is_id { digits } else { held }
}

/// Reads a number, which is 0 where the template had none.
fn number(value: &str) -> i64 {
    value.trim().parse().unwrap_or_default()
}

/// Reads the number of a season or an episode.
fn count(value: &str) -> i64 {
    value.trim().parse::<i32>().unwrap_or_default().into()
}

fn flag(value: &str) -> bool {
    value.trim().eq_ignore_ascii_case("true")
}

/// What the role answers to a post.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Answer {
    /// The play is on its way to the recorder.
    Taken,
    /// The event is none for the store. Jellyfin repeats what was refused, and the next post of
    /// the same event would be no better, so this is no refusal.
    Dropped,
    /// The body is no event.
    Unreadable,
    /// The bus took no message.
    Busy,
}

pub struct Webhook {
    out: Arc<Outbound>,
    bus: Arc<dyn Bus>,
    topics: Topics,
}

impl Webhook {
    pub fn new(out: Arc<Outbound>, bus: Arc<dyn Bus>, topics: Topics) -> Self {
        Webhook { out, bus, topics }
    }

    pub fn receive(&self, body: &[u8]) -> Answer {
        let event = match Event::read(body) {
            Ok(event) => event,
            Err(error) => return self.unreadable(&error),
        };
        let limit = Limit::of_one_event(&self.out.clock);
        let (name, play) = match self.play_of(&event, &limit) {
            Ok(Some(play)) => play,
            Ok(None) => return Answer::Dropped,
            Err(error) => return self.not_sent(&error),
        };
        let time = limit.left().unwrap_or(Duration::ZERO).min(REQUEST);
        if let Err(error) = self
            .bus
            .play(&self.topics.outside(&name), play.payload(), time)
        {
            return self.not_sent(&error);
        }
        // An event about the progress comes every ten seconds of a play.
        if !event.is(PROGRESS) {
            self.out.log.line(&format!(
                "jellyfin {} for person {}, user {}, item {}, of {}: published position {} of {}, ended {}",
                event.event,
                event.user,
                id(&event.user_id),
                id(&event.item_id),
                work::named(&play.aliases, play.season, play.episode),
                work::at(play.position),
                work::at(play.duration),
                play.ended,
            ));
        }
        Answer::Taken
    }

    pub fn unreadable(&self, error: &str) -> Answer {
        self.out
            .log
            .line(&format!("a jellyfin webhook reads as no event: {error}"));
        Answer::Unreadable
    }

    fn not_sent(&self, error: &str) -> Answer {
        self.out
            .log
            .line(&format!("could not queue a Jellyfin webhook: {error}"));
        Answer::Busy
    }

    /// Returns the play of an event and the name of its row, or none for an event that is none for
    /// the store.
    fn play_of(
        &self,
        event: &Event,
        limit: &Limit,
    ) -> Result<Option<(String, OutsidePlay)>, String> {
        let (user, item) = (id(&event.user_id), id(&event.item_id));
        if event.user.is_empty() || user.is_empty() || item.is_empty() {
            self.out
                .log
                .line("a jellyfin webhook names no user or no item");
            return Ok(None);
        }
        if !event.is_of_a_person() {
            return Ok(None);
        }
        let (position, duration) = event.position();
        let name = row(&user, &item);
        // The reading of a series takes time, and a later event can be done before it. So the
        // version is made first.
        let Some((at, version)) = self.time_of(event, &name, &user, &item, position)? else {
            return Ok(None);
        };
        self.out.outside(&user, &item, version);
        let aliases = self.aliases_of(event, limit);
        if aliases.is_empty() {
            self.out.log.line(&format!(
                "a jellyfin webhook for the item {item} names no provider ids"
            ));
            return Ok(None);
        }
        let play = OutsidePlay {
            position_version: version.to_string(),
            player: PLAYER.to_string(),
            people: vec![event.user.clone()],
            aliases,
            season: count(&event.season),
            episode: count(&event.episode),
            position,
            duration,
            ended: event.is(STOP) || flag(&event.played_to_completion),
            at: date::unix_seconds(at),
        };
        Ok(Some((name, play)))
    }

    /// Returns the time of an event and its version. An event with a date keeps both when Jellyfin
    /// posts it again.
    fn time_of(
        &self,
        event: &Event,
        name: &str,
        user: &str,
        item: &str,
        position: i64,
    ) -> Result<Option<(SystemTime, Version)>, String> {
        if let Some(at) = date::read(&event.utc_timestamp) {
            let version = Version::historical(at, name)
                .filter(|version| version.is_acceptable(self.out.millis()));
            if version.is_none() {
                let line = format!(
                    "a jellyfin webhook carried an out-of-range time {:?}",
                    event.utc_timestamp
                );
                self.out.log.line(&line);
            }
            return Ok(version.map(|version| (at, version)));
        }
        // Without a date, an event about the progress can be the role's own last write. A stop and
        // a mark by hand are somebody's, also at the same position.
        if event.is(PROGRESS)
            && self
                .out
                .echoes
                .has(user, item, position, self.out.clock.running())
        {
            return Ok(None);
        }
        Ok(Some((self.out.clock.now(), self.out.next_version()?)))
    }

    /// Returns the ids of the work. An episode has those of its series in the catalog, and the
    /// event has only the episode's own.
    fn aliases_of(&self, event: &Event, limit: &Limit) -> Aliases {
        match Kind::of(&event.item_type) {
            Kind::Episode => self.out.index.series_aliases(&id(&event.series_id), limit),
            _ => item::aliases([
                ("tmdb", event.tmdb.as_str()),
                ("imdb", event.imdb.as_str()),
                ("tvdb", event.tvdb.as_str()),
            ]),
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn an_id_has_one_spelling() {
        for (given, want) in [
            (
                "FFEEDDCC-BBAA-0011-2233-445566778890",
                "ffeeddccbbaa00112233445566778890",
            ),
            (
                " ffeeddccbbaa00112233445566778890 ",
                "ffeeddccbbaa00112233445566778890",
            ),
            ("Item-Film", "item-film"),
            ("", ""),
        ] {
            assert_eq!(id(given), want);
        }
    }

    #[test]
    fn a_value_that_the_template_did_not_have_is_zero() {
        assert_eq!([" 42 ", "", "x", "1.5"].map(number), [42, 0, 0, 0]);
        assert_eq!(["4", "2147483648", "-1"].map(count), [4, 0, -1]);
        assert_eq!(
            ["True", " true ", "False", "", "1"].map(flag),
            [true, true, false, false, false]
        );
    }

    #[test]
    fn a_body_of_another_form_is_no_event() {
        for body in [
            "",
            "[]",
            "[\"a\"]",
            "3",
            "{\"event\":3}",
            "{\"event\":\"PlaybackStop\"",
        ] {
            assert!(Event::read(body.as_bytes()).is_err(), "{body}");
        }
        for body in ["null", "{}", "{\"event\":null,\"paused\":\"True\"}"] {
            assert!(Event::read(body.as_bytes()).is_ok(), "{body}");
        }
    }
}
