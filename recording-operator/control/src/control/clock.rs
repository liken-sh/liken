//! The clock of the room. The loop watches the Sequencers of the namespace, and listens to the
//! conductor for the bar.
//!
//! The watch is apart from the ones that the space bar needs. Without it only the rows of the
//! Sequencers are missing, for example in a cluster without `midi-operator`.

use std::sync::Arc;
use std::time::Duration;

use recording::{Conditions, MidiClock, Object, Recorder, Sequencer};
use serde::Deserialize;
use serde_json::{Value, json};
use tokio::time::Instant;

use super::session::follow;
use super::{Control, Outcome};
use crate::clock::drums::{LastBeat, RoomSound, for_nobody, synthesizer_sounds};
use crate::clock::{
    CLOCK_READY, ClockFacts, KindSeen, SpecRequest, SpecWrites, followers_of, in_order,
};
use crate::cluster::{Absent, Failure, Options, Seen, Selection, Watch};
use crate::effects::Fields;
use crate::encoding;
use crate::feeds::conductor::ConductorFeed;
use crate::pages::SOMEBODY_THERE;
use crate::recorder::OnScreen;
use crate::requests::{KEYS, NO_ANSWER, PRESS_TIME, complain, message_of};
use crate::room::hearing::LEVELS_CONTACT;
use crate::time::{Span, Time};

/// The wait until the next look at a kind that is missing or that the pod may not read. Nothing
/// tells it that a Role or a CRD is there now.
const AGAIN: Duration = Duration::from_secs(60);

/// The same in the first minute, because the access often comes a moment after the pod asks for
/// the first time.
const SOON: Duration = Duration::from_secs(3);

/// What of the clock the page needs.
#[derive(Default)]
pub(super) struct ClockSide {
    sequencers: Option<Late<Sequencer>>,
    clocks: Option<Late<MidiClock>>,
    /// The Sequencers as the watch showed them last.
    all: Vec<Arc<Sequencer>>,
    kind: KindSeen,
    feed: Option<ConductorFeed>,
    last_beat: LastBeat,
    /// When somebody took the start of the clock away.
    unwanted_at: Time,
    /// What the keys change of the clock and of the Sequencers.
    pub writes: SpecWrites,
}

/// The result of one request.
pub(super) struct Written {
    path: String,
    /// The generation that the API server answered.
    generation: Result<i64, Failure>,
}

/// The watch of a kind that can come after the pod, and so can the access to it, for example in
/// an upgrade. The watch is empty until then.
struct Late<T: Object> {
    watch: Watch<T>,
    /// The log has the refusal.
    is_told: bool,
}

impl<T: Object> Late<T> {
    /// Returns why the pod may not read the kind, but only the first time.
    fn new_refusal(&mut self) -> Option<Failure> {
        if let Some(refusal) = self.watch.refusal() {
            return (!std::mem::replace(&mut self.is_told, true)).then_some(refusal);
        }
        if self.watch.seen() != Seen::Unknown {
            self.is_told = false;
        }
        None
    }
}

impl ClockSide {
    /// Every Sequencer of the namespace.
    pub fn sequencers(&self) -> &[Arc<Sequencer>] {
        &self.all
    }
}

impl Control {
    fn watch_late<T: Object>(&self, selection: Selection) -> Late<T> {
        let options = Options {
            absent: Absent::MissingOrForbidden,
            recheck: AGAIN,
            recheck_at_first: SOON,
            ..Options::default()
        };
        let changed = self.wakes.tell_cluster();
        Late {
            watch: follow(&self.cluster, selection, options, &changed, &self.log),
            is_told: false,
        }
    }

    /// Starts and ends the watches and the connection.
    pub(super) fn look_clock(&mut self) {
        let now = self.now.now();
        let recorder = self.session.recorder.clone();
        let wanted = recorder
            .as_deref()
            .filter(|recorder| recorder.spec.sends_clock().is_some());
        if wanted.is_none() {
            self.clock.sequencers = None;
            (self.clock.all, self.clock.kind) = Default::default();
        } else if self.clock.sequencers.is_none() {
            self.clock.sequencers = Some(self.watch_late(Selection::namespace(&self.namespace)));
        }
        // A Sequencer can follow another clock than the one of the room. The access comes with
        // `spec.live`.
        if !wanted.is_some_and(|recorder| recorder.spec.shows().notes) {
            self.clock.clocks = None;
        } else if self.clock.clocks.is_none() {
            self.clock.clocks = Some(self.watch_late(Selection::everywhere()));
        }
        let held = &mut self.clock;
        if let Some(refusal) = held.clocks.as_mut().and_then(Late::new_refusal) {
            (self.log)(format!(
                "the page takes the Sequencers on another MidiClock for a person who plays, because the pod may not read the MidiClocks: {refusal}. It sees the access within 2m"
            ));
        }
        if let Some(late) = &mut held.sequencers {
            if let Some(refusal) = late.new_refusal() {
                (self.log)(format!(
                    "the page has no rows for the Sequencers, because the pod may not read them: {refusal}. It sees the access within 2m"
                ));
            }
            // What the watch showed last stays while it is behind, and while the pod may not
            // read them.
            let seen = late.watch.seen();
            if seen != Seen::Unknown && late.watch.refusal().is_none() {
                held.all = late.watch.objects();
                held.kind = if seen == Seen::There {
                    KindSeen::There
                } else {
                    KindSeen::Missing
                };
            }
        }
        let address = wanted.map_or("", |recorder| &recorder.status.conductor_address);
        if held
            .feed
            .as_ref()
            .is_some_and(|feed| feed.address != address)
        {
            held.feed = None;
        }
        if held.feed.is_none() && !address.is_empty() {
            held.feed = Some(ConductorFeed::start(
                self.programs.clone(),
                address.to_owned(),
                self.now.clone(),
                self.wakes.tell_programs(),
            ));
        }
        if let Some(recorder) = &recorder {
            let (path, metadata) = (self.recorder_path(), &recorder.metadata);
            let writes = &mut self.clock.writes;
            writes.seen(&path, &metadata.uid, metadata.generation, now);
        }
        for each in &self.clock.all {
            let path = Sequencer::path(&self.namespace, &each.metadata.name);
            let metadata = &each.metadata;
            let writes = &mut self.clock.writes;
            writes.seen(&path, &metadata.uid, metadata.generation, now);
        }
    }

    fn recorder_path(&self) -> String {
        Recorder::path(&self.namespace, &self.name)
    }

    /// Collects what the page knows about the clock.
    pub(super) fn clock_now(&mut self, now: Time) -> ClockFacts {
        let Some(recorder) = self.session.recorder.clone() else {
            return ClockFacts::default();
        };
        let Some(clock) = recorder.spec.sends_clock() else {
            return ClockFacts::default();
        };
        let path = self.recorder_path();
        let studio = self.session.studio();
        let held = &mut self.clock;
        let wanted = held.writes.with_keys(&path, &recorder.metadata.uid, clock);
        let conductor = held.feed.as_ref().map(ConductorFeed::take);
        let conductor = conductor.unwrap_or_default().at(now);
        let clocks = held.clocks.as_ref().map(|late| &late.watch);
        let clocks = clocks.filter(|watch| watch.seen() == Seen::There);
        let by_sequencers = RoomSound {
            studio,
            sequencers: &held.all,
            clock: &wanted.name,
            plays: held.last_beat.sounds(&conductor, now),
            clocks: &clocks.map(Watch::objects).unwrap_or_default(),
            is_untouched: &|instrument| self.live.is_untouched(instrument, now),
        }
        .by_sequencers();
        if !wanted.start_at.is_empty() {
            held.unwanted_at = Time::NEVER;
        } else if held.unwanted_at.is_never() {
            held.unwanted_at = now;
        }
        let sequencers = followers_of(&wanted.name, &self.namespace, &held.all);
        let mut sequencers = in_order(sequencers, &wanted.sequencers);
        for each in &mut sequencers {
            let path = Sequencer::path(&self.namespace, &each.metadata.name);
            if held.writes.has(&path) {
                let spec = held.writes.with_keys(&path, &each.metadata.uid, &each.spec);
                Arc::make_mut(each).spec = spec;
            }
        }
        let drums = for_nobody(studio, &sequencers, &by_sequencers);
        ClockFacts {
            ready: recorder
                .status
                .conditions
                .named(CLOCK_READY)
                .cloned()
                .unwrap_or_default(),
            status: recorder.status.clock.clone(),
            conductor: conductor.unwanted(held.unwanted_at, now),
            unwritten: held.writes.has(&path),
            sequencers,
            kind: held.kind,
            returns: synthesizer_sounds(studio),
            sounds: self.person_sounds(&drums, now),
            played_at: self.live.presence.played_at,
            by_sequencers,
            wanted: Some(wanted),
        }
    }

    /// Whether an input is loud that isn't one of the drums.
    fn person_sounds(&self, drums: &[String], now: Time) -> bool {
        let session = &self.session;
        if now - session.levels_at <= LEVELS_CONTACT {
            let levels = session.levels.iter();
            return is_somebody_loud(levels.map(|level| (&level.name, level.peak)), drums);
        }
        let live = &self.live;
        let names = live.view.inputs.keys();
        let levels =
            names.filter_map(|name| Some((name, live.meters.peak_of(&live.view, name, now)?)));
        is_somebody_loud(levels, drums)
    }

    /// Hands a change to the writer. The screen can be out of date while the API server is away,
    /// so a key then does nothing but say so.
    pub(super) fn write_clock(&mut self, fields: Fields, quiet: Span) {
        let now = self.now.now();
        let recorder = self.session.recorder.as_ref();
        let Some(recorder) = recorder.filter(|_| self.session.is_reachable) else {
            let facts = self.facts(now);
            self.pages.clock_unwritten(&facts, NO_ANSWER, &fields);
            return;
        };
        let (path, uid) = (self.recorder_path(), recorder.metadata.uid.clone());
        let writes = &mut self.clock.writes;
        writes.add(&path, &uid, "clock", fields, now + quiet);
    }

    pub(super) fn write_sequencer(&mut self, name: &str, uid: &str, fields: Fields) {
        let now = self.now.now();
        if !self.session.is_reachable {
            let facts = self.facts(now);
            self.pages.complain(&facts, NO_ANSWER);
            return;
        }
        let path = Sequencer::path(&self.namespace, name);
        self.clock.writes.add(&path, uid, "", fields, now);
    }

    /// Sends what is due.
    pub(super) fn send_writes(&mut self, now: Time) {
        for due in self.clock.writes.take_due(now) {
            let cluster = self.cluster.until(Instant::now() + PRESS_TIME);
            let log = self.log.clone();
            self.request(async move {
                let path = format!("{}?fieldManager={KEYS}", due.path);
                let body = ("application/merge-patch+json", patch_of(&due));
                let patched: Result<Patched, _> = cluster
                    .request(http::Method::PATCH, &path, Some(body))
                    .await;
                // The log doesn't say what somebody chose, because no key is logged.
                let patched = patched.inspect_err(|failure| {
                    let why = message_of(failure);
                    log(format!("changing the clock or a Sequencer: {why}"));
                });
                Outcome::Spec(Written {
                    path: due.path,
                    generation: patched.map(|patched| patched.metadata.generation),
                })
            });
        }
    }

    pub(super) fn receive_spec(&mut self, written: Written) {
        let now = self.now.now();
        let path = written.path;
        let is_clock = path == self.recorder_path();
        let failure = match written.generation {
            Ok(generation) => {
                if self.clock.writes.written(&path, generation, now) && is_clock {
                    self.pages.clock_written();
                }
                return;
            }
            Err(failure) => failure,
        };
        let Some(lost) = self.clock.writes.failed(&path) else {
            return;
        };
        let facts = self.facts(now);
        let why = complain(&failure);
        if is_clock {
            self.pages.clock_unwritten(&facts, &why, &lost);
        } else {
            self.pages.complain(&facts, why);
        }
    }
}

/// The answer to a patch.
#[derive(Deserialize)]
struct Patched {
    metadata: recording::Metadata,
}

/// The uid makes the API server refuse the patch when another object has the name by now.
fn patch_of(due: &SpecRequest) -> Vec<u8> {
    let mut spec = Value::Object(due.fields.clone());
    if !due.section.is_empty() {
        spec = json!({ due.section: spec });
    }
    let patch = json!({"metadata": {"uid": due.uid}, "spec": spec});
    // A JSON value always has a text.
    encoding::to_vec(&patch).unwrap_or_default()
}

/// Whether one of the inputs is loud that isn't one of the drums. While nobody knows the levels,
/// a person can be playing.
fn is_somebody_loud<'a>(levels: impl Iterator<Item = (&'a String, f64)>, drums: &[String]) -> bool {
    let mut levels = levels.peekable();
    levels.peek().is_none()
        || levels.any(|(name, peak)| peak >= SOMEBODY_THERE && !drums.contains(name))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn who_makes_a_sound() {
        let (overhead, vocal) = ("overhead".to_owned(), "vocal".to_owned());
        let loud = [(&overhead, -12.0), (&vocal, -70.0)];
        for (name, levels, drums, want) in [
            ("certainly the drums", &loud[..], "overhead", false),
            ("perhaps the drums", &loud, "", true),
            ("another input", &loud, "vocal", true),
            ("nobody", &loud[1..], "", false),
            ("nobody knows", &[], "", true),
        ] {
            let levels = levels.iter().copied();
            assert_eq!(is_somebody_loud(levels, &[drums.into()]), want, "{name}");
        }
    }
}
