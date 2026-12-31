//! Each feed for a script: what the script does with it, and what a take has.

use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Arc, Mutex};

use serde::de::DeserializeOwned;
use serde_json::{Value, json};
use studio_control::chords::{HeardChords, PastChord};
use studio_control::clock::Going;
use studio_control::feeds::chords::{ChordFeed, Place};
use studio_control::feeds::conductor::ConductorFeed;
use studio_control::feeds::http::Client;
use studio_control::feeds::listener::ListenerFeed;
use studio_control::feeds::player::{Outcome, PlayerFeed};
use studio_control::feeds::recorder::RecorderFeed;
use studio_control::feeds::sounds::{Session, SoundFinder};
use studio_control::feeds::splitter::SplitterFeed;
use studio_control::feeds::tuner::{self, TunerFeed};
use studio_control::feeds::{Log, Tell};
use studio_control::keys::KeyPress;
use studio_control::now::Clock;
use studio_control::player::Do as Kind;
use studio_control::room::pads::PadWiring;
use studio_control::time::Time;

use super::script::{Do, Setup, Step};

const ADDRESS: &str = "10.0.0.7:8080";

/// What a feed gets from control.
#[derive(Clone)]
pub struct Room {
    pub client: Client,
    pub clock: Clock,
    pub told: Arc<AtomicBool>,
    pub logs: Arc<Mutex<Vec<String>>>,
}

impl Room {
    pub fn new(client: Client) -> Self {
        Self {
            client,
            clock: Clock::at(Time::from_nanoseconds(1_800_000_000_000_000_000)),
            told: Arc::default(),
            logs: Arc::default(),
        }
    }

    fn tell(&self) -> Tell {
        let told = self.told.clone();
        Arc::new(move || told.store(true, Ordering::Relaxed))
    }

    fn log(&self) -> Log {
        let logs = self.logs.clone();
        Arc::new(move |line| logs.lock().unwrap().push(line))
    }

    /// Returns the nanoseconds since the start, and nothing for no time.
    fn since(&self, at: Time) -> Option<i64> {
        (!at.is_never()).then(|| (at - self.clock.began()).as_nanoseconds())
    }

    fn milliseconds(&self, at: Time) -> Option<i64> {
        self.since(at).map(|since| since / 1_000_000)
    }
}

pub trait Feed {
    fn act(&mut self, _: &Step) {}
    fn take(&mut self) -> Value;
}

pub fn start(name: &str, setup: &Setup, room: Room) -> Box<dyn Feed> {
    let address = ADDRESS.to_owned();
    let (client, clock) = (room.client.clone(), room.clock.clone());
    match name {
        "splitter" => Box::new(SplitterFeed::start(
            client,
            address,
            room.tell(),
            room.log(),
        )),
        "tuner" => {
            let channels = setup.channels.iter().map(|each| tuner::Channel {
                number: each.number,
                name: each.name.clone(),
            });
            let wish = tuner::Wish {
                source: setup.source.clone(),
                channels: channels.collect(),
            };
            let feed = TunerFeed::start(client, address, wish, clock, room.tell());
            Box::new((feed, room))
        }
        "conductor" => {
            let feed = ConductorFeed::start(client, address, clock, room.tell());
            Box::new((feed, room))
        }
        "chords" => {
            let place = Place {
                address,
                splitter: String::new(),
            };
            let feed = ChordFeed::start(client, place, HeardChords::default(), clock, room.tell());
            Box::new((feed, room))
        }
        "recorder" => {
            let feed = RecorderFeed::start(client, address, setup.tracks, clock, room.tell());
            Box::new((feed, room))
        }
        "listener" => {
            let hits = Arc::new(Mutex::new(vec![]));
            let pads = (!setup.port.is_empty()).then(|| PadWiring {
                port: setup.port.clone(),
                channel: setup.channel,
                codes: setup.codes.clone(),
                ..PadWiring::default()
            });
            let hit = {
                let hits = hits.clone();
                Arc::new(move |key| hits.lock().unwrap().push(key))
            };
            let feed = ListenerFeed::start(client, address, pads, clock, hit, room.tell());
            Box::new(Listener { feed, hits, room })
        }
        "player" => {
            let feed = PlayerFeed::start(client, clock, room.tell(), room.log());
            Box::new((feed, room))
        }
        "sounds" => Box::new(Sounds {
            finder: SoundFinder::new(&client, room.tell(), room.log()),
            uid: String::new(),
        }),
        _ => panic!("there is no feed {name}"),
    }
}

fn body<T: DeserializeOwned>(step: &Step) -> T {
    serde_json::from_value(step.body.clone().unwrap()).unwrap()
}

impl Feed for SplitterFeed {
    fn act(&mut self, step: &Step) {
        match step.r#do {
            Do::Tell => self.tell(step.direct, step.names.clone()),
            Do::Shown => self.shown(),
            _ => {}
        }
    }

    fn take(&mut self) -> Value {
        let taken = SplitterFeed::take(self);
        let state = taken.state.map(|state| {
            let parts = state.parts.iter();
            let parts: Vec<_> = parts
                .map(|part| json!([part.name, part.key, part.out]))
                .collect();
            json!({
                "state": state.state, "message": state.message, "delay": state.delay,
                "model": state.model, "parts": parts,
                "song": [state.backing.left, state.backing.right],
                "heard": [state.heard.left, state.heard.right],
            })
        });
        json!({"state": state, "heard": taken.heard, "backing": taken.backing})
    }
}

impl Feed for (TunerFeed, Room) {
    fn take(&mut self) -> Value {
        let (said, room) = (self.0.take(), &self.1);
        json!({
            "state": said.state, "message": said.message, "pitches": said.pitches,
            "at": room.milliseconds(said.at), "several": said.several,
            "playedAt": room.milliseconds(said.played_at),
            "answeredAt": room.milliseconds(said.answered_at),
        })
    }
}

impl Feed for (ConductorFeed, Room) {
    fn take(&mut self) -> Value {
        let (said, room) = (self.0.take(), &self.1);
        json!({
            "state": word(said.state), "run": said.run, "reason": said.reason,
            "message": said.message,
            "tempo": [said.tempo.beats_per_minute, said.tempo.beats, said.tempo.unit],
            "bar": said.bar, "beats": said.beats, "beatsAt": room.milliseconds(said.beats_at),
            "lostAt": room.milliseconds(said.lost_at), "deaf": said.deaf,
        })
    }
}

fn word(going: Going) -> &'static str {
    match going {
        Going::Unknown => "",
        Going::Stopped => "stopped",
        Going::Starting => "starting",
        Going::Running => "running",
        Going::Stopping => "stopping",
        Going::Connecting => "connecting",
        Going::Other => "failed",
    }
}

impl Feed for (ChordFeed, Room) {
    fn act(&mut self, step: &Step) {
        if step.r#do == Do::Place {
            let place = Place {
                splitter: step.splitter.clone(),
                ..self.0.place.clone()
            };
            let (last, room) = (self.0.take(), &self.1);
            self.0 = ChordFeed::start(
                room.client.clone(),
                place,
                last,
                room.clock.clone(),
                room.tell(),
            );
        }
    }

    fn take(&mut self) -> Value {
        let room = &self.1;
        let past = |chords: &[PastChord]| -> Vec<_> {
            let chords = chords.iter();
            chords
                .map(|each| json!([each.name, room.since(each.from), room.since(each.to)]))
                .collect()
        };
        let heard = self.0.take();
        let inputs = heard.0.iter().map(|each| {
            let form = each.form.as_ref().map(|form| {
                json!({
                    "halves": form.halves, "began": room.since(form.began),
                    "bar": form.bar.as_nanoseconds(), "middle": form.middle,
                })
            });
            let held = Some(&each.held).filter(|held| !held.name.is_empty());
            json!({
                "input": each.input, "heardAt": room.since(each.heard_at),
                "now": each.now, "from": room.since(each.from),
                "soundedAt": room.since(each.sounded_at),
                "next": each.next, "at": room.since(each.at),
                "past": past(&each.past), "form": form,
                "held": held.map(|held| past(std::slice::from_ref(held))),
            })
        });
        inputs.collect()
    }
}

impl Feed for (RecorderFeed, Room) {
    fn take(&mut self) -> Value {
        let ((heard, levels), room) = (self.0.take(), &self.1);
        let state = heard.state.map(|state| {
            let notes = state.notes.iter();
            let notes: Vec<_> = notes
                .map(|(name, notes)| json!([name, notes.capturing]))
                .collect();
            let clock = state.clock.map(|clock| {
                json!({
                    "id": clock.id, "cookie": clock.cookie, "position": clock.position,
                    "nanoseconds": clock.nanoseconds, "frame": clock.frame,
                })
            });
            json!({
                "capturing": state.capturing, "reason": state.reason,
                "message": state.message, "started": state.started_at.is_some(),
                "frames": state.frames, "sampleRate": state.sample_rate, "gaps": state.gaps,
                "free": state.outbox_free_bytes, "notes": notes, "clock": clock,
            })
        });
        let tracks = 0..levels.peaks().len();
        json!({
            "state": state, "stateAt": room.milliseconds(heard.state_at), "lost": heard.lost,
            "peaksAt": room.milliseconds(heard.peaks_at), "low": heard.warnings.low,
            "slow": heard.warnings.slow, "peaks": levels.peaks(),
            "rms": tracks.filter_map(|track| levels.rms(track)).collect::<Vec<_>>(),
            "since": room.milliseconds(heard.since),
        })
    }
}

struct Listener {
    feed: ListenerFeed,
    hits: Arc<Mutex<Vec<KeyPress>>>,
    room: Room,
}

impl Feed for Listener {
    fn take(&mut self) -> Value {
        let ports = ["keys".to_owned(), "pads".to_owned()];
        let now = self.room.clock.now();
        let (channels, connected, played_at) = self.feed.read(|book| {
            let taken = (book.view(&ports), book.connected(&ports), book.played_at);
            book.sent(now);
            taken
        });
        let (works, presses) = self.feed.pads_work();
        let hits = std::mem::take(&mut *self.hits.lock().unwrap());
        let hits: Vec<_> = hits
            .iter()
            .map(|key| json!([key.code, key.pad, self.room.milliseconds(key.at)]))
            .collect();
        json!({
            "channels": channels,
            "connected": [connected.unwrap_or(false), connected.is_some()],
            "playedAt": self.room.milliseconds(played_at),
            "works": works, "takesPresses": presses, "hits": hits,
        })
    }
}

impl Feed for (PlayerFeed, Room) {
    fn act(&mut self, step: &Step) {
        match step.r#do {
            Do::Connect => self.0.connect(&step.address),
            Do::Load => self.0.load(&body(step)),
            Do::Mix => self.0.mix(&body(step)),
            Do::Unload => self.0.unload(),
            Do::Play => self.0.play(body(step)),
            _ => {}
        }
    }

    fn take(&mut self) -> Value {
        let (heard, room) = (self.0.take(), &self.1);
        let state = heard.state.map(|said| {
            json!({
                "state": said.state, "song": said.song, "run": said.run, "at": said.at,
                "anchors": said.anchors.len(),
            })
        });
        let mut answers: Vec<_> = heard.answers.iter().map(words).collect();
        answers.sort();
        json!({
            "state": state, "heardAt": room.milliseconds(heard.heard_at),
            "connected": heard.connected, "problem": heard.problem, "answers": answers,
        })
    }
}

fn words(answer: &studio_control::feeds::player::Answer) -> String {
    let kind = match answer.command.r#do {
        Kind::Listen => "listen",
        Kind::Jump => "jump",
        Kind::Take => "take",
        Kind::Stop => "stop",
    };
    let outcome = match answer.outcome {
        Outcome::Accepted => "accepted",
        Outcome::Refused => "refused",
        Outcome::NotNow => "notNow",
        Outcome::NoSink => "noSink",
        Outcome::Gone => "gone",
        Outcome::Slow => "slow",
        Outcome::Withdrawn => "withdrawn",
    };
    let words = format!("{kind} {} {outcome} {}", answer.command.run, answer.message);
    words.trim_end().to_owned()
}

struct Sounds {
    finder: SoundFinder,
    uid: String,
}

impl Feed for Sounds {
    fn act(&mut self, step: &Step) {
        if step.r#do != Do::Find {
            return;
        }
        let session = step.body.as_ref().map(|body| {
            let text = |name: &str| body[name].as_str().unwrap_or_default().to_owned();
            Session {
                uid: text("uid"),
                directory: text("directory"),
                pods: text("pods"),
                pods_directory: text("podsDirectory"),
            }
        });
        self.finder.find(&step.address, session.as_ref());
        self.uid = session.map(|session| session.uid).unwrap_or_default();
    }

    fn take(&mut self) -> Value {
        let taken = self.finder.take(&self.uid);
        let (known, why) = match &taken {
            Ok(found) => (Some(found), ""),
            Err(why) => (None, why.as_str()),
        };
        let spans = known.iter().flat_map(|found| &found.spans);
        let spans: serde_json::Map<_, _> = spans
            .map(|(track, span)| (track.clone(), json!([span.from, span.to, span.heard])))
            .collect();
        let delay = known.map_or(0, |found| found.delay);
        json!({"found": known.is_some(), "spans": spans, "delay": delay, "why": why})
    }
}
