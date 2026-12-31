//! Goes through an evening: what came from the cluster, the recorder, the listeners, the tuner,
//! and the splitter goes in, and each picture has to be the one of the file.

use std::sync::Arc;

use std::collections::HashMap;

use recording::{Mixer, Sequencer, Synthesizer};
use screen_contract::{Line, PlayAlongPart};
use serde::de::DeserializeOwned;
use serde_json::{Value, json};

use crate::recorder::OnScreen;
use crate::room::dark::Darkness;
use crate::room::hearing::{Hearing, RecorderState};
use crate::room::levels::{Meters, Presence};
use crate::room::live::Live;
use crate::room::live_view::LiveView;
use crate::room::loudness::Loudness;
use crate::room::notebook::{Notebook, Notes};
use crate::room::pads::{PadReader, PadWiring, PadsLost};
use crate::room::picture::{self, Moment};
use crate::room::played_parts::{PlayedParts, Players};
use crate::room::sight::{Objects, Sight, see};
use crate::room::song::{self, Song};
use crate::room::steady::steady;
use crate::room::tuner::{self, Tuning};
use crate::time::Time;

type Result<T = ()> = std::result::Result<T, String>;

/// Replays a file, and returns how many pictures agree.
pub fn replay(text: &str) -> Result<usize> {
    let mut evening = Evening::default();
    let mut before: HashMap<String, Value> = HashMap::new();
    for (index, line) in text.lines().enumerate() {
        let mut event: Value = serde_json::from_str(line).map_err(|error| error.to_string())?;
        // `as` has the fields that are as in the last step of this kind, so that a file is small.
        let kind = event["op"].to_string();
        let same: Vec<String> = get(&event["as"]);
        for name in same {
            event[&name] = before[&kind][&name].clone();
        }
        before.insert(kind, event.clone());
        let op = event["op"].as_str().unwrap_or_default().to_owned();
        let failed = |why| format!("line {}, {op}: {why}", index + 1);
        evening.step(&op, &event).map_err(failed)?;
    }
    Ok(evening.pictures)
}

#[derive(Default)]
struct Evening {
    pictures: usize,
    feeds: HashMap<u64, Feed>,
    recorders: HashMap<u64, Recorder>,
    rooms: HashMap<u64, Room>,
}

/// The listener of one address.
struct Feed {
    book: Notebook,
    pads: PadReader,
}

/// The recorder of one session.
struct Recorder {
    tracks: usize,
    heard: Hearing,
    levels: Loudness,
}

#[derive(Default)]
struct Room {
    objects: Objects,
    sight: Sight,
    view: LiveView,
    meters: Meters,
    parts: PlayedParts,
    presence: Presence,
    dark: Darkness,
    tuning: Tuning,
    song: Song,
    pads_lost: PadsLost,
    heard: Hearing,
    loud: Loudness,
}

fn time(value: &Value) -> Time {
    value.as_i64().map_or(Time::NEVER, Time::from_nanoseconds)
}

fn text(value: &Value) -> &str {
    value.as_str().unwrap_or_default()
}

fn flag(value: &Value) -> bool {
    value.as_bool().unwrap_or_default()
}

/// Reads a value as Go does: a field that is null is like none.
fn get<T: DeserializeOwned + Default>(value: &Value) -> T {
    let mut value = value.clone();
    without_nulls(&mut value);
    if value.is_null() {
        return T::default();
    }
    serde_json::from_value(value).expect("the value has the shape of its type")
}

fn without_nulls(value: &mut Value) {
    match value {
        Value::Object(fields) => {
            fields.retain(|_, field| !field.is_null());
            fields.values_mut().for_each(without_nulls);
        }
        Value::Array(values) => values.iter_mut().for_each(without_nulls),
        _ => {}
    }
}

/// Compares two documents. 440 is the same number as 440.0, and a missing field isn't an empty
/// one.
fn same(path: &str, got: &Value, want: &Value) -> Result {
    match (got, want) {
        (Value::Object(got), Value::Object(want)) => {
            for name in got.keys().chain(want.keys()) {
                let path = format!("{path}.{name}");
                match (got.get(name), want.get(name)) {
                    (Some(got), Some(want)) => same(&path, got, want)?,
                    (got, want) => return Err(format!("{path} is {got:?}, want {want:?}")),
                }
            }
            Ok(())
        }
        (Value::Array(got), Value::Array(want)) if got.len() == want.len() => got
            .iter()
            .zip(want)
            .enumerate()
            .try_for_each(|(index, (got, want))| same(&format!("{path}[{index}]"), got, want)),
        _ if got == want => Ok(()),
        _ => Err(format!("{path} is {got}, want {want}")),
    }
}

fn written(value: impl serde::Serialize) -> Value {
    crate::encoding::as_sent(value)
}

fn wires(wired: Option<&PadWiring>) -> Value {
    wired.map_or(Value::Null, |wired| {
        json!({"port": wired.port, "channel": wired.channel, "plays": wired.plays, "codes": wired.codes})
    })
}

fn wiring(value: &Value) -> Option<PadWiring> {
    value.is_object().then(|| PadWiring {
        port: text(&value["port"]).into(),
        channel: value["channel"].as_i64().unwrap_or_default(),
        plays: get(&value["plays"]),
        codes: get(&value["codes"]),
    })
}

/// The place of an input in the levels of a mixer, which has 16.
fn place(signal: &str) -> Option<usize> {
    let number: usize = signal.strip_prefix("Ch")?.parse().ok()?;
    number.checked_sub(1).filter(|place| *place < 16)
}

fn keys(keys: impl IntoIterator<Item = crate::keys::KeyPress>) -> Value {
    let pairs = keys.into_iter().map(|key| {
        let at = (key.at - Time::from_nanoseconds(0)).as_nanoseconds();
        json!([key.code, at])
    });
    pairs.collect()
}

fn tuned(value: &Value) -> Option<(tuner::Said<'_>, Vec<f64>)> {
    value.is_object().then(|| {
        let said = tuner::Said {
            state: text(&value["state"]),
            message: text(&value["message"]),
            pitches: &[],
            at: time(&value["at"]),
            answered_at: time(&value["answeredAt"]),
        };
        (said, get(&value["pitches"]))
    })
}

impl Evening {
    fn step(&mut self, op: &str, event: &Value) -> Result {
        let of = event["of"].as_u64().unwrap_or_default();
        let now = time(&event["now"]);
        match op {
            "feed" => {
                let began = time(&event["began"]);
                let pads = PadReader::new(wiring(&event["wires"]), began);
                let book = Notebook::new(began);
                self.feeds.insert(of, Feed { book, pads });
                Ok(())
            }
            "asks" | "ends" | "line" | "settle" => {
                let feed = self.feeds.get_mut(&of).ok_or("nobody started the feed")?;
                feed.step(op, event, now)
            }
            "recorder" | "state" | "lose" | "levels" => self.recorder(op, of, event, now),
            "takeLevels" => {
                let room = self.rooms.entry(of).or_default();
                let feed = event["feed"].as_u64();
                let Some(feed) = feed.and_then(|id| self.recorders.get_mut(&id)) else {
                    (room.heard, room.loud) = Default::default();
                    return Ok(());
                };
                room.loud.add(&std::mem::take(&mut feed.levels));
                room.heard = feed.heard.clone();
                room.heard.measure(&room.loud);
                same_list("peaks", &room.heard.peaks, &event["peaks"])?;
                same_list("rms", &room.heard.rms, &event["rms"])
            }
            "sent" => {
                let room = self.rooms.entry(of).or_default();
                room.meters.sent();
                room.loud.shown = true;
                if let Some(feed) = feed_of(&mut self.feeds, &event["notes"]) {
                    for note in feed.book.sent(now) {
                        feed.book.remember(note, now);
                    }
                }
                if let Some(feed) = feed_of(&mut self.feeds, &event["sequenced"]) {
                    feed.book.sent(now);
                }
                Ok(())
            }
            "padsLost" => {
                let feed = feed_of(&mut self.feeds, &event["notes"]);
                let works = feed.map_or((false, false), |feed| feed.pads.works(now));
                let works = (!flag(&event["none"])).then_some(works);
                let lost = self.rooms.entry(of).or_default().pads_lost.look(works, now);
                same("lost", &lost.into(), &event["lost"])
            }
            "show" => {
                let room = self.rooms.entry(of).or_default();
                let notes = event["notes"]
                    .as_u64()
                    .and_then(|id| self.feeds.remove(&id));
                let sequenced = event["sequenced"].as_u64();
                let sequenced = sequenced.and_then(|id| self.feeds.remove(&id));
                let mut feeds = [notes, sequenced];
                let result = room.show(event, now, &mut feeds);
                for (feed, name) in feeds.into_iter().zip(["notes", "sequenced"]) {
                    if let (Some(feed), Some(id)) = (feed, event[name].as_u64()) {
                        self.feeds.insert(id, feed);
                    }
                }
                self.pictures += 1;
                result
            }
            _ => self.rooms.entry(of).or_default().step(op, event, now),
        }
    }

    fn recorder(&mut self, op: &str, of: u64, event: &Value, now: Time) -> Result {
        if op == "recorder" {
            let recorder = Recorder {
                tracks: get(&event["tracks"]),
                heard: Hearing {
                    since: now,
                    ..Hearing::default()
                },
                levels: Loudness::default(),
            };
            self.recorders.insert(of, recorder);
            return Ok(());
        }
        let feed = self.recorders.get_mut(&of);
        let feed = feed.ok_or("nobody started the recorder")?;
        match op {
            "state" => {
                let state: RecorderState = get(&event["line"]);
                feed.heard.hear(state, feed.tracks, now);
                let warnings = &feed.heard.warnings;
                same("slow", &warnings.slow.clone().into(), &event["slow"])?;
                same("low", &warnings.low.into(), &event["low"])
            }
            "lose" => {
                feed.heard.lose();
                Ok(())
            }
            _ => {
                let [peaks, rms]: [Vec<f64>; 2] = [get(&event["peaks"]), get(&event["rms"])];
                feed.levels.add(&Loudness::measured(&peaks, &rms));
                feed.heard.peaks_at = now;
                Ok(())
            }
        }
    }
}

fn feed_of<'a>(feeds: &'a mut HashMap<u64, Feed>, id: &Value) -> Option<&'a mut Feed> {
    feeds.get_mut(&id.as_u64()?)
}

fn same_list(name: &str, got: &[f64], want: &Value) -> Result {
    same(name, &written(got), &written(get::<Vec<f64>>(want)))
}

impl Feed {
    fn step(&mut self, op: &str, event: &Value, now: Time) -> Result {
        match op {
            "asks" => self.pads.asks(now),
            "ends" => {
                self.book.close(now);
                self.pads.ends();
            }
            "settle" => return same("keys", &keys(self.pads.settle(now)), &event["keys"]),
            _ => {
                let mut line: Notes = get(&event["line"]);
                let hits = self.pads.hear(&mut line, now);
                let problem = hits.as_ref().err().cloned().unwrap_or_default();
                same("problem", &problem.into(), &event["problem"])?;
                if let Ok(hits) = hits {
                    self.book.hear(line, now);
                    return same("keys", &keys(hits), &event["keys"]);
                }
            }
        }
        Ok(())
    }
}

impl Room {
    fn step(&mut self, op: &str, event: &Value, now: Time) -> Result {
        match op {
            "see" => self.see(event),
            "view" => self.look(event),
            "meter" => {
                let levels = Loudness::measured(&get::<Vec<f64>>(&event["peaks"]), &[]);
                let address = text(&event["address"]);
                self.meters.hear(address, &levels, time(&event["at"]));
                Ok(())
            }
            "followSong" => {
                self.song.follow(now);
                Ok(())
            }
            "hearSong" => {
                self.song.hear(event["state"].as_str(), now);
                Ok(())
            }
            "lightUp" => {
                self.dark.light_up();
                Ok(())
            }
            "lookTuner" => {
                let said = tuned(&event["said"]);
                let said = said
                    .as_ref()
                    .map(|(said, pitches)| tuner::Said { pitches, ..*said });
                let recorder = self.sight.recorder.as_ref();
                let studio = self.objects.studio_of(recorder);
                let blocked = &self.sight.blocked;
                let follow = self.tuning.look(recorder, studio, blocked, said, now);
                same("address", &follow.address.clone().into(), &event["address"])?;
                if follow.address.is_empty() {
                    return Ok(());
                }
                same("source", &follow.wish.source.into(), &event["source"])?;
                let channels = follow.wish.channels.iter();
                let channels: Value = channels
                    .map(|channel| json!([channel.number, channel.name]))
                    .collect();
                same("channels", &channels, &event["channels"])
            }
            _ => Err("nobody knows this step".into()),
        }
    }

    fn see(&mut self, event: &Value) -> Result {
        self.objects = Objects {
            recorders: get(&event["recorders"]),
            recordings: get(&event["recordings"]),
            studios: get(&event["studios"]),
            studio_kind_missing: flag(&event["missing"]),
        };
        let (namespace, name) = (text(&event["namespace"]), text(&event["name"]));
        self.sight = see(namespace, name, &self.objects);
        let sight = &self.sight;
        let name = |session: &Option<recording::Recording>| {
            let session = session.as_ref();
            written(session.map(|session| &session.metadata.name))
        };
        let tracks: Vec<_> = sight
            .tracks
            .iter()
            .map(|track| json!([track.number, track.name]))
            .collect();
        let tracks = if tracks.is_empty() {
            Value::Null
        } else {
            tracks.into()
        };
        same("known", &sight.recorder.is_some().into(), &event["known"])?;
        same("tracks", &tracks, &event["tracks"])?;
        same("blocked", &sight.blocked.clone().into(), &event["blocked"])?;
        same("shown", &name(&sight.shown), &event["shown"])?;
        same("last", &name(&sight.last), &event["last"])?;
        same("unsaved", &name(&sight.unsaved), &event["unsaved"])
    }

    fn look(&mut self, event: &Value) -> Result {
        let recorder = self.sight.recorder.as_ref();
        let studio = self.objects.studio_of(recorder);
        let shows = recorder.map(|recorder| recorder.spec.shows());
        let mixers: Vec<Mixer> = get(&event["mixers"]);
        let synthesizers: Vec<Synthesizer> = get(&event["synthesizers"]);
        let shows = shows.unwrap_or_default();
        self.view = LiveView::of(shows, studio, &mixers, &synthesizers, place);
        let addresses: Vec<String> = get(&event["addresses"]);
        if !flag(&event["measures"]) {
            let mine = written(self.view.addresses());
            same("addresses", &mine, &written(&addresses))?;
        }
        self.meters
            .keep(|address| addresses.iter().any(|each| each == address));
        let wired = PadWiring::of(recorder, studio);
        same("wires", &wires(wired.as_ref()), &event["wires"])
    }

    fn show(&mut self, event: &Value, now: Time, feeds: &mut [Option<Feed>; 2]) -> Result {
        let [notes, sequenced] = feeds;
        self.is_heard(&event["heard"])?;
        let said = &event["moment"];
        let moment = Moment {
            now,
            reachable: flag(&said["reachable"]),
            since: time(&said["since"]),
            seconds: said["seconds"].as_f64().unwrap_or_default(),
            gaps: get(&said["gaps"]),
            complaint: text(&said["complaint"]).into(),
            keyboard_lost: flag(&said["keyboardLost"]),
            pads_lost: flag(&said["padsLost"]),
            cant_start: flag(&said["cantStart"]),
        };
        let recorder = self.sight.recorder.as_ref();
        let studio = self.objects.studio_of(recorder);

        let mut line = picture::draw(&self.sight, &self.heard, &moment);
        let sequencers: Vec<Arc<Sequencer>> = get(&event["sequencers"]);
        let all: Vec<Arc<Sequencer>> = get(&event["all"]);
        let holds: Vec<bool> = get(&event["holds"]);
        let held = |sequencer: &Sequencer| {
            let mut pairs = all.iter().zip(&holds);
            pairs.any(|(each, holds)| *holds && each.metadata.name == sequencer.metadata.name)
        };
        let live = Live {
            began: time(&event["began"]),
            now,
            recorder,
            shown: self.sight.shown.as_ref(),
            heard: &self.heard,
            view: &self.view,
            meters: &self.meters,
            sequencers: &sequencers,
            players: Players {
                sequencers: &all,
                holds: &held,
            },
            clock_goes: flag(&event["goes"]),
        };
        let mut played_at = None;
        let keyboards = notes.as_mut().map(|feed| {
            played_at = Some(feed.book.played_at);
            &mut feed.book
        });
        let played = sequenced.as_mut().map(|feed| &mut feed.book);
        live.draw(&mut line, &mut self.parts, keyboards, played);
        let tuned_now = tuned(&event["tuned"]);
        let said = tuned_now
            .as_ref()
            .map(|(said, pitches)| tuner::Said { pitches, ..*said });
        self.tuning.draw(&mut line, recorder, studio, said, now);
        same("room", &written(&line), &event["room"])?;

        let backing = &event["backing"];
        let state = &backing["state"];
        let parts = state["parts"].as_array().into_iter().flatten();
        let parts = parts.map(|part| PlayAlongPart {
            name: text(&part["name"]).into(),
            key: text(&part["key"]).into(),
            out: flag(&part["out"]),
        });
        let sides = |value: &Value| -> Option<[f64; 2]> {
            let levels: Vec<f64> = get(value);
            levels.try_into().ok()
        };
        let said = state.is_object().then(|| song::Said {
            state: text(&state["state"]),
            message: text(&state["message"]),
            delay: state["delay"].as_f64(),
            parts: parts.collect(),
            heard: sides(&backing["heard"]),
        });
        let room = song::Room {
            recorder,
            studio,
            shown: self.sight.shown.as_ref(),
            reachable: moment.reachable,
        };
        self.song
            .draw(&mut line, room, backing.is_object(), said.as_ref(), now);
        same("song", &written(&line.play_along), &event["song"])?;

        self.goes_dark(event, now, played_at)
    }

    fn is_heard(&self, want: &Value) -> Result {
        let heard = &self.heard;
        if heard.state != want["state"].is_object().then(|| get(&want["state"])) {
            return Err(format!("heard {:?}, want {}", heard.state, want["state"]));
        }
        same("lost", &heard.lost.into(), &want["lost"])?;
        for (name, at) in [
            ("since", heard.since),
            ("stateAt", heard.state_at),
            ("peaksAt", heard.peaks_at),
        ] {
            if at != time(&want[name]) {
                return Err(format!("{name} is {at:?}, want {}", want[name]));
            }
        }
        same_list("peaks", &heard.peaks, &want["peaks"])?;
        same_list("rms", &heard.rms, &want["rms"])
    }

    /// Checks the whole line of the Go program, and what follows from it.
    fn goes_dark(&mut self, event: &Value, now: Time, played_at: Option<Time>) -> Result {
        let line: Line = serde_json::from_value(event["final"].clone())
            .map_err(|error| format!("the line can't be read: {error}"))?;
        same("final", &written(&line), &event["final"])?;
        let without_plays = |mut value: Value| {
            let list = value["sequencers"].as_array_mut().into_iter().flatten();
            for each in list {
                each["plays"] = Value::Null;
            }
            value
        };
        let shown = Line {
            dark: flag(&event["dark"]),
            ..line.clone()
        };
        let quiet = without_plays(written(steady(&shown)));
        same("steady", &quiet, &without_plays(event["steady"].clone()))?;

        let backing = &event["backing"];
        let peaks: Vec<f64> = get(&backing["backing"]);
        let peaks = backing["state"].is_object().then_some(&peaks[..]);
        let sounds = self.song.sounds(peaks);
        let tuned = &event["tuned"];
        let tuned_at = tuned.is_object().then(|| time(&tuned["playedAt"]));
        let does = self
            .presence
            .look(&self.view, &self.meters, played_at, tuned_at, sounds, now);
        same("does", &json!([does.plays, does.sounds]), &event["does"])?;
        let waits = flag(&event["waits"]);
        let recorder = self.sight.recorder.as_ref();
        let dark = self.dark.covers(&line, recorder, waits, does, now);
        same("dark", &dark.into(), &event["dark"])?;
        let due = self.dark.due.map(|due| due.as_nanoseconds());
        same("due", &written(due), &event["due"])
    }
}
