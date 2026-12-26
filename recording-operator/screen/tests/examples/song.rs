//! The same invented music in several studios. Each JSON-lines file
//! gives the complete lines where the setup or the state changes. Fill
//! the time between them from one short performance at 20 Hz, and use
//! earlier takes of that performance to make the overview.

use std::collections::BTreeMap;
use std::path::Path;

use serde::Deserialize;
use serde_json::{Value, json};

/// Down and up in ms, key and velocity, by MIDI channel.
type Notes = BTreeMap<u8, Vec<(u32, u32, u8, u8)>>;
#[derive(Deserialize)]
struct Music {
    notes: Notes,
    orchestra: Notes,
    controls: Vec<(u32, String, Value)>,
    peaks: BTreeMap<String, Vec<f64>>,
}

/// Input, gain, crest factor, and player.
#[derive(Deserialize)]
struct Source(String, f64, f64, char);

/// Start and length in seconds, gain, players and transposition.
#[derive(Deserialize)]
struct Take(usize, usize, f64, String, i16);

pub fn example(name: &str) -> (String, Option<String>) {
    let path = Path::new(env!("CARGO_MANIFEST_DIR"))
        .join("tests/examples/testdata")
        .join(format!("{name}.jsonl"));
    let text = std::fs::read_to_string(path).unwrap();
    let lines: Vec<Value> = text
        .lines()
        .map(|line| serde_json::from_str(line).unwrap())
        .collect();
    let last = lines.last().unwrap();
    if last["tracks"][0]["peak"].is_null() && lines[0]["tracks"][0]["peak"].is_null() {
        return (text, None);
    }
    let mut music: Music = serde_json::from_str(include_str!("testdata/music.json")).unwrap();
    let sources: BTreeMap<String, Source> =
        serde_json::from_str(include_str!("testdata/sources.json")).unwrap();
    let sessions: BTreeMap<String, Vec<Take>> =
        serde_json::from_str(include_str!("testdata/sessions.json")).unwrap();
    let synth = &last["instruments"][0];

    if synth["selection"] == "Full Harbor" {
        music.notes = std::mem::take(&mut music.orchestra);
    }
    if synth["parts"].is_null() {
        music.notes.retain(|&channel, _| channel == 1);
    }

    let session = last["session"]["name"].as_str().unwrap_or("evening");
    let players = if name == "flowing-sparse" {
        "sv"
    } else {
        &sessions[session].last().unwrap().3
    };
    let stream = music.lines(&lines, &sources, players);
    let overview = match (lines[0]["state"].as_str(), last["state"].as_str()) {
        // The session starts within the detail. The recorder has no
        // earlier seconds when control asks for the first overview.
        (Some("ready"), Some("recording")) => {
            Some(json!({"session":session,"from":0,"tracks":[]}).to_string())
        }
        (Some("recording"), _) => Some(music.overview(name, &lines, &sources, &sessions[session])),
        _ => None,
    };
    (stream, overview)
}

impl Music {
    fn lines(&self, lines: &[Value], sources: &BTreeMap<String, Source>, players: &str) -> String {
        let mut stream = String::new();
        for (i, base) in lines.iter().enumerate() {
            let start = base["now"].as_u64().unwrap() as u32;
            let end = lines
                .get(i + 1)
                .map_or(start + 50, |next| next["now"].as_u64().unwrap() as u32);
            let mut line = base.clone();
            for now in (start..end).step_by(50) {
                line["now"] = json!(now);
                if line["state"] == "recording" {
                    line["session"]["seconds"] = json!(
                        base["session"]["seconds"].as_f64().unwrap()
                            + f64::from(now - start) / 1000.0
                    );
                }
                for (j, track) in line["tracks"]
                    .as_array_mut()
                    .unwrap()
                    .iter_mut()
                    .enumerate()
                {
                    // Leave disconnected, clipped and muted inputs as given.
                    let Some(level) = base["tracks"][j]["peak"].as_f64() else {
                        continue;
                    };
                    let Source(source, gain, crest, player) =
                        &sources[track["name"].as_str().unwrap()];
                    if !players.contains(*player) || !(-80.0..0.0).contains(&level) {
                        continue;
                    }
                    let peak = (self.peaks[source][now as usize / 50 - 1] + gain).max(-72.0);
                    track["peak"] = json!(peak);
                    if track["rms"].is_number() {
                        track["rms"] = json!(peak - crest);
                    }
                }
                // An explicit chord can set the sound check's range
                // before the part of the song still visible on screen.
                if base["instruments"][0]["channels"].is_null() && line["state"] != "interrupted" {
                    line["instruments"][0]["channels"] = self.channels(now);
                }
                stream.push_str(&line.to_string());
                stream.push('\n');
            }
        }
        stream
    }

    fn channels(&self, now: u32) -> Value {
        let mut channels = Vec::new();
        for (&channel, keys) in &self.notes {
            let current: Vec<_> = keys
                .iter()
                .filter(|&&(down, up, ..)| down <= now && up > now - 50)
                .map(|&(down, up, key, velocity)| (key, velocity, down, (up <= now).then_some(up)))
                .collect();
            let mut data = json!({"channel":channel,"notes":current});
            if channel == 1 && self.notes.len() <= 4 {
                for (at, control, value) in &self.controls {
                    if *at > now {
                        break;
                    }
                    if control == "bend" {
                        data["bend"] = value.clone();
                    } else {
                        data["controllers"][control] = value.clone();
                    }
                }
            }
            channels.push(data);
        }
        json!(channels)
    }

    fn overview(
        &self,
        name: &str,
        lines: &[Value],
        sources: &BTreeMap<String, Source>,
        takes: &[Take],
    ) -> String {
        let last = lines.last().unwrap();
        let synth = &last["instruments"][0];
        let session = last["session"]["name"].as_str().unwrap();
        let length = lines[0]["session"]["seconds"].as_f64().unwrap() as usize;
        let mut tracks = Vec::new();
        let trouble = name == "recording-trouble";
        for track in last["tracks"].as_array().unwrap() {
            let input = track["name"].as_str().unwrap();
            let Source(source, gain, crest, player) = &sources[input];
            let mut peaks = vec![-72.; length];
            let mut means = vec![-82.; length];
            for Take(start, duration, volume, who, _) in takes {
                if !who.contains(*player) {
                    continue;
                }
                for t in *start..(start + duration).min(length) {
                    let i = 20 * (2 + (t - start) % 50);
                    let levels = &self.peaks[source][i..i + 20];
                    peaks[t] =
                        (levels.iter().copied().fold(-72., f64::max) + volume + gain).min(-0.6);
                    let power = levels.iter().map(|db| 10f64.powf(db / 10.)).sum::<f64>() / 20.;
                    means[t] = (10. * power.log10() + volume + gain - crest).round();
                }
            }
            if trouble && input == "guitar" {
                peaks[2438..].fill(-95.);
                means[2438..].fill(-95.);
            }
            if (trouble || name == "recording") && input == "kick" {
                peaks[2101] = 0.;
            }
            if name == "recording" && input == "snare" {
                peaks[1212] = 0.;
            }
            tracks.push(json!({"name":input,"peaks":peaks,"means":means}));
        }
        // These takes precede the first line. The last one can already
        // be interrupted or stopping.
        let instruments = if lines[0]["instruments"][0]["saving"] == true {
            json!([{"name":synth["name"],"channels":self.past(takes, length)}])
        } else {
            json!([])
        };
        let chorus = 2559.0 - last["now"].as_f64().unwrap() / 1000.0;
        let markers = match session {
            "sparse" => json!([{"seconds":150,"label":"from the top"}]),
            "rig" => json!([{"seconds":190,"label":"with keys"}]),
            _ => json!([
                {"seconds":742,"label":"the slow one"},
                {"seconds":1975,"label":"new ending"},
                {"seconds":chorus,"label":"second chorus"}
            ]),
        };
        let gaps = if trouble {
            json!([[1063, 1.8], [2524.4, 0.4]])
        } else {
            json!([])
        };
        json!({
            "session": session, "from": 0, "tracks": tracks,
            "markers": markers, "gaps": gaps,
            "instruments":instruments
        })
        .to_string()
    }

    /// How long each key was down in each second of the earlier takes.
    fn past(&self, takes: &[Take], length: usize) -> Vec<Value> {
        let mut channels = Vec::new();
        for (&channel, keys) in &self.notes {
            let mut seconds = Vec::new();
            for Take(start, duration, _, who, transpose) in takes {
                if !who.contains('s') {
                    continue;
                }
                for t in *start..(start + duration).min(length) {
                    // The larger ensemble joins a few parts at a time.
                    if self.notes.len() == 16
                        && t < [0, 130, 372, 640, 1086][usize::from(channel % 5)]
                    {
                        continue;
                    }
                    let sec = if self.notes.len() == 16 {
                        12 + (t - start) % 20
                    } else {
                        2 + (t - start) % 50
                    };
                    let ms = sec as u32 * 1000;
                    let mut pressed = BTreeMap::new();
                    for &(down, up, key, _) in keys {
                        let held = up.min(ms + 1000).saturating_sub(down.max(ms));
                        if held > 0 {
                            let key = i16::from(key) + if channel == 10 { 0 } else { *transpose };
                            *pressed.entry(key).or_insert(0) += held;
                        }
                    }
                    if !pressed.is_empty() {
                        seconds.push((t, pressed.into_iter().collect::<Vec<_>>()));
                    }
                }
            }
            channels.push(json!({"channel":channel,"seconds":seconds}));
        }
        channels
    }
}
