//! The key table of a `Remote`: what the program publishes for each control of the
//! controller. The operator compiles it from the `Remote`'s `Keymap` and publishes it
//! on the topic `keys`.

use std::time::Duration;

use evdev::{Kind, Record};
use serde::Deserialize;

/// The key that makes the program publish nothing for a control.
pub const NONE: &str = "none";

/// The longest time of a repeat that the program takes from the bus. A longer one is
/// this one.
const LONGEST: i64 = 60_000;

/// The rows that every table starts from, so a controller works before the table of
/// the operator arrives. The operator has the same rows, in basekeys.go, and a test
/// there compares them with this file.
const BASE: &[u8] = include_bytes!("base.json");

/// One row: a control, by what the kernel reports for it, and the key to publish.
#[derive(Debug, Clone, Default, PartialEq, Eq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Row {
    #[serde(rename = "type")]
    kind: u16,
    code: u16,
    value: i32,
    pub key: String,
    /// In milliseconds.
    repeat_delay: i64,
    repeat_interval: i64,
}

impl Row {
    /// How long somebody holds the control before the time of the first repeat counts,
    /// and the time between two repeats. A row with no interval has no repeat, because
    /// the kernel repeats the keys of a keyboard itself.
    pub fn repeat(&self) -> Option<(Duration, Duration)> {
        let time = |millis: i64| {
            let millis = u64::try_from(millis.min(LONGEST)).unwrap_or_default();
            Duration::from_millis(millis)
        };
        let every = time(self.repeat_interval);
        (!every.is_zero()).then(|| (time(self.repeat_delay), every))
    }
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Table(Vec<Row>);

impl Table {
    pub fn base() -> Self {
        Self::read(BASE).unwrap_or(Self(Vec::new()))
    }

    /// Reads the JSON of the topic `keys`.
    pub fn read(payload: &[u8]) -> Result<Self, serde_json::Error> {
        let rows: Option<Vec<Row>> = serde_json::from_slice(payload)?;
        let mut rows = rows.unwrap_or_default();
        for row in &mut rows {
            row.repeat_delay = row.repeat_delay.min(LONGEST);
            row.repeat_interval = row.repeat_interval.min(LONGEST);
        }
        Ok(Self(rows))
    }

    pub fn len(&self) -> usize {
        self.0.len()
    }

    /// The row of an event. The press, the repeat, and the release of a key have the same
    /// row. Each direction of a hat has its own.
    pub fn row(&self, event: &Record) -> Option<&Row> {
        let value = match event.kind {
            kind if kind == Kind::Keys.number() => 1,
            _ => event.value,
        };
        let control = (event.kind, event.code, value);
        let mut rows = self.0.iter();
        rows.find(|row| (row.kind, row.code, row.value) == control)
    }
}
