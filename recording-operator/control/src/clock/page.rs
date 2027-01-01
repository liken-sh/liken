use recording::{Sequencer, Tempo};
use screen_contract::{Clock as DrawnClock, Page, Row, RowKind};
use serde_json::{Value, json};

use super::{
    CONDUCTOR_UNREACHABLE, FASTEST, Former, Going, KindSeen, Performer, SLOWEST, TAPS_APART,
    TAPS_COUNT, faults, length_of_bar, meter_of, next_meter, tempo_of_keys,
};
use crate::effects::{Effect, Fields};
use crate::facts::Facts;
use crate::keys::KeyPress;
use crate::numbers::{real, written};
use crate::pages::{Actions, KeyWords, Pages, TWICE_PRESSED, Word, action, hint, text, words};
use crate::time::{Span, Time};

/// How long J waits for the clock to do what it asked for.
const CLOCK_PATIENCE: Span = Span::seconds(5);

/// How long the keys of the tempo have to rest until the tempo is written, so that a tempo
/// which somebody looks for is one change.
const CLOCK_QUIET: Span = Span::millis(300);

/// How long a room can be empty until its clock stops.
const CLOCK_FORGOTTEN: Span = Span::minutes(30);

/// For a clock that starts and stops as always, and says nothing.
const CANT_SEE: &str = "The screen can't see it: the condition ClockReady says why";

/// The state of the page about the clock.
#[derive(Clone, Debug, Default)]
#[cfg_attr(
    test,
    derive(serde::Deserialize),
    serde(default, rename_all = "camelCase")
)]
pub struct RoomClock {
    /// The end of the wait of J. It's missing while nobody waits.
    pub(crate) until: Time,
    /// J was to stop the clock.
    pub(crate) stops: bool,
    /// The `startAt` of a start until the clock ran.
    pub(crate) run: String,
    /// When J works again. A second press right after one is a mistake.
    pub(crate) deaf_until: Time,
    /// The run and the reason of the last fault, which was there already when the page began
    /// if `looked` was false.
    fault: String,
    looked: bool,
    /// The Sequencer whose pattern or form a key changed last.
    pub(crate) changed: String,
    /// The tempo from before R, and what the last R made of it. So R leads back to it, also
    /// when a tempo on the way was at its limit.
    meter_from: Tempo,
    meter_to: Tempo,
    pub(crate) taps: Vec<Time>,
    /// When there was last a sign of somebody.
    pub(crate) used_at: Time,
}

impl RoomClock {
    pub(crate) fn waits(&self) -> bool {
        !self.until.is_never()
    }

    /// The time until the wait of J is over, or the one for a second tap.
    pub fn due(&self, now: Time) -> Option<Span> {
        if let [tap] = &self.taps[..]
            && self.is_tapping(now)
        {
            return Some(*tap + TAPS_APART - now + Span::millis(1));
        }
        self.waits()
            .then(|| (self.until - now).max(Span::millis(1)))
    }

    /// Whether another tap would count.
    pub(crate) fn is_tapping(&self, now: Time) -> bool {
        self.taps
            .last()
            .is_some_and(|last| now - *last <= TAPS_APART)
    }
}

/// A tempo and its meter, such as 120 bpm · 4/4.
pub(crate) fn words_of(tempo: Tempo) -> String {
    format!(
        "{} bpm · {}",
        written(tempo.beats_per_minute),
        meter_of(tempo)
    )
}

/// What the row of a Sequencer calls its form. With only one, there is nothing to choose.
fn shown_form(sequencer: &Sequencer, tempo: Tempo) -> String {
    if sequencer.status.forms.len() < 2 {
        return String::new();
    }
    sequencer.form(tempo).replace('-', " ")
}

pub(crate) fn fields<const N: usize>(fields: [(&str, Value); N]) -> Fields {
    fields
        .into_iter()
        .map(|(name, value)| (name.to_owned(), value))
        .collect()
}

impl Pages {
    pub(crate) fn write_clock(&mut self, fields: Fields, quiet: Span) {
        self.request(Effect::WriteClock { fields, quiet });
    }

    /// Whether the clock runs, or will in a moment.
    pub fn clock_goes(&self, f: &Facts) -> bool {
        f.clock.wanted.is_some()
            && (f.clock.heard().goes() || self.clock.waits() && !self.clock.stops)
    }

    pub(crate) fn clock_actions(&self, f: &Facts, actions: &mut Actions) {
        if f.clock.wanted.is_none() {
            return;
        }
        let heard = f.clock.heard();
        if !self.clock.waits() && heard.state != Going::Stopping {
            actions.insert("j", action(Self::press_clock));
        }
        if self.pattern_target(f).0.is_some() {
            actions.insert("[", action(|p, f, k| p.change_pattern(f, k, -1)));
            actions.insert("]", action(|p, f, k| p.change_pattern(f, k, 1)));
        }
        if self.form_target(f).0.is_some() {
            actions.insert("\\", action(Self::change_form));
        }
        self.loop_actions(f, actions);
        if !heard.goes() {
            return;
        }
        let step = |by: f64| {
            action(move |p: &mut Self, f: &Facts, k: &KeyPress| {
                let by = if k.shift { by * 10.0 } else { by };
                p.set_clock_tempo(f, f.clock.tempo().beats_per_minute + by, CLOCK_QUIET);
            })
        };
        actions.insert("-", step(-1.0));
        actions.insert("=", step(1.0));
        if !self.is_teaching() {
            // Another meter or another tempo would leave nothing of the chords that somebody
            // holds now.
            actions.insert("b", action(Self::tap_clock));
            actions.insert("r", action(|p, f, _| p.change_meter(f)));
        }
    }

    /// Starts the clock, or stops it at the end of the bar. The start is the present time,
    /// which the conductor accepts once, so a request that arrives twice starts it once.
    fn press_clock(&mut self, f: &Facts, _: &KeyPress) {
        if f.now < self.clock.deaf_until {
            return;
        }
        if f.clock.stops_with_j() {
            self.leave_teaching(f);
            // Without the conductor, the end of the last bar is the first sign. That bar can
            // have the tempo from before the last key.
            let bar = length_of_bar(f.clock.tempo()).max(length_of_bar(f.clock.heard().tempo));
            self.clock.until = f.now + bar + CLOCK_PATIENCE;
            self.clock.stops = true;
            self.clock.deaf_until = f.now + TWICE_PRESSED;
            self.write_clock(fields([("startAt", Value::Null)]), Span::ZERO);
            if f.clock.is_unseen() {
                self.complain(
                    f,
                    format!("The clock stops at the end of the bar, if it runs. {CANT_SEE}"),
                );
            } else if f.clock.conductor.deaf {
                self.complain(f, "The clock stops when its program answers again");
            }
            return;
        }
        if self.start_clock(f).is_none() {
            return;
        }
        if f.clock.is_unseen() {
            self.complain(f, format!("The clock starts. {CANT_SEE}"));
        } else if f.clock.kind == KindSeen::Missing {
            self.complain(f, "The clock starts, but nothing plays on it. Install midi-operator, and create a Sequencer");
        } else if f.clock.kind == KindSeen::There && f.clock.sequencers.is_empty() {
            let name = f.clock.wanted.as_ref().map_or("", |clock| &clock.name);
            self.complain(f, format!("The clock starts, but nothing plays on it. Create a Sequencer with spec.clock: {name}"));
        } else if f.splits {
            self.complain(
                f,
                "The song from the phone sends no beat, so the drums and the click don't follow it",
            );
        }
    }

    /// Starts the clock now, and returns its `startAt`. When it can't start, it says why.
    pub(crate) fn start_clock(&mut self, f: &Facts) -> Option<String> {
        // An operator that can't reach the conductor says that it isn't ready, and the
        // conductor reads the Recorder all the same.
        let ready = &f.clock.ready;
        if !ready.is_true() && ready.reason != CONDUCTOR_UNREACHABLE {
            self.complain(f, faults::cant_start(ready));
            return None;
        }
        let run = f.now.rfc3339();
        self.clock.until = f.now + CLOCK_PATIENCE;
        self.clock.stops = false;
        self.clock.run.clone_from(&run);
        self.clock.deaf_until = f.now + TWICE_PRESSED;
        self.write_clock(
            fields([("startAt", json!(run)), ("stopImmediately", Value::Null)]),
            Span::ZERO,
        );
        Some(run)
    }

    fn set_clock_tempo(&mut self, f: &Facts, beats_per_minute: f64, quiet: Span) {
        let now = f.clock.tempo();
        let next = tempo_of_keys(beats_per_minute, now.beats_per_minute, now.unit);
        // Somebody chose another speed, so R doesn't lead back to the one of before.
        self.clock.meter_to = Tempo::default();
        self.write_clock(fields([("beatsPerMinute", next.into())]), quiet);
    }

    /// Goes to the next meter. An eighth stays as long as it was, because the music goes on at
    /// its speed, so the number changes where the beats become others.
    fn change_meter(&mut self, f: &Facts) {
        let now = f.clock.tempo();
        if now != self.clock.meter_to {
            self.clock.meter_from = now;
        }
        let from = self.clock.meter_from;
        let (beats, unit) = next_meter(now.beats);
        let beats_per_minute =
            (from.beats_per_minute * real(unit) / real(from.unit)).clamp(SLOWEST, FASTEST);
        let mut changed = fields([("beats", json!(beats)), ("unit", json!(unit))]);
        #[expect(
            clippy::float_cmp,
            reason = "the same number comes from the same calculation"
        )]
        if beats_per_minute != now.beats_per_minute {
            changed.insert("beatsPerMinute".into(), beats_per_minute.into());
        }
        self.clock.meter_to = Tempo {
            beats_per_minute,
            beats,
            unit,
        };
        self.write_clock(changed, CLOCK_QUIET);
    }

    /// Sets the tempo from the time between the taps. It's written when the next tap doesn't
    /// come.
    fn tap_clock(&mut self, f: &Facts, k: &KeyPress) {
        let at = k.when(f.now);
        if self.clock.taps.last().is_some_and(|last| at < *last) {
            // Somebody else tapped on the keyboard since the hit.
            return;
        }
        if !self.clock.is_tapping(at) {
            self.clock.taps.clear();
        }
        self.clock.taps.push(at);
        let old = self.clock.taps.len().saturating_sub(TAPS_COUNT);
        self.clock.taps.drain(..old);
        let beats = self.clock.taps.len().cast_signed() as i64 - 1;
        if beats > 0 {
            let each = (at - self.clock.taps[0]) / beats;
            self.set_clock_tempo(
                f,
                60.0 / each.as_seconds(),
                (each * 3 / 2).max(CLOCK_QUIET).min(TAPS_APART),
            );
        }
    }

    pub(crate) fn mute_sequencer(&mut self, sequencer: &Sequencer) {
        self.write_sequencer(sequencer, fields([("muted", json!(!sequencer.spec.muted))]));
    }

    pub(crate) fn write_sequencer(&mut self, sequencer: &Sequencer, fields: Fields) {
        let held = &sequencer.metadata;
        self.request(Effect::WriteSequencer {
            name: held.name.clone(),
            uid: held.uid.clone(),
            fields,
        });
    }

    /// Whether the clock plays something that stops when somebody opens a song.
    pub(crate) fn stops_for_a_song(&self, f: &Facts) -> bool {
        self.clock_goes(f) || f.clock.wanted.is_some() && f.clock.stops_with_j()
    }

    /// Stops the clock at once for a song that somebody opens, because the count-in of the
    /// song can follow right away.
    pub(crate) fn leave_clock(&mut self, f: &Facts) {
        if self.stops_for_a_song(f) {
            self.stop_clock_now();
        }
    }

    /// Takes the fields that keys and the page changed for nothing, and the reason.
    pub fn clock_unwritten(&mut self, f: &Facts, why: &str, fields: &Fields) {
        let pressed = fields.get("startAt");
        if pressed.is_some() {
            self.clock.until = Time::NEVER;
        }
        self.saving.failed(f.now);
        let reason = why.strip_suffix(" Try again").unwrap_or(why);
        if self.saving.ended.is_none() && self.listening.is_none() {
            self.complain(f, why);
        } else if let Some(start) = pressed {
            // The page writes only the loop again, and says so after this.
            let did = if start.is_null() { "stop" } else { "start" };
            self.saving.pressed = format!("The clock didn't {did}. Press J to try again. {reason}");
            self.complain(f, self.saving.pressed.clone());
        } else if self.saving.pressed.is_empty() || self.complaint != self.saving.pressed {
            self.saving.says =
                format!("The loop isn't saved yet, and the screen tries again. {reason}");
            self.complain(f, self.saving.says.clone());
        }
    }

    /// Takes a write that worked. What the page said about the ones before is over.
    pub fn clock_written(&mut self) {
        if !self.saving.says.is_empty() && self.complaint == self.saving.says {
            self.complaint.clear();
        }
        self.saving.failures = 0;
        self.saving.says.clear();
    }

    pub(crate) fn stop_clock_now(&mut self) {
        self.clock.until = Time::NEVER;
        self.write_clock(
            fields([("startAt", Value::Null), ("stopImmediately", json!(true))]),
            Span::ZERO,
        );
    }

    /// Ends the wait of J, says when something is wrong, and stops a clock that somebody
    /// forgot.
    pub(crate) fn follow_clock(&mut self, f: &Facts) {
        if f.clock.wanted.is_none() {
            self.clock = RoomClock::default();
            return;
        }
        let heard = f.clock.heard();
        let c = &mut self.clock;
        let mut fault = String::new();
        if !heard.reason.is_empty() && !heard.goes() {
            fault = format!("{} {}", heard.run, heard.reason);
        }
        // The answer to J can come long after the wait, when nobody heard the clock.
        let ours = !c.run.is_empty() && !c.stops && heard.run == c.run;
        let mut news = !fault.is_empty() && fault != c.fault && (c.looked || ours);
        if matches!(&*heard.reason, "StartExpired" | "StartTooEarly") {
            // A conductor that begins refuses the start of an earlier day too, and nobody
            // waits for that one.
            news = news && ours;
        }
        if heard.goes() && heard.run == c.run {
            c.run.clear();
        }
        if heard.state != Going::Unknown {
            (c.fault, c.looked) = (fault, true);
        }
        if news {
            c.until = Time::NEVER;
            self.complain(f, faults::fault_of(&heard));
        }
        let c = &mut self.clock;
        if c.waits() {
            // Also when it was somebody else's start.
            let done = if c.stops {
                !heard.goes() || heard.state == Going::Stopping
            } else {
                heard.goes()
            };
            if done {
                c.until = Time::NEVER;
            } else if f.now >= c.until {
                c.until = Time::NEVER;
                let stops = c.stops;
                if f.clock.is_unseen() || !heard.lost_at.is_never() {
                    // Nobody knows whether it did.
                } else if stops {
                    self.complain(f, "The clock didn't stop. Press J to try again");
                } else {
                    self.complain(
                        f,
                        "The clock didn't start in 5 seconds. Press J to try again",
                    );
                }
            }
        }

        let c = &mut self.clock;
        c.used_at = c.used_at.max(f.clock.played_at);
        if !heard.goes() || f.clock.sounds || c.used_at.is_never() {
            c.used_at = f.now;
        }
        if f.now - c.used_at >= CLOCK_FORGOTTEN {
            c.used_at = f.now;
            self.stop_clock_now();
            self.complain(f, "The clock stopped after 30 minutes without playing");
        }
    }

    /// There is none while the clock stands.
    pub(crate) fn draw_clock(&self, f: &Facts) -> Option<DrawnClock> {
        if !self.clock_goes(f) {
            return None;
        }
        let heard = f.clock.heard();
        let mut drawn = DrawnClock {
            tempo: words_of(f.clock.tempo()),
            place: "playing".into(),
            beat: None,
            count_in: false,
        };
        if !heard.goes() || heard.state == Going::Starting {
            drawn.place = "starting".into();
            return Some(drawn);
        }
        if let Some((place, count_in, beat)) = self.place_of_teaching(f) {
            (drawn.place, drawn.count_in) = (place, count_in);
            drawn.beat = u32::try_from(beat).ok();
            return Some(drawn);
        }
        if heard.state == Going::Stopping {
            drawn.place = "last bar".into();
        } else if heard.bar == 0 {
            (drawn.place, drawn.count_in) = ("count-in".into(), true);
        } else if heard.bar > 0 {
            drawn.place = format!("bar {}", heard.bar);
        }
        drawn.beat = u32::try_from(heard.beat(f.now)).ok();
        Some(drawn)
    }

    pub(crate) fn sequencer_row(
        &self,
        f: &Facts,
        sequencer: &Sequencer,
        cap: Option<String>,
        lit: bool,
    ) -> Row {
        let tempo = f.clock.tempo();
        let mut unready =
            sequencer.unready(tempo, |trouble| self.pattern_advice(f, sequencer, trouble));
        if unready.passing && sequencer.ready().reason == "MeterNotPlayed" && !self.clock_goes(f) {
            // It hears of the new meter when the clock starts, and nothing starts before that.
            unready = super::sequencer::Unready::default();
        }
        Row {
            kind: RowKind::Sequencer,
            cap,
            name: sequencer.metadata.name.clone(),
            print: sequencer.playing(tempo),
            form: text(shown_form(sequencer, tempo)),
            muted: sequencer.spec.muted,
            lit,
            plays_into: f.clock.plays_into(sequencer).to_vec(),
            channel: u8::try_from(sequencer.spec.plays.channel).ok(),
            note: Some(unready.words),
            dim: unready.passing,
            ..Row::default()
        }
    }

    /// Adds the keys of the clock. While it runs, the keys of the tempo have the places of the
    /// keys that select and mute, which still work. J names what it stops, because the space
    /// bar stops something else.
    pub(crate) fn clock_foot(&self, f: &Facts, page: &mut Page, actions: &Actions) {
        let works = |key: &str| actions.contains_key(key);
        hint(page, works("["), "[ ]", "pattern");
        for key in ["\\", "j"] {
            hint(page, works(key), key, &self.clock_word(f, key).foot);
        }
    }

    /// What the keys of the clock do now.
    pub(crate) fn clock_word(&self, f: &Facts, key: &str) -> Word {
        match key {
            "j" if f.clock.stops_with_j() => Word::two("stop the clock", "stop the drums"),
            "j" => Word::two("start the clock", "start the drums"),
            "[" => "pattern before".into(),
            "]" => "next pattern".into(),
            "\\" => Word::two("form", "next form"),
            "-" => "slower".into(),
            "=" => "faster".into(),
            "b" if self.clock.taps.len() == 1 && self.clock.is_tapping(f.now) => "tap again".into(),
            "b" => Word::two("tap", "tap tempo"),
            "r" => Word::two(&meter_of(f.clock.tempo()), "next meter"),
            _ => self.loop_word(f, key),
        }
    }

    pub(crate) fn clock_help(&self, f: &Facts) -> Vec<KeyWords> {
        if f.clock.wanted.is_none() {
            return Vec::new();
        }
        let starts = if f.clock.stops_with_j() {
            "stop the clock at the end of the bar"
        } else {
            "start the clock, with one bar to count in"
        };
        let mut list = vec![
            words("j", "j", starts),
            words("[", "[ ]", self.pattern_help(f)),
            words("[", "shift [ ]", "another style"),
            words("\\", "\\", self.form_help(f)),
            words("\\", "shift \\", "the form before"),
            words("-", "− =", "slower or faster by 1"),
            words("-", "shift − =", "by 10"),
            words("b", "b", "tap the tempo"),
            words(
                "r",
                "r",
                format!("another meter than {}", meter_of(f.clock.tempo())),
            ),
        ];
        list.extend(self.loop_help(f));
        list
    }
}
