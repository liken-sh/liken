//! Reads the layers ahead of the place that plays, and keeps what it read for
//! a while.
//!
//! The song is cut into blocks of the same length, and each layer has a slot
//! for each block. Threads of their own fill the slots, those nearest to the
//! place first. One of them reads the outbox, and the others the archive. So a
//! share that hangs holds up only the layers that need it.

use std::collections::{BTreeMap, BTreeSet, HashMap};
use std::path::PathBuf;
use std::sync::{Arc, Condvar, Mutex, MutexGuard, PoisonError};
use std::thread;
use std::time::{Duration, Instant};

use crate::player::contract::{Layer, Load, Missing, Track};
use crate::player::files::{Fault, Files, Source, Store};
use crate::player::piece::{Cut, Renderer, Stretch, cuts};
use crate::player::tape::{Bell, Frame};

/// The length of a block, in frames of the song: a third of a second at 48
/// kHz. It's short enough to start soon, and long enough for few reads.
pub const BLOCK: i64 = 16_384;

/// How far ahead of the place the threads read.
const AHEAD: Duration = Duration::from_millis(10_500);

/// How many blocks behind the place stay.
const BEHIND: i64 = 2;

/// How many blocks stay ahead of a place that plays only until the files of
/// another one are there: more than 2 seconds.
const LEAVING: i64 = 8;

/// How long to wait before a read of a block that had something missing. A
/// share or a file that comes back sends no event.
const RETRY: Duration = Duration::from_secs(2);

/// The threads that read the archive. With two, one slow file doesn't hold up
/// all the others.
const ARCHIVE_READERS: usize = 2;

fn lock<T>(mutex: &Mutex<T>) -> MutexGuard<'_, T> {
    mutex.lock().unwrap_or_else(PoisonError::into_inner)
}

/// What is there of a block, and what a thread does with it next.
#[derive(Default)]
struct Slot {
    stretch: Option<Arc<Stretch>>,
    work: Work,
}

#[derive(Default)]
enum Work {
    /// A thread is on it.
    #[default]
    Reading,
    /// The outbox doesn't have all of its files.
    InArchive,
    Done,
    /// Something was missing. A thread looks again after this moment, or at
    /// once.
    Again(Option<Instant>),
}

/// One layer as it was loaded.
pub struct Strip {
    pub layer: String,
    cuts: Vec<Cut>,
    slots: Mutex<BTreeMap<i64, Slot>>,
    checks: Mutex<Checks>,
}

/// What is known about the files of a layer.
#[derive(Default)]
struct Checks {
    /// Whether the outbox was looked at, and whether that was enough.
    outbox: Option<bool>,
    is_checked: bool,
    /// What is wrong with a track, by its session and its name.
    faults: BTreeMap<(String, String), String>,
    /// The blocks that had something missing.
    missing: BTreeSet<i64>,
}

impl Checks {
    /// Notes whether a block has something missing. When it had and has it no
    /// more, what was wrong can be over, so a thread looks at every file again.
    fn look(&mut self, block: i64, is_missing: bool) {
        if is_missing {
            self.missing.insert(block);
        } else if self.missing.remove(&block) {
            *self = Self::default();
        }
    }
}

impl Strip {
    fn new(load: &Load, layer: &Layer) -> Self {
        Self {
            layer: layer.id.clone(),
            cuts: cuts(load, layer),
            slots: Mutex::default(),
            checks: Mutex::default(),
        }
    }

    pub fn cuts(&self) -> &[Cut] {
        &self.cuts
    }

    /// The place after the last sound.
    pub fn end(&self) -> Option<i64> {
        self.cuts.iter().map(|cut| cut.faded).max()
    }

    /// Whether a piece reaches into a block.
    fn has_sound(&self, block: i64) -> bool {
        self.sounds(block * BLOCK, (block + 1) * BLOCK)
    }

    /// Whether a piece reaches into a stretch.
    pub fn sounds(&self, from: i64, to: i64) -> bool {
        self.cuts.iter().any(|cut| cut.at < to && cut.faded > from)
    }

    /// How many frames from a place on are there. A stretch without a piece is
    /// always there.
    pub fn available(&self, place: i64) -> u64 {
        let Some(end) = self.end() else {
            return u64::MAX;
        };
        let slots = lock(&self.slots);
        let mut block = place.div_euclid(BLOCK);
        while block * BLOCK < end {
            let is_there = slots.get(&block).is_some_and(|slot| slot.stretch.is_some());
            if !is_there && self.has_sound(block) {
                return (block * BLOCK - place).max(0) as u64;
            }
            block += 1;
        }
        u64::MAX
    }

    /// Calls `mix` with each part of a stretch that is there: the number of
    /// frames before it, and its frames.
    pub fn play(&self, first: i64, count: usize, mut mix: impl FnMut(usize, &[Frame])) {
        let mut done = 0;
        while done < count {
            let place = first + done as i64;
            let within = place.rem_euclid(BLOCK) as usize;
            let part = (BLOCK as usize - within).min(count - done);
            if let Some(stretch) = self.block(place.div_euclid(BLOCK)) {
                mix(done, &stretch.frames[within..within + part]);
            }
            done += part;
        }
    }

    pub fn block(&self, block: i64) -> Option<Arc<Stretch>> {
        lock(&self.slots).get(&block)?.stretch.clone()
    }

    /// The places in a stretch at which a file is missing.
    pub fn missing(&self, from: i64, to: i64) -> Vec<(i64, i64)> {
        let blocks = from.div_euclid(BLOCK)..=(to - 1).div_euclid(BLOCK);
        let missing = blocks.filter_map(|block| self.block(block));
        missing
            .flat_map(|stretch| stretch.missing.clone())
            .map(|(begin, end)| (begin.max(from), end.min(to)))
            .filter(|(begin, end)| begin < end)
            .collect()
    }

    /// What is wrong with the files, once somebody has looked at all of them.
    fn fault(&self) -> Option<Missing> {
        let checks = lock(&self.checks);
        let message = checks.faults.values().next()?.clone();
        Some(Missing {
            layer: self.layer.clone(),
            message,
        })
    }

    fn is_checked(&self) -> bool {
        lock(&self.checks).is_checked
    }
}

/// What a reader does next.
enum Job {
    Check(Arc<Strip>),
    Block(Arc<Strip>, i64),
}

#[derive(Default)]
struct Plan {
    sample_rate: u32,
    strips: Vec<Arc<Strip>>,
    /// The directory of each session in the archive.
    directories: Arc<HashMap<String, Option<String>>>,
    place: i64,
    /// Another place that still plays, such as the one before a jump.
    fading: Option<i64>,
    is_closed: bool,
}

impl Plan {
    fn blocks_ahead(&self) -> i64 {
        (AHEAD.as_secs_f64() * f64::from(self.sample_rate) / BLOCK as f64).ceil() as i64
    }

    /// Whether some of what the next seconds need isn't there.
    fn is_behind(&self) -> bool {
        let near = u64::from(self.sample_rate) * AHEAD.as_secs() / 2;
        self.strips
            .iter()
            .any(|strip| strip.available(self.place) < near)
    }

    /// The next block that a reader of this store can do. One that already has a
    /// part of its sound can wait, and the flag says so.
    fn nearest(&self, strip: &Strip, store: Store, now: Instant) -> Option<(bool, i64)> {
        let slots = lock(&strip.slots);
        let first = self.place.div_euclid(BLOCK);
        let blocks = (first..=first + self.blocks_ahead()).filter(|block| strip.has_sound(*block));
        let is_next = |work: &Work| match work {
            Work::InArchive => store == Store::Archive,
            Work::Again(None) => store == Store::Outbox,
            Work::Again(Some(at)) => store == Store::Outbox && *at <= now,
            Work::Reading | Work::Done => false,
        };
        blocks
            .filter_map(|block| match slots.get(&block) {
                None => (store == Store::Outbox).then_some((false, block)),
                Some(slot) => is_next(&slot.work).then_some((slot.stretch.is_some(), block)),
            })
            .min()
    }

    /// Takes the most urgent work.
    fn next(&self, store: Store, now: Instant) -> Option<Job> {
        let unchecked = self.strips.iter().find(|strip| {
            let mut checks = lock(&strip.checks);
            let is_next = !checks.is_checked
                && match store {
                    Store::Outbox => checks.outbox.is_none(),
                    Store::Archive => checks.outbox == Some(false),
                };
            if is_next {
                // Nobody else begins with it.
                checks.outbox = Some(true);
            }
            is_next
        });
        if let Some(strip) = unchecked {
            return Some(Job::Check(Arc::clone(strip)));
        }
        let (strip, (_, block)) = self
            .strips
            .iter()
            .filter_map(|strip| Some((strip, self.nearest(strip, store, now)?)))
            .min_by_key(|(_, next)| *next)?;
        lock(&strip.slots).entry(block).or_default().work = Work::Reading;
        Some(Job::Block(Arc::clone(strip), block))
    }

    /// Drops the blocks that nobody plays soon.
    fn sweep(&self) {
        let ahead = self.blocks_ahead();
        let near = |block: i64, place: i64, ahead: i64| {
            let at = place.div_euclid(BLOCK);
            (at - BEHIND..=at + ahead + 1).contains(&block)
        };
        for strip in &self.strips {
            lock(&strip.slots).retain(|block, slot| {
                matches!(slot.work, Work::Reading)
                    || near(*block, self.place, ahead)
                    || self
                        .fading
                        .is_some_and(|place| near(*block, place, LEAVING))
            });
        }
    }
}

/// The layers that are loaded, and the threads that read them.
#[derive(Clone)]
pub struct Shelf {
    shared: Arc<(Mutex<Plan>, Condvar)>,
    files: Files,
    bell: Bell,
}

impl Shelf {
    /// `bell` rings after each block.
    pub fn new(files: Files, bell: Bell) -> Self {
        Self {
            shared: Arc::default(),
            files,
            bell,
        }
    }

    /// Starts the threads that read.
    pub fn start(&self) {
        let stores = [Store::Archive; ARCHIVE_READERS];
        for store in stores.into_iter().chain([Store::Outbox]) {
            let shelf = self.clone();
            thread::spawn(move || {
                yield_the_disk();
                shelf.read(store);
            });
        }
    }

    pub fn files(&self) -> &Files {
        &self.files
    }

    /// Replaces the layers. The ones with the same pieces stay as they are, and
    /// keep what was read. Returns all of them, in the order of the load.
    pub fn load(&self, load: &Load, place: i64) -> Vec<Arc<Strip>> {
        let mut plan = lock(&self.shared.0);
        let same_rate = plan.sample_rate == load.sample_rate;
        let strips: Vec<Arc<Strip>> =
            load.layers
                .iter()
                .map(|layer| {
                    let strip = Strip::new(load, layer);
                    let same = plan.strips.iter().find(|old| {
                        same_rate && old.layer == strip.layer && old.cuts == strip.cuts
                    });
                    let Some(old) = same else {
                        return Arc::new(strip);
                    };
                    // A file can be in the archive now that nobody had before.
                    for slot in lock(&old.slots).values_mut() {
                        if let Work::Again(at) = &mut slot.work {
                            *at = None;
                        }
                    }
                    if !lock(&old.checks).faults.is_empty() {
                        *lock(&old.checks) = Checks::default();
                    }
                    Arc::clone(old)
                })
                .collect();
        plan.sample_rate = load.sample_rate;
        plan.strips.clone_from(&strips);
        plan.directories = Arc::new(
            load.recordings
                .iter()
                .map(|recording| (recording.uid.clone(), recording.directory.clone()))
                .collect(),
        );
        plan.place = place;
        plan.fading = None;
        self.shared.1.notify_all();
        strips
    }

    /// Forgets every layer.
    pub fn clear(&self) -> Vec<Arc<Strip>> {
        let mut plan = lock(&self.shared.0);
        plan.strips.clear();
        plan.directories = Arc::default();
        Vec::new()
    }

    /// Says what plays now, and what fades out.
    pub fn look(&self, place: i64, fading: Option<i64>) {
        let mut plan = lock(&self.shared.0);
        let block = |place: i64| place.div_euclid(BLOCK);
        let moved =
            block(plan.place) != block(place) || plan.fading.map(block) != fading.map(block);
        (plan.place, plan.fading) = (place, fading);
        if moved {
            plan.sweep();
            self.shared.1.notify_all();
        }
    }

    /// Whether every file was looked for, and the sound at the place is there.
    pub fn is_ready(&self) -> bool {
        let plan = lock(&self.shared.0);
        plan.strips
            .iter()
            .all(|strip| strip.is_checked() && strip.available(plan.place) >= BLOCK as u64 / 2)
    }

    /// The layers that can't play all of their pieces.
    pub fn missing(&self) -> Vec<Missing> {
        let plan = lock(&self.shared.0);
        plan.strips
            .iter()
            .filter_map(|strip| strip.fault())
            .collect()
    }

    pub fn strip(&self, layer: &str) -> Option<Arc<Strip>> {
        let plan = lock(&self.shared.0);
        plan.strips.iter().find(|s| s.layer == layer).cloned()
    }

    /// The directory of a session in the archive, if the outbox doesn't have it
    /// anymore.
    pub fn archived(&self, uid: &str) -> Option<PathBuf> {
        let directory = self.directories().get(uid).cloned().flatten()?;
        let is_here = self.files.outbox.join(uid).exists();
        (!is_here).then(|| self.files.archive.join(directory))
    }

    /// Reads a stretch of a layer for somebody who doesn't play it.
    pub fn peek(
        &self,
        strip: &Strip,
        first: i64,
        count: usize,
        renderer: &mut Renderer,
    ) -> Stretch {
        let directories = self.directories();
        let mut read = |cut: &Cut, track: &Track, first: u64, samples: &mut [f32]| {
            let source = source(cut, track, &directories);
            let found = self.files.read(Store::Outbox, &source, first, samples);
            match found {
                Err(Fault::Absent(_)) => self.files.read(Store::Archive, &source, first, samples),
                found => found,
            }
            .ok()
        };
        renderer.render(&strip.cuts, first, count, &mut read)
    }

    pub fn sample_rate(&self) -> u32 {
        lock(&self.shared.0).sample_rate
    }

    fn directories(&self) -> Arc<HashMap<String, Option<String>>> {
        Arc::clone(&lock(&self.shared.0).directories)
    }

    /// Waits until the readers have what the next seconds need, for at most
    /// `limit`. Work that can wait comes after them.
    pub fn wait_for_quiet(&self, limit: Duration) {
        let plan = lock(&self.shared.0);
        let is_behind = |plan: &mut Plan| plan.is_behind();
        let _ = self.shared.1.wait_timeout_while(plan, limit, is_behind);
    }

    /// Whether every file was looked for, and the readers have what the next
    /// seconds need.
    pub fn is_quiet(&self) -> bool {
        let plan = lock(&self.shared.0);
        plan.strips.iter().all(|strip| strip.is_checked()) && !plan.is_behind()
    }

    pub fn close(&self) {
        lock(&self.shared.0).is_closed = true;
        self.shared.1.notify_all();
    }

    fn read(&self, store: Store) {
        let mut renderer = Renderer::new(48_000);
        let mut plan = lock(&self.shared.0);
        while !plan.is_closed {
            let Some(job) = plan.next(store, Instant::now()) else {
                // The time is only for a block with something missing.
                plan = self
                    .shared
                    .1
                    .wait_timeout(plan, RETRY)
                    .unwrap_or_else(PoisonError::into_inner)
                    .0;
                continue;
            };
            let directories = Arc::clone(&plan.directories);
            if renderer.sample_rate() != plan.sample_rate {
                renderer = Renderer::new(plan.sample_rate);
            }
            drop(plan);
            self.work(&job, store, &directories, &mut renderer);
            self.bell.ring();
            plan = lock(&self.shared.0);
            self.shared.1.notify_all();
        }
    }

    /// Does the work that is there, without the threads.
    #[cfg(test)]
    pub fn read_all(&self) {
        self.read_all_at(Instant::now());
    }

    #[cfg(test)]
    fn read_all_at(&self, now: Instant) {
        let mut renderer = Renderer::new(self.sample_rate());
        let mut next = |store| {
            let plan = lock(&self.shared.0);
            let job = plan.next(store, now);
            let directories = Arc::clone(&plan.directories);
            drop(plan);
            job.map(|job| self.work(&job, store, &directories, &mut renderer))
        };
        while next(Store::Outbox).is_some() || next(Store::Archive).is_some() {}
    }

    fn work(
        &self,
        job: &Job,
        store: Store,
        directories: &HashMap<String, Option<String>>,
        renderer: &mut Renderer,
    ) {
        match job {
            Job::Check(strip) => self.check(strip, store, directories),
            Job::Block(strip, block) => {
                let found = self.block(strip, *block, store, directories, renderer);
                let is_missing = found.as_ref().map(|stretch| !stretch.missing.is_empty());
                if let Some(is_missing) = is_missing {
                    lock(&strip.checks).look(*block, is_missing);
                }
                let mut slots = lock(&strip.slots);
                let slot = slots.entry(*block).or_default();
                slot.work = match is_missing {
                    None => Work::InArchive,
                    Some(true) => Work::Again(Some(Instant::now() + RETRY)),
                    Some(false) => Work::Done,
                };
                // What was there plays until this one is.
                slot.stretch = found.map(Arc::new).or(slot.stretch.take());
            }
        }
    }

    /// Looks for every file of a layer.
    fn check(&self, strip: &Strip, store: Store, directories: &HashMap<String, Option<String>>) {
        let mut faults = BTreeMap::new();
        for cut in &strip.cuts {
            for track in &cut.tracks {
                let want = cut.limit.min(cut.from + cut.frames);
                let source = source(cut, track, directories);
                let found = self.either(store, |store| {
                    let frames = self.files.frames(store, &source)?;
                    if frames < want {
                        return Err(Fault::Failed(format!(
                            "{}/{}.wav has only {frames} of {want} frames",
                            source.uid, source.track
                        )));
                    }
                    Ok(())
                });
                match found {
                    Some(Ok(())) => {}
                    Some(Err(fault)) => {
                        let key = (cut.uid.clone(), track.name.clone());
                        faults.insert(key, fault.message());
                    }
                    None => {
                        lock(&strip.checks).outbox = Some(false);
                        return;
                    }
                }
            }
        }
        let mut checks = lock(&strip.checks);
        checks.faults = faults;
        checks.is_checked = true;
    }

    /// Asks the outbox first, and the archive after that. `None` means that
    /// only a reader of the archive can do it.
    fn either<T>(
        &self,
        store: Store,
        ask: impl Fn(Store) -> Result<T, Fault>,
    ) -> Option<Result<T, Fault>> {
        match ask(Store::Outbox) {
            Err(Fault::Absent(_)) if store == Store::Outbox => None,
            Err(Fault::Absent(_)) => Some(ask(Store::Archive)),
            found => Some(found),
        }
    }

    /// Reads a block, or returns `None` when only a reader of the archive can.
    fn block(
        &self,
        strip: &Strip,
        block: i64,
        store: Store,
        directories: &HashMap<String, Option<String>>,
        renderer: &mut Renderer,
    ) -> Option<Stretch> {
        let mut is_elsewhere = false;
        let mut read = |cut: &Cut, track: &Track, first: u64, samples: &mut [f32]| {
            if is_elsewhere {
                return None;
            }
            let source = source(cut, track, directories);
            // The samples are borrowed anew for each store.
            let samples = std::cell::RefCell::new(samples);
            let found = self.either(store, |store| {
                self.files
                    .read(store, &source, first, &mut samples.borrow_mut())
            });
            let key = (cut.uid.clone(), track.name.clone());
            match found {
                Some(Ok(frames)) => Some(frames),
                Some(Err(fault)) => {
                    lock(&strip.checks).faults.insert(key, fault.message());
                    None
                }
                None => {
                    is_elsewhere = true;
                    None
                }
            }
        };
        let stretch = renderer.render(&strip.cuts, block * BLOCK, BLOCK as usize, &mut read);
        if is_elsewhere {
            return None;
        }
        Some(stretch)
    }
}

/// Lets every other thread have the CPU first, for work that only the screen
/// waits for. It lasts until the thread ends.
pub fn yield_the_cpu() {
    /// The highest number is 19, and a thread begins with 0.
    const LATER: i32 = 15;
    // On Linux, this changes the calling thread only, and needs no privilege.
    let _ = rustix::process::setpriority_process(None, LATER);
}

/// Lets a recorder that writes to the same disk go first. The kernel ignores
/// this on a disk without an I/O scheduler, whose queue is short.
pub fn yield_the_disk() {
    const WHO_PROCESS: i32 = 1;
    /// The class of best effort, and its lowest level.
    const LAST: i32 = 2 << 13 | 7;
    // SAFETY: the call takes numbers only, and 0 is the calling thread.
    unsafe { libc::syscall(libc::SYS_ioprio_set, WHO_PROCESS, 0, LAST) };
}

fn source<'a>(
    cut: &'a Cut,
    track: &'a Track,
    directories: &'a HashMap<String, Option<String>>,
) -> Source<'a> {
    Source {
        uid: &cut.uid,
        directory: directories.get(&cut.uid).and_then(Option::as_deref),
        track: &track.name,
        sample_rate: cut.sample_rate,
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::player::contract::{Piece, Recording};
    use crate::player::files::tests::{Disk, UID, disk};
    use crate::player::piece::tests::{piece, song};

    const DIRECTORY: &str = "room/monday";

    /// A song with one layer of a session with 40 seconds, whose samples are
    /// half of full scale.
    fn load(pieces: Vec<Piece>) -> Load {
        let mut load = song(pieces, 48_000, 40 * 48_000);
        let rename = |piece: &mut Piece| piece.recording = UID.into();
        load.layers[0].pieces.iter_mut().for_each(rename);
        load.recordings = vec![Recording {
            uid: UID.into(),
            sample_rate: 48_000,
            frames: 40 * 48_000,
            directory: Some(DIRECTORY.into()),
        }];
        load
    }

    struct Rig {
        disk: Disk,
        shelf: Shelf,
    }

    fn rig(store: Store) -> Rig {
        let disk = disk();
        let directory = match store {
            Store::Outbox => UID,
            Store::Archive => DIRECTORY,
        };
        let samples = vec![0.5; 40 * 48_000];
        disk.track(store, directory, "guitar", 48_000, &samples);
        let shelf = Shelf::new(disk.files.clone(), Bell::new().unwrap());
        Rig { disk, shelf }
    }

    fn sample(strip: &Strip, place: i64) -> Option<f32> {
        let mut sample = None;
        strip.play(place, 1, |_, frames| sample = Some(frames[0][0]));
        sample
    }

    #[test]
    fn a_layer_is_read_ahead_of_the_place_and_no_further() {
        for store in [Store::Outbox, Store::Archive] {
            let rig = rig(store);
            let strips = rig.shelf.load(&load(vec![piece(0, 30 * 48_000, 0)]), 0);
            assert!(!rig.shelf.is_ready());
            assert_eq!(strips[0].available(0), 0);
            rig.shelf.read_all();
            assert!(rig.shelf.is_ready());
            let ahead = strips[0].available(0);
            assert!((480_000..600_000).contains(&ahead), "{ahead}");
            assert_eq!(sample(&strips[0], 100_000), Some(0.5));

            rig.shelf.look(10 * 48_000, None);
            assert_eq!(sample(&strips[0], 100_000), None);
            rig.shelf.read_all();
            assert!(strips[0].available(10 * 48_000) >= 480_000);
            rig.shelf.look(25 * 48_000, None);
            rig.shelf.read_all();
            assert_eq!(strips[0].available(25 * 48_000), u64::MAX);
        }
    }

    #[test]
    fn the_place_before_a_jump_stays_until_it_has_faded_out() {
        let rig = rig(Store::Outbox);
        let strips = rig.shelf.load(&load(vec![piece(0, 30 * 48_000, 0)]), 0);
        rig.shelf.read_all();
        rig.shelf.look(20 * 48_000, Some(1_000));
        assert_eq!(sample(&strips[0], 1_000), Some(0.5));
        rig.shelf.look(20 * 48_000, None);
        assert_eq!(sample(&strips[0], 1_000), None);
    }

    #[test]
    fn a_file_that_goes_to_the_archive_is_read_there() {
        let rig = rig(Store::Outbox);
        let strips = rig.shelf.load(&load(vec![piece(0, 30 * 48_000, 0)]), 0);
        rig.shelf.read_all();
        let samples = vec![0.25; 40 * 48_000];
        rig.disk
            .track(Store::Archive, DIRECTORY, "guitar", 48_000, &samples);
        std::fs::remove_dir_all(&rig.disk.files.outbox).unwrap();
        rig.shelf.look(15 * 48_000, None);
        rig.shelf.read_all();
        assert_eq!(sample(&strips[0], 20 * 48_000), Some(0.25));
        assert_eq!(rig.shelf.missing(), []);
    }

    #[test]
    fn a_layer_with_the_same_pieces_keeps_what_was_read() {
        let rig = rig(Store::Outbox);
        let mut song = load(vec![piece(0, 48_000, 0)]);
        let before = rig.shelf.load(&song, 0);
        rig.shelf.read_all();
        song.recordings[0].frames += 48_000;
        let mut another = song.layers[0].clone();
        another.id = "l2".into();
        song.layers.push(another);
        let after = rig.shelf.load(&song, 0);
        assert!(Arc::ptr_eq(&before[0], &after[0]));
        song.layers[0].pieces[0].at = 5;
        let moved = rig.shelf.load(&song, 0);
        assert!(!Arc::ptr_eq(&before[0], &moved[0]));
        assert!(Arc::ptr_eq(&after[1], &moved[1]));
    }

    #[test]
    fn a_missing_file_is_said_and_another_load_looks_again() {
        let rig = rig(Store::Outbox);
        let mut song = load(vec![piece(0, 48_000, 100)]);
        song.layers[0].pieces[0].tracks[0].name = "vocal".into();
        let strips = rig.shelf.load(&song, 0);
        rig.shelf.read_all();
        assert!(rig.shelf.is_ready());
        let missing = rig.shelf.missing();
        assert_eq!(
            missing[0].message,
            "The archive has no file room/monday/vocal.wav"
        );
        assert_eq!(strips[0].missing(0, 1_000), [(100, 1_000)]);

        let samples = vec![0.5; 96_000];
        rig.disk
            .track(Store::Archive, DIRECTORY, "vocal", 48_000, &samples);
        let strips = rig.shelf.load(&song, 0);
        rig.shelf.read_all();
        assert_eq!(rig.shelf.missing(), []);
        assert_eq!(strips[0].missing(0, 1_000), []);
        assert_eq!(sample(&strips[0], 10_000), Some(0.5));
    }

    #[test]
    fn a_file_that_comes_back_is_read_without_another_load() {
        let rig = rig(Store::Archive);
        let archive = &rig.disk.files.archive;
        let away = archive.with_extension("away");
        std::fs::rename(archive, &away).unwrap();
        let strips = rig.shelf.load(&load(vec![piece(0, 48_000, 0)]), 0);
        rig.shelf.read_all();
        assert_eq!(rig.shelf.missing().len(), 1);
        std::fs::rename(&away, archive).unwrap();
        rig.shelf.read_all();
        assert_eq!(rig.shelf.missing().len(), 1);
        rig.shelf.read_all_at(Instant::now() + RETRY);
        assert_eq!(rig.shelf.missing(), []);
        assert_eq!(sample(&strips[0], 10_000), Some(0.5));
    }

    /// A layer with a track that is there and one that isn't.
    fn half() -> Load {
        let mut song = load(vec![piece(0, 48_000, 0)]);
        let tracks = &mut song.layers[0].pieces[0].tracks;
        tracks.push(tracks[0].clone());
        tracks[1].name = "vocal".into();
        song
    }

    #[test]
    fn what_a_layer_has_stays_while_a_thread_reads_it_again() {
        let rig = rig(Store::Archive);
        let strips = rig.shelf.load(&half(), 0);
        rig.shelf.read_all();
        assert_eq!(sample(&strips[0], 10_000), Some(0.5));
        for store in [Store::Outbox, Store::Archive] {
            let later = Instant::now() + RETRY;
            let job = lock(&rig.shelf.shared.0).next(store, later);
            assert!(matches!(job, Some(Job::Block(_, 0))));
            assert_eq!(sample(&strips[0], 10_000), Some(0.5));
            assert!(strips[0].available(0) > 0);
            let mut renderer = Renderer::new(48_000);
            let directories = Arc::clone(&lock(&rig.shelf.shared.0).directories);
            rig.shelf
                .work(&job.unwrap(), store, &directories, &mut renderer);
            assert_eq!(sample(&strips[0], 10_000), Some(0.5));
        }
    }

    #[test]
    fn a_load_keeps_what_a_layer_has_until_it_is_read_again() {
        let rig = rig(Store::Archive);
        rig.shelf.load(&half(), 0);
        rig.shelf.read_all();
        let strips = rig.shelf.load(&half(), 0);
        assert_eq!(sample(&strips[0], 10_000), Some(0.5));
        let samples = vec![0.25; 96_000];
        rig.disk
            .track(Store::Archive, DIRECTORY, "vocal", 48_000, &samples);
        rig.shelf.read_all();
        assert_eq!(sample(&strips[0], 10_000), Some(0.75));
    }

    #[test]
    fn a_block_that_nobody_has_comes_before_one_with_something_missing() {
        let rig = rig(Store::Outbox);
        let mut song = half();
        song.layers[0].pieces[0].frames = 30 * 48_000;
        rig.shelf.load(&song, 0);
        rig.shelf.read_all();
        rig.shelf.look(5 * 48_000, None);
        let later = Instant::now() + RETRY;
        let job = lock(&rig.shelf.shared.0).next(Store::Outbox, later);
        assert!(matches!(job, Some(Job::Block(_, block)) if block > 30));
    }

    #[test]
    fn a_file_that_is_too_short_is_said() {
        let rig = rig(Store::Outbox);
        let mut song = load(vec![piece(39 * 48_000, 2 * 48_000, 0)]);
        song.recordings[0].frames = 50 * 48_000;
        rig.shelf.load(&song, 0);
        rig.shelf.read_all();
        let message = &rig.shelf.missing()[0].message;
        assert!(
            message.contains("has only 1920000 of 1968000 frames"),
            "{message}"
        );
    }

    #[test]
    fn a_thread_that_yields_is_the_only_one_that_waits() {
        let nice = || rustix::process::getpriority_process(None).unwrap();
        let before = nice();
        let yielded = thread::spawn(move || {
            yield_the_cpu();
            nice()
        });
        assert_eq!(yielded.join().unwrap(), 15);
        assert_eq!(nice(), before);
    }

    #[test]
    fn the_threads_read_and_ring_the_bell() {
        let rig = rig(Store::Archive);
        let strips = rig.shelf.load(&load(vec![piece(0, 48_000, 0)]), 0);
        rig.shelf.start();
        while !rig.shelf.is_ready() {
            rig.shelf.bell.wait(Duration::from_secs(10));
        }
        rig.shelf.wait_for_quiet(Duration::from_secs(10));
        assert_eq!(strips[0].available(0), u64::MAX);
        rig.shelf.close();
    }
}
