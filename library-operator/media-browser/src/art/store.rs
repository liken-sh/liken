// The store's contract with the views: a hit answers at once, a miss
// queues a background decode and answers None, and the wake handle
// tells the loop to ask again once the decode lands.

use std::collections::HashMap;
use std::panic::{AssertUnwindSafe, catch_unwind};
use std::path::{Path, PathBuf};
use std::sync::{Arc, Condvar, Mutex, OnceLock};
use std::thread::{self, JoinHandle};

use super::cache::{Cache, Decoded};
use super::decode::decode_art;
use super::disk::{DiskCache, Result as DiskResult, SourceStamp};
use super::ground::Lights;
use super::key::Key;
use super::queue::{RequestQueue, Turn};
use super::{Fit, Image, trickplay};
use crate::harness::Waker;

// The pixel buffer is shared. A hit on every frame clones a pointer,
// not the pixels.
#[derive(Clone)]
pub struct Scaled {
    pub width: u32,
    pub height: u32,
    pub rgba: Arc<[u8]>,
    // The handles over these pixels, built on the first ask and held with
    // the cache entry. The renderer keys its uploads by handle id, so a
    // frame that draws the same handles draws uploads it already holds.
    pub art: Arc<OnceLock<Image>>,
    // The luminance counts of a fitted image, for the screen that asks
    // whether a logo can be seen on its page.
    pub(super) lights: Option<Arc<Lights>>,
}

impl Scaled {
    pub(crate) fn new(width: u32, height: u32, rgba: Arc<[u8]>) -> Self {
        Self {
            width,
            height,
            rgba,
            art: Arc::new(OnceLock::new()),
            lights: None,
        }
    }

    fn counted(self) -> Self {
        Self {
            lights: Some(Arc::new(Lights::of(self.width, [&*self.rgba]))),
            ..self
        }
    }
}

/// The worker requests that read a valid disk entry or fell back to the
/// source. A memory hit changes neither count. A failed source read still
/// counts because it performed the source I/O.
#[derive(Default, Clone, Copy, Debug, PartialEq, Eq)]
pub struct ArtCounts {
    pub from_cache: u64,
    pub from_source: u64,
}

// A decode of more than this many pixels takes the page lane. A poster
// slot is about 0.1 megapixels and a backdrop at 1920x1080 is 2.07, so
// one megapixel separates the two with room either way.
const PAGE_PIXELS: u64 = 1_000_000;

// A frame is small and the sheet it is cut from is not: a hundred frames
// decode to 17 MB. A composed page reads a whole backdrop, even for the home
// page's card, which is under the pixel count. One of these at a time bounds
// what they hold.
fn takes_the_page_lane(fit: Fit, width: u32, height: u32) -> bool {
    match fit {
        Fit::Frame(_) | Fit::Ground(_) => true,
        Fit::Cover | Fit::Contain => u64::from(width) * u64::from(height) > PAGE_PIXELS,
    }
}

struct Shared {
    cache: Cache<Key>,
    queue: RequestQueue<Key>,
    // A worker sets this after every insert, a success and a failure
    // alike, and the mark stands until a reader takes it, so a decode
    // that landed between two frames is never missed.
    delivered: bool,
    counts: ArtCounts,
    stop: bool,
}

/// What the store holds of one ask.
pub enum Look {
    Ready(Scaled),
    /// The decode is queued, and the waker fires when it lands.
    Waiting,
    /// The art cannot be read, or the ask names none.
    Failed,
}

pub struct Store {
    roots: Arc<HashMap<String, PathBuf>>,
    shared: Arc<(Mutex<Shared>, Condvar)>,
    workers: Vec<JoinHandle<()>>,
}

impl Store {
    // The pool caps at four workers, so decode work leaves cores for
    // the compositor and the rest of the machine.
    pub fn new(roots: HashMap<String, PathBuf>, budget: usize, waker: Waker) -> Self {
        Self::initialize(roots, budget, waker, worker_count(), None, None)
    }

    pub fn with_cache_dir(
        roots: HashMap<String, PathBuf>,
        budget: usize,
        waker: Waker,
        cache_dir: Option<PathBuf>,
        cache_budget: Option<usize>,
    ) -> Self {
        Self::initialize(
            roots,
            budget,
            waker,
            worker_count(),
            cache_dir,
            cache_budget,
        )
    }

    /// The root of one library's volume, or nothing where the store
    /// holds none for it.
    pub fn root(&self, library: &str) -> Option<&PathBuf> {
        self.roots.get(library)
    }

    pub fn with_workers(
        roots: HashMap<String, PathBuf>,
        budget: usize,
        waker: Waker,
        workers: usize,
    ) -> Self {
        Self::initialize(roots, budget, waker, workers, None, None)
    }

    fn initialize(
        roots: HashMap<String, PathBuf>,
        budget: usize,
        waker: Waker,
        workers: usize,
        cache_dir: Option<PathBuf>,
        cache_budget: Option<usize>,
    ) -> Self {
        let roots = Arc::new(roots);
        // A run under the operator states the bytes the disk cache keeps
        // under, because the operator sized a claim for it. Every other
        // run leaves it unstated and the cache holds its own default.
        let disk = cache_dir
            .map(|dir| match cache_budget {
                Some(budget) => DiskCache::with_budget(dir, budget),
                None => DiskCache::new(dir),
            })
            .map(Arc::new);
        let shared = Arc::new((
            Mutex::new(Shared {
                cache: Cache::new(budget),
                queue: RequestQueue::default(),
                delivered: false,
                counts: ArtCounts::default(),
                stop: false,
            }),
            Condvar::new(),
        ));
        let workers = (0..workers.max(1))
            .map(|_| spawn_worker(roots.clone(), shared.clone(), disk.clone(), waker.clone()))
            .collect();
        Self {
            roots,
            shared,
            workers,
        }
    }

    /// The decoded art, or nothing while it is on its way and where it will
    /// not come.
    pub fn scaled(
        &mut self,
        library: &str,
        art: &str,
        width: u32,
        height: u32,
        fit: Fit,
    ) -> Option<Scaled> {
        match self.look(library, art, width, height, fit, Turn::InTurn) {
            Look::Ready(scaled) => Some(scaled),
            Look::Waiting | Look::Failed => None,
        }
    }

    // An item with no art, and a library the store holds no root for,
    // can never produce art, so neither reaches the queue.
    pub(crate) fn look(
        &mut self,
        library: &str,
        art: &str,
        width: u32,
        height: u32,
        fit: Fit,
        turn: Turn,
    ) -> Look {
        if art.is_empty() || width == 0 || height == 0 {
            return Look::Failed;
        }
        if !self.roots.contains_key(library) {
            return Look::Failed;
        }
        let page = takes_the_page_lane(fit, width, height);
        let key = Key {
            library: library.to_owned(),
            art: art.to_owned(),
            width,
            height,
            fit,
        };
        let (lock, signal) = &*self.shared;
        let mut shared = lock.lock().expect("the store mutex is never poisoned");
        match shared.cache.get(&key) {
            Some(Decoded::Ready(scaled)) => return Look::Ready(scaled.clone()),
            Some(Decoded::Failed) => return Look::Failed,
            None => {}
        }
        if shared.queue.request(key, page, turn) {
            signal.notify_one();
        }
        Look::Waiting
    }

    /// Drop every ask no worker has taken, because the page that asked is
    /// gone.
    pub fn clear(&mut self) {
        let (lock, _) = &*self.shared;
        lock.lock()
            .expect("the store mutex is never poisoned")
            .queue
            .clear();
    }

    /// Move the memory budget, evicting down to it at once where it
    /// shrank.
    pub fn resize(&mut self, budget: usize) {
        let (lock, _) = &*self.shared;
        lock.lock()
            .expect("the store mutex is never poisoned")
            .cache
            .resize(budget);
    }

    // Take the mark a worker left, so the caller reads that a decode
    // landed and the mark is clear for the decodes after it.
    pub fn delivered(&mut self) -> bool {
        let (lock, _) = &*self.shared;
        let mut shared = lock.lock().expect("the store mutex is never poisoned");
        std::mem::take(&mut shared.delivered)
    }

    #[cfg(test)]
    pub(super) fn idle(&self) -> bool {
        self.shared.0.lock().unwrap().queue.idle()
    }

    pub fn counts(&self) -> ArtCounts {
        let (lock, _) = &*self.shared;
        lock.lock()
            .expect("the store mutex is never poisoned")
            .counts
    }

    /// The bytes the in-memory decode cache holds right now, from the
    /// cache's own budget accounting.
    pub fn cache_bytes(&self) -> usize {
        let (lock, _) = &*self.shared;
        lock.lock()
            .expect("the store mutex is never poisoned")
            .cache
            .used()
    }
}

// Dropping the store stops and joins the workers, so no decode outlives
// the screen that asked for it.
impl Drop for Store {
    fn drop(&mut self) {
        let (lock, signal) = &*self.shared;
        lock.lock().expect("the store mutex is never poisoned").stop = true;
        signal.notify_all();
        for worker in self.workers.drain(..) {
            let _ = worker.join();
        }
    }
}

fn worker_count() -> usize {
    thread::available_parallelism()
        .map(std::num::NonZeroUsize::get)
        .unwrap_or(1)
        .min(4)
}

// One decode, or the disk cache's copy of it. A frame's source is the sheet
// it is cut from, so the cache checks that file. The stamp is the one to keep
// a decode under, where the cache can keep it.
fn resolve(
    key: &Key,
    path: PathBuf,
    disk: Option<&DiskCache>,
) -> (DiskResult, Option<SourceStamp>) {
    let through = |source: &Path, decode: &dyn Fn() -> Option<Scaled>| match disk {
        Some(disk) => disk.resolve(key, source, decode),
        None => (DiskResult::Source(decode()), None),
    };
    match key.fit {
        Fit::Frame(frame) => match trickplay::tile(&path, frame) {
            Some(tile) => through(&tile.sheet, &|| {
                trickplay::decode(&tile, key.width, key.height)
            }),
            None => (DiskResult::Source(None), None),
        },
        fit => through(&path, &|| decode_art(&path, key.width, key.height, fit)),
    }
}

// The worker's loop: sleep until a request lands, decode with the lock
// released, insert the result, and wake the event loop. The disk cache comes
// after the wake, because the store of a page takes longer than its decode
// and nobody has to wait for it.
//
// A panic in the work on one file is a file that cannot be read. The worker
// goes on, and the page lane is free again.
fn spawn_worker(
    roots: Arc<HashMap<String, PathBuf>>,
    shared: Arc<(Mutex<Shared>, Condvar)>,
    disk: Option<Arc<DiskCache>>,
    waker: Waker,
) -> JoinHandle<()> {
    thread::spawn(move || {
        loop {
            let key = {
                let (lock, signal) = &*shared;
                let mut state = lock.lock().expect("the store mutex is never poisoned");
                loop {
                    if state.stop {
                        return;
                    }
                    if let Some(key) = state.queue.take() {
                        break key;
                    }
                    state = signal
                        .wait(state)
                        .expect("the store mutex is never poisoned");
                }
            };
            let (result, stamp) = catch_unwind(AssertUnwindSafe(|| {
                let path = roots[&key.library].join(&key.art);
                resolve(&key, path, disk.as_deref())
            }))
            .unwrap_or((DiskResult::Source(None), None));
            // A logo is the one kind of art a screen fits inside a box.
            let ready = |scaled: Scaled| match key.fit {
                Fit::Contain => Decoded::Ready(scaled.counted()),
                Fit::Cover | Fit::Frame(_) | Fit::Ground(_) => Decoded::Ready(scaled),
            };
            let fresh = match (&result, stamp, &disk) {
                (DiskResult::Source(Some(scaled)), Some(stamp), Some(disk)) => {
                    Some((scaled.clone(), stamp, disk))
                }
                _ => None,
            };
            let (value, from_cache) = match result {
                DiskResult::Cache(scaled) => (ready(scaled), true),
                DiskResult::Source(Some(scaled)) => (ready(scaled), false),
                DiskResult::Source(None) => (Decoded::Failed, false),
            };
            {
                let (lock, _) = &*shared;
                let mut state = lock.lock().expect("the store mutex is never poisoned");
                if from_cache {
                    state.counts.from_cache += 1;
                } else {
                    state.counts.from_source += 1;
                }
                state.cache.insert(key.clone(), value);
                state.queue.finish(&key);
                // The mark is set under the same lock as the insert
                // and before the wake fires, so the loop the wake
                // starts reads a mark the insert already left.
                state.delivered = true;
            }
            (*waker)();
            if let Some((scaled, stamp, disk)) = fresh {
                let _ = catch_unwind(AssertUnwindSafe(|| disk.keep(&key, stamp, &scaled)));
            }
            let (lock, _) = &*shared;
            let mut state = lock.lock().expect("the store mutex is never poisoned");
            state.queue.free(&key);
        }
    })
}

#[cfg(test)]
mod tests;
