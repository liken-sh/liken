//! The waves of the layers, for the screen's `GET /waves`. The player computes them, and the
//! answer passes through line by line, because a line comes as soon as the player has read
//! that far (`recorder/PLAYER.md`, GET /waves).

use std::collections::HashMap;
use std::sync::{Arc, Mutex};
use std::time::Duration;

use bytes::BytesMut;
use hyper::StatusCode;
use tokio::sync::{OwnedSemaphorePermit, Semaphore};
use tokio::time::{Instant, timeout_at};

use super::http::{Answer, Client, query};
use super::lines::Lines;
use super::lock;

/// How many waves the screen gets at the same time. The player reads the files for each of
/// them, beside the layers that it plays.
const AT_ONCE: usize = 4;

/// How long the player can take for the next line. A share can stall for seconds.
const SILENCE: Duration = Duration::from_secs(30);

/// Has room for the 4096 values that one request can have.
const MOST_IN_A_LINE: usize = 256 * 1024;

/// What the screen asks for. Every field is as it came.
#[derive(Clone, Debug, Default)]
pub struct Asked {
    pub wave: String,
    pub from: String,
    pub step: String,
    pub count: String,
}

/// Why there is no wave: the status of the answer to the screen, and its text.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Refusal {
    pub status: StatusCode,
    pub text: Vec<u8>,
}

impl Refusal {
    fn new(status: StatusCode, text: &str) -> Self {
        Self {
            status,
            text: format!("{text}\n").into(),
        }
    }

    fn unavailable(text: &str) -> Self {
        Self::new(StatusCode::SERVICE_UNAVAILABLE, text)
    }
}

/// The rest of a wave is lost. The screen must not take a part for the whole wave, so its
/// connection has to break.
#[derive(Debug, PartialEq, Eq)]
pub struct Cut;

/// Answers for the player and the rows that the loop of control shows.
pub struct Waves {
    client: Client,
    slots: Arc<Semaphore>,
    /// The address of the player, which is empty without one, and the layer of each wave that
    /// a row names.
    shown: Mutex<(String, HashMap<String, String>)>,
}

/// A wave on its way. The player stops reading files for it when this is dropped.
pub struct Wave {
    answer: Answer,
    lines: Lines,
    until: Instant,
    ended: bool,
    _slot: OwnedSemaphorePermit,
}

impl Waves {
    #[must_use]
    pub fn new(client: Client) -> Self {
        Self {
            client,
            slots: Arc::new(Semaphore::new(AT_ONCE)),
            shown: Mutex::default(),
        }
    }

    pub fn show(&self, address: String, layers: HashMap<String, String>) {
        *lock(&self.shown) = (address, layers);
    }

    /// Asks the player for a wave. The screen asks again after any status but 400. A layer
    /// that the player doesn't know is one that it hasn't loaded yet, because a row names it.
    pub async fn ask(&self, asked: &Asked) -> Result<Wave, Refusal> {
        let (address, layer) = {
            let (address, layers) = &*lock(&self.shown);
            (address.clone(), layers.get(&asked.wave).cloned())
        };
        let Some(layer) = layer.filter(|layer| !layer.is_empty()) else {
            return Err(Refusal::new(StatusCode::NOT_FOUND, "404 page not found"));
        };
        if address.is_empty() {
            return Err(Refusal::unavailable("the song has no player"));
        }
        let Ok(slot) = self.slots.clone().try_acquire_owned() else {
            return Err(Refusal::unavailable("too many waves at the same time"));
        };
        let query = query(&[
            ("count", &asked.count),
            ("from", &asked.from),
            ("layer", &layer),
            ("step", &asked.step),
        ]);
        let until = Instant::now() + SILENCE;
        let doesnt = |why: &str| Refusal::unavailable(&format!("the player doesn't answer: {why}"));
        let mut answer = timeout_at(until, self.client.get(&address, &format!("/waves?{query}")))
            .await
            .map_err(|_| doesnt("context canceled"))?
            .map_err(|failure| doesnt(&failure.to_string()))?;
        if answer.status != StatusCode::OK {
            let status = if answer.status == StatusCode::BAD_REQUEST {
                answer.status
            } else {
                StatusCode::SERVICE_UNAVAILABLE
            };
            let text = timeout_at(until, answer.said()).await.unwrap_or_default();
            return Err(Refusal {
                status,
                text: text.into(),
            });
        }
        Ok(Wave {
            answer,
            lines: Lines::new(MOST_IN_A_LINE),
            until,
            ended: false,
            _slot: slot,
        })
    }
}

impl Wave {
    /// Returns the next line without its end, and `None` at the end of the wave.
    pub async fn next(&mut self) -> Result<Option<BytesMut>, Cut> {
        loop {
            if let Some(line) = self.lines.take_line().map_err(|_| Cut)? {
                self.until = Instant::now() + SILENCE;
                return Ok(Some(line));
            }
            if self.ended {
                // Without its end, the last line isn't whole.
                return self.lines.rest().map_or(Ok(None), |_| Err(Cut));
            }
            let read = timeout_at(self.until, self.lines.read(&mut self.answer)).await;
            self.ended = !read.map_err(|_| Cut)?.map_err(|_| Cut)?;
        }
    }
}

#[cfg(test)]
mod tests;
