//! Why a call failed.

use std::fmt;
use std::io;

use crate::durable::WriteAgain;

/// A failure, and what the client was doing. Its text names stores and tables,
/// and never a key or a value of a row, because those can be private and
/// errors go to the log.
#[derive(Debug)]
pub struct Error {
    doing: String,
    cause: Cause,
}

/// What a program can tell apart.
#[derive(Debug)]
pub enum Cause {
    /// SQLite refused a statement or the file.
    Database(rusqlite::Error),
    /// The socket cannot work, for example because its path is too long.
    Io(io::Error),
    /// The agent sent a line that this client cannot read.
    Line(String),
    /// The agent refused the request. The reference page of notify.sock lists
    /// the reasons.
    Refused { reason: String, message: String },
    /// Rows of a write may not stay as they were written.
    WriteAgain(WriteAgain),
    /// No answer came in time. The text says why there is no connection, if
    /// there is none.
    Ended(Ended, Option<String>),
    /// A failure of the program's own, from [`Error::other`].
    Other(Box<dyn std::error::Error + Send + Sync>),
}

/// Why a wait gave up. The edits of a write are in this copy then, and the
/// agent goes on sending them, so do not write them again.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Ended {
    Stopped,
    Deadline,
}

impl Error {
    /// A failure of the program inside a transaction. It ends the transaction
    /// and leaves nothing of it in the file.
    pub fn other(cause: impl Into<Box<dyn std::error::Error + Send + Sync>>) -> Self {
        Cause::Other(cause.into()).into()
    }

    pub fn cause(&self) -> &Cause {
        &self.cause
    }

    /// The rows to write again, when that is what the call asks for.
    pub fn write_again(&self) -> Option<&WriteAgain> {
        match &self.cause {
            Cause::WriteAgain(again) => Some(again),
            _ => None,
        }
    }

    /// Why the wait gave up, when it did.
    pub fn ended(&self) -> Option<Ended> {
        match &self.cause {
            Cause::Ended(ended, _) => Some(*ended),
            _ => None,
        }
    }

    /// The same failure with what the caller was doing in front of it.
    pub(crate) fn during(mut self, doing: &str) -> Self {
        self.doing = match self.doing.as_str() {
            "" => doing.to_owned(),
            held => format!("{doing}: {held}"),
        };
        self
    }
}

impl fmt::Display for Error {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        if !self.doing.is_empty() {
            write!(f, "{}: ", self.doing)?;
        }
        write!(f, "{}", self.cause)
    }
}

impl fmt::Display for Cause {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            Cause::Database(error) => write!(f, "{error}"),
            Cause::Io(error) => write!(f, "{error}"),
            Cause::Line(problem) => write!(f, "{problem}"),
            Cause::Refused { reason, message } => {
                write!(f, "the agent answered {reason}: {message}")
            }
            Cause::WriteAgain(again) => write!(f, "{again}"),
            Cause::Ended(ended, None) => write!(f, "{ended}"),
            Cause::Ended(ended, Some(away)) => write!(f, "{ended}, and the agent was away: {away}"),
            Cause::Other(error) => write!(f, "{error}"),
        }
    }
}

impl fmt::Display for Ended {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.write_str(match self {
            Ended::Stopped => "the program stops",
            Ended::Deadline => "no answer came in time",
        })
    }
}

impl std::error::Error for Error {
    fn source(&self) -> Option<&(dyn std::error::Error + 'static)> {
        match &self.cause {
            Cause::Database(error) => Some(error),
            Cause::Io(error) => Some(error),
            Cause::Other(error) => Some(&**error),
            _ => None,
        }
    }
}

impl From<Cause> for Error {
    fn from(cause: Cause) -> Self {
        Self {
            doing: String::new(),
            cause,
        }
    }
}

impl From<rusqlite::Error> for Error {
    fn from(error: rusqlite::Error) -> Self {
        Cause::Database(error).into()
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::error::Error as _;

    #[test]
    fn the_text_says_what_failed_and_why() {
        let refused = || {
            Error::from(Cause::Refused {
                reason: "SiteChanged".into(),
                message: "the copy has another site".into(),
            })
        };
        let cases = [
            (
                refused(),
                "the agent answered SiteChanged: the copy has another site",
            ),
            (
                Error::other("no such film")
                    .during("adding a film")
                    .during("writing to the catalog"),
                "writing to the catalog: adding a film: no such film",
            ),
            (
                Cause::Ended(Ended::Deadline, None).into(),
                "no answer came in time",
            ),
            (
                Cause::Ended(Ended::Stopped, Some("connection refused".into())).into(),
                "the program stops, and the agent was away: connection refused",
            ),
            (Cause::Io(io::Error::other("too long")).into(), "too long"),
        ];
        for (error, text) in cases {
            assert_eq!(error.to_string(), text);
        }
        assert!(refused().source().is_none());
        assert!(refused().write_again().is_none());
        assert!(refused().ended().is_none());
    }

    #[test]
    fn a_failure_keeps_its_source() {
        let cases = [
            Error::other("own"),
            Error::from(rusqlite::Error::InvalidQuery),
            Cause::Io(io::Error::other("too long")).into(),
        ];
        for error in cases {
            assert_eq!(error.source().unwrap().to_string(), error.to_string());
        }
    }
}
