//! What the server says in place of a capture.

use http::StatusCode;
use serde::Serialize;
use std::io;

/// Why there is no capture. `display-api` reads it, and makes the document that its caller
/// gets from it.
#[derive(Clone, Debug, PartialEq, Eq, Serialize)]
pub struct Failure {
    /// The kind of the failure.
    pub reason: Reason,
    /// What happened, for a person.
    pub message: String,
    /// The Unix time in seconds when the capture that runs now ends, for [`Reason::Busy`]. It is
    /// absent when that capture runs until its client closes the connection.
    #[serde(rename = "untilUnixSeconds", skip_serializing_if = "Option::is_none")]
    pub until: Option<u64>,
}

/// The kinds of a [`Failure`].
#[derive(Clone, Copy, Debug, PartialEq, Eq, Hash, Serialize)]
pub enum Reason {
    /// The server has no such route.
    NotFound,
    /// The request asks for something that the screen or the format doesn't have.
    Invalid,
    /// The output has as many captures as it can have.
    Busy,
    /// The compositor doesn't answer, or has no such output. A later request can succeed.
    CompositorUnavailable,
    /// The compositor refused. It refuses a later request too.
    CaptureDenied,
    /// The encoder didn't start.
    EncoderFailed,
}

impl Failure {
    /// A failure with a message.
    pub fn new(reason: Reason, message: impl Into<String>) -> Self {
        Failure {
            reason,
            message: message.into(),
            until: None,
        }
    }

    /// The status of the response.
    pub fn status(&self) -> StatusCode {
        match self.reason {
            Reason::NotFound => StatusCode::NOT_FOUND,
            Reason::Invalid => StatusCode::BAD_REQUEST,
            Reason::Busy | Reason::CompositorUnavailable => StatusCode::SERVICE_UNAVAILABLE,
            Reason::CaptureDenied | Reason::EncoderFailed => StatusCode::INTERNAL_SERVER_ERROR,
        }
    }
}

/// The words of the system for an error, such as `no such file or directory`, without its number.
pub fn words(error: io::Error) -> String {
    let text = error.to_string();
    let text = text.split(" (os error").next().unwrap_or_default();
    let mut letters = text.chars();
    match letters.next() {
        Some(first) => first.to_lowercase().chain(letters).collect(),
        None => String::new(),
    }
}
