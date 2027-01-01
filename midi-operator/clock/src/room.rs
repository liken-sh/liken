//! A clock that a test sends, on a time of its own. A script says what comes when,
//! and the room keeps what the program wrote.

use std::cell::RefCell;
use std::collections::VecDeque;
use std::fmt::Write;
use std::rc::Rc;

use crate::log::quoted;
use crate::{Event, Follower, Inputs, Output, Part, Time};

thread_local!(static LOG: RefCell<Option<Vec<String>>> = const { RefCell::new(None) });

/// Keeps the line of a test's log, and returns false when no test asked for it.
pub(crate) fn keep(line: &str) -> bool {
    LOG.with_borrow_mut(|log| {
        log.as_mut()
            .map(|lines| lines.push(line.to_owned()))
            .is_some()
    })
}

/// Returns what the program logs while the function runs, without the times.
pub fn logged<T>(run: impl FnOnce() -> T) -> (T, Vec<String>) {
    LOG.set(Some(Vec::new()));
    let result = run();
    (result, LOG.take().unwrap_or_default())
}

#[derive(Clone, Debug)]
enum Arrival {
    Clock(Vec<u8>),
    Other(&'static str, Vec<u8>),
    EndOfClock,
    EndOfOther,
    Ended,
    /// The writes fail from now on, or work again.
    Refusing(bool),
    /// Something that only the test knows, such as a file that changes.
    Step(String),
}

/// What comes when. In the text of a script, each line is one step:
///
/// - `t 25000000 96` sends 96 ticks, and waits 25,000,000 ns after each of them.
/// - `c F0 7F` sends bytes of the clock, `k 90 3C 64` bytes of the keyboard in `chords`, and
///   `d 99 24 64` bytes of the drums. One line is one read.
/// - `w 1000` waits 1,000 ns.
/// - `c.` and `k.` end the clock and the keyboard.
/// - `x` ends the program, as the end of the script does.
/// - `f` makes the writes fail, and `f.` makes them work again.
/// - `+ words` calls what the test gave to [`Room::on_step`].
#[derive(Clone, Default)]
pub struct Script {
    arrivals: VecDeque<(Time, Arrival)>,
    at: Time,
}

impl Script {
    /// Reads the text of a script.
    pub fn read(text: &str) -> Self {
        let mut script = Self::default();
        for line in text.lines() {
            let (word, rest) = line.split_once(' ').unwrap_or((line, ""));
            let numbers = || {
                rest.split(' ')
                    .map(|number| number.parse().expect("a number"))
            };
            match word {
                "t" => {
                    let numbers: Vec<Time> = numbers().collect();
                    script.ticks(numbers[1], numbers[0]);
                }
                "w" => script.wait(numbers().sum()),
                "c" => script.clock(&bytes(rest)),
                "k" => script.other("chords", &bytes(rest)),
                "d" => script.other("drums", &bytes(rest)),
                "c." => script.come(Arrival::EndOfClock),
                "k." => script.come(Arrival::EndOfOther),
                "x" => script.come(Arrival::Ended),
                "f" => script.refuse(true),
                "f." => script.refuse(false),
                "+" => script.step(rest),
                "" => {}
                _ => panic!("the script has the line {line:?}"),
            }
        }
        script
    }

    fn come(&mut self, what: Arrival) {
        self.arrivals.push_back((self.at, what));
    }

    pub fn wait(&mut self, time: Time) {
        self.at += time;
    }

    pub fn clock(&mut self, bytes: &[u8]) {
        self.come(Arrival::Clock(bytes.to_vec()));
    }

    /// Sends bytes of another input, by its name.
    pub fn other(&mut self, name: &'static str, bytes: &[u8]) {
        self.come(Arrival::Other(name, bytes.to_vec()));
    }

    /// Sends what another program wrote, each message some time after it. What comes with a
    /// tick of the clock comes after the tick.
    pub fn hear(&mut self, name: &'static str, writes: &[(Time, Vec<u8>)], delay: Time) {
        for (at, bytes) in writes {
            let at = at + delay;
            let place = self.arrivals.partition_point(|(other, _)| *other <= at);
            let arrival = Arrival::Other(name, bytes.clone());
            self.arrivals.insert(place, (at, arrival));
        }
    }

    pub fn ticks(&mut self, count: i64, interval: Time) {
        for _ in 0..count {
            self.clock(&[0xF8]);
            self.wait(interval);
        }
    }

    pub fn step(&mut self, words: &str) {
        self.come(Arrival::Step(words.to_owned()));
    }

    pub fn refuse(&mut self, refusing: bool) {
        self.come(Arrival::Refusing(refusing));
    }

    /// What was sent, without its times.
    pub fn messages(&self) -> Vec<Vec<u8>> {
        let bytes = |(_, arrival): &(Time, Arrival)| match arrival {
            Arrival::Clock(bytes) | Arrival::Other(_, bytes) => Some(bytes.clone()),
            _ => None,
        };
        self.arrivals.iter().filter_map(bytes).collect()
    }

    /// Sends what a sender repeats before each bar.
    pub fn bar(&mut self, number: i64, beats: u8, unit: u8) {
        self.clock(&[
            0xF0,
            0x7F,
            0x7F,
            3,
            2,
            4,
            beats,
            unit.trailing_zeros() as u8,
            24,
            8,
            0xF7,
        ]);
        self.clock(&[
            0xF0,
            0x7F,
            0x7F,
            3,
            1,
            (number & 0x7F) as u8,
            (number >> 7 & 0x7F) as u8,
            0xF7,
        ]);
    }
}

/// Reads bytes such as `F0 7F`.
pub fn bytes(text: &str) -> Vec<u8> {
    text.split_whitespace()
        .map(|byte| u8::from_str_radix(byte, 16).expect("a byte"))
        .collect()
}

/// Reads bytes such as `4d546864`.
pub fn hex(text: &str) -> Vec<u8> {
    let digits = text.trim_matches('-').as_bytes().as_chunks::<2>().0;
    let byte = |pair: &[u8; 2]| u8::from_str_radix(str::from_utf8(pair).ok()?, 16).ok();
    digits
        .iter()
        .map(|pair| byte(pair).expect("a byte"))
        .collect()
}

struct State {
    script: Script,
    now: Time,
    ended: bool,
    refusing: bool,
    writes: Vec<(Time, Vec<u8>)>,
}

type OnStep = Rc<RefCell<dyn FnMut(Time, &str)>>;

/// The devices of a program in a test.
#[derive(Clone)]
pub struct Room {
    state: Rc<RefCell<State>>,
    on_step: OnStep,
}

impl Room {
    pub fn new(script: Script) -> Self {
        let state = State {
            script,
            now: 0,
            ended: false,
            refusing: false,
            writes: Vec::new(),
        };
        Self {
            state: Rc::new(RefCell::new(state)),
            on_step: Rc::new(RefCell::new(|_, _: &str| {})),
        }
    }

    /// Calls a function at each step of the script that begins with `+`.
    pub fn on_step(mut self, call: impl FnMut(Time, &str) + 'static) -> Self {
        self.on_step = Rc::new(RefCell::new(call));
        self
    }

    /// What the program wrote, and when.
    pub fn writes(&self) -> Vec<(Time, Vec<u8>)> {
        self.state.borrow().writes.clone()
    }

    /// Plays a part through the script on a channel, and returns what it wrote, what
    /// it logged, and how it ended, as the files of the Go programs have it.
    pub fn play<P: Part>(script: Script, part: P, channel: u8) -> String {
        Self::new(script).follow(part, channel)
    }

    /// Plays a part, as [`play`](Self::play) does.
    pub fn follow<P: Part>(mut self, part: P, channel: u8) -> String {
        let room = &mut self;
        let mut follower = Follower::new(part, Box::new(room.clone()), channel);
        let (ended, log) = logged(|| follower.play(room));
        room.story(&ended, &log)
    }

    /// Writes what happened, one line for each write.
    pub fn story(&self, ended: &Result<(), String>, log: &[String]) -> String {
        let mut story = String::new();
        for (at, data) in self.writes() {
            let bytes: Vec<String> = data.iter().map(|byte| format!("{byte:02X}")).collect();
            let _ = writeln!(story, "> {at} {}", bytes.join(" "));
        }
        for line in log {
            let _ = writeln!(story, "! {line}");
        }
        if let Err(error) = ended {
            let _ = writeln!(story, "= {}", quoted(error));
        }
        story
    }
}

impl Inputs for Room {
    fn now(&self) -> Time {
        self.state.borrow().now
    }

    fn ended(&self) -> bool {
        self.state.borrow().ended
    }

    fn wait(&mut self, deadline: Option<Time>, buffer: &mut [u8]) -> Result<Event, String> {
        let mut state = self.state.borrow_mut();
        loop {
            let next = state
                .script
                .arrivals
                .front()
                .map_or(state.script.at, |(at, _)| *at);
            if let Some(deadline) = deadline.filter(|deadline| *deadline <= next) {
                state.now = state.now.max(deadline);
                return Ok(Event::Deadline);
            }
            state.now = state.now.max(next);
            let mut take = |data: Vec<u8>| {
                buffer[..data.len()].copy_from_slice(&data);
                data.len()
            };
            match state.script.arrivals.pop_front().map(|(_, what)| what) {
                Some(Arrival::Clock(data)) => return Ok(Event::Clock(take(data))),
                Some(Arrival::Other(name, data)) => return Ok(Event::Other(name, take(data))),
                Some(Arrival::EndOfClock) => return Err("reading the clock: EOF".into()),
                Some(Arrival::EndOfOther) => return Err("reading the chords: EOF".into()),
                Some(Arrival::Refusing(refusing)) => state.refusing = refusing,
                Some(Arrival::Step(words)) => {
                    let now = state.now;
                    drop(state); // The test can ask for the time.
                    (self.on_step.borrow_mut())(now, &words);
                    return self.wait(deadline, buffer);
                }
                Some(Arrival::Ended) | None => {
                    state.ended = true;
                    return Ok(Event::Ended);
                }
            }
        }
    }
}

impl Output for Room {
    fn write(&mut self, message: &[u8]) -> Result<(), String> {
        let state = &mut *self.state.borrow_mut();
        state.writes.push((state.now, message.to_vec()));
        if state.refusing {
            Err("no such device".into())
        } else {
            Ok(())
        }
    }

    fn farewell(&mut self) {}
}

/// One recording of a program: what came when, and what the program wrote, logged, and
/// ended with. The Go programs that these ones replaced made the first ones.
///
/// ```text
/// @ the name of the case
/// % channel 10
/// t 25000000 96
/// > 25000000 99 24 7E
/// ! level=INFO msg=Playing
/// = "reading the clock: EOF"
/// ```
///
/// After the name come the settings of the case and the steps of its [`Script`]. A line
/// with `>` is a write with its time, one with `!` is a line of the log, and one with `=`
/// is the error at the end.
pub struct Recording {
    pub name: String,
    settings: Vec<(String, String)>,
    pub script: String,
    pub story: String,
}

impl Recording {
    /// Reads all recordings of a text.
    pub fn read_all(text: &str) -> Vec<Self> {
        let mut all: Vec<Self> = Vec::new();
        for line in text.lines() {
            if let Some(name) = line.strip_prefix("@ ") {
                all.push(Self {
                    name: name.into(),
                    settings: Vec::new(),
                    script: String::new(),
                    story: String::new(),
                });
                continue;
            }
            let recording = all.last_mut().expect("a line with @ comes first");
            if let Some((key, value)) = line
                .strip_prefix("% ")
                .and_then(|line| line.split_once(' '))
            {
                recording.settings.push((key.into(), value.into()));
                continue;
            }
            let to = if line.starts_with(['>', '!', '=']) {
                &mut recording.story
            } else {
                &mut recording.script
            };
            to.push_str(line);
            to.push('\n');
        }
        all
    }

    pub fn setting(&self, key: &str) -> Option<&str> {
        self.settings
            .iter()
            .find(|(each, _)| each == key)
            .map(|(_, value)| value.as_str())
    }

    /// The names and the texts of the files that the case has.
    pub fn files(&self) -> Vec<(&str, String)> {
        let files = self.settings.iter().filter(|(key, _)| key == "file");
        files
            // An empty text leaves no space after the name.
            .map(|(_, value)| value.split_once(' ').unwrap_or((value, "")))
            .map(|(name, text)| (name, text.replace('|', "\n")))
            .collect()
    }

    /// The channel of the notes.
    pub fn channel(&self, otherwise: u8) -> u8 {
        self.setting("channel")
            .map_or(otherwise, |channel| channel.parse().expect("a channel"))
    }
}
