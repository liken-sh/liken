//! The song that somebody plays along to: the connection to the splitter, and its part of a
//! line.

use recording::PlayAlong;
use screen_contract::{Line, PlayAlongPart};

use super::Control;
use crate::feeds::splitter::{SplitterFeed, Taken};
use crate::recorder::OnScreen;
use crate::room::song::{Room, Said, Song};
use crate::time::Time;

#[derive(Default)]
pub(super) struct SplitterSide {
    feed: Option<SplitterFeed>,
    song: Song,
}

impl SplitterSide {
    pub fn take(&self) -> Taken {
        self.feed
            .as_ref()
            .map(SplitterFeed::take)
            .unwrap_or_default()
    }

    /// Whether the splitter has a song that people hear, or will in a moment.
    pub fn splits(&self) -> bool {
        self.take()
            .state
            .is_some_and(|said| matches!(&*said.state, "starting" | "playing" | "late"))
    }

    /// Whether a song plays.
    pub fn sounds(&mut self) -> bool {
        let said = self.take();
        let peaks = said.state.as_ref().map(|_| &*said.backing);
        self.song.sounds(peaks)
    }

    /// Starts the next line.
    pub fn sent(&self) {
        if let Some(feed) = &self.feed {
            feed.shown();
        }
    }
}

impl Control {
    pub(super) fn plays_along(&self) -> Option<&PlayAlong> {
        self.session.recorder.as_ref()?.spec.plays_along()
    }

    /// Starts and ends what follows the splitter, and tells it whether people hear the phone
    /// itself, and which parts are out.
    pub(super) fn look_splitter(&mut self) {
        let play = self.plays_along().cloned();
        let recorder = self.session.recorder.as_ref().filter(|_| play.is_some());
        let address = recorder.map_or("", |recorder| &recorder.status.splitter_address);
        let held = &mut self.splitter;
        if held
            .feed
            .as_ref()
            .is_some_and(|feed| feed.address != address)
        {
            held.feed = None;
        }
        if held.feed.is_none() && !address.is_empty() {
            held.feed = Some(SplitterFeed::start(
                self.programs.clone(),
                address.to_owned(),
                self.wakes.tell_programs(),
                self.log.clone(),
            ));
            held.song.follow(self.now.now());
        }
        if let (Some(feed), Some(play)) = (&held.feed, play) {
            feed.tell(self.mixers.song.direct, play.without);
        }
        self.hear_splitter();
    }

    pub(super) fn hear_splitter(&mut self) {
        let said = self.splitter.take().state;
        let state = said.as_ref().map(|said| &*said.state);
        self.splitter.song.hear(state, self.now.now());
    }

    pub(super) fn draw_play_along(&self, line: &mut Line, now: Time) {
        let taken = self.splitter.take();
        let said = taken.state.as_ref().map(|said| Said {
            state: &said.state,
            message: &said.message,
            delay: said.delay,
            parts: said.parts.iter().map(part).collect(),
            heard: <[f64; 2]>::try_from(&*taken.heard).ok(),
        });
        let room = Room {
            recorder: self.session.recorder.as_deref(),
            studio: self.session.studio(),
            shown: self.session.shown.as_deref(),
            reachable: self.session.is_reachable,
        };
        let follows = self.splitter.feed.is_some();
        self.splitter
            .song
            .draw(line, room, follows, said.as_ref(), now);
    }
}

fn part(said: &crate::feeds::splitter::Part) -> PlayAlongPart {
    PlayAlongPart {
        name: said.name.clone(),
        key: said.key.clone(),
        out: said.out,
    }
}
