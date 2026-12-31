//! The letters that take a part of a song out and bring it back. A letter changes
//! `playAlong.without` of the Recorder, and everything else follows from there: the splitter
//! gets the new list, and the screen shows it. So a letter and kubectl do the same.
//!
//! The space bar comes first. The queue of the keys drops a letter when too many wait, and the
//! requests run beside the loop.

use std::collections::BTreeMap;

use recording::Recorder;
use serde_json::json;
use tokio::time::Instant;

use super::{Control, Outcome};
use crate::keys::{LETTERS, NAMES};
use crate::live_view::MAIN_KEYS;
use crate::recorder::OnScreen;
use crate::requests::{KEYS, PRESS_TIME, message_of};

/// The parts that are out in one version of a Recorder.
#[derive(Clone, Debug, Default)]
pub(super) struct Choice {
    uid: String,
    generation: i64,
    without: Vec<String>,
}

impl Choice {
    fn of(recorder: &Recorder) -> Self {
        let play = recorder.spec.plays_along();
        Self {
            uid: recorder.metadata.uid.clone(),
            generation: recorder.metadata.generation,
            without: play.map(|play| play.without.clone()).unwrap_or_default(),
        }
    }

    /// Returns the parts that are out after a press for each of the names.
    fn flipped(&self, names: Vec<String>) -> Vec<String> {
        let mut out = self.without.clone();
        for name in names {
            let before = out.len();
            out.retain(|held| *held != name);
            if out.len() == before {
                out.push(name);
            }
        }
        out
    }
}

/// The presses that the watch doesn't show yet.
#[derive(Default)]
pub(super) struct PartKeys {
    /// The part of each press that no request has yet. One request runs at a time, so that they
    /// arrive in order.
    waiting: Vec<String>,
    is_sending: bool,
    /// What the API server answered last. It's newer than the watch for a moment.
    written: Choice,
}

/// Returns the key of a part. The model chooses the letters, and a key of the live view keeps
/// its meaning.
fn code_of(letter: &str) -> Option<u16> {
    let mut codes = LETTERS.iter();
    let (_, code) = codes.find(|(known, _)| letter.chars().eq([*known]))?;
    let name = NAMES.iter().find(|(known, _)| known == code);
    let is_taken = name.is_some_and(|(_, name)| MAIN_KEYS.contains(name));
    (!is_taken).then_some(*code)
}

impl Control {
    /// Takes a part out or brings it back.
    pub(super) fn flip_part(&mut self, name: String) {
        // The screen can be out of date otherwise.
        if self.session.is_reachable {
            self.parts.waiting.push(name);
            self.send_parts();
        }
    }

    /// Returns the part of each letter while there is one that can be taken out. While people
    /// hear the phone itself, there is none.
    pub(super) fn parts_by_key(&self) -> BTreeMap<u16, String> {
        let mut names = BTreeMap::new();
        let said = self.splitter.take().state;
        for part in said
            .iter()
            .filter(|said| said.state != "direct")
            .flat_map(|said| &said.parts)
        {
            if let Some(code) = code_of(&part.key) {
                names.entry(code).or_insert_with(|| part.name.clone());
            }
        }
        names
    }

    /// Sends the presses that wait, unless a request runs.
    fn send_parts(&mut self) {
        let keys = &mut self.parts;
        if keys.is_sending || keys.waiting.is_empty() {
            return;
        }
        let waiting = std::mem::take(&mut keys.waiting);
        let Some(recorder) = &self.session.recorder else {
            return;
        };
        let mut base = Choice::of(recorder);
        if keys.written.uid == base.uid && keys.written.generation > base.generation {
            base = keys.written.clone();
        }
        keys.is_sending = true;
        // The uid makes the API server refuse the patch when another Recorder has the name by
        // now.
        let patch = json!({
            "metadata": {"uid": base.uid},
            "spec": {"playAlong": {"without": base.flipped(waiting)}},
        });
        let cluster = self.cluster.until(Instant::now() + PRESS_TIME);
        let (namespace, name) = (self.namespace.clone(), self.name.clone());
        let log = self.log.clone();
        self.request(async move {
            let written = cluster
                .patch::<Recorder>(&namespace, &name, &patch, KEYS)
                .await;
            // The log doesn't say which part it was, because no key is logged.
            let written = written.inspect_err(|failure| {
                let why = message_of(failure);
                log(format!(
                    "changing the parts of the song that are out: {why}"
                ));
            });
            Outcome::Parts(written.ok().as_ref().map(Choice::of))
        });
    }

    /// Takes the result of a request, and sends what waited for it.
    pub(super) fn receive_parts(&mut self, written: Option<Choice>) {
        self.parts.is_sending = false;
        let Some(written) = written else {
            // The presses after it were made for a list that isn't there. A press acts now or
            // not at all.
            self.parts.waiting.clear();
            return;
        };
        self.parts.written = written;
        self.send_parts();
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::keys::name_of;

    #[test]
    fn a_part_never_takes_a_key_of_the_live_view() {
        assert_eq!(code_of("m"), None);
        assert_eq!(code_of("b").map(name_of), Some("b"));
    }
}
