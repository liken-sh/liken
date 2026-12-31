//! Why a request to the API server didn't work.

use crate::decoding;
use serde::Deserialize;
use std::fmt;
use std::time::Duration;

/// The most bytes of an answer that an error quotes.
const MOST_TEXT: usize = 2048;

/// Why a request failed. [`Failure::status`] is 0 when no answer came, and then nobody
/// knows whether the API server carried out a write.
#[derive(Debug, Clone, PartialEq)]
pub struct Failure {
    status: u16,
    request: String,
    /// The answer, or what went wrong without one.
    text: String,
    /// What a 429 asks for.
    retry_after: Option<Duration>,
}

/// The fields of a Status that the programs read.
#[derive(Deserialize, Default)]
#[serde(default, rename_all = "camelCase")]
struct Status {
    message: String,
    details: Details,
}

#[derive(Deserialize, Default)]
#[serde(default, rename_all = "camelCase")]
struct Details {
    causes: Vec<Cause>,
    retry_after_seconds: u64,
}

#[derive(Deserialize, Default)]
#[serde(default)]
struct Cause {
    reason: String,
}

impl Failure {
    /// Without an answer.
    pub(super) fn unanswered(request: &str, text: impl fmt::Display) -> Self {
        Self {
            status: 0,
            request: request.to_string(),
            text: text.to_string(),
            retry_after: None,
        }
    }

    /// The API server carried out the request, and its answer can't be read.
    pub(super) fn unreadable(request: &str, status: u16, why: &str) -> Self {
        Self {
            status,
            ..Self::unanswered(request, format!("reading the answer: {why}"))
        }
    }

    /// The API server answered with something else than success.
    pub(super) fn answered(request: &str, status: u16, header: Option<&str>, body: &[u8]) -> Self {
        let text = String::from_utf8_lossy(&body[..body.len().min(MOST_TEXT)])
            .trim_end()
            .to_string();
        let mut failure = Self {
            status,
            request: request.to_string(),
            text,
            retry_after: None,
        };
        if status == 429 {
            let asked = header
                .and_then(|seconds| seconds.trim().parse().ok())
                .filter(|seconds| *seconds > 0)
                .unwrap_or(failure.body().details.retry_after_seconds);
            failure.retry_after = Some(Duration::from_secs(asked.max(1)));
        }
        failure
    }

    fn body(&self) -> Status {
        serde_json::from_str(&self.text).unwrap_or_default()
    }

    /// The HTTP status, or 0 when no answer came.
    pub fn status(&self) -> u16 {
        self.status
    }

    pub fn not_found(&self) -> bool {
        self.status == 404
    }

    /// The object changed since it was read, or it exists already.
    pub fn conflict(&self) -> bool {
        self.status == 409
    }

    pub fn forbidden(&self) -> bool {
        self.status == 403
    }

    /// Whether the answer proves that a write changed nothing. After a timeout or a 5xx,
    /// the API server can have carried it out.
    pub fn refused(&self) -> bool {
        (400..500).contains(&self.status)
    }

    /// The namespace is being deleted.
    pub fn namespace_terminating(&self) -> bool {
        self.forbidden()
            && self
                .body()
                .details
                .causes
                .iter()
                .any(|cause| cause.reason == "NamespaceTerminating")
    }

    pub(super) fn retry_after(&self) -> Option<Duration> {
        self.retry_after
    }

    /// The API server's own words. They can quote what somebody typed.
    pub fn message(&self) -> String {
        match self.body().message {
            message if message.is_empty() => self.to_string(),
            message => message,
        }
    }

    /// The same failure with only the status in its text. The API server quotes the value
    /// that it refuses. That can be a name, and somebody can type a password by mistake.
    pub fn without_names(self) -> Self {
        if self.status < 400 {
            return self;
        }
        Self {
            text: String::new(),
            request: String::new(),
            ..self
        }
    }
}

/// The status as an HTTP answer names it, such as "404 Not Found".
pub(super) fn status_line(status: u16) -> String {
    let reason = http::StatusCode::from_u16(status)
        .ok()
        .and_then(|status| status.canonical_reason());
    format!("{status} {}", reason.unwrap_or_default())
}

impl fmt::Display for Failure {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        let status = status_line(self.status);
        match (self.status, self.request.is_empty()) {
            (0, _) => write!(f, "{}: {}", self.request, self.text),
            (_, true) => write!(f, "the API server answered {status}"),
            (404, _) => f.write_str("not found"),
            (409, _) => {
                f.write_str("conflict: the object changed since it was read, or it already exists")
            }
            _ if self.namespace_terminating() => {
                write!(f, "{}: the namespace is being deleted", self.request)
            }
            _ => write!(f, "{}: {status}: {}", self.request, self.text),
        }
    }
}

impl std::error::Error for Failure {}

/// An error with its causes, each one once. An answer that serde can't read has a text
/// without its values.
pub(super) fn causes(error: &(dyn std::error::Error + 'static)) -> String {
    let mut chain = std::iter::successors(Some(error), |error| error.source());
    if let Some(unreadable) = chain.find_map(|error| error.downcast_ref()) {
        return format!(
            "reading the answer: {}",
            decoding::without_values(unreadable)
        );
    }
    let mut text = error.to_string();
    let mut next = error.source();
    while let Some(cause) = next {
        let cause_text = cause.to_string();
        if !text.contains(&cause_text) {
            text = format!("{text}: {cause_text}");
        }
        next = cause.source();
    }
    text
}
