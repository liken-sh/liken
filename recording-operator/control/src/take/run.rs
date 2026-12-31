//! A listening or a take, as the player and the recorder say that it goes.

use recording::TakeRecording;

use super::lead_in::LeadIn;
use super::place::Placing;
use super::tally::Tally;
use super::who::WhoHeard;
use crate::effects::Effect;
use crate::facts::{Facts, Level};
use crate::numbers::{frames_in, real, whole};
use crate::pages::{ENDED_ALONE, LINE_GAP, Pages};
use crate::player::{Command, Do, Doing};
use crate::song::{bars, length, pieces};
use crate::time::{Span, Time};

/// How long the player has to begin, and how long it can say nothing.
const START_PATIENCE: Span = Span::seconds(5);
pub(crate) const LOST_PATIENCE: Span = Span::seconds(2);

/// The age at which the place in the last line of the player doesn't count on any more.
pub(crate) const LONGEST_LINE: Span = Span::seconds(1);

/// The same for the last frame of the recorder.
const LONGEST_SAVED: Span = Span::seconds(2);

/// How much of a beat the number of a count-in comes before it.
pub(crate) const EARLY_BEAT: f64 = 0.02;

/// A pitch in hertz at a place in the song.
#[derive(Clone, Debug, PartialEq)]
pub struct PlayedNote {
    pub place: i64,
    pub track: String,
    pub hertz: f64,
}

#[derive(Clone, Debug, Default)]
pub struct Run {
    pub take: bool,
    pub id: String,
    /// Where it belongs, from where it begins to play, and where a beat 1 is.
    pub at: i64,
    pub(super) from_place: i64,
    pub(crate) beat_one: i64,
    /// When the player was asked, or for a pending take when somebody pressed the key.
    pub(super) sent: Time,
    /// When the player last said something about it.
    pub(crate) said: Time,
    /// The player plays it.
    pub(crate) begun: bool,
    /// Its last known place.
    pub(crate) where_now: i64,
    /// When a listening went on from another place.
    pub(crate) jumped: Time,

    /// The layer of a take. `fresh` means that the take makes it.
    pub layer: String,
    pub fresh: bool,
    /// What the layer played until now, and the take that this one replaces a stretch of.
    pub(crate) before: String,
    pub(super) base: String,
    pub(crate) number: i64,
    /// The song had no layer.
    pub(super) first: bool,
    /// What the layer had so far, or what somebody played last.
    pub(super) rows: Vec<String>,
    pub(crate) inputs: Vec<String>,
    /// A key said which inputs the layer has.
    pub(super) chosen: bool,
    /// The inputs of the take as it is in the Song.
    pub(super) wrote: Vec<String>,
    /// The name that the last write gave the new layer.
    pub(super) named: String,
    /// The player is gone in the middle of a take, and the recorder says where it is.
    pub(crate) alone: bool,
    /// The last frame that the recorder said, and when.
    pub(super) frame: i64,
    pub(super) frame_at: Time,
    /// The row that was lit before.
    pub(super) lit: String,
    pub(crate) soloed: bool,

    /// A click counts in.
    pub(crate) counted: bool,
    /// `at` is over.
    pub(crate) inside: bool,
    /// Somebody heard the click after that.
    pub(super) clicked: bool,
    /// Where the other layers end, or 0 without any.
    pub(crate) over: i64,

    pub(super) room: TakeRecording,
    pub(super) placing: Placing,
    /// The levels before the place, and the ones after it.
    pub(super) early: Tally,
    pub(super) tally: Tally,
    pub(super) who_heard: WhoHeard,
    pub(super) lead: LeadIn,
    pub(super) measured: bool,
    pub(super) loud_at: Time,
    pub(super) notes: Vec<PlayedNote>,
    /// The takes that are written.
    pub(super) ids: Vec<String>,
}

impl Run {
    pub(super) fn tally_of(&self, inside: bool) -> &Tally {
        if inside { &self.tally } else { &self.early }
    }

    /// Whether somebody played before the place of the take.
    pub(crate) fn has_played_early(&self) -> bool {
        self.early.has_sound()
    }

    /// Where the run begins to play.
    pub(crate) fn from(&self) -> i64 {
        self.from_place
    }

    pub(super) fn stop(&self) -> Effect {
        Effect::Command(Command::stop(&self.id))
    }

    /// Follows a take by the clock of the recorder, from the last anchor of the player. It
    /// returns false when the two had no clock in common, and in the count-in, because nobody
    /// hears that any more.
    fn goes_on_alone(&mut self, f: &Facts) -> bool {
        if !self.take || !self.inside {
            return false;
        }
        let Some((anchor, files)) = self.placing.compared() else {
            return false;
        };
        if let Some(clock) = f.room.clock().filter(|clock| clock.frame != self.frame) {
            (self.frame, self.frame_at) = (clock.frame, f.now);
        }
        let rates = self.placing.rates;
        let Some(place) = anchor
            .place_of(self.frame, files, rates)
            .filter(|_| self.frame != 0)
        else {
            return false;
        };
        self.alone = true;
        let since = (f.now - self.frame_at).min(LONGEST_SAVED);
        self.where_now = self.where_now.max(place + frames_in(since, rates.song));
        true
    }
}

impl Pages {
    pub(super) fn run_mut(&mut self) -> &mut Run {
        self.opened_mut().run.as_mut().expect("something runs")
    }

    /// Plays the song. From the start, it also plays what somebody played in a count-in.
    pub(crate) fn listen(&mut self, f: &Facts, mut place: i64) {
        let id = format!("r{}", self.number(f));
        let opened = self.opened_mut();
        let song = opened.heard_song();
        let length = length(&song);
        if length > 0 && place > length - song.spec.sample_rate * 3 / 10 {
            place = 0;
        }
        opened.place = place;
        let mut from = place;
        if place == 0 {
            let begins = song
                .spec
                .layers
                .iter()
                .flat_map(|layer| pieces(&song, layer))
                .map(|piece| piece.at);
            from = begins.min().unwrap_or(0).min(0);
        }
        let beat_one = if bars(&song).is_some() { 0 } else { place };
        opened.run = Some(Run {
            id: id.clone(),
            at: place,
            from_place: from,
            where_now: from,
            beat_one,
            sent: f.now,
            said: f.now,
            ..Run::default()
        });
        self.request(Effect::Command(Command {
            r#do: Do::Listen,
            from: Some(from),
            beat_one: Some(beat_one),
            ..Command::stop(&id)
        }));
    }

    /// Goes on from another place while somebody listens.
    pub(crate) fn jump(&mut self, f: &Facts, place: i64) {
        self.opened_mut().place = place;
        let run = self.run_mut();
        (run.at, run.where_now, run.jumped) = (place, place, f.now);
        let command = Command {
            r#do: Do::Jump,
            from: Some(place),
            beat_one: Some(run.beat_one),
            ..Command::stop(&run.id)
        };
        self.request(Effect::Command(command));
    }

    /// Does what the player, the recorder, and the levels say.
    pub(crate) fn follow(&mut self, f: &Facts, levels: &[Level], lasted: Span) {
        if self.opened().pending.is_some() {
            self.wait(f);
        }
        let opened = self.opened_mut();
        let Some(run) = &mut opened.run else {
            opened.refine(f);
            return;
        };
        let mine = f.player.as_deref().filter(|player| player.run == run.id);
        let fails = mine.is_some_and(|player| player.state == Doing::Failed);
        if mine.is_some_and(|player| player.plays()) {
            (run.begun, run.said, run.alone) = (true, f.now, false);
            let position = opened.position(f);
            self.run_mut().where_now = position;
        } else if !run.begun
            && !mine.is_some_and(|player| {
                player.state == Doing::Stopped || player.state == Doing::Failed
            })
        {
            // The player can also still load.
            if f.now - run.sent >= START_PATIENCE {
                self.stop_run(f);
                self.complain(f, "The player didn't start. Try again");
            }
            return;
        } else if (run.alone || mine.is_none() || fails) && run.goes_on_alone(f) {
            // Nobody hears the layers, and somebody can still play. So only a key ends the take.
        } else if f.player.is_some() || f.now - run.said >= LOST_PATIENCE {
            // After another load, the state isn't stopped but ready.
            if let Some(at) = mine.and_then(|player| player.at) {
                run.where_now = at;
            }
            self.ended_itself(f);
            return;
        }
        if self.opened().is_taking() {
            self.follow_take(f, levels, lasted);
        }
    }

    /// Takes the reason why the player doesn't play a run. An answer for a run that plays
    /// already is about nothing.
    pub fn refused(&mut self, f: &Facts, id: &str, why: &str) -> Vec<Effect> {
        let run = self.song.as_ref().and_then(|song| song.run.as_ref());
        if run.is_some_and(|run| run.id == id && !run.begun) {
            self.stop_run(f);
            self.complain(f, why);
        }
        self.settle(f)
    }

    /// Makes [`Self::quiet`] send the stop again, if the player still plays that run.
    pub fn stop_failed(&mut self, id: &str) {
        if self.quieted == id {
            self.quieted.clear();
        }
    }

    /// Stops a run that nobody follows. The player goes on alone when `control` starts again in
    /// the middle of a take.
    pub(crate) fn quiet(&mut self, f: &Facts) {
        let runs = self.song.as_ref().is_some_and(|song| song.run.is_some());
        if let Some(player) = f
            .player
            .as_ref()
            .filter(|player| player.plays() && player.run != self.quieted && !runs)
        {
            self.request(Effect::Command(Command::stop(&player.run)));
        }
    }

    /// Whether somebody listens or waits for a take.
    pub fn is_busy(&self) -> bool {
        self.song.as_ref().is_some_and(|song| {
            song.run.is_some() || song.pending.is_some() || !song.begins.is_never()
        })
    }

    /// The time until the next tick, and nothing when nothing moves. A tick comes with each beat
    /// of a count-in, because the page shows its number.
    pub fn due(&self, f: &Facts) -> Option<Span> {
        const LEAST: Span = Span::millis(1);
        if let Some(field) = &self.field {
            return Some(field.due(f.now).max(LEAST));
        }
        if let Some(field) = &self.chords {
            return Some(field.due(f.now).max(LEAST));
        }
        let opened = self.song.as_ref()?;
        let run = opened.run.as_ref()?;
        let mut next = LINE_GAP;
        if run.take
            && !run.inside
            && let Some(click) = &opened.view().spec.click
        {
            let rate = real(opened.rate());
            let beat = rate * 60.0 / click.beats_per_minute;
            let beats = real(opened.position(f) - run.beat_one) / beat;
            let left = ((beats + EARLY_BEAT).floor() + 1.0 - EARLY_BEAT - beats) * beat / rate;
            next = next.min(Span::millis(whole((left * 1000.0).ceil())));
        }
        Some(next.max(LEAST))
    }

    /// Follows a run that ended by itself.
    fn ended_itself(&mut self, f: &Facts) {
        self.deaf_until = f.now + ENDED_ALONE;
        let run = self.run_mut();
        if run.take {
            let end = run.where_now;
            self.finish(f, end);
        } else {
            self.opened_mut().run = None;
        }
    }

    /// Ends what runs. The music counts up to this moment, whatever the player says later.
    pub(crate) fn stop_run(&mut self, f: &Facts) {
        let run = self.run_mut();
        let is_take = run.take;
        let stop = run.stop();
        self.request(stop);
        if is_take {
            let end = self.opened().position(f);
            self.finish(f, end);
        } else {
            self.opened_mut().run = None;
        }
    }
}
