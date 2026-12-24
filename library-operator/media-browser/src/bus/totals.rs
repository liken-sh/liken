// The totals of a store, as library-operator publishes them: how many rows
// each table of the main copy has. `library-operator`'s `copytotals.go`
// holds the same shape.

use serde_json::Value;

use crate::catalog::copy::{Rows, Store};

/// Where the totals of each store arrive. An empty topic is one the
/// operator did not name.
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct Topics {
    pub catalog: String,
    pub progress: String,
}

impl Topics {
    /// The store whose totals arrive on this topic.
    pub fn store(&self, topic: &str) -> Option<Store> {
        self.named()
            .find(|(named, _)| *named == topic)
            .map(|(_, store)| store)
    }

    /// Every topic the operator named, with its store.
    pub fn named(&self) -> impl Iterator<Item = (&str, Store)> {
        [
            (self.catalog.as_str(), Store::Catalog),
            (self.progress.as_str(), Store::Progress),
        ]
        .into_iter()
        .filter(|(topic, _)| !topic.is_empty())
    }
}

/// The totals the bytes carry. An empty payload is a cleared topic, which
/// says that no total is known. Bytes that are not this message are an
/// error, and the caller keeps the totals it has.
pub fn rows(payload: &[u8]) -> Result<Option<Rows>, String> {
    if payload.is_empty() {
        return Ok(None);
    }
    let message: Value = serde_json::from_slice(payload).map_err(|error| error.to_string())?;
    let tables = message
        .get("tables")
        .and_then(Value::as_object)
        .ok_or("the message has no tables")?;
    tables
        .iter()
        .map(|(table, rows)| {
            let rows = rows
                .as_u64()
                .ok_or_else(|| format!("the rows of {table} are not a count"))?;
            Ok((table.clone(), rows))
        })
        .collect::<Result<Rows, String>>()
        .map(Some)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_topic_the_operator_did_not_name_is_no_stores() {
        let topics = Topics {
            catalog: "totals/catalog".into(),
            progress: String::new(),
        };
        let cases = [
            ("totals/catalog", Some(Store::Catalog)),
            ("", None),
            ("x", None),
        ];
        for (topic, store) in cases {
            assert_eq!(topics.store(topic), store, "{topic:?}");
        }
        assert_eq!(topics.named().count(), 1);
    }

    #[test]
    fn the_message_carries_the_rows_of_each_table() {
        let payload = br#"{"tables":{"movies":12,"credits":0}}"#;
        let expected = Rows::from([("credits".into(), 0), ("movies".into(), 12)]);
        assert_eq!(rows(payload), Ok(Some(expected)));
        assert_eq!(rows(br#"{"tables":{}}"#), Ok(Some(Rows::new())));
    }

    #[test]
    fn a_cleared_topic_carries_no_totals() {
        assert_eq!(rows(b""), Ok(None));
    }

    #[test]
    fn bytes_of_another_shape_are_an_error() {
        let cases: [&[u8]; 5] = [
            b"online",
            b"[]",
            b"{}",
            br#"{"tables":[1]}"#,
            br#"{"tables":{"movies":-1}}"#,
        ];
        for payload in cases {
            assert!(rows(payload).is_err(), "{payload:?}");
        }
    }
}
