//! Which sound the tuner has to hear, and the pitch of each channel. A tuner that fails or is
//! gone has no other effect on a picture than its own message.

use std::collections::BTreeMap;

use recording::{Conditions, Recorder, Studio};
use screen_contract::{Line, Pitch, State, Tuner};

use super::loudness::tenth;
use super::sight::{not_ready, sentence};
use crate::inputs::named::tuned_channels;
use crate::numbers::{nearest, real};
use crate::reasons::TUNER_READY;
use crate::recorder::{OnScreen, reference_of};
use crate::studio::{WiredChannel, ready_source};
use crate::time::{Span, Time};

/// The age at which a pitch says nothing about now. The tuner sends one every 50 ms.
const PITCH_CONTACT: Span = Span::millis(300);

/// How far in cents a pitch goes beyond the middle between two notes before the next one gets
/// its name.
const NOTE_MARGIN: f64 = 5.0;

/// How long the tuner says that it starts when the Studio isn't ready, or the access or the
/// tuner's pod isn't there. All of them take a moment after somebody turned the mixer on.
const PATIENCE: Span = Span::seconds(10);

/// The same when the mixer comes back. The tuner's pod ends with the mixer, because it has a
/// claim for its Sink. So a new one has to find its node and start.
const START_PATIENCE: Span = Span::seconds(60);

const NO_ANSWER: &str = "Its pod doesn't answer";
const CANT_LISTEN: &str = "The tuner isn't working. ";

const STARTING: &str = "starting";
const LISTENING: &str = "listening";
const FAILED: &str = "failed";

/// The sound that the tuner has to hear. The channels are all of one Source.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct Wish {
    pub source: String,
    pub channels: Vec<WiredChannel>,
}

/// What the tuner said last.
#[derive(Clone, Copy, Debug)]
pub struct Said<'a> {
    pub state: &'a str,
    pub message: &'a str,
    /// The pitch of each channel of the wish in hertz, 0 for one without any, and when they
    /// came.
    pub pitches: &'a [f64],
    pub at: Time,
    /// When the last line about the wish came.
    pub answered_at: Time,
}

/// Where the tuner is, and what it has to hear there. Without an address, nothing follows it.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct Follow {
    pub address: String,
    pub wish: Wish,
}

/// What `wished` found.
enum Wished {
    /// There is nothing to hear.
    Nothing,
    Sound {
        wish: Wish,
        from: &'static str,
    },
    /// There is something to hear, and no way to get it.
    Unheard(String),
    /// The tuner goes on as it is.
    Keep,
}

/// What control knows about the tuner of one Recorder.
#[derive(Clone, Debug, Default)]
pub struct Tuning {
    /// What a person calls the interface.
    from: &'static str,
    /// The last note of each channel that has a pitch.
    noted: BTreeMap<String, u8>,
    /// When the tuner last answered, or when control began to want one. It's never while there
    /// is nothing to hear.
    since: Time,
    /// The mixer came back then, and no tuner has answered since.
    starts: bool,
    /// Why there is no tuner although there is something to hear.
    unheard: String,
    unheard_since: Time,
    /// What the tuner has to hear now.
    wish: Wish,
}

impl Tuning {
    /// Returns what has to follow the tuner now. The tuner hears the sound only while somebody
    /// follows it. `said` is what the tuner of before says, `room` is the Studio of the
    /// Recorder, and `blocked` is why no session can start.
    pub fn look(
        &mut self,
        recorder: Option<&Recorder>,
        room: Option<&Studio>,
        blocked: &str,
        said: Option<Said<'_>>,
        now: Time,
    ) -> Follow {
        let wished = wished(recorder, room, blocked, said);
        self.unheard = match &wished {
            Wished::Unheard(why) => why.clone(),
            _ => String::new(),
        };
        let returns = self.unheard.is_empty() && !self.unheard_since.is_never();
        if self.unheard.is_empty() {
            self.unheard_since = Time::NEVER;
        } else if self.unheard_since.is_never() {
            self.unheard_since = now;
        }
        match wished {
            Wished::Keep => {}
            Wished::Sound { wish, from } => (self.wish, self.from) = (wish, from),
            Wished::Nothing | Wished::Unheard(_) => {
                (self.wish, self.from) = (Wish::default(), "");
            }
        }
        let mut address = String::new();
        if self.wish.channels.is_empty() || self.wish.source.is_empty() {
            self.since = Time::NEVER;
        } else {
            if let Some(recorder) = recorder {
                address.clone_from(&recorder.status.tuner_address);
            }
            if self.since.is_never() {
                (self.since, self.starts) = (now, returns);
            }
        }
        Follow {
            address,
            wish: self.wish.clone(),
        }
    }

    /// Adds the state of the tuner and the pitches to a line. Nobody knows what an unknown
    /// picture is about, so it has neither. `said` is what the tuner that is followed now says.
    pub fn draw(
        &mut self,
        line: &mut Line,
        recorder: Option<&Recorder>,
        room: Option<&Studio>,
        said: Option<Said<'_>>,
        now: Time,
    ) {
        let Some(recorder) = recorder.filter(|_| line.state != State::Unknown) else {
            return;
        };
        let Some(tuner) = recorder.spec.tunes() else {
            return;
        };
        let reference = real(reference_of(tuner));
        let mut drawn = Tuner {
            state: STARTING.into(),
            reference: Some(reference),
            message: None,
        };
        if let Some(said) = &said
            && said.answered_at > self.since
        {
            (self.since, self.starts) = (said.answered_at, false);
        }
        let mut fail = |message| {
            (drawn.state, drawn.message) = (FAILED.into(), Some(message));
        };
        if !self.since.is_never() && now - self.since >= self.patience(recorder) {
            fail(format!("{CANT_LISTEN}{}", why_silent(recorder)));
        } else if let Some(said) = said {
            if said.state == FAILED {
                fail(format!(
                    "The tuner can't hear {}, because {}",
                    self.from, said.message
                ));
            } else {
                drawn.state = said.state.into();
            }
            self.name_pitches(line, said, reference, now);
        } else {
            if let Some(Ok((channels, Some(wrong)))) =
                room.map(|room| tuned_channels(room, recorder))
                && channels.is_empty()
            {
                fail(wrong);
            }
            if !self.unheard.is_empty() && now - self.unheard_since >= PATIENCE {
                fail(format!("{CANT_LISTEN}{}", self.unheard));
            }
        }
        line.tuner = Some(drawn);
    }

    /// Returns how long a tuner that doesn't answer is one that starts. A fault that only a
    /// person can end shows as early as ever.
    fn patience(&self, recorder: &Recorder) -> Span {
        let ready = recorder.status.conditions.named(TUNER_READY);
        let passes = ready.is_none_or(|ready| ready.is_true() || passes(&ready.reason));
        if self.starts && passes {
            START_PATIENCE
        } else {
            PATIENCE
        }
    }

    fn name_pitches(&mut self, line: &mut Line, said: Said<'_>, reference: f64, now: Time) {
        let mut noted = BTreeMap::new();
        for (name, hertz) in self.pitches(said, now) {
            let mut tracks = line.tracks.iter_mut();
            let Some(track) = tracks.find(|track| track.name == name) else {
                continue;
            };
            let pitch = pitch_of(hertz, reference, self.noted.get(name).copied());
            noted.insert(name.to_owned(), pitch.note);
            track.pitch = Some(pitch);
        }
        self.noted = noted;
    }

    /// Returns the notes of the tuner in hertz, with their channels.
    pub fn pitches<'a>(
        &'a self,
        said: Said<'a>,
        now: Time,
    ) -> impl Iterator<Item = (&'a str, f64)> {
        let is_new = now - said.at <= PITCH_CONTACT;
        let pitches = said.pitches.iter().copied().filter(move |_| is_new);
        let named = self.wish.channels.iter().map(|channel| &*channel.name);
        named.zip(pitches).filter(|(_, hertz)| *hertz != 0.0)
    }
}

fn wished(
    recorder: Option<&Recorder>,
    room: Option<&Studio>,
    blocked: &str,
    said: Option<Said<'_>>,
) -> Wished {
    let Some(recorder) = recorder.filter(|recorder| recorder.spec.tunes().is_some()) else {
        return Wished::Nothing;
    };
    let Some(room) = room else {
        return Wished::Unheard(blocked.into());
    };
    let channels = match tuned_channels(room, recorder) {
        Ok((channels, _)) => channels,
        Err(why) => return Wished::Unheard(sentence(&why)),
    };
    let Some(first) = channels.first() else {
        return Wished::Nothing;
    };
    let source = match ready_source(room, &first.source) {
        Ok(source) => source.selected.source.clone(),
        // Without a reason, studio-operator hasn't read the last edit yet. And a Studio also
        // isn't ready when another interface of it is away.
        Err(why) => {
            let unread = why.reason() == Some("");
            return match said {
                Some(said) if unread || said.state == LISTENING => Wished::Keep,
                _ => Wished::Unheard(not_ready(room, &why)),
            };
        }
    };
    let mut entries = room.spec.sources.iter();
    let from = if entries.any(|entry| entry.mixer == first.source) {
        "the mixer"
    } else {
        "the audio interface"
    };
    Wished::Sound {
        wish: Wish { source, channels },
        from,
    }
}

/// Says whether a reason of `TunerReady` ends by itself.
fn passes(reason: &str) -> bool {
    matches!(
        reason,
        "TunerStarting"
            | "Unschedulable"
            | "StudioNotReady"
            | "PlaybackNotReady"
            | "SourceNotReady"
    )
}

/// Returns why no tuner answers. The operator knows it when the pod can't start.
fn why_silent(recorder: &Recorder) -> &str {
    let ready = recorder.status.conditions.named(TUNER_READY);
    ready
        .filter(|ready| ready.status == "False")
        .map_or(NO_ANSWER, |ready| &ready.message)
}

/// Names a pitch. `before` is the last note of the channel.
pub(crate) fn pitch_of(hertz: f64, reference: f64, before: Option<u8>) -> Pitch {
    let exact = 69.0 + 12.0 * (hertz / reference).log2();
    let stays = |before: &f64| (exact - before).abs() * 100.0 <= 50.0 + NOTE_MARGIN;
    let before = before.filter(|before| *before != 0).map(f64::from);
    let note = before.filter(stays).unwrap_or_else(|| exact.round());
    let cents = tenth((exact - note) * 100.0).clamp(-50.0, 50.0);
    Pitch {
        note: u8::try_from(nearest(note)).unwrap_or_default(),
        // The sum turns a negative zero into zero.
        cents: cents + 0.0,
        hertz: Some((hertz * 100.0).round() / 100.0),
    }
}

#[cfg(test)]
mod tests;
