// The JSON of a message, as Go's encoding/json reads and writes it: a field that
// is absent or null has its empty value, and a field that nobody knows is left
// alone.

use std::fmt;

use serde::de::DeserializeOwned;
use serde::{Deserialize, Deserializer, Serialize};

/// A message of the bus.
pub trait Message: Serialize + DeserializeOwned {
    /// Reads a payload that isn't empty. An empty one is a topic that somebody
    /// cleared, and the caller looks for it first.
    fn read(payload: &[u8]) -> Result<Self, Unreadable> {
        // serde also takes an array for a struct, with the fields in order.
        if payload.trim_ascii_start().first() != Some(&b'{') {
            return Err(Unreadable("it is no JSON object".into()));
        }
        serde_json::from_slice(payload).map_err(|error| Unreadable(error.to_string()))
    }

    fn payload(&self) -> Vec<u8> {
        serde_json::to_vec(self).unwrap_or_default()
    }
}

/// Why a payload is not the message that its topic carries.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Unreadable(pub String);

impl fmt::Display for Unreadable {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        self.0.fmt(f)
    }
}

impl std::error::Error for Unreadable {}

/// Reads null as the empty value. Go writes null for a list or a map that it
/// never made.
pub(crate) fn null_is_empty<'de, D, T>(from: D) -> Result<T, D::Error>
where
    D: Deserializer<'de>,
    T: Default + Deserialize<'de>,
{
    Ok(Option::<T>::deserialize(from)?.unwrap_or_default())
}

/// Leaves a field out of a message where the Go side leaves it out.
pub(crate) fn is_empty<T: Default + PartialEq>(value: &T) -> bool {
    *value == T::default()
}

#[cfg(test)]
mod tests {
    use serde_json::Value;

    use super::*;
    use crate::{
        Audience, LastStatus, Mark, OutsidePlay, PlaybackTopics, Recorded, Report, StoreReport,
        Topics, Totals,
    };

    // The messages as the Go operator writes them.
    fn shared() -> Value {
        serde_json::from_str(include_str!("../testdata/messages.json")).unwrap()
    }

    fn written_again<M: Message>(name: &str) {
        for message in shared()[name].as_array().unwrap() {
            let mut read = serde_json::to_value(M::read(message.to_string().as_bytes()).unwrap());
            // Go writes null for a list or a map that it never made.
            for (key, value) in message.as_object().unwrap() {
                if value.is_null() {
                    read.as_mut().unwrap()[key] = Value::Null;
                }
            }
            assert_eq!(read.unwrap(), *message, "{name}");
        }
    }

    #[test]
    fn each_message_of_the_go_side_is_the_same_after_a_read_and_a_write() {
        written_again::<Audience>("audience");
        written_again::<Report>("report");
        written_again::<LastStatus>("lastStatus");
        written_again::<Recorded>("recorded");
        written_again::<OutsidePlay>("outside");
        written_again::<Mark>("mark");
        written_again::<StoreReport>("storeReport");
        written_again::<Totals>("totals");
    }

    #[test]
    fn a_mark_writes_the_rows_that_the_go_side_writes() {
        let shared = shared();
        for (mark, rows) in shared["mark"]
            .as_array()
            .unwrap()
            .iter()
            .zip(shared["markRows"].as_array().unwrap())
        {
            let mark = Mark::read(mark.to_string().as_bytes()).unwrap();
            let written: Vec<_> = mark
                .works("press")
                .iter()
                .map(|work| (work.row.clone(), mark.play(work)))
                .collect();
            assert_eq!(written.len(), rows.as_object().unwrap().len());
            for (row, play) in written {
                let expected = OutsidePlay::read(rows[&row].to_string().as_bytes());
                assert_eq!(Ok(play), expected, "{row}");
            }
        }
    }

    #[test]
    fn each_topic_is_the_one_of_the_go_side() {
        let topics = Topics::new("liken/library", "den");
        let playback = PlaybackTopics::new("liken/media", "den");
        let written = serde_json::json!({
            "audience": topics.audience("film"),
            "outside": topics.outside("film"),
            "mark": topics.mark("film"),
            "markSent": topics.mark_sent("film"),
            "lastStatus": topics.last_status("film"),
            "recorded": topics.recorded("film"),
            "recommendation": topics.recommendation("film"),
            "forget": topics.forget("ada"),
            "forgotten": topics.forgotten("ada"),
            "availability": topics.availability(),
            "totals": topics.totals(),
            "store": topics.store(),
            "status": playback.status("film"),
        });
        assert_eq!(written, shared()["topics"]);
    }

    #[test]
    fn a_payload_of_another_form_is_unreadable() {
        for payload in [
            "",
            "online",
            "[]",
            "null",
            "{",
            r#"{"item":"1"}"#,
            r#"{"item":1.5}"#,
        ] {
            assert!(Report::read(payload.as_bytes()).is_err(), "{payload:?}");
        }
        assert!(Totals::read(b"{}").is_err());
        let error = Report::read(b"[]").unwrap_err();
        assert_eq!(error.to_string(), "it is no JSON object");
    }

    #[test]
    fn a_field_that_is_null_or_unknown_changes_nothing() {
        let report = Report::read(br#" {"item":null,"position":null,"buffered":3}"#).unwrap();
        assert_eq!(report, Report::default());
        assert_eq!(Report::read(&report.payload()), Ok(Report::default()));
    }
}
