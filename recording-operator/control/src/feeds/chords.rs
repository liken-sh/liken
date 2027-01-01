//! The connection to the chord finder, which hears the inputs of the studio and names their
//! chords. `testdata/feeds/chords.jsonl` has examples of its lines.
//!
//! The chords stay for the short time that another connection takes, so nobody sees that
//! there is one. The line on the page ends by itself when nobody says any more that something
//! sounds.

use std::sync::{Arc, Mutex};
use std::time::Duration;

use chord::Chord;
use serde::Deserialize;

use super::http::{Client, query};
use super::lines::{Following, Hears, LineStream};
use super::{Tell, lock, read};
use crate::chords::{HeardChords, LONGEST_LOOP, PastChord, SongChords, SongForm};
use crate::now::Clock;
use crate::numbers::real;
use crate::room::remote_clock::RemoteClock;
use crate::time::{Span, Time};

/// How long the program can say nothing. It sends a line at least each second.
const SILENCE: Duration = Duration::from_secs(3);

/// How long the last chord in `heard` goes on after the held one began when the two are the
/// same. The beginning of a chord can move a little.
const HELD_IS_HEARD: Span = Span::millis(200);

/// More than any music has.
const LONGEST_METER: i64 = 64;

/// One line of the stream. The times are nanoseconds on the clock of the program's machine.
#[derive(Default, Deserialize)]
#[serde(default)]
struct Line {
    time: i64,
    inputs: Vec<Input>,
}

#[derive(Default, Deserialize)]
#[serde(default)]
struct Input {
    name: String,
    now: Option<Sounding>,
    next: Option<Coming>,
    heard: Vec<Over>,
    beat: i64,
    form: Option<Form>,
    strikes: Vec<i64>,
}

#[derive(Default, Deserialize)]
#[serde(default)]
struct Sounding {
    name: String,
    from: i64,
    sure: bool,
}

#[derive(Default, Deserialize)]
#[serde(default)]
struct Coming {
    name: String,
    at: i64,
    sure: bool,
}

#[derive(Default, Deserialize)]
#[serde(default)]
struct Over {
    name: String,
    from: i64,
    to: i64,
    sure: bool,
}

#[derive(Default, Deserialize)]
#[serde(default)]
struct Form {
    beats: i64,
    meter: i64,
    began: i64,
    chords: Vec<Placed>,
}

#[derive(Default, Deserialize)]
#[serde(default)]
struct Placed {
    name: String,
    beat: i64,
}

/// Returns a name that the page can show, or an empty one.
fn sure_name(name: String, sure: bool) -> String {
    if sure && name.parse::<Chord>().is_ok() {
        name
    } else {
        String::new()
    }
}

impl Input {
    /// Returns what a line says about one input. `before` is what the line before it said.
    fn read(
        self,
        before: Option<&SongChords>,
        local: impl Fn(i64) -> Time,
        arrival: Time,
    ) -> SongChords {
        let mut next = SongChords {
            form: self.form(&local),
            input: self.name,
            heard_at: arrival,
            sounded_at: before.map_or(Time::NEVER, |before| before.sounded_at),
            strikes: self.strikes.iter().copied().map(&local).collect(),
            ..SongChords::default()
        };
        if let Some(now) = self.now {
            next.now = sure_name(now.name, now.sure);
            (next.from, next.sounded_at) = (local(now.from), arrival);
        }
        if let Some(after) = self.next {
            next.next = sure_name(after.name, after.sure);
            if !next.next.is_empty() {
                next.at = local(after.at);
            }
        }
        for each in self.heard {
            let name = sure_name(each.name, each.sure);
            if !name.is_empty() {
                let (from, to) = (local(each.from), local(each.to));
                next.past.push(PastChord { name, from, to });
            }
        }
        hold(&mut next, before, arrival);
        next
    }

    /// Returns the form, when it fits on the line of a loop.
    fn form(&self, local: impl Fn(i64) -> Time) -> Option<SongForm> {
        let form = self.form.as_ref()?;
        if self.beat <= 0
            || form.began == 0
            || !(2..=LONGEST_METER).contains(&form.meter)
            || form.beats % form.meter != 0
        {
            return None;
        }
        let bars = usize::try_from(form.beats / form.meter).ok()?;
        if !(1..=LONGEST_LOOP).contains(&bars) {
            return None;
        }
        // The second chord of a bar begins in its middle, as in a loop.
        let half = (form.meter + 1) / 2;
        let mut halves = vec![String::new(); 2 * bars];
        for each in &form.chords {
            let name = sure_name(each.name.clone(), true);
            if !(0..form.beats).contains(&each.beat) || name.is_empty() {
                return None;
            }
            let second = i64::from(each.beat % form.meter >= half);
            halves[usize::try_from(2 * (each.beat / form.meter) + second).ok()?] = name;
        }
        (!form.chords.is_empty()).then(|| SongForm {
            halves,
            began: local(form.began),
            // A beat without an end goes around, as a number of the machine does.
            bar: Span::nanoseconds(self.beat.wrapping_mul(form.meter)),
            middle: real(half) / real(form.meter),
        })
    }
}

/// Keeps the chord that the finder isn't sure of any more. The finder has it in `past` only
/// when it knows when the chord ended, some tenths of a second later.
fn hold(next: &mut SongChords, before: Option<&SongChords>, arrival: Time) {
    let Some(before) = before.filter(|_| next.now.is_empty()) else {
        return;
    };
    let held = if before.now.is_empty() {
        before.held.clone()
    } else {
        PastChord {
            name: before.now.clone(),
            from: before.from,
            to: arrival,
        }
    };
    let is_heard = |last: &PastChord| last.to - held.from > HELD_IS_HEARD;
    if !held.name.is_empty() && !next.past.last().is_some_and(is_heard) {
        next.past.push(held.clone());
        next.held = held;
    }
}

/// Where the program is, and the address of the splitter that it needs to know when the
/// player hears a song. The program can't read the Recorder itself.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct Place {
    pub address: String,
    pub splitter: String,
}

impl Place {
    fn path(&self) -> String {
        if self.splitter.is_empty() {
            return "/state".to_owned();
        }
        format!("/state?{}", query(&[("splitter", &self.splitter)]))
    }
}

/// Follows the program at one address.
pub struct ChordFeed {
    pub place: Place,
    last: Arc<Mutex<HeardChords>>,
    _state: Following,
}

pub(crate) struct Lines {
    clock: Clock,
    remote: RemoteClock,
    last: Arc<Mutex<HeardChords>>,
    tell: Tell,
}

#[cfg(test)]
impl Lines {
    /// Hears lines without a connection. What they said last is in the second value.
    pub(crate) fn alone(clock: Clock) -> (Self, Arc<Mutex<HeardChords>>) {
        let last = Arc::default();
        let lines = Self {
            clock,
            remote: RemoteClock::default(),
            last: Arc::clone(&last),
            tell: Arc::new(|| {}),
        };
        (lines, last)
    }
}

impl Hears for Lines {
    fn hear(&mut self, line: &[u8]) -> Result<(), String> {
        let said: Line = read(line)?;
        if said.time == 0 {
            let line = String::from_utf8_lossy(line);
            return Err(format!("the line {line:?} has no time"));
        }
        let arrival = self.clock.now();
        let since_1970 = arrival.since_1970();
        self.remote
            .hear(Span::nanoseconds(said.time), since_1970, arrival);
        let remote = &self.remote;
        let local = |at: i64| arrival + (remote.local(Span::nanoseconds(at)) - since_1970);
        let before = lock(&self.last).clone();
        let of = |name: &str| before.0.iter().find(|heard| heard.input == name);
        let next = said
            .inputs
            .into_iter()
            .map(|input| {
                let before = of(&input.name);
                input.read(before, local, arrival)
            })
            .collect();
        *lock(&self.last) = HeardChords(next);
        (self.tell)();
        Ok(())
    }

    fn ended(&mut self) {
        self.remote = RemoteClock::default();
        (self.tell)();
    }
}

impl ChordFeed {
    /// Begins with what the connection before it said.
    #[must_use]
    pub fn start(
        client: Client,
        place: Place,
        last: HeardChords,
        clock: Clock,
        tell: Tell,
    ) -> Self {
        let last = Arc::new(Mutex::new(last));
        let stream = LineStream {
            program: "chord finder",
            client,
            address: place.address.clone(),
            path: place.path(),
            silence: SILENCE,
            paced: true,
        };
        let state = stream.follow(Lines {
            clock,
            remote: RemoteClock::default(),
            last: last.clone(),
            tell,
        });
        Self {
            place,
            last,
            _state: state,
        }
    }

    #[must_use]
    pub fn take(&self) -> HeardChords {
        lock(&self.last).clone()
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn question(splitter: &str) -> String {
        let place = Place {
            address: "10.42.0.30:8080".into(),
            splitter: splitter.into(),
        };
        place.path()
    }

    /// The program reads the same examples in its tests.
    #[test]
    fn what_control_asks_the_chord_finder() {
        let examples = include_str!("../../../recorder/testdata/chords-questions.txt");
        let asked = ["10.42.0.31:8080", "[2001:db8::7]:8080"].map(question);
        assert_eq!(examples.lines().collect::<Vec<_>>(), asked);
        assert_eq!(question(""), "/state");
        assert_eq!(question("fd00::1&x"), "/state?splitter=fd00%3A%3A1%26x");
    }
}
