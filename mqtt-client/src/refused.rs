//! Why the client did not take a message, and why a record did not arrive.

use std::fmt;

/// Why a call of [`crate::Client`] did nothing.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum Refused {
    /// There is no session, and an event is never sent in a later one.
    Offline,
    /// The list of records that wait for the broker is full, or the broker
    /// does not read what the client sends and too many events wait.
    Full,
    /// The connection ended, or [`crate::Client::close`] was called.
    Closed,
    /// MQTT does not allow this topic or filter.
    Topic(String),
    /// The topic and the payload are together longer than one packet of
    /// this client can be.
    TooLarge { bytes: usize },
    /// The client already subscribes to this topic, so its retained message
    /// arrives in [`crate::Events`].
    Subscribed(String),
    /// The broker refused the subscription.
    Denied(String),
}

impl fmt::Display for Refused {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            Self::Offline => write!(f, "the client has no session with the broker"),
            Self::Full => write!(f, "too many messages wait for the broker"),
            Self::Closed => write!(f, "the connection to the broker is closed"),
            Self::Topic(topic) => write!(f, "MQTT does not allow the topic or filter {topic:?}"),
            Self::TooLarge { bytes } => write!(
                f,
                "the topic and the payload are {bytes} bytes, and this client sends at most {}",
                crate::MAX_MESSAGE
            ),
            Self::Subscribed(topic) => write!(
                f,
                "the client subscribes to {topic:?}, so its retained message arrives with the other messages"
            ),
            Self::Denied(topic) => write!(f, "the broker refused the subscription to {topic:?}"),
        }
    }
}

impl std::error::Error for Refused {}

/// The connection ended before the broker acknowledged this many records.
/// The broker can have some of them, because an acknowledgement can be lost
/// with the connection.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct Undelivered {
    pub records: usize,
}

impl fmt::Display for Undelivered {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        write!(
            f,
            "the connection to the broker ended with {} records that the broker did not acknowledge",
            self.records
        )
    }
}

impl std::error::Error for Undelivered {}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_refusal_names_what_it_refused() {
        let cases = [
            (
                Refused::Offline,
                "the client has no session with the broker",
            ),
            (Refused::Full, "too many messages wait for the broker"),
            (Refused::Closed, "the connection to the broker is closed"),
            (
                Refused::Topic("den/+".into()),
                r#"MQTT does not allow the topic or filter "den/+""#,
            ),
            (
                Refused::TooLarge { bytes: 2_000_000 },
                "the topic and the payload are 2000000 bytes, and this client sends at most 1048576",
            ),
            (
                Refused::Subscribed("den/keys".into()),
                r#"the client subscribes to "den/keys", so its retained message arrives with the other messages"#,
            ),
            (
                Refused::Denied("den/work".into()),
                r#"the broker refused the subscription to "den/work""#,
            ),
        ];
        for (refused, want) in cases {
            assert_eq!(refused.to_string(), want);
        }
    }

    #[test]
    fn an_undelivered_record_is_counted() {
        assert_eq!(
            Undelivered { records: 2 }.to_string(),
            "the connection to the broker ended with 2 records that the broker did not acknowledge"
        );
    }
}
