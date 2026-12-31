//! The live view: the levels of the mixer, the notes, and the instruments, and what of it
//! lights a dark screen.

use std::collections::BTreeMap;
use std::sync::Arc;

use recording::{Mixer, Sequencer, Synthesizer};
use screen_contract::Line;

use super::session::follow;
use super::{Control, Copies};
use crate::chords::PlayedKey;
use crate::clock::Performer;
use crate::cluster::{Absent, Options, Selection, Watch};
use crate::feeds::Tell;
use crate::feeds::listener::ListenerFeed;
use crate::feeds::meters::{MeterFeed, place};
use crate::recorder::OnScreen;
use crate::room::dark::Activity;
use crate::room::levels::{Meters, Presence};
use crate::room::live::Live;
use crate::room::live_view::LiveView;
use crate::room::notebook::Notebook;
use crate::room::pads::{PadWiring, PadsLost};
use crate::room::played_parts::{PlayedParts, Players};
use crate::room::sequencer_notes::sequencers_heard;
use crate::studio::{current_instruments, heard_ports};
use crate::time::Time;

#[derive(Default)]
pub(super) struct LiveSide {
    watches: Option<LiveWatches>,
    pub view: LiveView,
    feeds: BTreeMap<String, MeterFeed>,
    pub meters: Meters,
    pub keyboards: Option<Followed>,
    /// The notes of the Sequencers. Those of the keyboards say that a person is there.
    pub sequencers: Option<Followed>,
    pub presence: Presence,
    played: PlayedParts,
    pads: PadsLost,
}

/// The watches that only the live view needs. No press waits for them, and the account of the
/// pod has the permission only while the Recorder asks for something live.
struct LiveWatches {
    mixers: Watch<Mixer>,
    synthesizers: Watch<Synthesizer>,
    known_mixers: Copies<Mixer>,
    known_synthesizers: Copies<Synthesizer>,
}

/// A listener, and what of the Recorder and the Studio it depends on.
pub(super) struct Followed {
    address: String,
    pads: Option<PadWiring>,
    pub feed: ListenerFeed,
}

impl LiveSide {
    /// Takes the levels of the mixers.
    pub fn hear(&mut self) {
        for (address, feed) in &self.feeds {
            let (levels, at) = feed.take();
            self.meters.hear(address, &levels, at);
        }
    }

    /// Whether it's known that nobody plays the keys of an instrument.
    pub fn is_untouched(&self, instrument: &str, now: Time) -> bool {
        let mut instruments = self.view.instruments.iter();
        let Some(viewed) = instruments.find(|each| each.name == instrument) else {
            return false;
        };
        let keyboards = self.keyboards.as_ref().filter(|_| self.view.shows.notes);
        keyboards.is_some_and(|keyboards| {
            keyboards
                .feed
                .read(|book| book.is_untouched(&viewed.requests, now))
        })
    }

    /// Returns the notes that somebody played, and nothing without a keyboard.
    pub fn keys_now(&self, now: Time) -> Option<Vec<PlayedKey>> {
        self.keyboards.as_ref()?.feed.read(|book| {
            let is_there = book.any_connected();
            is_there.then(|| book.keys_played(now))
        })
    }

    /// Starts the next line. The levels stay until others come, and the notes that ended are
    /// gone.
    pub fn sent(&mut self, now: Time) {
        self.meters.sent();
        if let Some(keyboards) = &self.keyboards {
            keyboards.feed.read(|book| {
                for note in book.sent(now) {
                    book.remember(note, now);
                }
            });
        }
        if let Some(sequencers) = &self.sequencers {
            // Nobody asks for these notes again.
            sequencers.feed.read(|book| book.sent(now));
        }
    }
}

impl Control {
    /// Starts and ends what the live view needs.
    pub(super) fn look_live(&mut self) {
        let now = self.now.now();
        let recorder = self.session.recorder.clone();
        let recorder = recorder.as_deref();
        let shows = recorder.map(|recorder| recorder.spec.shows());
        let shows = shows.filter(|shows| shows.levels || shows.notes);
        if shows.is_none() {
            self.live.watches = None;
        } else if self.live.watches.is_none() {
            self.live.watches = Some(self.watch_live());
        }
        self.live.view = match (&mut self.live.watches, &shows) {
            (Some(watches), Some(shows)) => {
                watches.known_mixers.look(&watches.mixers);
                watches.known_synthesizers.look(&watches.synthesizers);
                LiveView::of(
                    shows.clone(),
                    self.session.studio(),
                    &watches.known_mixers.list,
                    &watches.known_synthesizers.list,
                    place,
                )
            }
            _ => LiveView::default(),
        };
        self.follow_mixers(now);

        let pads = PadWiring::of(recorder, self.session.studio());
        let shows_notes = shows.is_some_and(|shows| shows.notes);
        let address = recorder
            .filter(|_| shows_notes || pads.is_some())
            .map_or("", |recorder| &recorder.status.listener_address);
        let before = self.live.keyboards.take();
        let tell = self.wakes.tell_programs();
        self.live.keyboards = self.follow_notes(before, address, pads, tell);

        let address = sequencers_heard(recorder).map_or("", |listener| &listener.address);
        let before = self.live.sequencers.take();
        let tell = self.wakes.tell_sequencers();
        self.live.sequencers = self.follow_notes(before, address, None, tell);
        self.live.hear();
    }

    fn watch_live(&self) -> LiveWatches {
        let options = Options {
            absent: Absent::Missing,
            trusts_old_objects: true,
            ..Options::default()
        };
        let (cluster, everywhere) = (&self.cluster, Selection::everywhere);
        let tell = self.wakes.tell_cluster();
        LiveWatches {
            mixers: follow(cluster, everywhere(), options, &tell, &self.log),
            synthesizers: follow(cluster, everywhere(), options, &tell, &self.log),
            known_mixers: Copies::default(),
            known_synthesizers: Copies::default(),
        }
    }

    /// Follows every mixer of the view, unless the recorder of a session sends levels.
    fn follow_mixers(&mut self, now: Time) {
        let live = &mut self.live;
        let wanted = if self.session.heard.measures(now) {
            Default::default()
        } else {
            live.view.addresses()
        };
        live.feeds.retain(|address, _| wanted.contains(&**address));
        live.meters.keep(|address| wanted.contains(address));
        for address in wanted {
            if !live.feeds.contains_key(address) {
                let feed = MeterFeed::start(
                    self.dial.clone(),
                    address.to_owned(),
                    self.now.clone(),
                    self.wakes.tell_programs(),
                );
                live.feeds.insert(address.to_owned(), feed);
            }
        }
    }

    /// Returns the feed of a listener, which is a new one after a change of its address or of
    /// the pads, and nothing without an address.
    fn follow_notes(
        &self,
        before: Option<Followed>,
        address: &str,
        pads: Option<PadWiring>,
        tell: Tell,
    ) -> Option<Followed> {
        if let Some(before) = before
            && before.address == address
            && before.pads == pads
        {
            return Some(before);
        }
        if address.is_empty() {
            return None;
        }
        let keys = Arc::clone(&self.keys);
        Some(Followed {
            address: address.to_owned(),
            pads: pads.clone(),
            feed: ListenerFeed::start(
                self.programs.clone(),
                address.to_owned(),
                pads,
                self.now.clone(),
                Arc::new(move |hit| keys.add(hit)),
                tell,
            ),
        })
    }

    /// Whether somebody could hit a pad and nothing would happen.
    pub(super) fn pads_lost(&mut self, now: Time) -> bool {
        let recorder = self.session.recorder.as_ref();
        let has_pads = recorder.is_some_and(|recorder| recorder.spec.reads_pads().is_some());
        let keyboards = &self.live.keyboards;
        let works = has_pads.then(|| {
            keyboards
                .as_ref()
                .map_or((false, false), |keyboards| keyboards.feed.pads_work())
        });
        self.live.pads.look(works, now)
    }

    /// Returns the keys that play an instrument, and nothing when none of its keyboards is
    /// there. Its chords come from its sound then.
    pub(super) fn keys_of(&self, instrument: &str, now: Time) -> Option<Vec<PlayedKey>> {
        let current = current_instruments(self.session.studio()?).ok()?;
        let ports: Vec<_> = heard_ports(current)
            .into_iter()
            .filter(|port| port.plays.iter().any(|(plays, _)| plays == instrument))
            .map(|port| port.request)
            .collect();
        self.live.keyboards.as_ref()?.feed.read(|book| {
            if book.connected(&ports) != Some(true) {
                return None;
            }
            let mut keys = book.keys_played(now);
            keys.retain(|key| ports.contains(&key.port));
            Some(keys)
        })
    }

    pub(super) fn draw_live(&mut self, line: &mut Line, now: Time) {
        let known = if self.live.view.shows.notes {
            self.facts(now)
        } else {
            Default::default()
        };
        let tempo = known.clock.tempo();
        let live = Live {
            began: self.now.began(),
            now,
            recorder: self.session.recorder.as_deref(),
            shown: self.session.shown.as_deref(),
            heard: &self.session.heard,
            view: &self.live.view,
            meters: &self.live.meters,
            sequencers: &known.clock.sequencers,
            players: Players {
                sequencers: self.clock.sequencers(),
                holds: &|each: &Sequencer| each.holds_channel(tempo),
            },
            clock_goes: self.pages.clock_goes(&known),
        };
        let parts = &mut self.live.played;
        let sequencers = &self.live.sequencers;
        let mut draw = |keyboards: Option<&mut Notebook>| match sequencers {
            Some(played) => played
                .feed
                .read(|book| live.draw(line, parts, keyboards, Some(book))),
            None => live.draw(line, parts, keyboards, None),
        };
        match &self.live.keyboards {
            Some(keyboards) => keyboards.feed.read(|book| draw(Some(book))),
            None => draw(None),
        }
    }

    /// Looks at what somebody in the room did since the last look.
    pub(super) fn activity(&mut self, now: Time) -> Activity {
        let song_plays = self.splitter.sounds();
        let live = &mut self.live;
        let keyboards = live.keyboards.as_ref();
        live.presence.look(
            &live.view,
            &live.meters,
            keyboards.map(|keyboards| keyboards.feed.read(|book| book.played_at)),
            self.tuner.played_at(),
            song_plays,
            now,
        )
    }
}
