//! The song and the mix that the player has to have. Each goes out once for each connection,
//! and whenever it changes. A body that a newer one replaced before it went out never does.

use std::sync::Arc;
use std::time::Duration;

use bytes::Bytes;
use hyper::{Method, StatusCode};
use tokio::sync::{Notify, watch};
use tokio::time::sleep;

use super::super::lock;
use super::{Shared, State, during};

/// The limit of one request, and the wait after one that failed. Nothing tells a client when
/// it works again.
const PATIENCE: Duration = Duration::from_secs(5);
const RETRY: Duration = Duration::from_secs(1);

#[derive(Clone, Copy, PartialEq, Eq)]
pub(super) enum Kind {
    Song,
    Mix,
}

impl Kind {
    const fn path(self) -> &'static str {
        match self {
            Self::Song => "/load",
            Self::Mix => "/mix",
        }
    }
}

/// The newest song or the newest mix that control wants.
#[derive(Default)]
pub(super) struct Wish {
    /// Is `None` while nobody wants one, and `number` counts the bodies.
    pub body: Option<Bytes>,
    pub number: u64,
    /// The number of the last body that this connection's player answered, and why it refused
    /// that one.
    pub answered: u64,
    pub problem: String,
}

/// A body on its way.
struct Next {
    method: Method,
    body: Option<Bytes>,
    number: u64,
    address: String,
    connection: watch::Receiver<u64>,
}

impl State {
    pub(super) fn wish(&mut self, kind: Kind) -> &mut Wish {
        match kind {
            Kind::Song => &mut self.song,
            Kind::Mix => &mut self.mix,
        }
    }

    /// Returns what to send. Without a song, that unloads the one that the player has.
    fn next(&mut self, kind: Kind) -> Option<Next> {
        let connected = self.connected;
        let wish = self.wish(kind);
        if !connected || wish.answered == wish.number || wish.body.is_none() && kind == Kind::Mix {
            return None;
        }
        let (body, number) = (wish.body.clone(), wish.number);
        Some(Next {
            method: if body.is_some() {
                Method::PUT
            } else {
                Method::DELETE
            },
            body,
            number,
            address: self.address.clone(),
            connection: self.connection.subscribe(),
        })
    }
}

impl Shared {
    pub(super) const fn asked(&self, kind: Kind) -> &Notify {
        match kind {
            Kind::Song => &self.song_asked,
            Kind::Mix => &self.mix_asked,
        }
    }

    pub(super) async fn keep_sending(self: Arc<Self>, kind: Kind) {
        loop {
            let next = lock(&self.state).next(kind);
            let failed = next.is_some();
            if let Some(next) = next
                && self.send_wish(kind, next).await
            {
                continue;
            }
            tokio::select! {
                () = self.asked(kind).notified() => {}
                () = sleep(RETRY), if failed => {}
            }
        }
    }

    /// Sends a body, and returns false when it has to go out again.
    async fn send_wish(&self, kind: Kind, next: Next) -> bool {
        let path = kind.path();
        let connection = next.connection.clone();
        let asking = self.ask(&next.address, next.method, path, next.body, PATIENCE);
        let answered = during(next.connection, asking).await;
        self.note(path, &answered);
        let Ok((status, said)) = answered else {
            return false;
        };
        if !status.is_success() && status != StatusCode::BAD_REQUEST {
            return false;
        }
        {
            let mut state = lock(&self.state);
            if !connection.has_changed().unwrap_or(true) {
                let wish = state.wish(kind);
                (wish.answered, wish.problem) = (next.number, said);
                self.moved.notify_one();
            }
        }
        (self.tell)();
        true
    }
}
