//! Finds the hits of the pads in the lines of the listener.

use std::collections::BTreeMap;

use super::PadWiring;
use crate::keys::{KeyPress, name_of};
use crate::room::notebook::{Note, Notes, from_milliseconds, milliseconds};
use crate::room::remote_clock::RemoteClock;
use crate::time::{Span, Time};

/// The age at which a hit does nothing any more.
const FRESH: Span = Span::seconds(1);

/// How long after a hit another note belongs to it. A pad beside the one that somebody hits can
/// sound along, and an old pad can send its note twice.
const ONE_HIT: Span = Span::millis(50);

/// How long after the first note of a hit a harder one is the pad that somebody meant. A
/// keyboard sends the notes of one hit one after the other.
const SAME_MOMENT: Span = Span::millis(10);

/// How long control waits for that note. The listener sends its line at the first note, and the
/// next one up to 20 ms later. The network can delay that one too.
pub const SETTLED: Span = Span::millis(40);

/// The longest time between two hits of a roll. It's also how fast somebody presses a key
/// twice.
const ONE_ROLL: Span = Span::millis(700);

/// The largest error of the listener's clock with which control still tells the age of a hit.
const CLOCK_DOUBT: Span = Span::millis(250);

const CLOCK_UNKNOWN: &str = "the first line took too long to tell the time of the pads";
const CLOCK_JUMPED: &str =
    "the clock of the listener is another one than before, so nobody knows how old its lines are";

/// Says whether a key begins, ends, or throws away something, or goes to another page, where the
/// next hit would do something else. Many keyboards repeat the note of a pad that somebody
/// holds, and people drum on a pad. A computer keyboard marks its repeats, and these keys ignore
/// them. Of a roll on a pad, they take only the first hit. The other keys have no such rule,
/// because people hit b and the arrows fast on purpose.
fn is_once(code: u16) -> bool {
    matches!(
        name_of(code),
        "space" | "enter" | "esc" | "backspace" | "delete" | "x" | "j" | "l"
    )
}

/// The hardest note of a hit so far.
#[derive(Clone, Copy, Debug)]
struct OpenHit {
    note: Note,
    /// When somebody hit the pad.
    at: Time,
    /// When the first line of the hit came.
    arrived: Time,
}

/// Without a wiring, the reader does nothing. Every span in it counts from `began`.
#[derive(Clone, Debug)]
pub struct PadReader {
    wired: Option<PadWiring>,
    began: Time,
    /// When control sent the request of this connection.
    asked: Time,
    /// The first line of the connection hasn't come yet.
    fresh: bool,
    clock: RemoteClock,
    /// The start of the last note that was looked at, on the listener's clock.
    newest: f64,
    /// The one of the first note of the last hit.
    hit: f64,
    /// A hit whose hardest note isn't known yet.
    open: Option<OpenHit>,
    /// When somebody last hit a pad for one of the keys that count once.
    last: BTreeMap<u16, Time>,
    /// When the first line of this connection came.
    connected: Time,
    /// A hit would count now, also one that could belong to a roll.
    works: bool,
}

impl PadReader {
    pub fn new(wired: Option<PadWiring>, began: Time) -> Self {
        Self {
            wired,
            began,
            asked: Time::NEVER,
            fresh: false,
            clock: RemoteClock::default(),
            newest: 0.0,
            hit: 0.0,
            open: None,
            last: BTreeMap::new(),
            connected: Time::NEVER,
            works: false,
        }
    }

    /// Starts a new connection.
    pub fn asks(&mut self, at: Time) {
        (self.asked, self.fresh) = (at, true);
    }

    pub fn ends(&mut self) {
        self.works = false;
    }

    /// Says whether a hit would count now, and whether one that begins or ends something would
    /// too. Right after a new connection, a hit could belong to a roll.
    pub fn works(&self, now: Time) -> (bool, bool) {
        (self.works, self.works && now - self.connected > ONE_ROLL)
    }

    /// Says whether a hit waits for `settle`.
    pub fn is_open(&self) -> bool {
        self.open.is_some()
    }

    /// Takes a line, and returns the keys that somebody hit. When a hit is still open after it,
    /// the caller calls `settle`. The notes of the pads leave the line, because they aren't
    /// music. After an error, another connection has to begin.
    pub fn hear(&mut self, line: &mut Notes, arrival: Time) -> Result<Vec<KeyPress>, String> {
        let Some(wired) = self.wired.take() else {
            return Ok(Vec::new());
        };
        let heard = self.hear_pads(&wired, line, arrival);
        self.wired = Some(wired);
        heard
    }

    fn hear_pads(
        &mut self,
        wired: &PadWiring,
        line: &mut Notes,
        arrival: Time,
    ) -> Result<Vec<KeyPress>, String> {
        let present = arrival - self.began;
        let now = from_milliseconds(line.now);
        self.set_clock(now, present, arrival)?;
        if self.fresh {
            // Everything in the first line is from before the connection.
            self.fresh = false;
            (self.newest, self.hit) = (line.now, f64::NEG_INFINITY);
            self.connected = arrival;
        }
        let (mut notes, connected) = self.take(wired, line);
        self.works = connected && present - self.clock.local(now) < FRESH;
        notes.sort_by(|a, b| a.2.total_cmp(&b.2));
        let mut keys = Vec::new();
        for note in notes {
            let start = self.clock.local(from_milliseconds(note.2)).min(present);
            let at = self.began + start;
            if note.2 > self.hit + milliseconds(ONE_HIT) {
                keys.extend(self.close(wired, arrival));
                self.hit = note.2;
                self.open = Some(OpenHit {
                    note,
                    at,
                    arrived: arrival,
                });
            } else if let Some(open) = &mut self.open
                && note.1 > open.note.1
                && note.2 <= self.hit + milliseconds(SAME_MOMENT)
            {
                (open.note, open.at) = (note, at);
            }
        }
        keys.extend(self.settle_in(wired, arrival));
        Ok(keys)
    }

    /// Returns the key of the open hit, once no harder note can belong to it.
    pub fn settle(&mut self, now: Time) -> Option<KeyPress> {
        let wired = self.wired.take()?;
        let key = self.settle_in(&wired, now);
        self.wired = Some(wired);
        key
    }

    fn settle_in(&mut self, wired: &PadWiring, now: Time) -> Option<KeyPress> {
        self.open.filter(|open| now - open.arrived >= SETTLED)?;
        self.close(wired, now)
    }

    fn close(&mut self, wired: &PadWiring, now: Time) -> Option<KeyPress> {
        let OpenHit { note, at, .. } = self.open.take()?;
        let code = *wired.codes.get(&note.0.into())?;
        if self.rolls(code, at) || now - at >= FRESH {
            return None;
        }
        Some(KeyPress {
            code,
            pad: true,
            at,
            ..KeyPress::default()
        })
    }

    /// Says whether a hit belongs to a roll that began before it. Each hit of the roll counts
    /// for that, also one that did nothing. Nobody knows the hits from before the connection,
    /// so a hit right after its first line can belong to a roll too. A press that is lost is
    /// better than one that nobody made, which could end a session.
    fn rolls(&mut self, code: u16, at: Time) -> bool {
        if !is_once(code) {
            return false;
        }
        let before = self.last.insert(code, at).unwrap_or_default();
        at - before <= ONE_ROLL || at - self.connected <= ONE_ROLL
    }

    /// Compares the clock of the listener with this one. A line that waited in the network
    /// looks new by its own time, and the difference of the clocks tells its age.
    ///
    /// That needs one line that didn't wait. The listener makes the first one after the
    /// request, so its delay is at most the time since then. When a later line shows that even
    /// that one waited longer, one of the two machines slept, and lines of before can still be
    /// on their way.
    fn set_clock(&mut self, now: Span, present: Span, arrival: Time) -> Result<(), String> {
        if self.fresh {
            if arrival - self.asked > CLOCK_DOUBT {
                return Err(CLOCK_UNKNOWN.into());
            }
            self.clock = RemoteClock::default();
            self.clock.hear(now, present, arrival);
            return Ok(());
        }
        let before = self.clock.local(now);
        self.clock.hear(now, present, arrival);
        if before - self.clock.local(now) > CLOCK_DOUBT {
            return Err(CLOCK_JUMPED.into());
        }
        Ok(())
    }

    /// Removes the mapped notes from a line. It returns every new note on the channel of the
    /// pads, also those of pads without a key, and whether the port has a device.
    fn take(&mut self, wired: &PadWiring, line: &mut Notes) -> (Vec<Note>, bool) {
        let mut hits: Vec<Note> = Vec::new();
        let (mut connected, mut newest) = (false, self.newest);
        for port in line.ports.iter_mut().filter(|port| port.name == wired.port) {
            connected = port.connected;
            let channels = port.channels.iter_mut();
            for channel in channels.filter(|each| i64::from(each.channel) == wired.channel) {
                // A line repeats what still sounds, and can come twice.
                hits.extend(channel.notes.iter().filter(|note| note.2 > self.newest));
                newest = hits.iter().map(|note| note.2).fold(newest, f64::max);
                channel
                    .notes
                    .retain(|note| !wired.codes.contains_key(&note.0.into()));
            }
        }
        self.newest = newest;
        (hits, connected)
    }
}
