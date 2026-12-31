//! The notes of the Sequencers in the lines of the screen. They come from a listener of their
//! own, and stay apart from the notes of the keyboards: a program that plays is no person who
//! is there, and it plays on when the keyboard is unplugged.

use std::sync::Arc;

use recording::{Recorder, SequencerListener};
use screen_contract::Sequencer;

use super::live_view::{LiveView, small};
use super::notebook::{Notebook, silent};
use crate::recorder::OnScreen;
use crate::studio::RequestNames;

/// Returns the listener that the screen follows.
pub fn sequencers_heard(recorder: Option<&Recorder>) -> Option<&SequencerListener> {
    let recorder = recorder.filter(|recorder| recorder.spec.shows().notes)?;
    recorder.status.sequencer_listener.as_ref()
}

/// Returns the ones that the listener hears now. A Sequencer plays one channel, and its row is
/// about that one.
pub fn draw(
    listener: Option<&SequencerListener>,
    sequencers: &[Arc<recording::Sequencer>],
    view: &LiveView,
    book: &mut Notebook,
) -> Vec<Sequencer> {
    let mut names = RequestNames::default();
    let heard = listener.map_or(&[][..], |listener| &listener.sequencers);
    let ports: Vec<_> = heard.iter().map(|name| (name, names.next(name))).collect();
    let mut drawn = Vec::new();
    for each in sequencers {
        let name = &each.metadata.name;
        let Some((_, request)) = ports.iter().find(|(known, _)| *known == name) else {
            continue;
        };
        let from = [request.clone()];
        let number = small(each.spec.plays.channel);
        // Also of a muted one, so that its notes don't come when the mute ends.
        let channels = book.view(&from);
        if book.connected(&from) != Some(true) {
            continue;
        }
        let plays = channels
            .into_iter()
            .find(|channel| channel.channel == number);
        drawn.push(Sequencer {
            name: name.clone(),
            drums: view.is_rhythm(each),
            plays: plays
                .filter(|_| !each.spec.muted)
                .unwrap_or_else(|| silent(number)),
        });
    }
    drawn
}

impl LiveView {
    /// Says whether a Sequencer plays a part with a rhythm set.
    fn is_rhythm(&self, sequencer: &recording::Sequencer) -> bool {
        let plays = &sequencer.spec.plays;
        let synthesizers = self
            .instruments
            .iter()
            .filter_map(|each| each.synthesizer.as_ref());
        synthesizers
            .filter(|each| each.metadata.name == plays.synthesizer)
            .flat_map(|each| &each.status.parts)
            .any(|part| part.channel == plays.channel && part.rhythm_set.is_some())
    }
}
