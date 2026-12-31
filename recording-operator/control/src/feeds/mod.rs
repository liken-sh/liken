//! The connections of control to the programs that it listens to, one file for each.
//!
//! The loop of control only ever takes what a program said last, and says what it wants.
//! So nothing that happens on a network can delay a press. A feed ends when it is
//! dropped, and nothing waits for that.
//!
//! Every feed calls `Tell` when there is something to take.

pub mod chords;
pub mod conductor;
pub mod http;
pub mod lines;
pub mod listener;
pub mod meters;
pub mod player;
pub mod recorder;
pub mod sounds;
pub mod splitter;
pub mod tuner;
pub mod waves;

use std::sync::{Arc, Mutex, MutexGuard, PoisonError};

use crate::decoding;
use serde::de::DeserializeOwned;
use serde_json::{Map, Value};

/// Wakes the loop of control. It returns at once.
pub type Tell = Arc<dyn Fn() + Send + Sync>;

/// Writes a line to the log.
pub type Log = Arc<dyn Fn(String) + Send + Sync>;

/// Locks what a feed and the loop share. Nobody holds it for longer than a few
/// assignments.
fn lock<T>(shared: &Mutex<T>) -> MutexGuard<'_, T> {
    shared.lock().unwrap_or_else(PoisonError::into_inner)
}

/// Reads a line. A program can leave a field out or send `null`, and both mean the same. A
/// line that is only `null` has no field.
fn read<T: DeserializeOwned>(line: &[u8]) -> Result<T, String> {
    let value = serde_json::from_str(&String::from_utf8_lossy(line));
    typed(value.map_err(|error| error.to_string())?)
}

/// Reads the first value of a body, whatever comes after it.
pub(crate) fn read_first<T: DeserializeOwned>(body: &[u8]) -> Result<T, String> {
    let body = String::from_utf8_lossy(body);
    let first = serde_json::Deserializer::from_str(&body).into_iter().next();
    let value = first.ok_or("there is no value")?;
    typed(value.map_err(|error| error.to_string())?)
}

fn typed<T: DeserializeOwned>(mut value: Value) -> Result<T, String> {
    if value.is_null() {
        value = Value::Object(Map::new());
    }
    if !value.is_object() {
        // serde would take a list for the fields in their order.
        return Err("the value isn't an object".to_owned());
    }
    decoding::without_nulls(&mut value);
    decoding::from_value(value)
}
