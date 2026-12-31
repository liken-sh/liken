//! The tuner and the chord finder: the connections to both, and the place on the screen that
//! they share.

use std::collections::BTreeMap;

use screen_contract::Line;

use super::Control;
use crate::chords::{Beside, HeardChords, SongChords, TunersPlace, chords_of_keys};
use crate::feeds::chords::{ChordFeed, Place};
use crate::feeds::tuner::{Channel, Tuned, TunerFeed, Wish};
use crate::inputs::named::inputs_named;
use crate::recorder::OnScreen;
use crate::room::tuner::{Said, Tuning};
use crate::time::{Span, Time};

/// The age at which a line of the chord finder says nothing about now. One comes at least each
/// second.
const CHORD_CONTACT: Span = Span::seconds(2);

#[derive(Default)]
pub(super) struct TunerSide {
    tuning: Tuning,
    /// It's missing while there is nothing to hear or no tuner that could.
    feed: Option<TunerFeed>,
    chords: Option<ChordFeed>,
    /// What each input of the chord finder shows in the tuner's place.
    places: BTreeMap<String, TunersPlace>,
}

fn said(tuned: &Tuned) -> Said<'_> {
    Said {
        state: &tuned.state,
        message: &tuned.message,
        pitches: &tuned.pitches,
        at: tuned.at,
        answered_at: tuned.answered_at,
    }
}

impl TunerSide {
    fn take(&self) -> Option<Tuned> {
        self.feed.as_ref().map(TunerFeed::take)
    }

    /// Returns when somebody last held a note.
    pub fn played_at(&self) -> Option<Time> {
        self.take().map(|tuned| tuned.played_at)
    }

    /// Returns the notes of the tuner in hertz, by the channel.
    pub fn pitches(&self, now: Time) -> BTreeMap<String, f64> {
        let Some(tuned) = self.take() else {
            return BTreeMap::new();
        };
        let pitches = self.tuning.pitches(said(&tuned), now);
        pitches
            .map(|(name, hertz)| (name.to_owned(), hertz))
            .collect()
    }
}

impl Control {
    /// Starts and ends the connection to the tuner. The tuner hears the sound only while it's
    /// open.
    pub(super) fn look_tuner(&mut self) {
        let held = &mut self.tuner;
        let tuned = held.take();
        let follow = held.tuning.look(
            self.session.recorder.as_deref(),
            self.session
                .objects
                .studio_of(self.session.recorder.as_deref()),
            &self.session.sight.blocked,
            tuned.as_ref().map(said),
            self.now.now(),
        );
        let channels = follow.wish.channels.into_iter().map(|channel| Channel {
            number: channel.number,
            name: channel.name,
        });
        let wish = Wish {
            source: follow.wish.source,
            channels: channels.collect(),
        };
        let is_other = |feed: &TunerFeed| feed.address != follow.address || feed.wish != wish;
        if held.feed.as_ref().is_some_and(is_other) {
            held.feed = None;
        }
        if held.feed.is_none() && !follow.address.is_empty() {
            held.feed = Some(TunerFeed::start(
                self.programs.clone(),
                follow.address,
                wish,
                self.now.clone(),
                self.wakes.tell_programs(),
            ));
        }
    }

    /// Starts and ends the connection to the chord finder.
    pub(super) fn look_chords(&mut self) {
        let status = self
            .session
            .recorder
            .as_ref()
            .map(|recorder| &recorder.status);
        let place = status.map_or_else(Place::default, |status| Place {
            address: status.chords_address.clone(),
            splitter: status.splitter_address.clone(),
        });
        let held = &mut self.tuner.chords;
        let before = held.as_ref().map(ChordFeed::take).unwrap_or_default();
        if held.as_ref().is_some_and(|feed| feed.place != place) {
            *held = None;
        }
        if held.is_none() && !place.address.is_empty() {
            *held = Some(ChordFeed::start(
                self.programs.clone(),
                place,
                before,
                self.now.clone(),
                self.wakes.tell_programs(),
            ));
        }
    }

    /// Returns every input that the Recorder names, in its order. The notes of an instrument
    /// name its chords better than its sound does.
    pub(super) fn chords_now(&self, now: Time) -> Option<HeardChords> {
        let names = self.session.recorder.as_ref()?.spec.chord_inputs();
        let heard = self.tuner.chords.as_ref().map(ChordFeed::take);
        let heard = heard.unwrap_or_default();
        let of = |input: &String| {
            if let Some(keys) = self.keys_of(input, now) {
                return chords_of_keys(input, keys, now);
            }
            let known = heard.0.iter().find(|each| each.input == *input);
            known.cloned().unwrap_or_else(|| SongChords {
                input: input.clone(),
                ..SongChords::default()
            })
        };
        let chords: Vec<_> = names.iter().map(of).collect();
        (!chords.is_empty()).then_some(HeardChords(chords))
    }

    pub(super) fn draw_tuner(&mut self, line: &mut Line, now: Time) {
        let tuned = self.tuner.take();
        self.tuner.tuning.draw(
            line,
            self.session.recorder.as_deref(),
            self.session
                .objects
                .studio_of(self.session.recorder.as_deref()),
            tuned.as_ref().map(said),
            now,
        );
        self.draw_beside(line, tuned.as_ref(), now);
    }

    /// Puts the chords into the tracks that the tuner hears.
    fn draw_beside(&mut self, line: &mut Line, tuned: Option<&Tuned>, now: Time) {
        let mut before = std::mem::take(&mut self.tuner.places);
        let is_listening = line
            .tuner
            .as_ref()
            .is_some_and(|tuner| tuner.state == "listening");
        let (Some(tuned), Some(feed), Some(studio), Some(recorder), true) = (
            tuned,
            &self.tuner.feed,
            self.session.studio(),
            &self.session.recorder,
            is_listening,
        ) else {
            return;
        };
        let named = inputs_named(studio, recorder.spec.chord_inputs()).unwrap_or_default();
        let heard = self.chords_now(now).unwrap_or_default();
        let mut places = BTreeMap::new();
        for input in named.found {
            let is_heard = |name: &str| {
                input.channels.iter().any(|channel| channel.name == name)
                    && feed
                        .wish
                        .channels
                        .iter()
                        .any(|channel| channel.name == name)
            };
            let has_place = |track: &&mut screen_contract::Track| is_heard(&track.name);
            let mut tracks: Vec<_> = line.tracks.iter_mut().filter(has_place).collect();
            let pitched = tracks.iter().find_map(|track| {
                let pitch = track.pitch.as_ref().filter(|pitch| pitch.note != 0)?;
                Some((pitch.note, tuned.several.contains(&track.name)))
            });
            let (note, several) = pitched.unwrap_or_default();
            let mut place = before.remove(&input.name).unwrap_or_default();
            let says = heard.0.iter().find(|each| each.input == input.name);
            let says = says.filter(|says| now - says.sounded_at <= CHORD_CONTACT);
            let none = SongChords::default();
            let shows = place.look(now, says.unwrap_or(&none), note, several);
            places.insert(input.name, place);
            // An input before it in the list can have the track too.
            for track in tracks.iter_mut().filter(|track| track.chord.is_none()) {
                match &shows {
                    Beside::Chord(chord) => {
                        (track.pitch, track.chord) = (None, Some(chord.clone()))
                    }
                    Beside::Nothing => track.pitch = None,
                    Beside::Note => {}
                }
            }
        }
        self.tuner.places = places;
    }
}
