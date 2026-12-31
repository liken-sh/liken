//! The session on the screen: what the watches show of it, what its recorder says, and the
//! space bar.

use std::sync::Arc;
use std::sync::atomic::Ordering;

use recording::{Recorder, Recording, Studio};

use super::{Control, Outcome, is_same};
use crate::cluster::{Absent, Cluster, Options, Seen, Selection, Watch};
use crate::facts::Level;
use crate::feeds::recorder::RecorderFeed;
use crate::feeds::{Log, Tell};
use crate::room::hearing::Hearing;
use crate::room::loudness::Loudness;
use crate::room::picture::Moment;
use crate::room::press::{Answer, BOUNCE, COMPLAINT_TIME, Press, Presser};
use crate::room::sight::{Objects, Sight, see};
use crate::time::Time;

pub(super) struct Session {
    recorders: Watch<Recorder>,
    recordings: Watch<Recording>,
    studios: Watch<Studio>,
    presser: Presser,

    /// What the watches showed last, and the same as values.
    versions: Versions,
    pub objects: Objects,
    pub sight: Sight,
    /// Shared copies of what the sight has.
    pub recorder: Option<Arc<Recorder>>,
    pub shown: Option<Arc<Recording>>,
    /// The watches have the present state of the API server.
    pub is_reachable: bool,

    feed: Option<RecorderFeed>,
    pub heard: Hearing,
    pub loudness: Loudness,
    /// The last levels of the recorder, and when they came.
    pub levels: Vec<Level>,
    pub levels_at: Time,

    /// The uid of the shown session and whether it's active, and since when.
    about: Option<(String, bool)>,
    since: Time,
    /// Its last known length and gaps.
    seconds: f64,
    gaps: i64,

    pub pressed: Option<Press>,
    last_press: Time,
    complaint: String,
    complaint_until: Time,
    cant_start: bool,
}

#[derive(Default)]
struct Versions {
    recorders: Vec<Arc<Recorder>>,
    recordings: Vec<Arc<Recording>>,
    studios: Vec<Arc<Studio>>,
}

fn copies<T: Clone>(of: &[Arc<T>]) -> Vec<T> {
    of.iter().map(|each| T::clone(each)).collect()
}

impl Session {
    /// A press must not act on a watch that has fallen behind, so a watch that fails is not
    /// ready until it works again.
    pub fn start(
        cluster: &Cluster,
        (namespace, name): (&str, &str),
        changed: &Tell,
        log: &Log,
    ) -> Self {
        Self {
            recorders: watch(cluster, namespace, Absent::Never, changed, log),
            recordings: watch(cluster, namespace, Absent::Never, changed, log),
            studios: watch(cluster, namespace, Absent::Missing, changed, log),
            presser: Presser::new(cluster.clone(), namespace, name, Arc::clone(log)),
            versions: Versions::default(),
            objects: Objects::default(),
            sight: Sight::default(),
            recorder: None,
            shown: None,
            is_reachable: false,
            feed: None,
            heard: Hearing::default(),
            loudness: Loudness::default(),
            levels: Vec::new(),
            levels_at: Time::NEVER,
            about: None,
            since: Time::NEVER,
            seconds: 0.0,
            gaps: 0,
            pressed: None,
            last_press: Time::NEVER,
            complaint: String::new(),
            complaint_until: Time::NEVER,
            cant_start: false,
        }
    }

    /// Returns the Studio of the Recorder.
    pub fn studio(&self) -> Option<&Studio> {
        self.objects.studio_of(self.recorder.as_deref())
    }

    pub fn presser(&self) -> &Presser {
        &self.presser
    }

    /// Every Recording of the namespace.
    pub fn recordings(&self) -> &[Arc<Recording>] {
        &self.versions.recordings
    }

    /// Whether the result of a press is still to come.
    pub fn is_pressing(&self, now: Time) -> bool {
        self.pressed.as_ref().is_some_and(|press| press.waits(now))
    }

    /// Forgets a complaint after its time.
    pub fn forget_complaint(&mut self, now: Time) {
        if now > self.complaint_until {
            self.complaint.clear();
            self.cant_start = false;
        }
    }

    /// Notes the levels that arrived since the last look, by the names of their tracks.
    fn keep_levels(&mut self, came: &Loudness) {
        let snapshot = self
            .shown
            .as_ref()
            .and_then(|shown| shown.status.snapshot.as_ref());
        let peaks = came.peaks();
        let Some(tracks) = snapshot.map(|taken| &taken.tracks) else {
            return;
        };
        if peaks.is_empty() || peaks.len() != tracks.len() {
            return;
        }
        self.levels_at = self.heard.peaks_at;
        let level = |(track, peak): (&recording::Track, &f64)| Level {
            name: track.name.clone(),
            peak: *peak,
        };
        self.levels = tracks.iter().zip(peaks).map(level).collect();
    }
}

/// Watches a kind of a namespace that decides about writes.
pub(super) fn watch<T: recording::Object>(
    cluster: &Cluster,
    namespace: &str,
    absent: Absent,
    changed: &Tell,
    log: &Log,
) -> Watch<T> {
    let options = Options {
        absent,
        ..Options::default()
    };
    let selection = Selection::namespace(namespace);
    follow(cluster, selection, options, changed, log)
}

pub(super) fn follow<T: recording::Object>(
    cluster: &Cluster,
    selection: Selection,
    options: Options,
    changed: &Tell,
    log: &Log,
) -> Watch<T> {
    let (changed, log) = (Arc::clone(changed), Arc::clone(log));
    let changed = move || changed();
    Watch::start(cluster, selection, options, changed, move |line| log(line))
}

impl Control {
    /// Reads the watches of the session. While one of them is behind, the last sight stays, so
    /// that a session doesn't vanish from the screen.
    pub(super) fn look_at_session(&mut self) {
        let held = &mut self.session;
        held.is_reachable =
            held.recorders.synced() && held.recordings.synced() && held.studios.synced();
        if !held.is_reachable {
            return;
        }
        let now = Versions {
            recorders: held.recorders.objects(),
            recordings: held.recordings.objects(),
            studios: held.studios.objects(),
        };
        let studio_kind_missing = held.studios.seen() == Seen::Missing;
        let before = &held.versions;
        if !is_same(&before.recorders, &now.recorders)
            || !is_same(&before.recordings, &now.recordings)
            || !is_same(&before.studios, &now.studios)
            || studio_kind_missing != held.objects.studio_kind_missing
            || held.sight.recorder.is_none()
        {
            held.objects = Objects {
                recorders: copies(&now.recorders),
                recordings: copies(&now.recordings),
                studios: copies(&now.studios),
                studio_kind_missing,
            };
            held.versions = now;
            held.sight = see(&self.namespace, &self.name, &held.objects);
            held.recorder = held.sight.recorder.clone().map(Arc::new);
            held.shown = held.sight.shown.clone().map(Arc::new);
        }
        if held.cant_start && !held.sight.blocked.is_empty() {
            // The watch shows the cause now, and it also shows its end.
            held.complaint.clear();
            held.cant_start = false;
        }
    }

    /// Follows the recorder of the shown session.
    pub(super) fn follow_recorder(&mut self) {
        let now = self.now.now();
        let held = &mut self.session;
        let (mut about, mut address, mut tracks) = (None, "", 0);
        if let Some(shown) = &held.shown {
            about = Some((shown.metadata.uid.clone(), shown.active()));
            address = &shown.status.recorder_address;
            if let Some(taken) = &shown.status.snapshot {
                tracks = taken.tracks.len();
            }
        }
        let uid = |about: &Option<(String, bool)>| about.as_ref().map(|(uid, _)| uid.clone());
        if uid(&about) != uid(&held.about) {
            (held.seconds, held.gaps) = (0.0, 0);
        }
        if about != held.about {
            (held.about, held.since) = (about, now);
        }
        let gaps = held.shown.as_ref().and_then(|shown| shown.status.gaps);
        held.gaps = held.gaps.max(gaps.unwrap_or_default());
        if held
            .feed
            .as_ref()
            .is_some_and(|feed| feed.address != address)
        {
            held.feed = None;
            held.loudness = Loudness::default();
            (held.levels, held.levels_at) = (Vec::new(), Time::NEVER);
        }
        if held.feed.is_none() && !address.is_empty() {
            held.feed = Some(RecorderFeed::start(
                self.programs.clone(),
                address.to_owned(),
                tracks,
                self.now.clone(),
                self.wakes.tell_programs(),
            ));
        }
        self.hear_recorder();
    }

    /// Takes what the recorder said last.
    pub(super) fn hear_recorder(&mut self) {
        let held = &mut self.session;
        if let Some(feed) = &held.feed {
            let came;
            (held.heard, came) = feed.take();
            held.loudness.add(&came);
            held.keep_levels(&came);
            held.heard.measure(&held.loudness);
        } else {
            (held.heard, held.loudness) = Default::default();
        }
        if let Some(state) = &held.heard.state {
            (held.seconds, held.gaps) = (state.length(), state.gaps);
        }
        self.served.overview.show(
            self.session.shown.as_deref(),
            self.session.heard.state.as_ref(),
            crate::room::pads::PadWiring::of(
                self.session.recorder.as_deref(),
                self.session.studio(),
            ),
        );
    }

    /// Returns what a picture depends on beside the objects and the recorder.
    pub(super) fn moment(&mut self, now: Time) -> Moment {
        let held = &self.session;
        Moment {
            now,
            reachable: held.is_reachable,
            since: held.since,
            seconds: held.seconds,
            gaps: held.gaps,
            complaint: held.complaint.clone(),
            cant_start: held.cant_start,
            keyboard_lost: self.keyboard.is_lost.load(Ordering::Relaxed),
            pads_lost: self.pads_lost(now),
        }
    }

    /// Starts the requests of a press, unless it comes right after another one or the result
    /// of the last one isn't there yet.
    pub(super) fn press(&mut self) {
        let now = self.now.now();
        let held = &mut self.session;
        if held.is_pressing(now) || !held.last_press.is_never() && now - held.last_press < BOUNCE {
            return;
        }
        let sight = (held.is_reachable && held.pressed.is_none()).then(|| held.sight.clone());
        let before = held.pressed.take().and_then(|press| press.answer);
        let before = before.unwrap_or_default();
        held.pressed = Some(Press {
            at: now,
            answer: None,
        });
        held.last_press = now;
        let presser = held.presser.clone();
        let (underway, outcomes) = (Arc::clone(&self.underway), self.outcomes.clone());
        self.underway.spawn(async move {
            let ended = underway.ended();
            let answer = presser.act(now, sight.as_ref(), &before, ended).await;
            // Without a loop, nobody needs it.
            let _ = outcomes.send(Outcome::Press(answer));
        });
    }

    pub(super) fn receive_press(&mut self, answer: Answer) {
        let held = &mut self.session;
        held.complaint.clone_from(&answer.complaint);
        held.cant_start = answer.cant_start;
        held.complaint_until = self.now.now() + COMPLAINT_TIME;
        if let Some(press) = &mut held.pressed {
            press.answer = Some(answer);
        }
        self.settle_press();
    }

    /// Forgets a press once the watch shows its result. A watch that doesn't show it in time is
    /// behind, although it looks healthy.
    pub(super) fn settle_press(&mut self) {
        let now = self.now.now();
        let held = &mut self.session;
        let Some(press) = &held.pressed else {
            return;
        };
        let Some(answer) = &press.answer else {
            return;
        };
        if answer.asked() {
            if !held.is_reachable || !answer.is_visible(&held.objects.recordings) {
                if press.is_lost(now) {
                    held.is_reachable = false;
                }
                return;
            }
            // The press worked although its answer got lost.
            held.complaint.clear();
        }
        held.pressed = None;
    }
}
