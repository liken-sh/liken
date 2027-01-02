//! What the operator writes into the environment of the container.

use std::collections::HashMap;

use media_screen::tracks::preferences::Preferences;
use progress_clock::Version;
use serde_json::value::RawValue;

use crate::topics::{self, Play};

/// A remote of the `Player`, with the topic of its focus mark. `focus` is empty for a
/// remote that has none.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Remote {
    pub events: String,
    pub focus: String,
}

/// A presentation block or an up-next block, as the operator wrote it. The sidecar
/// passes it on and reads only what it needs itself.
pub type Block = Box<RawValue>;

pub struct Settings {
    pub bus_address: String,
    pub metrics_address: String,
    pub version: String,
    /// The name of this client on the message bus.
    pub client_id: String,
    pub topics: Play,
    /// The name of the `Player`. It is empty for a pod that has none, and then no
    /// remote has the focus on it.
    pub player: String,
    /// The `Player`'s commands topic, for a pod that has a `Player`.
    pub player_commands: Option<String>,
    /// The topic of the `Player`'s level. It is empty for a `Player` with no sound
    /// device, and then the display draws no level.
    pub volume: String,
    pub remotes: Vec<Remote>,
    /// The block of each item, in the order of the playlist.
    pub presentations: Vec<Block>,
    /// The up-next block, for a `Play` with a next work.
    pub next: Option<Block>,
    /// The preferences that the sidecar chooses a subtitle track by. With none, mpv's
    /// own choice stands.
    pub subtitles: Option<Preferences>,
    pub play_uid: String,
    pub pod_uid: String,
    pub attempt: u64,
    /// The newest version of a position that the operator has seen of this `Play`.
    pub clock: Option<Version>,
}

impl Settings {
    /// Reads the settings from `variable`, which answers with the value of one. `now`
    /// is the time in Unix milliseconds.
    pub fn read(variable: impl Fn(&str) -> Option<String>, now: u64) -> Result<Self, String> {
        let text = |name: &str| variable(name).unwrap_or_default();
        let base = Some(text("MEDIA_TOPIC_BASE")).filter(|base| !base.is_empty());
        let base = base.unwrap_or_else(|| topics::DEFAULT_BASE.to_string());
        let (namespace, name) = (text("MEDIA_PLAY_NAMESPACE"), text("MEDIA_PLAY_NAME"));
        let player = text("MEDIA_PLAYER_NAME");
        let attempt = match text("MEDIA_PLAY_ATTEMPT").as_str() {
            "" => 0,
            attempt => (attempt.parse().ok())
                .filter(|attempt| *attempt > 0)
                .ok_or("MEDIA_PLAY_ATTEMPT is not a whole number from 1")?,
        };
        let clock = match text("MEDIA_PLAY_CLOCK").as_str() {
            "" => None,
            clock => Some(
                Version::accept(clock, now)
                    .ok_or("MEDIA_PLAY_CLOCK is not the version of a position")?,
            ),
        };
        Ok(Self {
            bus_address: text("MEDIA_BUS_ADDRESS"),
            metrics_address: text("MEDIA_METRICS_ADDRESS"),
            version: text("MEDIA_VERSION"),
            client_id: mqtt_client::client_id("play", &namespace, &name),
            topics: topics::play(&base, &namespace, &name),
            player_commands: (!player.is_empty())
                .then(|| topics::player_commands(&base, &namespace, &player)),
            player,
            volume: text("MEDIA_PLAYER_VOLUME_TOPIC"),
            remotes: remotes(
                &text("MEDIA_REMOTE_EVENTS_TOPICS"),
                &text("MEDIA_REMOTE_FOCUS_TOPICS"),
            ),
            presentations: serde_json::from_str(&text("MEDIA_PRESENTATIONS")).unwrap_or_default(),
            next: object(&text("MEDIA_NEXT")),
            subtitles: object(&text("MEDIA_SUBTITLE_PREFERENCES"))
                .map(|preferences| Preferences::parse(preferences.get())),
            play_uid: text("MEDIA_PLAY_UID"),
            pod_uid: text("MEDIA_POD_UID"),
            attempt,
            clock,
        })
    }

    /// The topics to subscribe to.
    pub fn filters(&self) -> Vec<String> {
        let remotes = self
            .remotes
            .iter()
            .flat_map(|remote| [&remote.events, &remote.focus]);
        [&self.topics.commands, &self.volume]
            .into_iter()
            .chain(remotes)
            .filter(|topic| !topic.is_empty())
            .cloned()
            .collect()
    }

    /// The payload of the availability topic: the word and the UID of the pod. The
    /// broker can publish the Last Will of an old pod after the new pod of the `Play`
    /// came online, and the operator ignores it by the UID.
    pub fn availability(&self, word: &str) -> String {
        match self.pod_uid.as_str() {
            "" => word.to_string(),
            pod => format!("{word} {pod}"),
        }
    }
}

// The operator writes the two lists in the same order, so the topics at one place are
// those of one remote.
fn remotes(events: &str, focuses: &str) -> Vec<Remote> {
    let mut focuses = topics::lines(focuses).into_iter();
    topics::lines(events)
        .into_iter()
        .map(|events| Remote {
            events,
            focus: focuses.next().unwrap_or_default(),
        })
        .filter(|remote| !remote.events.is_empty())
        .collect()
}

// A value that is not one JSON object counts as no value.
fn object(value: &str) -> Option<Block> {
    serde_json::from_str::<HashMap<&str, &RawValue>>(value).ok()?;
    serde_json::from_str(value).ok()
}

#[cfg(test)]
mod tests {
    use super::*;

    fn read(values: &[(&str, &str)]) -> Result<Settings, String> {
        let variable = |name: &str| {
            let found = values.iter().find(|(key, _)| *key == name);
            found.map(|(_, value)| value.to_string())
        };
        Settings::read(variable, 1_000)
    }

    #[test]
    fn an_empty_environment_gives_a_pod_with_nothing_to_act_on() {
        let settings = read(&[]).unwrap();
        assert_eq!(settings.topics.status, "liken/media/plays///status");
        assert_eq!(settings.filters(), ["liken/media/plays///commands"]);
        assert_eq!(settings.player_commands, None);
        assert_eq!(settings.availability("online"), "online");
        assert!(settings.next.is_none() && settings.subtitles.is_none());
    }

    #[test]
    fn the_topics_start_with_the_base() {
        let settings = read(&[
            ("MEDIA_TOPIC_BASE", "film"),
            ("MEDIA_PLAY_NAMESPACE", "house"),
            ("MEDIA_PLAY_NAME", "movie"),
            ("MEDIA_PLAYER_NAME", "theater"),
            ("MEDIA_PLAYER_VOLUME_TOPIC", "film/level"),
            ("MEDIA_REMOTE_EVENTS_TOPICS", "a/events\n\nc/events"),
            ("MEDIA_REMOTE_FOCUS_TOPICS", "a/focus\nb/focus"),
        ])
        .unwrap();
        assert_eq!(settings.client_id, "play/house/movie");
        assert_eq!(
            settings.player_commands.as_deref(),
            Some("film/players/house/theater/commands")
        );
        assert_eq!(
            settings.filters(),
            [
                "film/plays/house/movie/commands",
                "film/level",
                "a/events",
                "a/focus",
                "c/events"
            ]
        );
    }

    #[test]
    fn a_wrong_attempt_or_clock_is_an_error() {
        let late = Version {
            millis: 3_600_000,
            ..Version::default()
        }
        .to_string();
        for (name, value) in [
            ("MEDIA_PLAY_ATTEMPT", "0"),
            ("MEDIA_PLAY_ATTEMPT", "first"),
            ("MEDIA_PLAY_CLOCK", "now"),
            ("MEDIA_PLAY_CLOCK", &late),
        ] {
            let error = read(&[(name, value)]).err().unwrap();
            assert!(error.starts_with(name), "{value}: {error}");
        }
    }
}
