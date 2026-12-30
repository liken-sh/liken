//! Where each file of a session has sound.
//!
//! The archive's overview knows it. Its values have no names in the outbox, and
//! an old session has none, so then the files are read: each one from its start
//! to the first sound, and from its end back to the last one.

use std::collections::BTreeMap;
use std::path::Path;

use serde::{Deserialize, Serialize};

use crate::player::archived::{self, Levels};
use crate::player::files::{Files, Source, Store, Track};
use crate::player::waves::parameter;
use crate::session::{is_directory, is_label};

/// A second below this level is silence, in dBFS.
const QUIETEST: f64 = -45.0;

/// The answer of `GET /sounds`.
#[derive(Clone, Debug, Deserialize, PartialEq, Serialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct Sounds {
    pub sample_rate: u32,
    pub frames: u64,
    pub sounds: BTreeMap<String, Span>,
    /// How many frames after its note a Sequencer sounds ([`super::delay`]). Absent
    /// when nobody knows.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub delay: Option<u64>,
    /// Whether the search ended early, so another one can find a delay, or a better one.
    #[serde(default, skip_serializing_if = "std::ops::Not::not")]
    pub delay_unfinished: bool,
}

/// From the start of the first second with sound to the end of the last one,
/// in frames of the files.
#[derive(Clone, Debug, Deserialize, PartialEq, Serialize)]
#[serde(deny_unknown_fields)]
pub struct Span {
    pub from: u64,
    pub to: u64,
    /// The first sample in that first second that is loud enough. Absent when the
    /// file has none there, or can't be read.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub heard: Option<u64>,
}

/// The session that a client asked for.
#[derive(Clone, Debug, PartialEq)]
pub struct Request {
    pub uid: String,
    pub directory: Option<String>,
    pub pods: Option<Pods>,
}

/// Where the notes of the session's Sequencers are.
#[derive(Clone, Debug, PartialEq)]
pub struct Pods {
    /// The directory in the outbox.
    pub name: String,
    /// The one below the archive, when the archive has them.
    pub directory: Option<String>,
}

impl Request {
    pub fn parse(query: &str) -> Result<Self, String> {
        let uid = parameter(query, "recording").ok_or("recording is missing")?;
        if !is_label(&uid.to_ascii_lowercase()) {
            return Err(format!("recording: {uid:?} isn't a uid"));
        }
        let below = |name: &str| {
            let directory = parameter(query, name).filter(|value| !value.is_empty());
            if directory.as_deref().is_some_and(|path| !is_directory(path)) {
                return Err(format!("{name}: want a path below the archive"));
            }
            Ok(directory)
        };
        let pods = parameter(query, "pods").filter(|value| !value.is_empty());
        if let Some(name) = pods.as_deref()
            && !is_label(&name.to_ascii_lowercase())
        {
            return Err(format!("pods: {name:?} isn't the name of a directory"));
        }
        let directory = below("directory")?;
        let of_pods = below("podsDirectory")?;
        Ok(Self {
            uid,
            directory,
            pods: pods.map(|name| Pods {
                name,
                directory: of_pods,
            }),
        })
    }
}

/// Looks for the sounds, or returns `None` when the session isn't there.
pub fn find(files: &Files, request: &Request) -> Option<Sounds> {
    let outbox = files.outbox.join(&request.uid);
    if let Some(names) = tracks_in(&outbox) {
        return search(files, request, Store::Outbox, &names, &Levels::new());
    }
    let directory = files.archive.join(request.directory.as_ref()?);
    match archived::summary(&directory) {
        Some(summary) => {
            let names: Vec<String> = summary.tracks.into_iter().map(|t| t.name).collect();
            let levels = archived::levels(&directory);
            search(files, request, Store::Archive, &names, &levels)
        }
        None => {
            let names = tracks_in(&directory)?;
            search(files, request, Store::Archive, &names, &Levels::new())
        }
    }
}

/// The names of the tracks in a directory, or `None` without one.
fn tracks_in(directory: &Path) -> Option<Vec<String>> {
    let entries = std::fs::read_dir(directory).ok()?;
    let names = entries.filter_map(|entry| {
        let name = entry.ok()?.file_name().into_string().ok()?;
        let name = name.strip_suffix(".wav")?;
        is_label(name).then(|| name.to_owned())
    });
    let names: Vec<String> = names.collect();
    (!names.is_empty()).then_some(names)
}

fn search(
    files: &Files,
    request: &Request,
    store: Store,
    names: &[String],
    levels: &Levels,
) -> Option<Sounds> {
    let mut found: Option<Sounds> = None;
    for (index, name) in names.iter().enumerate() {
        let source = Source {
            uid: &request.uid,
            directory: request.directory.as_deref(),
            track: name,
            sample_rate: 0,
        };
        // A track whose file is gone has no sound that anyone could play.
        let Ok(track) = files.open(store, &source) else {
            continue;
        };
        let sounds = found.get_or_insert_with(|| Sounds {
            sample_rate: track.sample_rate,
            frames: track.frames,
            sounds: BTreeMap::new(),
            delay: None,
            delay_unfinished: false,
        });
        let rate = u64::from(track.sample_rate);
        let level = |second: u64| match levels.get(&(second as usize)) {
            Some(peaks) => peaks.get(index).copied().flatten(),
            None => peak(&track, second),
        };
        let has_sound = |second: &u64| level(*second).is_some_and(|level| level >= QUIETEST);
        let seconds = 0..track.frames.div_ceil(rate);
        let Some(first) = seconds.clone().find(has_sound) else {
            continue;
        };
        let last = seconds.rev().find(has_sound).unwrap_or(first);
        let span = Span {
            from: first * rate,
            to: ((last + 1) * rate).min(track.frames),
            heard: heard(&track, first),
        };
        sounds.sounds.insert(name.clone(), span);
    }
    found
}

/// The highest level in a second of a file. A stretch that can't be read has
/// none.
fn peak(track: &Track, second: u64) -> Option<f64> {
    let highest = read(track, second)?
        .iter()
        .fold(0f32, |most, sample| most.max(sample.abs()));
    (highest > 0.0).then(|| decibels(highest))
}

/// The first sample in a second of a file that isn't silence, in frames of the file.
fn heard(track: &Track, second: u64) -> Option<u64> {
    let samples = read(track, second)?;
    let first = samples
        .iter()
        .position(|sample| decibels(sample.abs()) >= QUIETEST)?;
    Some(second * u64::from(track.sample_rate) + first as u64)
}

fn read(track: &Track, second: u64) -> Option<Vec<f32>> {
    let mut samples = vec![0.0; track.sample_rate as usize];
    let from = second * u64::from(track.sample_rate);
    track.read(from, &mut samples).ok()?;
    Some(samples)
}

fn decibels(level: f32) -> f64 {
    20.0 * f64::from(level).log10()
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::player::files::tests::{Disk, disk};
    use std::fs;

    const EXAMPLE: &str = include_str!("../../testdata/play-sounds.json");
    const UNFINISHED: &str = include_str!("../../testdata/play-sounds-unfinished.json");
    const RATE: usize = 8_000;

    /// A file of 5.5 seconds that is loud in some of them.
    fn seconds(loud: &[usize]) -> Vec<f32> {
        let level = |frame: usize| {
            if loud.contains(&(frame / RATE)) {
                0.1
            } else {
                0.001
            }
        };
        (0..RATE * 11 / 2).map(level).collect()
    }

    fn request(directory: Option<&str>) -> Request {
        Request {
            uid: "session".into(),
            directory: directory.map(str::to_owned),
            pods: None,
        }
    }

    fn found(disk: &Disk, directory: Option<&str>) -> Option<Vec<(String, u64, u64)>> {
        let sounds = find(&disk.files, &request(directory))?;
        assert_eq!((sounds.sample_rate, sounds.frames), (8_000, 44_000));
        let spans = sounds.sounds.into_iter();
        Some(spans.map(|(name, s)| (name, s.from, s.to)).collect())
    }

    fn write(disk: &Disk, store: Store, directory: &str) {
        for (name, loud) in [("guitar", &[1, 3][..]), ("vocals", &[5]), ("kick", &[])] {
            disk.track(store, directory, name, RATE as u32, &seconds(loud));
        }
    }

    #[test]
    fn the_example_is_what_the_player_writes() {
        for text in [EXAMPLE, UNFINISHED] {
            let example: Sounds = serde_json::from_str(text).unwrap();
            assert_eq!(serde_json::to_string(&example).unwrap(), text.trim_end());
        }
    }

    #[test]
    fn the_files_say_where_sound_is() {
        let want = vec![
            ("guitar".to_owned(), 8_000, 32_000),
            ("vocals".to_owned(), 40_000, 44_000),
        ];
        let disk = disk();
        assert_eq!(found(&disk, Some("room/monday")), None);
        write(&disk, Store::Archive, "room/monday");
        assert_eq!(found(&disk, None), None);
        assert_eq!(found(&disk, Some("room/monday")), Some(want.clone()));
        write(&disk, Store::Outbox, "session");
        assert_eq!(found(&disk, None), Some(want));
    }

    #[test]
    fn a_sound_in_the_middle_of_a_second_is_found_to_the_sample() {
        let disk = disk();
        let mut samples = seconds(&[3]);
        samples[RATE + 2_500] = -0.02;
        samples[RATE + 2_400] = 0.005;
        disk.track(Store::Outbox, "session", "guitar", RATE as u32, &samples);
        let sounds = find(&disk.files, &request(None)).unwrap();
        let guitar = &sounds.sounds["guitar"];
        assert_eq!((guitar.from, guitar.heard), (8_000, Some(10_500)));
    }

    #[test]
    fn the_overview_says_it_for_the_seconds_that_it_has() {
        let disk = disk();
        write(&disk, Store::Archive, "room/monday");
        let directory = disk.files.archive.join("room/monday");
        let yaml = "tracks:\n- name: kick\n- name: guitar\n- name: vocals\n- name: gone\n";
        fs::write(directory.join("session.yaml"), yaml).unwrap();
        let lines = [
            r#"{"tracks":{"second":0,"peaks":[-45.0,-45.1,null],"means":[]}}"#,
            r#"{"tracks":{"second":1,"peaks":[-60,-50,null],"means":[]}}"#,
        ];
        fs::write(directory.join("overview.jsonl"), lines.join("\n")).unwrap();
        let want = vec![
            ("guitar".to_owned(), 24_000, 32_000),
            ("kick".to_owned(), 0, 8_000),
            ("vocals".to_owned(), 40_000, 44_000),
        ];
        assert_eq!(found(&disk, Some("room/monday")), Some(want));
    }

    #[test]
    fn a_name_that_leaves_its_directory_is_refused() {
        let whole = "recording=session&directory=room%2Fmonday";
        assert_eq!(Request::parse(whole), Ok(request(Some("room/monday"))));
        assert_eq!(Request::parse("recording=session"), Ok(request(None)));
        for wrong in [
            "",
            "recording=..",
            "recording=a%2Fb",
            "recording=a&directory=../b",
            "recording=a&pods=..",
            "recording=a&pods=a%2Fb",
            "recording=a&pods=b&podsDirectory=../b",
        ] {
            assert!(Request::parse(wrong).is_err(), "{wrong}");
        }
    }
}
