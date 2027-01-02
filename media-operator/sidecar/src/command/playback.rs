//! One run of a `Play`, from the start of the container to the end of mpv. It opens no
//! socket: what arrives goes in with the time, and the [`Effect`]s come out in the order
//! in which they must happen.

mod bus;
mod ending;
mod mpv;
#[cfg(test)]
mod replay;

use std::collections::HashMap;
use std::sync::{Arc, Mutex, PoisonError};
use std::time::Duration;

use media_screen::volume::Volume;
use mpv_ipc::Command;

use super::decode::Decode;
use super::report::{Playing, Report};
use super::requests::{self, Requests};
use super::settings::Settings;
use super::subtitles::{self, Choices};
use super::versions::Versions;
use ending::Ending;

/// The time of an input: since the start of the container, and in Unix milliseconds.
#[derive(Debug, Clone, Copy, Default)]
pub struct Now {
    pub elapsed: Duration,
    pub unix: u64,
}

/// What the program must do.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum Effect {
    /// Write a line to mpv's socket.
    Mpv(String),
    /// Publish something that happened. It is lost when the broker is away.
    Event { topic: String, payload: Vec<u8> },
    /// Publish what is true now, retained. A later one replaces it.
    State { topic: String, payload: Vec<u8> },
    /// Publish, retained, what the broker must have before the container ends.
    Record { topic: String, payload: Vec<u8> },
    /// Write a line to the log of what people did.
    Log(String),
    /// Send what is left, and exit.
    Done,
}

pub struct Playback {
    settings: Settings,
    versions: Versions,
    decode: Arc<Mutex<Decode>>,
    effects: Vec<Effect>,

    /// Whether mpv's socket is open.
    connected: bool,
    requests: Requests,
    /// There is none for a `Play` whose subtitle mode leaves the choice to mpv.
    choices: Option<Choices>,

    playing: Playing,
    version: Option<progress_clock::Version>,
    /// The newest report, also when it waits for its turn. The ending is made from it.
    last: Option<Report>,
    /// The newest report with a position. mpv can name the next item before it has a
    /// position there, and the ending then has the position in this item.
    last_with_position: Option<Report>,
    /// When the last report went out.
    reported: Option<Duration>,
    ending: Ending,

    /// The name on the focus mark of each remote, by its events topic.
    marks: HashMap<String, String>,
    /// How often each held key repeated, by its remote's events topic and its name.
    repeats: HashMap<(String, String), u32>,
    volume: Volume,
}

impl Playback {
    /// The run at the start of the container, which makes the pod available on the bus.
    pub fn start(settings: Settings, versions: Versions, decode: Arc<Mutex<Decode>>) -> Self {
        let preferences = settings.subtitles.clone();
        let choices =
            preferences.map(|preferences| Choices::new(preferences, &settings.presentations));
        let online = Effect::State {
            topic: settings.topics.availability.clone(),
            payload: settings.availability("online").into(),
        };
        Self {
            settings,
            versions,
            decode,
            effects: vec![online],
            connected: false,
            requests: Requests::default(),
            choices,
            playing: Playing::default(),
            version: None,
            last: None,
            last_with_position: None,
            reported: None,
            ending: Ending::None,
            marks: HashMap::new(),
            repeats: HashMap::new(),
            volume: Volume::default(),
        }
    }

    /// What to do now, in order.
    pub fn effects(&mut self) -> Vec<Effect> {
        std::mem::take(&mut self.effects)
    }

    /// When to call [`tick`](Self::tick), if nothing arrives before.
    pub fn deadline(&self) -> Option<Duration> {
        let choice = self.choices.as_ref().and_then(Choices::deadline);
        [self.ending.deadline(), choice].into_iter().flatten().min()
    }

    /// A deadline passed.
    pub fn tick(&mut self, now: Now) {
        self.end_grace(now);
        if let Some(choices) = &mut self.choices {
            let next = choices.tick(now.elapsed);
            self.choose(now, next);
        }
    }

    fn log(&mut self, line: String) {
        self.effects.push(Effect::Log(line));
    }

    /// Sends a command whose answer nobody waits for. Without a connection it is lost.
    fn command(&mut self, command: &Command) {
        if self.connected {
            self.effects.push(Effect::Mpv(mpv_ipc::line(command)));
        }
    }

    /// Sends a command that a person caused, and logs `line` once mpv answers.
    fn request(&mut self, line: &str, command: Command) {
        let line = requests::sent(line, &command);
        if !self.connected {
            self.log(format!(
                "{line}, not delivered, because mpv's socket is not open"
            ));
            return;
        }
        let id = self.requests.add(line);
        self.effects
            .push(Effect::Mpv(mpv_ipc::command(id, command)));
    }

    /// Carries out a step of the subtitle choice, and those that follow at once.
    fn choose(&mut self, now: Now, mut next: subtitles::Next) {
        loop {
            match next {
                subtitles::Next::Ask(property) => {
                    let id = self.requests.id();
                    let command = mpv_ipc::get_property(property);
                    self.effects
                        .push(Effect::Mpv(mpv_ipc::command(id, command)));
                    if let Some(choices) = &mut self.choices {
                        choices.asked(id, now.elapsed);
                    }
                    return;
                }
                subtitles::Next::Say(line) => self.log(line),
                subtitles::Next::Set(line, command) => self.request(&line, command),
                subtitles::Next::Nothing => {}
            }
            next = match &mut self.choices {
                Some(choices) => choices.start(),
                None => return,
            };
            if next == subtitles::Next::Nothing {
                return;
            }
        }
    }

    fn with_decode(&self, change: impl FnOnce(&mut Decode)) {
        change(&mut self.decode.lock().unwrap_or_else(PoisonError::into_inner));
    }
}

/// The JSON of a message. Its types always have one.
fn json(message: &impl serde::Serialize) -> Vec<u8> {
    serde_json::to_vec(message).unwrap_or_default()
}
