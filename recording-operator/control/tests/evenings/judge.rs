//! Compares what control did with the recording.

use std::collections::VecDeque;
use std::time::Duration;

use serde_json::{Number, Value};

use crate::tape::Event;

/// How far two times can be apart. The timers of tokio have whole milliseconds.
pub const CLOSE: i64 = 3_000_000;

/// How long the first answers of the API server can take.
const FIRST_MOMENT: i64 = 100_000_000;

/// How long a watch can wait after its connection broke.
const LONGEST_BREAK: i64 = 1_700_000_000;

/// The IDs of commands are random, 26 letters and digits each.
pub fn ids_in(text: &str) -> Vec<&str> {
    let is_other = |letter: char| !letter.is_ascii_uppercase() && !('2'..='7').contains(&letter);
    text.split(is_other)
        .filter(|word| word.len() == 26)
        .collect()
}

fn plain(text: &str) -> Value {
    let mut text = text.to_owned();
    for id in ids_in(&text.clone()) {
        text = text.replace(id, "ID");
    }
    let mut value = serde_json::from_str(&text).unwrap_or(Value::String(text));
    without_listen(&mut value);
    value
}

/// The program in Go knew no `listen`, so it never took one away.
fn without_listen(body: &mut Value) {
    if let Some(Value::Object(chords)) = body.pointer_mut("/spec/clock/loop")
        && chords.get("listen").is_some_and(Value::is_null)
    {
        chords.remove("listen");
    }
}

fn sorted(query: &str) -> Vec<&str> {
    let mut parts: Vec<_> = query.split('&').filter(|part| !part.is_empty()).collect();
    parts.sort_unstable();
    parts
}

/// The requests of a recording that control didn't make yet.
#[derive(Default)]
pub struct Requests {
    left: VecDeque<Event>,
}

impl Requests {
    pub fn of(events: &[Event], kind: &str) -> Self {
        Self::of_either(events, kind, kind)
    }

    pub fn of_either(events: &[Event], kind: &str, other: &str) -> Self {
        let is_one = |event: &&Event| event.kind == kind || event.kind == other;
        let left = events.iter().filter(is_one);
        Self {
            left: left.cloned().collect(),
        }
    }

    /// Takes the one that is the closest in time of those that fit.
    pub fn take(&mut self, now: i64, fits: impl Fn(&Event) -> bool) -> Option<Event> {
        let fitting = self.left.iter().enumerate().filter(|(_, each)| fits(each));
        let (index, _) = fitting.min_by_key(|(_, each)| (each.at - now).abs())?;
        self.left.remove(index)
    }

    pub fn closest(&self, now: i64, fits: impl Fn(&Event) -> bool) -> Option<&Event> {
        let fitting = self.left.iter().filter(|each| fits(each));
        fitting.min_by_key(|each| (each.at - now).abs())
    }

    pub fn left(&self) -> impl Iterator<Item = &Event> {
        self.left.iter()
    }
}

pub struct Asked<'a> {
    pub method: &'a str,
    pub path: &'a str,
    pub query: &'a str,
    pub body: &'a str,
}

impl Asked<'_> {
    pub fn fits(&self, event: &Event) -> bool {
        event.method == self.method
            && event.path == self.path
            && sorted(&event.query) == sorted(self.query)
            && is_close(&plain(&event.body), &plain(self.body))
    }
}

/// Whether a number is a whole one that has a point. Go writes none.
fn has_a_needless_point(number: &Number) -> bool {
    number.is_f64() && number.as_f64().is_some_and(|value| value.fract() == 0.0)
}

/// Whether two values say the same. Times and seconds can be some milliseconds apart.
pub fn is_close(one: &Value, other: &Value) -> bool {
    match (one, other) {
        (Value::Number(one), Value::Number(other)) => {
            if [one, other].into_iter().any(has_a_needless_point) {
                return false;
            }
            let (one, other) = (one.as_f64().unwrap(), other.as_f64().unwrap());
            let most = if one.fract() == 0.0 && other.fract() == 0.0 {
                3.0
            } else {
                0.003
            };
            one == other
                || one.abs() > 1000.0 && (one - other).abs() <= most
                || most < 1.0 && (one - other).abs() <= most
        }
        (Value::Array(one), Value::Array(other)) => {
            one.len() == other.len()
                && one
                    .iter()
                    .zip(other)
                    .all(|(one, other)| is_close(one, other))
        }
        (Value::Object(one), Value::Object(other)) => {
            one.len() == other.len()
                && one.iter().all(|(name, value)| {
                    other.get(name).is_some_and(|other| is_close(value, other))
                })
        }
        _ => one == other,
    }
}

/// Says where two values differ.
pub fn difference(path: &str, want: &Value, got: &Value) -> Vec<String> {
    match (want, got) {
        (Value::Object(want), Value::Object(got)) => {
            let names: std::collections::BTreeSet<_> = want.keys().chain(got.keys()).collect();
            let nothing = &Value::Null;
            let of = |name: &String| {
                let (want, got) = (
                    want.get(name).unwrap_or(nothing),
                    got.get(name).unwrap_or(nothing),
                );
                difference(&format!("{path}.{name}"), want, got)
            };
            names.into_iter().flat_map(of).collect()
        }
        (Value::Array(want), Value::Array(got)) if want.len() == got.len() => {
            let pairs = want.iter().zip(got).enumerate();
            pairs
                .flat_map(|(at, (want, got))| difference(&format!("{path}[{at}]"), want, got))
                .collect()
        }
        _ if is_close(want, got) => vec![],
        _ => vec![format!("{path}: want {want}, got {got}")],
    }
}

/// The lines of the screen, with the last one of each moment. What was between two changes of
/// one moment depends on which program was first.
pub fn settled(lines: impl IntoIterator<Item = (i64, String)>) -> Vec<(i64, Value)> {
    let mut settled: Vec<(i64, Value)> = vec![];
    for (at, line) in lines {
        serde_json::from_str::<screen_contract::Line>(&line).expect("the screen reads a line");
        let mut line: Value = serde_json::from_str(&line).expect("a line is JSON");
        if let Some(page) = line.get_mut("page").and_then(Value::as_object_mut) {
            // The Go program had no picture of the pads.
            page.remove("pads");
        }
        match settled.last_mut() {
            Some(last) if at - last.0 < CLOSE => last.1 = line,
            _ => settled.push((at, line)),
        }
    }
    settled
}

/// Returns the lines that don't depend on chance. In the first moment of an evening the
/// watches answer one after the other, and only the last line of it counts. After a break,
/// a watch waits for a time that is random in Go and here, and nothing of that time counts.
pub fn certain(began: i64, breaks: &[i64], lines: Vec<(i64, Value)>) -> Vec<(i64, Value)> {
    let is_first = |at: i64| at - began < FIRST_MOMENT;
    let first = lines.iter().filter(|line| is_first(line.0)).count();
    let is_random = |at: i64| {
        breaks
            .iter()
            .any(|from| (0..LONGEST_BREAK).contains(&(at - from)))
    };
    let lines = lines.into_iter().skip(first.saturating_sub(1));
    lines
        .map(|(at, mut line)| {
            if is_first(at) {
                line["now"] = 0.into();
                return (began, line);
            }
            (at, line)
        })
        .filter(|line| !is_random(line.0))
        .collect()
}

/// Compares the lines, and says the first difference and how many lines differ.
pub fn compare(began: i64, want: &[(i64, Value)], got: &[(i64, Value)]) -> Option<String> {
    if want.len() != got.len() {
        let (want, got) = (want.len(), got.len());
        return Some(format!("want {want} lines, got {got}"));
    }
    let after = |at: i64| Duration::from_nanos((at - began).unsigned_abs());
    let pairs = want.iter().zip(got).filter_map(|(want, got)| {
        let found = difference("", &want.1, &got.1);
        let is_late = (want.0 - got.0).abs() > CLOSE;
        (is_late || !found.is_empty()).then(|| {
            let (want, got) = (after(want.0), after(got.0));
            format!(
                "want the line of {want:?}, got it after {got:?}: {}",
                found.join("; ")
            )
        })
    });
    let differ: Vec<_> = pairs.collect();
    let first = differ.first()?;
    Some(format!(
        "{} of {} lines differ: {first}",
        differ.len(),
        want.len()
    ))
}
