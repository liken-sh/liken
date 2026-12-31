//! The edits of one Song that are on their way.

use std::collections::VecDeque;
use std::sync::Arc;

use recording::{Song, SongSpec};
use serde_json::{Map, Value};

use crate::songs::SongEdit;
use crate::time::Time;

/// A key's change of one Song.
pub(super) struct Edit {
    pub id: i64,
    /// Is empty when nobody knows it yet.
    pub uid: String,
    /// Is missing for the edit that creates the Song.
    pub change: Option<Arc<[SongEdit]>>,
    /// When the edit is of no use any more. A take has no such time and is sent until it
    /// lands. The take's sound is saved, and only its place would be lost.
    pub until: Option<Time>,
    /// The fields of the spec that the last request changed. There are none before the first
    /// one.
    pub sent: Option<Fields>,
    /// One of the requests had no answer, so the API server can have carried it out.
    pub is_unsure: bool,
}

impl Edit {
    pub fn is_late(&self, now: Time) -> bool {
        self.until.is_some_and(|until| now >= until)
    }

    /// Whether a spec has all of the fields as they were sent.
    fn is_in(&self, spec: &SongSpec) -> bool {
        self.sent.as_ref().is_some_and(|sent| holds(spec, sent))
    }
}

/// What `control` knows about a Song beside the watch.
#[derive(Default)]
pub(super) struct Held {
    pub edits: VecDeque<Edit>,
    pub is_sending: bool,
    /// The Song of an edit that creates it.
    pub created: Option<Arc<Song>>,
    /// The last answer of the API server, until the watch has it.
    pub written: Option<Arc<Song>>,
    /// Why the edit of a take isn't in the Song yet.
    pub trouble: String,
}

impl Held {
    /// Whether the first edit is sent until it lands. The one that creates a Song is, when a
    /// take waits for that Song.
    pub fn stays(&self) -> bool {
        let Some(first) = self.edits.front() else {
            return false;
        };
        let has_take = || self.edits.iter().any(|edit| edit.until.is_none());
        first.until.is_none() || first.change.is_none() && has_take()
    }

    pub fn is_done(&self) -> bool {
        !self.is_sending && self.edits.is_empty() && self.written.is_none()
    }

    /// Returns a Song with every edit that is on its way.
    pub fn over(&self, base: &Arc<Song>) -> Arc<Song> {
        let mut next = Arc::clone(base);
        for edit in &self.edits {
            // The watch can have the edit before its request has an answer.
            if let Some(change) = edit.change.as_ref().filter(|_| !edit.is_in(&base.spec)) {
                let spec = &mut Arc::make_mut(&mut next).spec;
                change.iter().for_each(|edit| edit.apply(spec));
            }
        }
        next
    }
}

/// Fields of a spec as JSON. `null` is a field that isn't there.
pub(super) type Fields = Map<String, Value>;

fn fields_of(spec: &SongSpec) -> Fields {
    match serde_json::to_value(spec) {
        Ok(Value::Object(fields)) => fields,
        _ => Fields::new(),
    }
}

/// Whether a spec has these fields.
pub(super) fn holds(spec: &SongSpec, wanted: &Fields) -> bool {
    let held = fields_of(spec);
    wanted
        .iter()
        .all(|(name, value)| held.get(name).unwrap_or(&Value::Null) == value)
}

/// Returns the fields that a change makes different.
pub(super) fn changes_of(change: &[SongEdit], spec: &SongSpec) -> Fields {
    let mut next = spec.clone();
    change.iter().for_each(|edit| edit.apply(&mut next));
    let (before, mut after) = (fields_of(spec), fields_of(&next));
    for name in before.keys() {
        after.entry(name.clone()).or_insert(Value::Null);
    }
    after.retain(|name, value| before.get(name) != Some(value));
    after
}
