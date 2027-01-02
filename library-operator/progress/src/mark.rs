// The mark that a person sets in the media browser for everybody at the screen:
// a title is watched, or its progress is cleared. The browser publishes it
// retained, because the person presses once and nothing repeats the press. The
// recorder writes it to the store, and the jellyfin role sends it to Jellyfin.

use std::collections::BTreeMap;

use serde::{Deserialize, Deserializer, Serialize};

use crate::message::{Message, is_empty, null_is_empty};
use crate::play::OutsidePlay;

/// Which of the two marks it is. The store has no column for it: a watched title
/// is a row at its end, and a cleared one a row at 0.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Hash, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum Kind {
    Watched,
    Cleared,
}

impl Kind {
    pub fn word(self) -> &'static str {
        match self {
            Self::Watched => "watched",
            Self::Cleared => "cleared",
        }
    }

    /// The position that the mark gives a work of this duration.
    pub fn position(self, duration: i64) -> i64 {
        match self {
            Self::Watched => duration,
            Self::Cleared => 0,
        }
    }
}

/// One press. It names one work, or several episodes of one series.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct Mark {
    #[serde(
        default,
        skip_serializing_if = "is_empty",
        deserialize_with = "null_is_empty"
    )]
    pub position_version: String,
    pub mark: Kind,
    /// The Player whose screen it was.
    #[serde(default, deserialize_with = "null_is_empty")]
    pub player: String,
    /// The names of the Persons at the screen. Empty where nobody said who is
    /// watching.
    #[serde(default, deserialize_with = "null_is_empty")]
    pub people: Vec<String>,
    /// The id of the work at each provider. For an episode, those of the series.
    #[serde(default, deserialize_with = "null_is_empty")]
    pub aliases: BTreeMap<String, String>,
    /// 0 for a work that has none, and for a mark with `episodes`.
    #[serde(default, deserialize_with = "null_is_empty")]
    pub season: i64,
    #[serde(default, deserialize_with = "null_is_empty")]
    pub episode: i64,
    /// In seconds.
    #[serde(default, deserialize_with = "null_is_empty")]
    pub position: i64,
    #[serde(default, deserialize_with = "null_is_empty")]
    pub duration: i64,
    /// The Unix second of the press. The row has it as its time, so the mark
    /// wins over every play before it.
    #[serde(default, deserialize_with = "null_is_empty")]
    pub at: i64,
    /// The episodes that one press marks: the earlier ones watched, and the
    /// later ones cleared. Empty for a mark of one work.
    #[serde(
        default,
        skip_serializing_if = "is_empty",
        deserialize_with = "null_is_empty"
    )]
    pub episodes: Vec<Episode>,
}

/// One episode of a [`Mark`] of several.
#[derive(Debug, Clone, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(default)]
pub struct Episode {
    /// The mark of the message where there is none.
    #[serde(
        skip_serializing_if = "Option::is_none",
        deserialize_with = "no_word_is_none"
    )]
    pub mark: Option<Kind>,
    #[serde(deserialize_with = "null_is_empty")]
    pub season: i64,
    #[serde(deserialize_with = "null_is_empty")]
    pub episode: i64,
    #[serde(deserialize_with = "null_is_empty")]
    pub position: i64,
    #[serde(deserialize_with = "null_is_empty")]
    pub duration: i64,
}

fn no_word_is_none<'de, D: Deserializer<'de>>(from: D) -> Result<Option<Kind>, D::Error> {
    #[derive(Deserialize)]
    #[serde(untagged)]
    enum Word {
        Kind(Kind),
        Text(String),
    }
    match Option::<Word>::deserialize(from)? {
        Some(Word::Kind(kind)) => Ok(Some(kind)),
        Some(Word::Text(text)) if !text.is_empty() => Err(serde::de::Error::custom(format!(
            "the mark is {text:?}, which is neither watched nor cleared"
        ))),
        _ => Ok(None),
    }
}

impl Message for Mark {
    /// Leaves the numbers and the position out of a mark of several episodes,
    /// because each episode has its own.
    fn payload(&self) -> Vec<u8> {
        let mut message = serde_json::to_value(self).unwrap_or_default();
        if let (false, Some(fields)) = (self.episodes.is_empty(), message.as_object_mut()) {
            for own in ["season", "episode", "position", "duration"] {
                fields.remove(own);
            }
        }
        message.to_string().into_bytes()
    }
}

/// One row that a mark writes to the store: its name there, which mark it is,
/// and the numbers and the position of the work.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Work {
    pub row: String,
    pub mark: Kind,
    pub season: i64,
    pub episode: i64,
    pub position: i64,
    pub duration: i64,
}

impl Mark {
    /// The rows of the mark with this name: one with the name itself, or one
    /// for each episode.
    ///
    /// All rows of a press have the same time, and a reader then takes the last
    /// one by name as where the series stands. Four digits for each number put
    /// the names in the order of the series. A cleared row is at 0, so
    /// `cleared` in its name puts it before every watched one, and the series
    /// stands at the last watched episode.
    pub fn works(&self, name: &str) -> Vec<Work> {
        if self.episodes.is_empty() {
            return vec![Work {
                row: name.to_string(),
                mark: self.mark,
                season: self.season,
                episode: self.episode,
                position: self.position,
                duration: self.duration,
            }];
        }
        self.episodes
            .iter()
            .map(|episode| {
                let mark = episode.mark.unwrap_or(self.mark);
                let cleared = match mark {
                    Kind::Watched => "",
                    Kind::Cleared => "cleared-",
                };
                Work {
                    row: format!(
                        "{name}-{cleared}s{:04}e{:04}",
                        episode.season, episode.episode
                    ),
                    mark,
                    season: episode.season,
                    episode: episode.episode,
                    position: episode.position,
                    duration: episode.duration,
                }
            })
            .collect()
    }

    /// The contents of one row of the mark. Nothing plays behind a mark, so the
    /// row has ended at the press.
    pub fn play(&self, work: &Work) -> OutsidePlay {
        OutsidePlay {
            position_version: self.position_version.clone(),
            player: self.player.clone(),
            people: self.people.clone(),
            aliases: self.aliases.clone(),
            season: work.season,
            episode: work.episode,
            position: work.position,
            duration: work.duration,
            ended: true,
            at: self.at,
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_mark_of_several_episodes_has_no_number_or_position_of_its_own() {
        let mark = Mark {
            position_version: String::new(),
            mark: Kind::Watched,
            player: "den".into(),
            people: vec!["ada".into()],
            aliases: BTreeMap::from([("tvdb".into(), "8001".into())]),
            season: 0,
            episode: 0,
            position: 0,
            duration: 0,
            at: 5,
            episodes: vec![Episode {
                mark: Some(Kind::Watched),
                season: 1,
                episode: 4,
                position: 60,
                duration: 60,
            }],
        };

        let message: serde_json::Value = serde_json::from_slice(&mark.payload()).unwrap();

        assert_eq!(
            message,
            serde_json::json!({
                "mark": "watched", "player": "den", "people": ["ada"], "aliases": {"tvdb": "8001"}, "at": 5,
                "episodes": [{"mark": "watched", "season": 1, "episode": 4, "position": 60, "duration": 60}],
            })
        );
        assert_eq!(Mark::read(&mark.payload()), Ok(mark));
    }

    #[test]
    fn a_mark_gives_the_position_of_its_kind() {
        let given = [Kind::Watched, Kind::Cleared].map(|kind| (kind.word(), kind.position(90)));
        assert_eq!(given, [("watched", 90), ("cleared", 0)]);
    }

    #[test]
    fn a_mark_of_another_word_is_no_mark() {
        let unreadable: [&[u8]; 5] = [
            br#"{"mark":"seen"}"#,
            br#"{"mark":""}"#,
            br#"{}"#,
            br#"{"mark":"watched","episodes":[{"mark":"seen"}]}"#,
            br#"["",  "watched"]"#,
        ];
        for payload in unreadable {
            assert!(Mark::read(payload).is_err(), "{payload:?}");
        }
    }

    #[test]
    fn an_episode_with_no_mark_takes_the_marks_own() {
        let mark = Mark::read(
            br#"{"mark":"cleared","episodes":[{"mark":"","season":1,"episode":2},{"mark":null},{"mark":"watched"}]}"#,
        )
        .unwrap();
        let works: Vec<_> = mark
            .works("m")
            .into_iter()
            .map(|w| (w.row, w.mark))
            .collect();
        assert_eq!(
            works,
            [
                ("m-cleared-s0001e0002".to_string(), Kind::Cleared),
                ("m-cleared-s0000e0000".to_string(), Kind::Cleared),
                ("m-s0000e0000".to_string(), Kind::Watched),
            ]
        );
    }
}
