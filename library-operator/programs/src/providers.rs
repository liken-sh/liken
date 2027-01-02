//! The requests to a provider of metadata: the pace that it asks for, its cooldowns, and the
//! bounds of an answer. Each provider has its own module with its address and its calls.

mod access;
mod answer;
pub mod archive;
pub mod credited;
pub mod dates;
pub mod fanart;
pub mod imdb;
pub mod introdb;
pub mod omdb;
pub mod peertube;
pub mod theintrodb;
pub mod tmdb;
pub mod tvmaze;
pub mod wikidata;

pub use access::{Access, Account, Block, NeedsKey, accounts};

use std::fmt;
use std::io::{self, Read, Write};
use std::sync::{Arc, Mutex, PoisonError};
use std::time::Duration;

use serde::de::DeserializeOwned;

use crate::clock::Clock;
use crate::ending::{Ended, Ending};
use crate::http::{Key, Request, Response, Transport, query};

/// The cooldown of a 429 that names none.
const COOLDOWN: Duration = Duration::from_secs(10);

/// The longest cooldown that a container waits for. A provider with a daily allowance names a
/// reset that is hours away. The request then fails with the provider's own answer, and the fact
/// asks again in a later Job.
const LONGEST_COOLDOWN: Duration = Duration::from_secs(60);

/// How many times one request goes out.
const ATTEMPTS: usize = 3;

const REQUEST_TIME: Duration = Duration::from_secs(30);

/// The most bytes of an answer with JSON, and of a file that stays in memory.
const ANSWER_LIMIT: u64 = 1 << 20;
const FILE_LIMIT: u64 = 16 << 20;

/// What is known of a provider before the first request.
#[derive(Clone)]
pub struct Settings {
    /// The name of its block in `spec.metadata`, which its errors and its counts have.
    pub provider: &'static str,
    /// The address that each path comes after.
    pub base: String,
    pub key: Option<Key>,
    /// Headers of every JSON request beside `accept`.
    pub headers: Vec<(&'static str, String)>,
    /// The time from one request to the next.
    pub pace: Duration,
}

/// The requests to one provider. One value serves all threads of a program, so that they share the
/// pace.
pub struct Requests {
    settings: Settings,
    transport: Arc<dyn Transport>,
    clock: Clock,
    ending: Ending,
    /// When the next request may go, as `Clock::running` counts.
    next: Mutex<Duration>,
    counted: Box<dyn Fn(&Counted) + Send + Sync>,
}

/// One request that went out, for the counts of a run.
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Counted {
    pub provider: &'static str,
    /// `2xx`, `4xx`, `5xx`, `429`, or `error` for no answer and for every other status.
    pub status: &'static str,
    pub took: Duration,
}

/// Why a request has no result.
#[derive(Clone, Debug, PartialEq, Eq)]
pub enum Failed {
    /// The provider answered with a status that isn't 2xx.
    Answered {
        provider: &'static str,
        path: String,
        status: u16,
        body: String,
    },
    /// There was no answer, or one that can't be read.
    Broken {
        provider: &'static str,
        path: String,
        reason: String,
    },
    Ended(Ended),
}

impl Failed {
    /// Whether this is the provider's answer with that status, such as 404 for a title that it
    /// doesn't have.
    pub fn answered_with(&self, wanted: u16) -> bool {
        matches!(self, Failed::Answered { status, .. } if *status == wanted)
    }
}

impl fmt::Display for Failed {
    /// The path can have a title in it, so a text for the log goes through `Log::line`.
    fn fmt(&self, text: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            Failed::Answered {
                provider,
                path,
                status,
                body,
            } => write!(text, "{provider} {path}: {status}: {body}"),
            Failed::Broken {
                provider,
                path,
                reason,
            } => write!(text, "{provider} {path}: {reason}"),
            Failed::Ended(ended) => ended.fmt(text),
        }
    }
}

impl From<Ended> for Failed {
    fn from(ended: Ended) -> Self {
        Failed::Ended(ended)
    }
}

impl From<Failed> for String {
    fn from(failed: Failed) -> String {
        failed.to_string()
    }
}

/// An answer with a status of 2xx, whose body nobody read yet.
struct Good(Response);

impl Requests {
    pub fn new(
        settings: Settings,
        transport: Arc<dyn Transport>,
        clock: Clock,
        ending: Ending,
    ) -> Self {
        Requests {
            settings,
            transport,
            clock,
            ending,
            next: Mutex::new(Duration::ZERO),
            counted: Box::new(|_| ()),
        }
    }

    /// Gives each request to a function that counts it.
    pub fn counting(mut self, counted: impl Fn(&Counted) + Send + Sync + 'static) -> Self {
        self.counted = Box::new(counted);
        self
    }

    /// Asks for a JSON document.
    pub fn get<T: DeserializeOwned>(
        &self,
        path: &str,
        parameters: &[(&str, &str)],
    ) -> Result<T, Failed> {
        let mut request = Request::get(format!("{}{path}", self.settings.base), REQUEST_TIME);
        if !parameters.is_empty() {
            request.address += &format!("?{}", query(parameters));
        }
        request
            .headers
            .push(("accept", "application/json".to_string()));
        request
            .headers
            .extend(self.settings.headers.iter().cloned());
        request.key = self.settings.key.clone();
        let (body, _) = self.in_memory(&request, path, ANSWER_LIMIT)?;
        serde_json::from_slice(&body)
            .map_err(|error| self.broken(path, format!("reading the answer: {error}")))
    }

    /// Reads a file such as a picture into memory. Its host gets no key.
    pub fn file(&self, address: &str) -> Result<Vec<u8>, Failed> {
        let (body, status) =
            self.in_memory(&Request::get(address, REQUEST_TIME), address, FILE_LIMIT)?;
        if body.is_empty() {
            return Err(self.answered(address, status, "the answer was empty".to_string()));
        }
        Ok(body)
    }

    /// Writes a file as it arrives, and returns its length. The time is for the whole file, and a
    /// file with more bytes than the limit is an error.
    pub fn file_into(
        &self,
        address: &str,
        into: &mut dyn Write,
        time: Duration,
        limit: u64,
    ) -> Result<u64, Failed> {
        let mut request = Request::get(address, time);
        request.key = self.settings.key.clone();
        let length = self.asked(&request, address, |Good(answer)| {
            io::copy(&mut answer.body.take(limit + 1), into)
        })?;
        if length > limit {
            return Err(self.broken(address, format!("the answer has more than {limit} bytes")));
        }
        Ok(length)
    }

    fn in_memory(
        &self,
        request: &Request,
        path: &str,
        limit: u64,
    ) -> Result<(Vec<u8>, u16), Failed> {
        self.asked(request, path, |Good(answer)| {
            let mut body = Vec::new();
            answer.body.take(limit).read_to_end(&mut body)?;
            Ok((body, answer.status))
        })
    }

    /// Sends the request, and again after the cooldown of a 429. `take` reads the body of a good
    /// answer.
    fn asked<T>(
        &self,
        request: &Request,
        path: &str,
        mut take: impl FnMut(Good) -> io::Result<T>,
    ) -> Result<T, Failed> {
        let mut attempt = 1;
        loop {
            self.turn()?;
            let began = self.clock.running();
            let count = |status| {
                let took = self.clock.running().saturating_sub(began);
                (self.counted)(&Counted {
                    provider: self.settings.provider,
                    status,
                    took,
                });
            };
            let answer = self.transport.send(request).inspect_err(|_| count("error"));
            let answer = answer.map_err(|error| self.broken(path, error))?;
            let (status, cooldown) = (answer.status, cooldown(&answer));
            if answer.is_success() {
                let taken = take(Good(answer));
                count(status_class(status));
                return taken
                    .map_err(|error| self.broken(path, format!("reading the answer: {error}")));
            }
            let mut body = Vec::new();
            let read = answer.body.take(ANSWER_LIMIT).read_to_end(&mut body);
            count(status_class(status));
            read.map_err(|error| self.broken(path, format!("reading the answer: {error}")))?;
            if status != 429 || attempt == ATTEMPTS || cooldown > LONGEST_COOLDOWN {
                return Err(self.answered(
                    path,
                    status,
                    String::from_utf8_lossy(&body).trim().to_string(),
                ));
            }
            self.clock.wait(&self.ending, cooldown)?;
            attempt += 1;
        }
    }

    /// Waits for the turn of one request. Each caller takes its turn under the lock and waits
    /// without it, so they go one after the other.
    fn turn(&self) -> Result<(), Failed> {
        let now = self.clock.running();
        let turn = {
            let mut next = self.next.lock().unwrap_or_else(PoisonError::into_inner);
            let turn = now.max(*next);
            *next = turn + self.settings.pace;
            turn
        };
        if turn > now {
            self.clock.wait(&self.ending, turn - now)?;
        }
        Ok(())
    }

    fn answered(&self, path: &str, status: u16, body: String) -> Failed {
        Failed::Answered {
            provider: self.settings.provider,
            path: path.to_string(),
            status,
            body,
        }
    }

    fn broken(&self, path: &str, reason: String) -> Failed {
        Failed::Broken {
            provider: self.settings.provider,
            path: path.to_string(),
            reason,
        }
    }
}

fn status_class(status: u16) -> &'static str {
    match status {
        429 => "429",
        200..=299 => "2xx",
        400..=499 => "4xx",
        500..=599 => "5xx",
        _ => "error",
    }
}

/// Reads how long a provider wants a program to wait. `Retry-After` is the standard header.
/// TheIntroDB has headers of its own for its daily allowance and for its window of seconds, with
/// the requests that are left and the seconds until the reset. The daily one comes first, because
/// its reset is the later one when both are used up.
fn cooldown(answer: &Response) -> Duration {
    if let Some(value) = answer.header("retry-after") {
        return seconds(Some(value));
    }
    for window in ["x-usagelimit", "x-ratelimit"] {
        if answer
            .header(&format!("{window}-remaining"))
            .is_some_and(|left| left.trim() == "0")
        {
            return seconds(answer.header(&format!("{window}-reset")));
        }
    }
    COOLDOWN
}

fn seconds(value: Option<&str>) -> Duration {
    let seconds = value
        .and_then(|value| value.trim().parse().ok())
        .filter(|seconds| *seconds > 0);
    seconds.map_or(COOLDOWN, Duration::from_secs)
}

#[cfg(test)]
mod tests;
