use std::sync::Arc;

use recording::{Clock, ClockStatus, Loop, Recorder};
use serde_json::{Map, Value, json};

use crate::chords::{HeardChords, PastChord, SongChords};
use crate::clock::{ClockBar, ClockHearing, ClockLine, ClockListens, Going};
use crate::effects::Effect;
use crate::facts::Facts;
use crate::keys::{ESC, J, KeyPress};
use crate::pages::Pages;
use crate::time::{Span, Time};

const START: Time = Time::from_nanoseconds(1_797_898_502_000_000_000);
const STEP: Span = Span::millis(10);
const L: u16 = 38;

/// A `null` in a patch takes a field away.
fn without_nulls(fields: &mut Map<String, Value>) {
    fields.retain(|_, value| !value.is_null());
    for value in fields.values_mut() {
        if let Value::Object(inner) = value {
            without_nulls(inner);
        }
    }
}

/// A studio with a guitar, a clock at 120 beats a minute, and its conductor. A beat is half a
/// second, and a bar two.
struct Studio {
    pages: Pages,
    f: Facts,
    /// When the clock started, and the beat of the count-in with which bar 1 began.
    started: Time,
    entered: Option<i64>,
    last_beat: i64,
    /// Chords that somebody strums, each until the next one: the seconds since the start of the
    /// test, and the name.
    strums: Vec<(f64, &'static str)>,
    /// How late the chord finder knows a chord.
    knows_after: Span,
    /// The API server refuses every write.
    refuses: bool,
    writes: usize,
    /// The chord finder is gone.
    deaf: bool,
}

impl Studio {
    fn new() -> Self {
        let mut f = Facts {
            now: START,
            began: START,
            recorder: Some(Arc::new(Recorder::default())),
            chords: Some(HeardChords(vec![SongChords {
                input: "guitar".into(),
                heard_at: START,
                ..SongChords::default()
            }])),
            ..Facts::default()
        };
        f.clock.ready.status = "True".into();
        f.clock.wanted = Some(
            serde_json::from_value(json!({
                "name": "desk", "beatsPerMinute": 120, "beats": 4, "unit": 4,
                "loop": {"bars": ["Bb", "F"]},
            }))
            .unwrap(),
        );
        f.clock.status = Some(ClockStatus::default());
        f.clock.conductor.state = Going::Stopped;
        Self {
            pages: Pages::default(),
            f,
            started: Time::NEVER,
            entered: None,
            last_beat: 0,
            strums: Vec::new(),
            knows_after: Span::millis(600),
            refuses: false,
            writes: 0,
            deaf: false,
        }
    }

    /// The band plays since 20 seconds.
    fn with_the_band() -> Self {
        let mut studio = Self::new();
        studio.write(json!({"startAt": "before"}).as_object().unwrap());
        studio.started = START - Span::seconds(20);
        studio.entered = Some(1);
        studio.wait(0.02);
        studio.wait(2.0);
        studio
    }

    fn write(&mut self, fields: &Map<String, Value>) {
        let wanted = self.f.clock.wanted.clone().unwrap_or_default();
        let Value::Object(mut clock) = serde_json::to_value(wanted).unwrap() else {
            unreachable!()
        };
        clock.extend(fields.clone());
        without_nulls(&mut clock);
        self.f.clock.wanted = Some(serde_json::from_value::<Clock>(Value::Object(clock)).unwrap());
    }

    fn carry_out(&mut self, effects: Vec<Effect>) {
        for effect in effects {
            let Effect::WriteClock { fields, .. } = effect else {
                continue;
            };
            self.writes += 1;
            if self.refuses {
                self.pages.clock_unwritten(&self.f, "No", &fields);
            } else {
                self.write(&fields);
                self.pages.clock_written();
            }
        }
    }

    fn chords(&self) -> Loop {
        self.f.clock.loop_now()
    }

    /// What the conductor does with the Recorder (`recorder/CONDUCTOR.md`).
    fn conduct(&mut self) {
        let run = self.f.clock.wanted_start().to_owned();
        if run.is_empty() {
            self.started = Time::NEVER;
            self.f.clock.conductor = ClockHearing {
                state: Going::Stopped,
                run: self.f.clock.conductor.run.clone(),
                ..ClockHearing::default()
            };
            return;
        }
        let listen = self.chords().listen.filter(|listen| listen.start_at == run);
        if self.started.is_never() {
            (self.started, self.last_beat) = (self.f.now, 0);
            self.entered = if listen.is_some() { None } else { Some(5) };
            self.f.clock.conductor.state = Going::Starting;
        }
        let beat = (self.f.now - self.started).as_nanoseconds() / 500_000_000 + 1;
        if beat == self.last_beat {
            return;
        }
        self.last_beat = beat;
        if self.entered.is_none() {
            self.entered = listen
                .and_then(|listen| listen.enter_at)
                .filter(|at| *at <= beat);
        }
        let (listening, number) = match self.entered {
            Some(entered) if beat >= entered => (None, (beat - entered) / 4 + 1),
            Some(_) => (None, 0),
            None => (Some(ClockListens { beat }), 0),
        };
        let line = ClockLine {
            state: Going::Running,
            run,
            reason: String::new(),
            message: String::new(),
            tempo: self.f.clock.tempo(),
            bar: Some(ClockBar { number }),
            listening,
        };
        self.f.clock.conductor.hear(line, self.f.now);
    }

    /// What the chord finder says about the strums.
    fn listen(&mut self) {
        if self.deaf {
            return;
        }
        let now = self.f.now;
        let at = |seconds: f64| START + Span::from_seconds(seconds);
        let mut heard = SongChords {
            input: "guitar".into(),
            heard_at: now,
            ..SongChords::default()
        };
        for (index, (seconds, name)) in self.strums.iter().enumerate() {
            let from = at(*seconds);
            if from + Span::millis(40) <= now {
                heard.strikes.push(from);
            }
            if from + self.knows_after > now {
                continue;
            }
            let next = self.strums.get(index + 1);
            let to = next.map_or(from + Span::seconds(5), |(next, _)| at(*next));
            if to <= now {
                let name = (*name).to_owned();
                heard.past.push(PastChord { name, from, to });
            } else {
                (heard.now, heard.from) = ((*name).to_owned(), from);
            }
        }
        heard.strikes.retain(|at| now - *at < Span::seconds(10));
        self.f.chords = Some(HeardChords(vec![heard]));
    }

    fn wait(&mut self, seconds: f64) {
        let until = self.f.now + Span::from_seconds(seconds);
        while self.f.now < until {
            self.f.now = self.f.now + STEP;
            self.turn();
        }
    }

    fn turn(&mut self) {
        self.conduct();
        self.listen();
        let effects = self.pages.tick(&self.f);
        self.carry_out(effects);
    }

    /// Waits until some seconds after the start of the test.
    fn until(&mut self, seconds: f64) {
        self.wait(seconds - (self.f.now - START).as_seconds());
    }

    fn press(&mut self, code: u16) {
        let press = KeyPress {
            code,
            page: self.pages.id(),
            ..KeyPress::default()
        };
        let effects = self.pages.press(&self.f, &press);
        self.carry_out(effects);
    }

    /// Somebody strums a chord at the begin of each bar, from a time on.
    fn play(&mut self, from: f64, chords: &[&'static str]) {
        let bars = chords.iter().enumerate();
        #[expect(clippy::cast_precision_loss, reason = "no test has that many bars")]
        let strums = bars.map(|(bar, name)| (from + 2.0 * bar as f64, *name));
        self.strums.extend(strums);
    }

    fn bars(&self) -> String {
        self.chords().bars.join(" ")
    }

    /// The bar that plays, and where the line of the loop has it.
    fn bar(&mut self) -> (String, Option<usize>) {
        let (page, _) = self.pages.draw(&self.f);
        let page = page.unwrap();
        let now = page.r#loop.and_then(|chords| chords.now).map(|now| now.bar);
        (
            page.clock.map_or_else(String::new, |clock| clock.place),
            now,
        )
    }

    fn told(&mut self) -> String {
        self.pages.draw(&self.f).1
    }
}

/// The first chord comes on beat 7 of the clock, which is no beat 1 for anybody else.
#[test]
fn a_loop_begins_with_the_first_chord_and_is_as_long_as_somebody_plays() {
    let mut studio = Studio::new();
    studio.press(L);
    studio.play(3.05, &["Am", "F", "C", "G", "Am", "F", "E7"]);
    studio.until(2.9);
    assert_eq!(studio.bar(), ("listening".into(), None));
    studio.until(6.0);
    assert_eq!(studio.bar(), ("bar 2".into(), Some(2)));
    assert_eq!(studio.bars(), "Bb F");
    studio.until(19.5);
    assert_eq!(studio.bar(), ("count-in".into(), None));
    studio.until(21.2);
    assert_eq!(studio.bars(), "Am F C G Am F E7");
    assert_eq!(studio.bar(), ("bar 1".into(), Some(1)));
    assert_eq!(studio.chords().listen, None);
    studio.until(23.2);
    assert_eq!(studio.bar(), ("bar 2".into(), Some(2)));
}

#[test]
fn the_clock_waits_for_a_long_time() {
    let mut studio = Studio::new();
    studio.press(L);
    studio.wait(120.0);
    assert_eq!(studio.bar(), ("listening".into(), None));
    studio.play(121.0, &["Am", "F"]);
    studio.wait(12.0);
    assert_eq!(studio.bars(), "Am F");
}

#[test]
fn an_empty_bar_in_the_middle_stays() {
    let mut studio = Studio::new();
    studio.press(L);
    studio.play(2.0, &["Am", "F"]);
    studio.play(8.0, &["G"]);
    studio.wait(20.0);
    assert_eq!(studio.bars(), "Am F F G");
}

/// It rings for 5 seconds, which is longer than the two bars.
#[test]
fn a_chord_that_rings_on_does_not_keep_the_loop_open() {
    let mut studio = Studio::new();
    studio.press(L);
    studio.play(2.0, &["Am", "F"]);
    studio.until(10.3);
    assert_eq!(studio.bars(), "Am F");
    assert_eq!(studio.bar().0, "bar 1");
}

#[test]
fn one_strum_of_the_first_chord_after_four_bars_is_a_landing() {
    let mut studio = Studio::new();
    studio.press(L);
    studio.play(2.0, &["Am", "F", "C", "G", "Am"]);
    studio.wait(20.0);
    assert_eq!(studio.bars(), "Am F C G");
}

#[test]
fn a_fifth_bar_with_another_chord_is_no_landing() {
    let mut studio = Studio::new();
    studio.press(L);
    studio.play(2.0, &["Am", "F", "C", "G", "F"]);
    studio.wait(20.0);
    assert_eq!(studio.bars(), "Am F C G F");
}

#[test]
fn a_fifth_bar_with_more_strums_is_no_landing() {
    let mut studio = Studio::new();
    studio.press(L);
    studio.play(2.0, &["Am", "F", "C", "G", "Am"]);
    studio.strums.push((11.0, "Am"));
    studio.wait(20.0);
    assert_eq!(studio.bars(), "Am F C G Am");
}

/// It is pressed in the third bar, and the clock begins with the next bar line that it can reach.
#[test]
fn l_ends_the_loop_with_the_bar_that_plays() {
    let mut studio = Studio::new();
    studio.press(L);
    studio.play(2.0, &["Am", "F", "C", "G"]);
    studio.until(6.9);
    studio.press(L);
    studio.until(8.3);
    assert_eq!(studio.bar(), ("bar 1".into(), Some(1)));
    assert_eq!(studio.bars(), "Am F C");
}

#[test]
fn l_on_the_beat_ends_the_loop_with_the_bar_before() {
    let mut studio = Studio::new();
    studio.press(L);
    studio.play(2.0, &["Am", "F", "C"]);
    studio.until(6.1);
    studio.press(L);
    studio.wait(4.0);
    assert_eq!(studio.bars(), "Am F");
}

/// A bar line of the band is at 4 seconds, and the strum a little after it.
#[test]
fn a_band_that_plays_keeps_its_bars() {
    let mut studio = Studio::with_the_band();
    studio.press(L);
    studio.play(4.1, &["Am", "F", "C"]);
    studio.until(3.5);
    assert_eq!(studio.chords().learn, None);
    studio.until(5.0);
    assert_eq!(studio.bar(), ("bar 1".into(), Some(1)));
    let learn = studio.chords().learn.unwrap();
    assert_eq!((learn.bar, studio.bars()), (13, "Bb F".into()));
    studio.until(14.3);
    assert_eq!(studio.chords().learn, None);
    assert_eq!(studio.bars(), "Am F C");
    assert_eq!(studio.bar(), ("bar 18".into(), Some(1)));
}

#[test]
fn esc_leaves_the_old_loop_and_stops_a_clock_that_only_listened() {
    let mut studio = Studio::new();
    studio.press(L);
    studio.play(2.0, &["Am", "F"]);
    studio.until(5.0);
    studio.press(ESC);
    studio.wait(5.0);
    assert_eq!(studio.chords().listen, None);
    assert_eq!(studio.bars(), "Bb F");
    assert_eq!(studio.f.clock.conductor.state, Going::Stopped);
    assert_eq!(studio.told(), "");
}

#[test]
fn esc_lets_a_band_play_on() {
    let mut studio = Studio::with_the_band();
    studio.press(L);
    studio.play(4.0, &["Am", "F"]);
    studio.until(7.0);
    studio.press(ESC);
    studio.wait(1.0);
    assert_eq!(studio.chords().learn, None);
    assert_eq!(studio.bars(), "Bb F");
    assert_eq!(studio.f.clock.conductor.state, Going::Running);
}

#[test]
fn j_stops_a_clock_that_listens() {
    let mut studio = Studio::new();
    studio.press(L);
    studio.until(3.0);
    studio.press(J);
    studio.wait(2.0);
    assert_eq!(studio.chords().listen, None);
    assert_eq!(studio.f.clock.conductor.state, Going::Stopped);
    assert_eq!(studio.told(), "");
}

/// The click is also in the sound of the guitar, and a strike of it is 0.25 seconds before the
/// strum. The nearest beat of the click would be another one.
#[test]
fn bar_1_begins_with_the_strum_and_not_with_a_click_before_it() {
    let mut studio = Studio::new();
    studio.press(L);
    studio.strums = vec![(3.0, ""), (3.5, ""), (3.72, "")];
    studio.play(3.95, &["Am", "F"]);
    studio.until(6.2);
    assert_eq!(studio.bar(), ("bar 2".into(), Some(2)));
    studio.wait(8.0);
    assert_eq!(studio.bars(), "Am F");
}

/// A note that nobody can name comes first, and then the chord.
#[test]
fn a_single_note_begins_nothing() {
    let mut studio = Studio::new();
    studio.press(L);
    studio.strums = vec![(2.0, ""), (3.0, "")];
    studio.until(3.9);
    assert_eq!(studio.bar(), ("listening".into(), None));
    studio.play(4.0, &["Am", "F"]);
    studio.wait(12.0);
    assert_eq!(studio.bars(), "Am F");
}

#[test]
fn a_chord_from_before_l_begins_nothing() {
    let mut studio = Studio::new();
    studio.play(0.1, &["C"]);
    studio.wait(1.0);
    studio.press(L);
    studio.wait(3.5);
    assert_eq!(studio.bar(), ("listening".into(), None));
}

#[test]
fn a_loop_ends_after_32_bars() {
    let mut studio = Studio::new();
    studio.press(L);
    studio.play(2.0, &["Am", "F"].repeat(20));
    studio.until(66.3);
    assert_eq!(studio.chords().bars.len(), 32);
    assert_eq!(studio.bar(), ("bar 1".into(), Some(1)));
}

/// The program that listened ended in the third bar.
#[test]
fn a_new_control_listens_again() {
    let mut studio = Studio::new();
    studio.press(L);
    studio.play(2.0, &["Am", "F", "C"]);
    studio.until(6.5);
    studio.pages = Pages::default();
    studio.wait(0.1);
    assert!(studio.told().starts_with("The screen listens from now on"));
    studio.play(20.0, &["Dm", "G"]);
    studio.until(33.0);
    assert_eq!(studio.bars(), "Dm G");
}

#[test]
fn a_new_control_gives_up_a_loop_that_the_band_waits_for() {
    let mut studio = Studio::with_the_band();
    studio.press(L);
    studio.play(4.0, &["Am", "F", "C"]);
    studio.until(7.0);
    studio.pages = Pages::default();
    studio.wait(0.1);
    assert_eq!(studio.chords().learn, None);
    assert_eq!(studio.bars(), "Bb F");
    assert!(studio.told().ends_with("The old loop stays"));
}

/// The API server refuses everything from the third bar until the loop had to begin.
#[test]
fn a_loop_that_nobody_could_save_begins_when_somebody_can() {
    let mut studio = Studio::new();
    studio.press(L);
    studio.play(2.0, &["Am", "F", "C"]);
    studio.until(7.0);
    (studio.refuses, studio.writes) = (true, 0);
    studio.until(20.0);
    assert!(studio.told().starts_with("The loop isn't saved yet"));
    assert!(studio.writes < 6, "{} writes", studio.writes);
    studio.refuses = false;
    studio.wait(20.0);
    assert_eq!(studio.bars(), "Am F C");
    assert_eq!(studio.chords().listen, None);
    assert_eq!(studio.told(), "");
}

#[test]
fn a_band_gets_a_loop_that_nobody_could_save_at_first() {
    let mut studio = Studio::with_the_band();
    studio.press(L);
    studio.play(4.0, &["Am", "F", "C"]);
    (studio.refuses, studio.writes) = (true, 0);
    studio.until(20.0);
    assert!(studio.writes < 8, "{} writes", studio.writes);
    studio.refuses = false;
    studio.wait(40.0);
    assert_eq!(studio.bars(), "Am F C");
    assert_eq!(studio.chords().learn, None);
}

/// It hits the pad in the second bar, and the hit arrives in the third one.
#[test]
fn a_late_pad_ends_the_loop_with_the_bar_of_the_hit() {
    let mut studio = Studio::new();
    studio.press(L);
    studio.play(2.0, &["Am", "F", "C"]);
    studio.until(5.99);
    let at = studio.f.now;
    studio.until(6.6);
    let pad = KeyPress {
        code: L,
        page: studio.pages.id(),
        pad: true,
        at,
        ..KeyPress::default()
    };
    let effects = studio.pages.press(&studio.f, &pad);
    studio.carry_out(effects);
    studio.wait(5.0);
    assert_eq!(studio.bars(), "Am F");
}

/// The fifth bar has the first chord once, as a landing has, and somebody asked for it.
#[test]
fn l_keeps_every_bar() {
    let mut studio = Studio::new();
    studio.press(L);
    studio.play(2.0, &["Am", "F", "C", "G", "Am"]);
    studio.until(11.5);
    studio.press(L);
    studio.wait(5.0);
    assert_eq!(studio.bars(), "Am F C G Am");
}

#[test]
fn nobody_listens_when_the_chord_finder_is_gone() {
    let mut studio = Studio::new();
    studio.press(L);
    studio.until(3.0);
    studio.deaf = true;
    studio.wait(10.0);
    assert_eq!(studio.chords().listen, None);
    assert_eq!(studio.f.clock.conductor.state, Going::Stopped);
    assert_eq!(
        studio.told(),
        "Nobody hears guitar any more. The old loop stays"
    );
}

/// Control wakes when it asked for it, and a timer of tokio is up to a millisecond late. Two bars
/// from beat 5 on and two quiet ones make 21.
#[test]
fn a_late_timer_makes_no_quiet_bar_more() {
    let mut studio = Studio::new();
    studio.press(L);
    studio.play(2.0, &["Am", "F"]);
    studio.until(5.0);
    while studio.chords().listen.unwrap().enter_at.is_none() {
        let since = (studio.f.now - studio.started).as_nanoseconds() / 1_000_000;
        let beat = Span::millis(500 - since % 500);
        let due = studio
            .pages
            .end_due(&studio.f)
            .map_or(beat, |due| due.min(beat));
        studio.f.now = studio.f.now + due + Span::from_seconds(0.0006);
        studio.turn();
    }
    assert_eq!(studio.chords().listen.unwrap().enter_at, Some(21));
}

/// Plays four bars of a pattern, with the strums on these beats, and then what comes at the end.
fn four_bars_of(beats: &[f64], end: &[(f64, &'static str)]) -> String {
    let mut studio = Studio::new();
    studio.press(L);
    for (from, name) in [(2.0, "Am"), (4.0, "F"), (6.0, "C"), (8.0, "G")] {
        let strums = beats.iter().map(|beat| (from + beat * 0.5, name));
        studio.strums.extend(strums);
    }
    studio.strums.extend(end);
    studio.wait(22.0);
    studio.bars()
}

/// The last one is on the "and" of beat 4, and comes a little late.
#[test]
fn the_last_upstroke_is_no_bar() {
    let bars = four_bars_of(&[0.0, 1.04, 1.54, 2.54, 3.04, 3.54], &[]);
    assert_eq!(bars, "Am F C G");
}

#[test]
fn a_swung_upstroke_is_no_bar() {
    let bars = four_bars_of(&[0.0, 1.0, 1.67, 2.67, 3.0, 3.72], &[]);
    assert_eq!(bars, "Am F C G");
}

/// The upstroke before it counts for the fifth bar too.
#[test]
fn a_landing_after_an_upstroke_is_no_bar() {
    let bars = four_bars_of(&[0.0, 1.0, 1.5, 2.5, 3.0, 3.6], &[(10.0, "Am")]);
    assert_eq!(bars, "Am F C G");
}

/// Each chord comes nearly an eighth before its bar, also the last one.
#[test]
fn a_chord_that_comes_early_has_its_bar() {
    let mut studio = Studio::new();
    studio.press(L);
    studio.play(2.0, &["Am"]);
    studio.play(3.77, &["F", "C"]);
    studio.wait(20.0);
    assert_eq!(studio.bars(), "Am F C");
}

#[test]
fn the_last_of_32_bars_has_both_of_its_chords() {
    let mut studio = Studio::new();
    studio.press(L);
    studio.play(2.0, &["Am"].repeat(40));
    studio.play(3.0, &["F"].repeat(40));
    studio
        .strums
        .sort_by(|one, other| one.0.total_cmp(&other.0));
    studio.wait(66.5);
    assert_eq!(studio.chords().bars, ["Am F"; 32]);
}

#[test]
fn a_loop_in_three_four_can_have_32_bars() {
    let mut studio = Studio::new();
    studio.write(json!({"beats": 3}).as_object().unwrap());
    studio.press(L);
    studio.strums = (0..40)
        .map(|bar| (2.0 + 1.5 * f64::from(bar), "Am"))
        .collect();
    studio.wait(49.9);
    assert_eq!(studio.chords().bars.len(), 32);
}

/// The conductor of these tests counts to 4 only after the count-in, so this looks at the beat
/// with which bar 1 begins: one bar of 2 beats from beat 5 on, and three quiet ones.
#[test]
fn short_bars_have_one_quiet_bar_more() {
    let mut studio = Studio::new();
    studio.write(
        json!({"beats": 2, "beatsPerMinute": 120})
            .as_object()
            .unwrap(),
    );
    studio.press(L);
    studio.play(2.0, &["Am"]);
    while studio.chords().listen.unwrap().enter_at.is_none() {
        studio.wait(0.01);
    }
    assert_eq!(studio.chords().listen.unwrap().enter_at, Some(13));
}

#[test]
fn control_sleeps_while_a_finished_loop_waits_for_the_api_server() {
    let mut studio = Studio::with_the_band();
    studio.press(L);
    studio.refuses = true;
    studio.play(4.0, &["Am", "F", "C"]);
    studio.until(20.0);
    assert_eq!(studio.pages.end_due(&studio.f), None);
}

/// Shift with L turns the loop off while the click counts in.
#[test]
fn what_somebody_changes_before_bar_1_stays() {
    let mut studio = Studio::new();
    studio.press(L);
    studio.play(2.0, &["Am", "F"]);
    studio.until(9.6);
    let press = KeyPress {
        code: L,
        shift: true,
        page: studio.pages.id(),
        ..KeyPress::default()
    };
    let effects = studio.pages.press(&studio.f, &press);
    studio.carry_out(effects);
    studio.wait(3.0);
    assert!(studio.chords().off);
    assert_eq!(studio.chords().listen, None);
}

#[test]
fn l_keeps_the_loop_while_nobody_knows_the_beat() {
    let mut studio = Studio::with_the_band();
    studio.press(L);
    studio.play(4.0, &["Am", "F", "C", "G"]);
    studio.until(11.0);
    studio.f.clock.conductor.lose(studio.f.now);
    studio.press(L);
    assert!(
        studio
            .told()
            .starts_with("The screen doesn't know the beat")
    );
    studio.wait(6.0);
    assert_eq!(studio.bars(), "Am F C G");
}

#[test]
fn the_start_of_somebody_else_keeps_its_listen() {
    let mut studio = Studio::new();
    studio.press(L);
    studio.until(3.0);
    studio.started = Time::NEVER;
    let other = json!({"startAt": "other", "loop": {"listen": {"startAt": "other"}}});
    studio.write(other.as_object().unwrap());
    studio.wait(3.0);
    assert_eq!(studio.chords().listen.unwrap().start_at, "other");
}

#[test]
fn control_stops_listening_when_somebody_else_ends_the_count_in() {
    let mut studio = Studio::new();
    studio.press(L);
    studio.until(3.0);
    studio.entered = Some(8);
    studio.wait(4.0);
    assert_eq!(studio.chords().listen, None);
    assert_eq!(studio.f.clock.conductor.state, Going::Running);
    assert!(studio.bar().0.starts_with("bar"));
}

/// The pads of a Recorder that says nothing about them.
fn with_pads(studio: &mut Studio) {
    let spec = json!({"screen": {}, "pads": {"port": "keys", "channel": 10}});
    let recorder = serde_json::from_value(json!({"spec": spec})).unwrap();
    studio.f.recorder = Some(Arc::new(recorder));
}

/// Somebody with a guitar in their hands has only the pads, and reads there how to get out.
#[test]
fn the_pads_end_a_loop_and_give_it_up() {
    let mut studio = Studio::new();
    with_pads(&mut studio);
    let words = |studio: &mut Studio| {
        let pads = studio.pages.draw(&studio.f).0.unwrap().pads.unwrap();
        let [upper, lower] = &pads.rows[..] else {
            unreachable!()
        };
        (upper[2].does.clone(), lower[0].does.clone())
    };
    assert_eq!(words(&mut studio), ("teach loop".into(), String::new()));
    studio.press(L);
    studio.play(3.05, &["Am", "F", "C", "G"]);
    studio.until(2.0);
    assert_eq!(
        words(&mut studio),
        ("stop listening".into(), "cancel".into())
    );
    studio.until(6.0);
    assert_eq!(words(&mut studio), ("end here".into(), "cancel".into()));
    studio.press(ESC);
    assert_eq!(words(&mut studio).1, "");
    assert_eq!(studio.bars(), "Bb F");
}
