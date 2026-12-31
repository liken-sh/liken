//! The keys that write fields of the Recorder's clock and of a Sequencer. A new value is on the
//! screen at once, and until the watch shows what became of it. Each value is absolute, so a
//! write that arrives twice changes nothing the second time, and of two values only the last
//! one is sent.
//!
//! At most one request for each object is on its way. Whoever sends them does it beside the
//! loop, so a slow API server never holds up the space bar.

use std::collections::BTreeMap;

use serde::Serialize;
use serde::de::DeserializeOwned;
use serde_json::Value;

use crate::decoding::without_nulls;
use crate::effects::Fields;
use crate::time::{Span, Time};

/// How long a written value stays on the screen when the watch doesn't show it.
const WATCH_PATIENCE: Span = Span::seconds(5);

/// The writes of each object by its path.
#[derive(Clone, Debug, Default)]
pub struct SpecWrites(BTreeMap<String, SpecWrite>);

#[derive(Clone, Debug, Default)]
struct SpecWrite {
    uid: String,
    section: &'static str,
    /// The fields that no request has yet, and when they go out.
    waiting: Option<Fields>,
    due: Time,
    /// Everything that was sent since the watch last had all of it.
    sent: Option<Fields>,
    /// Only the fields that the last request changes.
    asked: Fields,
    is_sending: bool,
    /// The generation that the API server answered, and the end of the wait for the watch.
    written: i64,
    until: Time,
}

/// A change to send. The uid makes the API server refuse it when another object has the name by
/// now.
#[derive(Clone, Debug, PartialEq)]
pub struct SpecRequest {
    pub path: String,
    pub uid: String,
    /// The field of the spec that the fields are in, or empty for the spec itself.
    pub section: &'static str,
    pub fields: Fields,
}

impl SpecWrites {
    /// Takes new values for an object. They replace the ones that wait.
    pub fn add(&mut self, path: &str, uid: &str, section: &'static str, fields: Fields, due: Time) {
        let held = self.0.entry(path.to_owned()).or_default();
        if held.uid != uid {
            *held = SpecWrite {
                uid: uid.to_owned(),
                section,
                ..SpecWrite::default()
            };
        }
        held.section = section;
        held.waiting.get_or_insert_default().extend(fields);
        held.due = due;
    }

    /// Whether the watch doesn't show everything that the keys changed in an object.
    pub fn has(&self, path: &str) -> bool {
        self.0.contains_key(path)
    }

    /// Returns the values of an object with what the keys changed. `spec` is the section.
    pub fn with_keys<T: Clone + Serialize + DeserializeOwned>(
        &self,
        path: &str,
        uid: &str,
        spec: &T,
    ) -> T {
        let changed = || {
            let held = self.0.get(path).filter(|held| held.uid == uid)?;
            let Ok(Value::Object(mut fields)) = serde_json::to_value(spec) else {
                return None;
            };
            for (name, value) in held.sent.iter().chain(&held.waiting).flatten() {
                if value.is_null() {
                    fields.remove(name);
                } else {
                    fields.insert(name.clone(), value.clone());
                }
            }
            let mut spec = Value::Object(fields);
            without_nulls(&mut spec);
            serde_json::from_value(spec)
                .inspect_err(|why| debug_assert!(false, "a key wrote what no kind has: {why}"))
                .ok()
        };
        changed().unwrap_or_else(|| spec.clone())
    }

    /// Drops what the watch shows by now, and what is about an object that is gone.
    pub fn seen(&mut self, path: &str, uid: &str, generation: i64, now: Time) {
        let Some(held) = self.0.get_mut(path) else {
            return;
        };
        if held.uid != uid {
            self.0.remove(path);
            return;
        }
        let is_over = generation >= held.written || now >= held.until;
        if held.is_sending || held.sent.is_none() || !is_over {
            return;
        }
        held.sent = None;
        if held.waiting.is_none() {
            self.0.remove(path);
        }
    }

    /// Returns when a write has to go out, or nothing when none waits for a time.
    pub fn due(&self, now: Time) -> Option<Span> {
        let waits = |held: &&SpecWrite| held.waiting.is_some() && !held.is_sending;
        let left = |held: &SpecWrite| (held.due - now).max(Span::millis(1));
        self.0.values().filter(waits).map(left).min()
    }

    /// Returns what has to go out now. Each request needs an answer in [`Self::written`] or
    /// [`Self::failed`].
    pub fn take_due(&mut self, now: Time) -> Vec<SpecRequest> {
        let mut requests = Vec::new();
        for (path, held) in &mut self.0 {
            if held.is_sending || now < held.due {
                continue;
            }
            let Some(fields) = held.waiting.take() else {
                continue;
            };
            held.sent.get_or_insert_default().extend(fields.clone());
            (held.asked, held.is_sending, held.written) = (fields.clone(), true, 0);
            requests.push(SpecRequest {
                path: path.clone(),
                uid: held.uid.clone(),
                section: held.section,
                fields,
            });
        }
        requests
    }

    /// Takes the generation of an object after a request, and returns whether the request was
    /// still one of this object.
    pub fn written(&mut self, path: &str, generation: i64, now: Time) -> bool {
        let Some(held) = self.0.get_mut(path) else {
            return false;
        };
        (held.is_sending, held.written, held.until) = (false, generation, now + WATCH_PATIENCE);
        true
    }

    /// Takes the failure of a request, and returns the fields that nobody writes now. What the
    /// keys changed since the request is one of them, because somebody chose it for a state that
    /// isn't there.
    pub fn failed(&mut self, path: &str) -> Option<Fields> {
        let held = self.0.remove(path)?;
        let mut lost = held.asked;
        lost.extend(held.waiting.unwrap_or_default());
        Some(lost)
    }
}

#[cfg(test)]
mod tests {
    use recording::{Clock, Learn, Loop};
    use serde_json::json;

    use super::*;

    /// A patch has `null` for what it takes away, also deep inside of a value.
    #[test]
    fn a_loop_is_there_before_the_watch_shows_it() {
        let mut writes = SpecWrites::default();
        let chords =
            json!({"bars": null, "off": null, "learn": {"bar": 1, "length": 4, "heard": null}});
        let fields = Fields::from_iter([("loop".to_owned(), chords)]);
        writes.add("/practice", "u1", "clock", fields, Time::NEVER);
        let clock = writes.with_keys("/practice", "u1", &Clock::default());
        let learn = Learn {
            bar: 1,
            length: 4,
            ..Learn::default()
        };
        let wanted = Loop {
            learn: Some(learn),
            ..Loop::default()
        };
        assert_eq!(clock.chord_loop, Some(wanted));
    }
}
