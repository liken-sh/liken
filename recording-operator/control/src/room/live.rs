//! Adds everything to a line that isn't about the state of the session: the levels of the
//! mixer, the notes, and the instruments.

use std::collections::BTreeSet;
use std::sync::Arc;

use recording::{Recorder, Recording, Sequencer};
use screen_contract::{Line, State};

use super::hearing::{Hearing, RecorderState};
use super::levels::Meters;
use super::live_view::{LiveView, ViewedInstrument};
use super::loudness::tenth;
use super::notebook::{Notebook, milliseconds};
use super::played_parts::{PlayedParts, Players};
use super::sequencer_notes::{self, sequencers_heard};
use crate::numbers::real;
use crate::time::{Span, Time};

/// What the live view needs beside its own state.
pub struct Live<'a> {
    /// The zero of every time in a line.
    pub began: Time,
    pub now: Time,
    pub recorder: Option<&'a Recorder>,
    /// The session that the screen is about.
    pub shown: Option<&'a Recording>,
    pub heard: &'a Hearing,
    pub view: &'a LiveView,
    pub meters: &'a Meters,
    /// The Sequencers of the room's clock, in the order of the page.
    pub sequencers: &'a [Arc<Sequencer>],
    /// Every Sequencer of the namespace, because one on another clock plays too.
    pub players: Players<'a>,
    /// The clock of the room goes.
    pub clock_goes: bool,
}

impl Live<'_> {
    /// Draws the live view. `keyboards` has the notes of the people, and `played` those of the
    /// Sequencers. Each is absent while no listener has an address.
    pub fn draw(
        &self,
        line: &mut Line,
        parts: &mut PlayedParts,
        mut keyboards: Option<&mut Notebook>,
        played: Option<&mut Notebook>,
    ) {
        line.now = Some(milliseconds(self.now - self.began));
        line.live = self.view.is_live();
        self.draw_session(line);
        // A level during a session would say that audio is being saved, and the mixer doesn't
        // know that.
        if matches!(line.state, State::Ready | State::Starting | State::Stopping) {
            for track in &mut line.tracks {
                let peak = self.meters.peak_of(self.view, &track.name, self.now);
                track.peak = peak.map(tenth).or(track.peak);
            }
        }
        if !self.view.shows.notes {
            return;
        }
        if let Some(book) = played {
            let listener = sequencers_heard(self.recorder);
            line.sequencers = sequencer_notes::draw(listener, self.sequencers, self.view, book);
        }
        let keep = line.session.is_some() || self.clock_goes;
        for each in &self.view.instruments {
            let mut drawn = each.draw(keyboards.as_deref_mut());
            drawn.saving = saves_notes(self.shown, self.heard.current(self.now), each);
            if let Some(synthesizer) = &each.synthesizer {
                let name = &synthesizer.metadata.name;
                parts.mark(&mut drawn, name, &self.players, keep, self.now);
            }
            line.instruments.push(drawn);
        }
    }

    fn draw_session(&self, line: &mut Line) {
        let (Some(drawn), Some(shown)) = (&mut line.session, self.shown) else {
            return;
        };
        drawn.markers = shown.spec.markers.len() as u64;
        let state = self.heard.current(self.now);
        if let (Some(held), Some(state)) = (&shown.status.snapshot, state) {
            // The seconds would change with each line.
            let minute = Span::minutes(1).as_nanoseconds();
            let left = state.room(held.tracks.len());
            drawn.free_seconds = left.map(|left| real(left.as_nanoseconds() / minute * 60));
        }
    }
}

/// Says whether the recorder of a session saves what somebody plays on an instrument. The
/// listener hears a keyboard that the recorder doesn't have, such as one that was plugged in
/// after the session started.
///
/// The recorder reports only on the ports that it has. So every port that plays the instrument
/// has to be one of them, also after an edit of the Studio.
fn saves_notes(
    session: Option<&Recording>,
    heard: Option<&RecorderState>,
    instrument: &ViewedInstrument,
) -> bool {
    let snapshot = session.and_then(|session| session.status.snapshot.as_ref());
    let (Some(session), Some(snapshot), Some(heard)) = (session, snapshot, heard) else {
        return false;
    };
    let notes = heard.notes.get(&instrument.name);
    if !heard.capturing || !notes.is_some_and(|notes| notes.capturing) {
        return false;
    }
    let mut instruments = snapshot.instruments.iter();
    let Some(held) = instruments.find(|held| held.name == instrument.name) else {
        return false;
    };
    let has: BTreeSet<_> = held
        .ports
        .iter()
        .filter(|port| session.status.recorder_ports.contains(&port.request))
        .map(|port| (&port.class, &port.selector))
        .collect();
    let mut wanted = instrument.devices.iter();
    wanted.all(|device| has.contains(&(&device.class, &device.selector)))
}
