//! How long after its note a Sequencer sounds in the files of a session.
//!
//! A note leaves on a beat of the clock. MIDI, the synthesizer, and the mixer take
//! some time, always the same, until the files have its sound. A Sequencer's
//! attacks are therefore all at one distance from their notes. The attacks of a
//! person who plays along spread much wider, and give no answer.

use std::cmp::Reverse;
use std::collections::BTreeMap;
use std::fs;
use std::io;
use std::os::fd::AsFd;
use std::path::PathBuf;
use std::sync::atomic::{AtomicBool, AtomicUsize, Ordering};
use std::sync::{Arc, Mutex, PoisonError, mpsc};
use std::thread;
use std::time::{Duration, Instant};

use rustix::event::{PollFd, PollFlags, Timespec, poll};
use rustix::io::Errno;

use crate::http::Reader;
use crate::journal;
use crate::midi::{Action, action, smf};
use crate::notes::timing::Timing;
use crate::notes::{self, Line, from_hex};
use crate::player::files::{Fault, Files, Source, Store, Track};
use crate::player::shelf::{yield_the_cpu, yield_the_disk};
use crate::player::sounds::{Pods, Request, Sounds};

/// How long the whole search can take. Whoever opens a session waits for it.
pub const PATIENCE: Duration = Duration::from_secs(3);

/// Notes that are this close together are one moment, in milliseconds.
const TOGETHER: u32 = 5;

/// The stretch in which the attack is looked for, in milliseconds from the note. The
/// time of a note can be a little off, so it begins before the note.
const EARLIEST: u32 = 3;
const LATEST: u32 = 45;

/// The stretch before that one, which has to be quieter, in milliseconds.
const BEFORE: u32 = 20;

/// How much louder the attack has to be, and the least that it can be.
const LOUDER: f32 = 3.0;
const QUIETEST: f32 = 3e-5;

/// An attack begins where the level has risen by this part.
const BEGINS: f32 = 0.2;

/// How far apart the attacks of a Sequencer can be, in milliseconds.
const SPREAD: u32 = 3;

/// The fewest attacks that have to be that close together. They also have to be
/// half of all.
const FEWEST: usize = 12;

/// The moments that are read of one track: some from each of these parts of the
/// session. The first one of each part shows whether the others are worth it.
const PARTS: usize = 24;
const IN_A_PART: usize = 5;

/// How many reads run at one time. A read from a share mostly waits for the network.
pub const READERS: usize = 8;

/// Says whether a search has to end.
type Over<'a> = &'a (dyn Fn() -> bool + Sync);

#[derive(Clone, Copy, Debug, Default, PartialEq)]
pub struct Answer {
    /// The time from a note to its sound, in frames of the files.
    pub delay: Option<u64>,
    /// The search ended early, so another one can find a delay, or a better one.
    pub unfinished: bool,
}

impl Answer {
    pub const UNFINISHED: Self = Self {
        delay: None,
        unfinished: true,
    };
}

/// Runs a search in a thread of its own, until `limit`, until `client` leaves, or
/// until something plays that needs the disk. The answer is then the best delay so
/// far. `search` gets a function that says whether it has to end. A share that hangs
/// keeps the thread, but nobody waits for it any longer. `running` counts the thread
/// until it ends.
pub(crate) fn within(
    limit: Duration,
    client: impl AsFd,
    running: Reader,
    is_playing: impl Fn() -> bool + Send + Sync + 'static,
    search: impl FnOnce(Over, &Mutex<Option<u64>>) -> bool + Send + 'static,
) -> Answer {
    // The end of the thread closes the pipe, also after a panic.
    let Ok((ended, end)) = io::pipe() else {
        return Answer::UNFINISHED;
    };
    let best = Arc::new(Mutex::new(None));
    let is_over = Arc::new(AtomicBool::new(false));
    let (sender, finished) = mpsc::channel();
    let (so_far, stop) = (Arc::clone(&best), Arc::clone(&is_over));
    let search = move || {
        let is_over = || {
            // Once it has to end, it doesn't go on after the song is there.
            if is_playing() {
                stop.store(true, Ordering::Relaxed);
            }
            stop.load(Ordering::Relaxed)
        };
        let _ = sender.send(search(&is_over, &so_far));
        drop((running, end));
    };
    // Without a thread, the pipe is closed and the wait ends at once.
    let _ = thread::Builder::new().spawn(search);
    wait(limit, &ended, &client);
    is_over.store(true, Ordering::Relaxed);
    let delay = *best.lock().unwrap_or_else(PoisonError::into_inner);
    Answer {
        delay,
        unfinished: !finished.try_recv().unwrap_or(false),
    }
}

/// Waits until the other end of the pipe or the client is gone, for at most `limit`.
fn wait(limit: Duration, ended: &impl AsFd, client: &impl AsFd) {
    let until = Instant::now() + limit;
    let mut either = [
        PollFd::new(ended, PollFlags::IN),
        PollFd::new(client, PollFlags::RDHUP),
    ];
    loop {
        let left = Timespec::try_from(until.saturating_duration_since(Instant::now())).ok();
        // Only a signal goes on with the wait.
        if poll(&mut either, left.as_ref()) != Err(Errno::INTR) {
            return;
        }
    }
}

/// Looks for the time from a note to its sound, and keeps `best` at the most
/// trustworthy one so far. Returns false when it had to end first.
pub fn find(
    files: &Files,
    request: &Request,
    sounds: &Sounds,
    is_over: Over,
    best: &Mutex<Option<u64>>,
) -> bool {
    let Some(pods) = &request.pods else {
        return true;
    };
    search(files, request, pods, sounds, is_over, best).is_some()
}

fn search(
    files: &Files,
    request: &Request,
    pods: &Pods,
    sounds: &Sounds,
    is_over: Over,
    best: &Mutex<Option<u64>>,
) -> Option<()> {
    let rate = sounds.sample_rate;
    let names: Vec<&String> = sounds.sounds.keys().collect();
    let tracks = side_by_side(&names, is_over, |name| open(files, request, name, rate))?;
    let tracks: Vec<Track> = tracks.into_iter().flatten().collect();
    let mut sequencers: Vec<Vec<u64>> = played(files, pods, rate, sounds.frames, is_over)?
        .into_iter()
        .map(|frames| moments(frames, rate))
        .collect();
    sequencers.sort_by_key(|moments| Reverse(moments.len()));
    let mut most = 0;
    for moments in &sequencers {
        let moments = chosen(moments);
        // One with fewer moments than another one has matches can't win.
        if moments.len() < FEWEST.max(most) {
            break;
        }
        let (first, others) = moments.split_at(moments.len().min(PARTS));
        let mut found: Option<Match> = None;
        for (track, mut attacks) in promising(&tracks, first, rate, is_over)? {
            if found.is_none() && attacks.len() + others.len() <= most {
                continue;
            }
            let more = side_by_side(others, is_over, |moment| attack_after(track, *moment, rate))?;
            attacks.extend(more.into_iter().flatten());
            let Some(next) = matched(attacks, rate) else {
                continue;
            };
            // A microphone hears a loudspeaker later than the mixer hears the
            // synthesizer.
            let both = found.map_or(next, |found| Match {
                count: found.count.max(next.count),
                delay: found.delay.min(next.delay),
            });
            found = Some(both);
            if both.count > most {
                // The attack can't be before its note.
                let delay = both.delay.max(0) as u64;
                *best.lock().unwrap_or_else(PoisonError::into_inner) = Some(delay);
            }
        }
        most = most.max(found.map_or(0, |found| found.count));
    }
    Some(())
}

/// The tracks that can have the sound of a Sequencer, with their attacks at the first
/// moments. The one with the most that are close together comes first, so that a
/// search without much time ends with the best one.
fn promising<'a>(
    tracks: &'a [Track],
    moments: &[u64],
    rate: u32,
    is_over: Over,
) -> Option<Vec<(&'a Track, Vec<i64>)>> {
    let reads: Vec<(&Track, u64)> = tracks
        .iter()
        .flat_map(|track| moments.iter().map(move |moment| (track, *moment)))
        .collect();
    let found = side_by_side(&reads, is_over, |(track, moment)| {
        attack_after(track, *moment, rate)
    })?;
    let mut all: Vec<(usize, &Track, Vec<i64>)> = Vec::new();
    for (track, attacks) in tracks.iter().zip(found.chunks(moments.len())) {
        let mut attacks: Vec<i64> = attacks.iter().copied().flatten().collect();
        let near = closest(&mut attacks, rate).len();
        // The attacks of a person are nowhere close together.
        if near > 0 && (attacks.len() < FEWEST || near * 3 > attacks.len()) {
            all.push((near, track, attacks));
        }
    }
    all.sort_by_key(|(near, ..)| Reverse(*near));
    Some(all.into_iter().map(|(_, track, a)| (track, a)).collect())
}

/// Does some jobs, several at one time, and returns what each one gave, or `None`
/// when `is_over` came first. Everything else that wants the CPU or the disk goes first.
fn side_by_side<J: Sync, R: Send>(
    jobs: &[J],
    is_over: Over,
    work: impl Fn(&J) -> R + Sync,
) -> Option<Vec<R>> {
    let next = AtomicUsize::new(0);
    let worker = || {
        yield_the_disk();
        yield_the_cpu();
        let mut done = Vec::new();
        loop {
            let index = next.fetch_add(1, Ordering::Relaxed);
            let Some(job) = jobs.get(index).filter(|_| !is_over()) else {
                return done;
            };
            done.push((index, work(job)));
        }
    };
    let mut done: Vec<(usize, R)> = thread::scope(|scope| {
        let start = |_| thread::Builder::new().spawn_scoped(scope, worker).ok();
        let workers: Vec<_> = (0..READERS.min(jobs.len())).filter_map(start).collect();
        workers
            .into_iter()
            .flat_map(|worker| worker.join().unwrap_or_default())
            .collect()
    });
    done.sort_unstable_by_key(|(index, _)| *index);
    (done.len() == jobs.len()).then(|| done.into_iter().map(|(_, result)| result).collect())
}

fn open(files: &Files, request: &Request, name: &str, rate: u32) -> Option<Track> {
    let source = Source {
        uid: &request.uid,
        directory: request.directory.as_deref(),
        track: name,
        sample_rate: rate,
    };
    match files.open(Store::Outbox, &source) {
        Err(Fault::Absent(_)) => files.open(Store::Archive, &source),
        found => found,
    }
    .ok()
}

/// The frames of the notes of each Sequencer, from the log in the outbox, or from
/// the MIDI files in the archive. Returns `None` when `is_over` came first.
fn played(
    files: &Files,
    pods: &Pods,
    rate: u32,
    frames: u64,
    is_over: Over,
) -> Option<Vec<Vec<u64>>> {
    let logged = logged(files, pods, rate, frames).unwrap_or_default();
    if !logged.is_empty() {
        return Some(logged.into_values().collect());
    }
    let directory = pods.directory.as_ref().map(|path| files.archive.join(path));
    let entries = directory.and_then(|path| fs::read_dir(path).ok());
    let mut paths: Vec<PathBuf> = entries
        .into_iter()
        .flatten()
        .filter_map(|entry| Some(entry.ok()?.path()))
        .filter(|path| path.extension().is_some_and(|extension| extension == "mid"))
        .collect();
    paths.sort_unstable();
    let read = |path: &PathBuf| smf::notes(&fs::read(path).ok()?, rate);
    Some(
        side_by_side(&paths, is_over, read)?
            .into_iter()
            .flatten()
            .collect(),
    )
}

fn logged(
    files: &Files,
    pods: &Pods,
    rate: u32,
    frames: u64,
) -> std::io::Result<BTreeMap<String, Vec<u64>>> {
    let mut timing = Timing::new(rate, frames);
    let mut struck = Vec::new();
    let mut runs = 0usize;
    let log = files.outbox.join(&pods.name).join(notes::FILE_NAME);
    journal::read(&log, |line| {
        timing.read(&line);
        match line {
            Line::Run { .. } => runs += 1,
            Line::Message { at, port, bytes } => {
                let message = from_hex(&bytes).unwrap_or_default();
                if let (Some((_, Action::NoteOn { .. })), Some(run)) =
                    (action(&message), runs.checked_sub(1))
                {
                    struck.push((run, at, port));
                }
            }
            Line::Anchor { .. } | Line::Lost { .. } => {}
        }
    })?;
    let mut played: BTreeMap<String, Vec<u64>> = BTreeMap::new();
    for (run, at, port) in struck {
        if let Some(frame) = timing.frame_at(run, at) {
            played.entry(port).or_default().push(frame);
        }
    }
    Ok(played)
}

fn in_frames(milliseconds: u32, rate: u32) -> u64 {
    u64::from(milliseconds) * u64::from(rate) / 1000
}

/// The first note of each moment. The others come later, because a cable carries
/// one after another.
fn moments(mut frames: Vec<u64>, rate: u32) -> Vec<u64> {
    frames.sort_unstable();
    let mut moments: Vec<u64> = Vec::new();
    for frame in frames {
        if moments
            .last()
            .is_none_or(|last| frame - last > in_frames(TOGETHER, rate))
        {
            moments.push(frame);
        }
    }
    moments
}

/// Chooses moments from the whole session, the first one of each part before the
/// others. Those of a part follow each other, because a disk reads them faster.
fn chosen(moments: &[u64]) -> Vec<u64> {
    let start = |part: usize| part * moments.len() / PARTS;
    (0..IN_A_PART)
        .flat_map(|index| (0..PARTS).map(move |part| (part, index)))
        .filter(|(part, index)| start(*part) + index < start(part + 1))
        .map(|(part, index)| moments[start(part) + index])
        .collect()
}

/// Returns how many frames after a note an attack in a track begins, or `None`
/// without one. A stretch that can't be read has none.
fn attack_after(track: &Track, moment: u64, rate: u32) -> Option<i64> {
    let before = in_frames(BEFORE, rate) as usize;
    let early = in_frames(EARLIEST, rate);
    let mut samples = vec![0.0; before + (early + in_frames(LATEST, rate)) as usize];
    let first = moment.checked_sub(before as u64 + early)?;
    let count = track.read(first, &mut samples).ok()?;
    let (quiet, loud) = samples.split_at(before);
    let place = attack(quiet, loud).filter(|_| count == samples.len())?;
    Some(place as i64 - early as i64)
}

/// Where an attack begins, or `None` when nothing gets much louder.
fn attack(quiet: &[f32], loud: &[f32]) -> Option<usize> {
    let highest = |samples: &[f32]| samples.iter().fold(0f32, |most, s| most.max(s.abs()));
    let (floor, peak) = (highest(quiet), highest(loud));
    if peak < LOUDER * floor + QUIETEST {
        return None;
    }
    let level = floor + (peak - floor) * BEGINS;
    loud.iter().position(|sample| sample.abs() > level)
}

/// The attacks of a track that are close together.
#[derive(Clone, Copy, Debug, PartialEq)]
struct Match {
    count: usize,
    /// The one in the middle, in frames.
    delay: i64,
}

fn matched(mut attacks: Vec<i64>, rate: u32) -> Option<Match> {
    let count = attacks.len();
    let near = closest(&mut attacks, rate);
    (near.len() >= FEWEST && near.len() * 2 >= count).then(|| Match {
        count: near.len(),
        delay: near[near.len() / 2],
    })
}

/// Sorts the attacks, and returns the most that are close together.
fn closest(attacks: &mut [i64], rate: u32) -> &[i64] {
    attacks.sort_unstable();
    let spread = in_frames(SPREAD, rate) as i64;
    let mut most = 0..0;
    for first in 0..attacks.len() {
        let end = attacks.partition_point(|place| *place <= attacks[first] + spread);
        if end - first > most.len() {
            most = first..end;
        }
    }
    &attacks[most]
}

#[cfg(test)]
mod tests;
