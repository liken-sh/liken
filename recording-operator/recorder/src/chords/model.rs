//! The net of the chord finder. The program has one of its own, and an image that has only files
//! can replace it, as with the splitter's. The crate `chord-ear` runs the net, and mixes it with
//! the arithmetic.
//!
//! The program says on `GET /model` what became of the files, a stream of JSON lines as
//! `GET /state`:
//!
//! ```json
//! {"name":"small-1"}
//! {"name":"small-1","failure":"chords.safetensors: conv1a.bias is missing"}
//! ```
//!
//! The operator reads it for `ChordsReady`. It's a path of its own, because the program listens to
//! the inputs for as long as somebody reads the other one.

use std::io::Read;
use std::path::Path;
use std::sync::{Arc, Mutex, MutexGuard, PoisonError};
use std::time::{Duration, Instant};

use chord_ear::net::{CHANCES, Mix, Model, Net, Sure};
use chord_ear::{Ear, SecondNet, State};
use serde::{Deserialize, Serialize};

use super::finder::Input;
use super::folder::Folder;
use super::sound::{NewEar, SongEar};
use super::{Nanos, SECOND};

/// One line of `GET /model`. It never changes while the program runs.
#[derive(Clone, Debug, Default, Deserialize, PartialEq, Serialize)]
#[serde(deny_unknown_fields)]
pub struct Line {
    pub name: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub failure: Option<String>,
}

/// Reads the net from a directory, or takes the one of the program. A net that it can't use is no
/// reason to stop, so the answer also has why that one isn't there.
pub fn load(directory: Option<&Path>) -> (Arc<Model>, Option<String>) {
    match directory.map(read) {
        Some(Ok(model)) => (Arc::new(model), None),
        Some(Err(failure)) => (Arc::new(Model::own()), Some(failure)),
        None => (Arc::new(Model::own()), None),
    }
}

/// No file of a model can lead out of its directory, and nobody waits for a named pipe.
fn read(directory: &Path) -> Result<Model, String> {
    let folder = Folder::open(directory)
        .map_err(|error| format!("opening {}: {error}", directory.display()))?;
    Model::read(|name, most| {
        let within = |error: std::io::Error| format!("opening {name}: {error}");
        let file = folder.open_file(name).map_err(within)?;
        if !file.metadata().map_err(within)?.is_file() {
            return Err(format!("{name} isn't a file"));
        }
        let mut body = Vec::new();
        file.take(most + 1).read_to_end(&mut body).map_err(within)?;
        if body.len() as u64 > most {
            return Err(format!("{name} has more than {most} bytes"));
        }
        Ok(body)
    })
}

/// How an input gets its ears. One that people hear later uses the net, which needs the seconds
/// that follow.
pub fn ears(input: &Input, model: &Arc<Model>) -> NewEar {
    if !input.splits {
        return Box::new(|rate| Ok(Box::new(Ear::new(rate)?)));
    }
    let (name, model) = (input.name.clone(), Arc::clone(model));
    Box::new(move |rate| {
        let answers = Watch::default();
        let net = TimedNet {
            net: Net::new(Arc::clone(&model)),
            watch: answers.clone(),
        };
        Ok(Box::new(TimedEar {
            ear: Ear::with_net(rate, Box::new(net))?,
            name: name.clone(),
            hearing: Stopwatch::default(),
            answers,
        }))
    })
}

/// The times of one kind of work in one song.
#[derive(Clone, Copy, Debug, Default)]
struct Stopwatch {
    count: u32,
    all: Duration,
    worst: Duration,
}

impl Stopwatch {
    fn add(&mut self, began: Instant) {
        let took = began.elapsed();
        self.count += 1;
        self.all += took;
        self.worst = self.worst.max(took);
    }
}

/// The ear has the net, so both share this one.
#[derive(Clone, Default)]
struct Watch(Arc<Mutex<Stopwatch>>);

impl Watch {
    fn get(&self) -> MutexGuard<'_, Stopwatch> {
        self.0.lock().unwrap_or_else(PoisonError::into_inner)
    }
}

/// Measures what a song costs, for the log. All of it runs in the thread that hears the sound, so
/// a machine that is too slow shows here first.
struct TimedEar {
    ear: Ear,
    name: String,
    hearing: Stopwatch,
    answers: Watch,
}

impl SongEar for TimedEar {
    fn hear(&mut self, sound: &[f32]) {
        let began = Instant::now();
        self.ear.hear(sound);
        self.hearing.add(began);
    }

    fn heard(&self) -> Nanos {
        self.ear.heard()
    }

    fn at(&self, place: Nanos, state: &mut State) {
        self.ear.at(place, state);
    }

    fn strikes(&self) -> Vec<Nanos> {
        self.ear.strikes().collect()
    }

    fn restart(&mut self) {
        self.ear.restart();
    }

    fn later(&mut self, on: bool) {
        self.ear.later(on);
    }

    fn end(&mut self) {
        self.ear.end();
    }

    fn is_over(&mut self) {
        let hearing = std::mem::take(&mut self.hearing);
        let answers = std::mem::take(&mut *self.answers.get());
        if let Some(line) = cost(
            &self.name,
            self.ear.heard(),
            self.ear.silent(),
            hearing,
            answers,
        ) {
            eprintln!("chords: {line}");
        }
    }
}

/// Says what a song cost, when the net heard some of it.
fn cost(
    name: &str,
    heard: Nanos,
    silent: Nanos,
    hearing: Stopwatch,
    answers: Stopwatch,
) -> Option<String> {
    if answers.count == 0 || heard <= 0 {
        return None;
    }
    let seconds = heard as f64 / SECOND as f64;
    let milliseconds = |took: Duration| took.as_secs_f64() * 1000.0;
    Some(format!(
        "the end of a song of {seconds:.0} s on {name}. No chord sounded in {:.0}% of it. \
         Finding its chords took {:.1}% of that time, and {:.1} ms at most in one go. An answer \
         of the model took {:.1} ms on average and {:.1} ms at most",
        100.0 * silent as f64 / heard as f64,
        100.0 * hearing.all.as_secs_f64() / seconds,
        milliseconds(hearing.worst),
        milliseconds(answers.all / answers.count),
        milliseconds(answers.worst),
    ))
}

struct TimedNet {
    net: Net,
    watch: Watch,
}

impl SecondNet for TimedNet {
    fn tune(&mut self, semitones: f64) {
        self.net.tune(semitones);
    }

    fn hear(&mut self, sample: f32) {
        self.net.hear(sample);
    }

    fn answer(&mut self) {
        let began = Instant::now();
        self.net.answer();
        self.watch.get().add(began);
    }

    fn chances(&self, step: usize) -> Option<[f32; CHANCES]> {
        self.net.chances(step)
    }

    fn restart(&mut self) {
        self.net.restart();
    }

    fn weights(&self) -> Mix {
        self.net.weights()
    }

    fn sounds(&self) -> f64 {
        self.net.sounds()
    }

    fn sure(&self) -> Sure {
        self.net.sure()
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_model_that_nobody_can_read_is_replaced() {
        let made_up = Path::new("../chord-ear/testdata/net");
        let (model, failure) = load(Some(made_up));
        assert_eq!((&model.name[..], failure), ("made-up", None));
        let own = load(None).0.name.clone();
        let directory = tempfile::tempdir().unwrap();
        let path = directory.path().join("model.json");
        let failure = || {
            let (model, failure) = load(Some(directory.path()));
            assert_eq!(model.name, own);
            failure.unwrap()
        };
        assert!(failure().contains("opening model.json: No such file"));
        std::fs::create_dir(&path).unwrap();
        assert_eq!(failure(), "model.json isn't a file");
        std::fs::remove_dir(&path).unwrap();
        std::os::unix::fs::symlink("/etc/hostname", &path).unwrap();
        assert!(failure().contains("leads out of its directory"));
        std::fs::remove_file(&path).unwrap();
        std::fs::write(&path, vec![b' '; 1 << 20]).unwrap();
        assert!(failure().contains("model.json has more than"));
        let (_, failure) = load(Some(Path::new("testdata/no-model")));
        assert!(failure.unwrap().starts_with("opening testdata/no-model"));
    }

    #[test]
    fn the_log_says_how_long_the_model_took_for_a_song() {
        let watch = |count, all, worst| Stopwatch {
            count,
            all: Duration::from_millis(all),
            worst: Duration::from_millis(worst),
        };
        let line = cost(
            "phone",
            33 * SECOND,
            11 * SECOND,
            watch(660, 660, 9),
            watch(40, 100, 8),
        );
        assert_eq!(
            line.unwrap(),
            "the end of a song of 33 s on phone. No chord sounded in 33% of it. Finding its \
             chords took 2.0% of that time, and 9.0 ms at most in one go. An answer of the model \
             took 2.5 ms on average and 8.0 ms at most"
        );
        assert_eq!(
            cost("phone", SECOND, 0, watch(1, 1, 1), watch(0, 0, 0)),
            None
        );
    }
}
