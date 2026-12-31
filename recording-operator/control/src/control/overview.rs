//! `GET /overview`, the history of the session on the screen. It's the recorder's own document
//! with the name of the session and its markers, which only the Recording has. The document
//! grows with the session, so it passes through in parts. When the notes of pads have to go, the
//! largest part is a whole track (`overview/without_pads.rs`).

mod without_pads;

use std::io;
use std::sync::{Mutex, PoisonError};
use std::time::Duration;

use bytes::{Buf, Bytes, BytesMut};
use futures::stream;
use http::{Response, StatusCode};
use recording::Recording;
use serde::Serialize;
use tokio::time::{Instant, timeout_at};

use self::without_pads::without_pads;
use super::served::{Body, not_found, short, streamed};
use crate::encoding;
use crate::feeds::http::{Answer, Client};
use crate::room::hearing::RecorderState;
use crate::room::loudness::tenth;
use crate::room::pads::PadWiring;
use crate::time::Time;

/// How long the recorder has for the whole document.
const PATIENCE: Duration = Duration::from_secs(10);

#[derive(Clone, Debug, Serialize)]
struct Marker {
    seconds: f64,
    label: String,
}

/// What the document of the recorder doesn't have.
#[derive(Serialize)]
struct Added<'a> {
    session: &'a str,
    markers: &'a [Marker],
}

/// The session that the loop shows.
#[derive(Clone, Default)]
struct Session {
    /// It's empty when the screen shows none.
    name: String,
    address: String,
    markers: Vec<Marker>,
    /// The pads that somebody hits.
    pads: Option<PadWiring>,
}

pub(super) struct Overview {
    programs: Client,
    session: Mutex<Session>,
}

impl Overview {
    pub fn new(programs: Client) -> Self {
        Self {
            programs,
            session: Mutex::default(),
        }
    }

    pub fn show(
        &self,
        shown: Option<&Recording>,
        said: Option<&RecorderState>,
        pads: Option<PadWiring>,
    ) {
        let mut session = Session {
            pads,
            ..Session::default()
        };
        if let Some(shown) = shown {
            session.name.clone_from(&shown.metadata.name);
            session.address.clone_from(&shown.status.recorder_address);
            let started = said.and_then(|said| said.started_at);
            let started = started.or(shown.status.started_at).map(Time::from);
            let marker = |each: &recording::Marker| {
                let at = Time::from(each.time) - started?;
                Some(Marker {
                    seconds: tenth(at.as_seconds().max(0.0)),
                    label: each.label.clone(),
                })
            };
            session.markers = shown.spec.markers.iter().filter_map(marker).collect();
        }
        *self.session.lock().unwrap_or_else(PoisonError::into_inner) = session;
    }

    pub async fn answer(&self) -> Response<Body> {
        let session = self.session.lock();
        let session = session.unwrap_or_else(PoisonError::into_inner).clone();
        if session.name.is_empty() {
            return not_found();
        }
        if session.address.is_empty() {
            return short(
                StatusCode::SERVICE_UNAVAILABLE,
                "the session has no recorder\n",
            );
        }
        let until = Instant::now() + PATIENCE;
        let asked = timeout_at(until, self.programs.get(&session.address, "/overview")).await;
        let why = match asked {
            Ok(Ok(answer)) => return pass_on(answer, session, until).await,
            Ok(Err(failure)) => failure.to_string(),
            Err(_) => "context deadline exceeded".to_owned(),
        };
        let text = format!("the recorder doesn't answer: {why}\n");
        short(StatusCode::SERVICE_UNAVAILABLE, text)
    }
}

/// The rest of a document, until its time is over.
struct Rest {
    answer: Answer,
    until: Instant,
}

impl Rest {
    async fn part(&mut self) -> io::Result<Option<Bytes>> {
        let part = timeout_at(self.until, self.answer.part()).await?;
        part.map_err(|failure| io::Error::other(failure.to_string()))
    }
}

/// Puts the fields of the session at the start of the recorder's document.
async fn pass_on(answer: Answer, session: Session, until: Instant) -> Response<Body> {
    let is_there = answer.status == StatusCode::OK;
    let mut rest = Rest { answer, until };
    // A recorder of an earlier release has no overview.
    let Ok(Some(mut begins)) = rest.part().await else {
        return not_found();
    };
    if !is_there || begins[0] != b'{' {
        return not_found();
    }
    const KIND: &str = "application/json";
    let added = Added {
        session: &session.name,
        markers: &session.markers,
    };
    // Texts and numbers always have a JSON.
    let mut added = encoding::to_string(&added).unwrap_or_default();
    if let Some(pads) = session.pads {
        return streamed(KIND, without_pads(rest, begins, added, pads));
    }
    begins.advance(1);
    let parts = stream::unfold(Some((rest, begins)), |state| async move {
        let (mut rest, begins) = state?;
        let part = if begins.is_empty() {
            rest.part().await.transpose()?
        } else {
            Ok(begins)
        };
        let next = part.is_ok().then(|| (rest, Bytes::new()));
        Some((part, next))
    });
    added.pop();
    streamed(KIND, joined(added, parts))
}

/// Joins the opening of an object with the rest of another one, which can be empty.
fn joined(
    opening: String,
    rest: impl futures::Stream<Item = io::Result<Bytes>> + Send + 'static,
) -> impl futures::Stream<Item = io::Result<Bytes>> + Send + 'static {
    use futures::StreamExt;

    let mut opening = Some(opening);
    rest.map(move |part| {
        let part = part?;
        let Some(opening) = opening.take() else {
            return Ok(part);
        };
        let between = if part.trim_ascii_start().starts_with(b"}") {
            ""
        } else {
            ","
        };
        let mut joined = BytesMut::from(opening.as_bytes());
        joined.extend_from_slice(between.as_bytes());
        joined.extend_from_slice(&part);
        Ok(joined.freeze())
    })
}

#[cfg(test)]
mod tests;
