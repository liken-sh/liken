//! What the server says in place of a tap.

use http::StatusCode;
use serde::Serialize;

/// Why there is no tap. `audio-api` reads it, and makes the problem document that its caller
/// gets from it.
#[derive(Clone, Debug, PartialEq, Eq, Serialize)]
pub struct Failure {
    /// The kind of the failure.
    pub reason: Reason,
    /// What happened, for a person.
    pub message: String,
}

/// The kinds of a [`Failure`].
#[derive(Clone, Copy, Debug, PartialEq, Eq, Serialize)]
pub enum Reason {
    /// The server has no such route.
    NotFound,
    /// The request isn't one of the contract.
    Invalid,
    /// PipeWire has no node with this name and direction.
    NoSuchNode,
    /// The node has as many taps as it can have.
    Busy,
    /// PipeWire doesn't answer. A later request can succeed.
    PipeWireUnavailable,
    /// The stream has no link to the node, or one to another node.
    WrongTarget,
    /// The encoder didn't start.
    EncoderFailed,
}

impl Failure {
    /// A failure with a message.
    pub fn new(reason: Reason, message: impl Into<String>) -> Self {
        Failure {
            reason,
            message: message.into(),
        }
    }

    /// The status of the response.
    pub fn status(&self) -> StatusCode {
        match self.reason {
            Reason::NotFound | Reason::NoSuchNode => StatusCode::NOT_FOUND,
            Reason::Invalid => StatusCode::BAD_REQUEST,
            Reason::Busy | Reason::PipeWireUnavailable | Reason::EncoderFailed => {
                StatusCode::SERVICE_UNAVAILABLE
            }
            Reason::WrongTarget => StatusCode::INTERNAL_SERVER_ERROR,
        }
    }
}
