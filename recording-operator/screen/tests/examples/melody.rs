//! What the tuner hears of a player. `testdata/melodies.json` has each note
//! as points of milliseconds and cents, and from when it has a vibrato.

use std::collections::BTreeMap;

use serde::Deserialize;
use serde_json::{Value, json};

#[derive(Deserialize)]
struct Melody {
    track: String,
    notes: Vec<Note>,
}

#[derive(Deserialize)]
struct Note {
    key: u8,
    points: Vec<(f64, f64)>,
    /// When it begins, and its depth in cents.
    vibrato: Option<(f64, f64)>,
}

impl Note {
    fn cents(&self, now: f64) -> Option<f64> {
        let next = self.points.iter().position(|(t, _)| *t > now)?;
        let (a, from) = *self.points.get(next.checked_sub(1)?)?;
        let (b, to) = self.points[next];
        let (start, depth) = self.vibrato.unwrap_or((now, 0.0));
        let turn = (now * 5.4 / 1000.0 * std::f64::consts::TAU).sin();
        let vibrato = depth * ((now - start) / 1000.0).clamp(0.0, 1.0) * turn;
        // No string and no lip stands quite still.
        let noise = 0.3 * (now / 37.0).sin();
        Some(from + (to - from) * (now - a) / (b - a) + vibrato + noise)
    }
}

/// Adds the player of this example to its lines.
pub fn play(name: &str, stream: &str) -> String {
    let melodies: BTreeMap<String, Melody> =
        serde_json::from_str(include_str!("testdata/melodies.json")).unwrap();
    let melody = &melodies[name];
    let lines = stream.lines().map(|line| {
        let mut line: Value = serde_json::from_str(line).unwrap();
        let now = line["now"].as_f64().unwrap();
        let sound = melody
            .notes
            .iter()
            .find_map(|note| Some((note, note.cents(now)?)));
        let tracks = line["tracks"].as_array_mut().unwrap();
        let track = tracks.iter_mut().find(|t| t["name"] == melody.track);
        let track = track.expect("the input of the melody");
        if let Some((note, cents)) = sound {
            let hertz = 440.0 * ((f64::from(note.key) - 69.0 + cents / 100.0) / 12.0).exp2();
            let peak = -14.0 - (now - note.points[0].0) / 1000.0 + (now / 90.0).sin();
            track["peak"] = json!(peak);
            track["rms"] = json!(peak - 7.0);
            track["pitch"] = json!({"note": note.key, "cents": cents, "hertz": hertz});
        } else {
            track["peak"] = json!(-74.0);
            track["rms"] = json!(-84.0);
        }
        line.to_string()
    });
    lines.collect::<Vec<_>>().join("\n")
}

/// The part of a stream until this millisecond.
pub fn until(stream: &str, now: f64) -> String {
    let time = |line: &&str| serde_json::from_str::<Value>(line).unwrap()["now"].as_f64();
    let lines: Vec<&str> = stream.lines().filter(|l| time(l) <= Some(now)).collect();
    lines.join("\n")
}
