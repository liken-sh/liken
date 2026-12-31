//! The connections to the recorder of the session on the screen: its state, and its levels.
//! `recorder/README.md` documents both, and the files `recorder/testdata/state.jsonl` and
//! `levels.jsonl` have examples of the lines.

use std::sync::{Arc, Mutex};
use std::time::Duration;

use serde::Deserialize;

use super::http::Client;
use super::lines::{Following, Hears, LineStream};
use super::{Tell, lock, read};
use crate::now::Clock;
use crate::room::hearing::Hearing;
use crate::room::loudness::Loudness;

/// How long the recorder can say nothing. It repeats its state every 10 seconds, and sends
/// levels every 50 ms. The second one is long enough for a machine under load.
const STATE_SILENCE: Duration = Duration::from_secs(12);
const LEVELS_SILENCE: Duration = Duration::from_secs(3);

/// One line of the levels, in dBFS for each track.
#[derive(Default, Deserialize)]
#[serde(default)]
struct Levels {
    peaks: Vec<f64>,
    rms: Vec<f64>,
}

struct Shared {
    heard: Hearing,
    /// What arrived since the last call of `take`.
    levels: Loudness,
}

/// Follows one recorder.
pub struct RecorderFeed {
    pub address: String,
    pub tracks: usize,
    shared: Arc<Mutex<Shared>>,
    _streams: [Following; 2],
}

#[derive(Clone)]
struct Ear {
    tracks: usize,
    clock: Clock,
    shared: Arc<Mutex<Shared>>,
    tell: Tell,
}

struct StateLines(Ear);

impl Hears for StateLines {
    fn hear(&mut self, line: &[u8]) -> Result<(), String> {
        let (ear, state) = (&self.0, read(line)?);
        let now = ear.clock.now();
        lock(&ear.shared).heard.hear(state, ear.tracks, now);
        (ear.tell)();
        Ok(())
    }

    /// A state that is too old says nothing either. That is only for a connection that stays
    /// open and goes silent.
    fn ended(&mut self) {
        let had = lock(&self.0.shared).heard.lose();
        if had {
            (self.0.tell)();
        }
    }
}

struct LevelLines(Ear);

impl Hears for LevelLines {
    fn hear(&mut self, line: &[u8]) -> Result<(), String> {
        let (ear, levels) = (&self.0, read::<Levels>(line)?);
        {
            let mut shared = lock(&ear.shared);
            let levels = Loudness::measured(&levels.peaks, &levels.rms);
            shared.levels.add(&levels);
            shared.heard.peaks_at = ear.clock.now();
        }
        (ear.tell)();
        Ok(())
    }
}

impl RecorderFeed {
    #[must_use]
    pub fn start(client: Client, address: String, tracks: usize, clock: Clock, tell: Tell) -> Self {
        let shared = Arc::new(Mutex::new(Shared {
            heard: Hearing {
                since: clock.now(),
                ..Hearing::default()
            },
            levels: Loudness::default(),
        }));
        let stream = |path: &str, silence| LineStream {
            program: "recorder",
            client: client.clone(),
            address: address.clone(),
            path: path.to_owned(),
            silence,
            paced: false,
        };
        let ear = Ear {
            tracks,
            clock,
            shared: shared.clone(),
            tell,
        };
        let streams = [
            stream("/state", STATE_SILENCE).follow(StateLines(ear.clone())),
            stream("/levels", LEVELS_SILENCE).follow(LevelLines(ear)),
        ];
        Self {
            address,
            tracks,
            shared,
            _streams: streams,
        }
    }

    /// Returns what the recorder said last, without its peaks, and the levels since the last
    /// call.
    #[must_use]
    pub fn take(&self) -> (Hearing, Loudness) {
        let mut shared = lock(&self.shared);
        (shared.heard.clone(), std::mem::take(&mut shared.levels))
    }
}
