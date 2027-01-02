//! What a provider is asked about the marks of a video, and how it answers.

use std::collections::BTreeMap;

use nfo::Show;
use serde::Deserialize;
use volume::ledger::Mark;

/// The movie or the episode in a file.
#[derive(Clone, Debug, Default)]
pub struct Question {
    pub is_movie: bool,
    /// The ids of the movie or of the series, by provider.
    pub ids: BTreeMap<String, String>,
    pub season: i64,
    pub episode: i64,
    /// In milliseconds, and 0 for an unknown one. TheIntroDB chooses the release with it.
    pub duration: i64,
    /// The show of the episode's season on each provider, where it is another one than the series.
    pub shows: BTreeMap<String, Show>,
}

impl Question {
    /// The id on a provider, and the season there. The id is empty where there is none.
    pub fn on(&self, provider: &str) -> (&str, i64) {
        match self.shows.get(provider) {
            Some(show) => (&show.id, show.season),
            None => (
                self.ids.get(provider).map_or("", String::as_str),
                self.season,
            ),
        }
    }
}

/// A span as a provider answers it, in milliseconds. Without a start it is from the start of the
/// file, and without an end to its end.
#[derive(Clone, Copy, Debug, Default, Deserialize)]
#[serde(default)]
pub struct Answer {
    start_ms: Option<i64>,
    end_ms: Option<i64>,
}

impl Answer {
    /// The mark for the ledger, without the path.
    pub fn mark(self, kind: &str, source: &str) -> Mark {
        Mark {
            path: String::new(),
            kind: kind.to_owned(),
            start: self.start_ms,
            end: self.end_ms,
            source: source.to_owned(),
        }
    }
}
