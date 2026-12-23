// The library roots, each read by a thread of its own. A root is a network
// volume, and a read of one whose server is away can wait for hours with
// nothing to end it. Only that library's thread waits. The others go on,
// and the thread that writes the index never reads a library itself.

use std::collections::{HashMap, VecDeque};
use std::fs::File;
use std::io::Read;
use std::path::{Component, Path, PathBuf};
use std::sync::{Arc, Condvar, Mutex, MutexGuard};
use std::thread;
use std::time::{Duration, UNIX_EPOCH};

use crate::catalog::Change;
use crate::catalog::dialogue::srt::{self, Line};
use crate::catalog::local::updates::Shared;

/// How long a pass waits for the next text of any library. A disk that
/// spins up answers in seconds, so a minute of nothing is a server that is
/// away.
pub(super) const PATIENCE: Duration = Duration::from_secs(60);

// How many texts of one library wait for the writer, which bounds what its
// reader holds in memory.
const AHEAD: usize = 4;

// The most of one text file that is read. The longest films hold a few
// hundred KiB of text, so a larger file is not one.
const FILE_BYTES: u64 = 8 << 20;

/// One text to read.
pub(super) struct Job {
    /// Its place in the caller's order.
    pub place: usize,
    /// The file, relative to the library's root.
    pub text: String,
    /// The modified time of the file the index already holds.
    pub known: Option<i64>,
}

/// What came of one job.
pub(super) struct Told {
    pub place: usize,
    pub text: Option<Text>,
}

/// A text file that the index does not hold.
#[derive(Debug)]
pub(super) struct Text {
    /// The file's own modified time.
    pub modified: i64,
    pub bytes: usize,
    pub lines: Vec<Line>,
}

#[derive(Clone, Copy, PartialEq, Eq)]
enum State {
    Idle,
    Reading,
    // Reading, and a pass gave up on it.
    Hung,
}

// One library's reader, as the pass and the thread both see it.
struct Root {
    library: String,
    state: Mutex<State>,
    shared: Arc<Shared>,
}

impl Root {
    // Move to a state, and answer the one before it.
    fn turn(&self, state: State) -> State {
        let mut held = held(&self.state);
        std::mem::replace(&mut *held, state)
    }

    // Take the root for a new reader, unless one is still at work on it. A
    // hung reader never gets a second one beside it, so a volume that is
    // away holds one thread and not one more at each retry.
    fn take(&self) -> bool {
        let mut held = held(&self.state);
        let idle = *held == State::Idle;
        if idle {
            *held = State::Reading;
        }
        idle
    }

    fn give_up(&self) {
        let mut held = held(&self.state);
        if *held == State::Reading {
            *held = State::Hung;
            crate::metrics::record_dialogue_hung(&self.library, true);
            eprintln!(
                "media-browser: the volume of library {} does not answer, so its new dialogue \
                 is not indexed until it does",
                self.library
            );
        }
    }

    // The reader is at its end. One that a pass gave up on says that its
    // volume answers again, which is the event the next pass waits for.
    fn end(&self) {
        if self.turn(State::Idle) == State::Hung {
            crate::metrics::record_dialogue_hung(&self.library, false);
            eprintln!(
                "media-browser: the volume of library {} answers again",
                self.library
            );
            self.shared.mark(Change::Catalog);
        }
    }
}

// The texts between the readers and the writer: a short queue for each
// library, so one that reads fast fills its own and no other's.
#[derive(Default)]
struct Desk {
    queues: Mutex<Queues>,
    moved: Condvar,
}

#[derive(Default)]
struct Queues {
    texts: HashMap<String, VecDeque<Told>>,
    readers: usize,
    // Whether the writer wants no more.
    closed: bool,
}

impl Queues {
    // The text with the first place of all that wait.
    fn take(&mut self) -> Option<Told> {
        self.texts
            .values_mut()
            .filter(|queue| !queue.is_empty())
            .min_by_key(|queue| queue.front().map(|told| told.place))?
            .pop_front()
    }
}

impl Desk {
    fn open(&self) {
        held(&self.queues).readers += 1;
    }

    // Hand one text over, once there is a place in the library's queue. The
    // answer is whether the writer wants more.
    fn put(&self, library: &str, told: Told) -> bool {
        let full = |queues: &mut Queues| {
            let waiting = queues.texts.get(library).map_or(0, VecDeque::len);
            !queues.closed && waiting >= AHEAD
        };
        let mut queues = self
            .moved
            .wait_while(held(&self.queues), full)
            .unwrap_or_else(|held| held.into_inner());
        if queues.closed {
            return false;
        }
        let queue = queues.texts.entry(library.to_string()).or_default();
        queue.push_back(told);
        self.moved.notify_all();
        true
    }

    // The next text. The error is a wait that ran out with a reader still
    // at work.
    fn next(&self, patience: Duration) -> Result<Option<Told>, ()> {
        let idle = |queues: &mut Queues| {
            queues.readers > 0 && queues.texts.values().all(VecDeque::is_empty)
        };
        let (mut queues, _) = self
            .moved
            .wait_timeout_while(held(&self.queues), patience, idle)
            .unwrap_or_else(|held| held.into_inner());
        let told = queues.take();
        self.moved.notify_all();
        match told.is_none() && queues.readers > 0 {
            true => Err(()),
            false => Ok(told),
        }
    }

    fn close(&self) {
        held(&self.queues).closed = true;
        self.moved.notify_all();
    }

    fn leave(&self) {
        held(&self.queues).readers -= 1;
        self.moved.notify_all();
    }
}

// A lock whose value is whole even where a thread that held it ended.
fn held<T>(lock: &Mutex<T>) -> MutexGuard<'_, T> {
    lock.lock().unwrap_or_else(|held| held.into_inner())
}

// A reader at work. Its end is told however the thread ends.
struct Work {
    root: Arc<Root>,
    desk: Arc<Desk>,
}

impl Drop for Work {
    fn drop(&mut self) {
        // The root is free before the writer sees the end, so the next pass
        // finds it so.
        self.root.end();
        self.desk.leave();
    }
}

/// The readers of every library.
pub(super) struct Roots {
    patience: Duration,
    shared: Arc<Shared>,
    roots: HashMap<String, Arc<Root>>,
}

impl Roots {
    pub fn new(patience: Duration, shared: Arc<Shared>) -> Self {
        Self {
            patience,
            shared,
            roots: HashMap::new(),
        }
    }

    /// Read these texts, each library's in the order given. A library whose
    /// reader is still at work since an earlier pass is left out. The
    /// readers stop once the answer is dropped.
    ///
    /// Nothing waits for a reader to end, and a stop of the browser does
    /// not either: the end of the process ends a read that a network volume
    /// holds.
    pub fn read(&mut self, work: HashMap<String, (PathBuf, Vec<Job>)>) -> Reading<'_> {
        let desk = Arc::new(Desk::default());
        for (library, (path, jobs)) in work {
            let root = self.roots.entry(library.clone()).or_insert_with(|| {
                crate::metrics::record_dialogue_hung(&library, false);
                Arc::new(Root {
                    library,
                    state: Mutex::new(State::Idle),
                    shared: self.shared.clone(),
                })
            });
            if root.take() {
                desk.open();
                let work = Work {
                    root: root.clone(),
                    desk: desk.clone(),
                };
                // On Linux a thread starts with the priority of the one
                // that starts it, so a reader is as low as the writer.
                thread::spawn(move || work.run(&path, jobs));
            }
        }
        Reading {
            roots: self,
            desk,
            ended: false,
        }
    }
}

impl Work {
    fn run(&self, root: &Path, jobs: Vec<Job>) {
        for job in jobs {
            let told = Told {
                place: job.place,
                text: text(root, &job.text, job.known),
            };
            if !self.desk.put(&self.root.library, told) {
                return;
            }
        }
    }
}

/// The texts of one pass, as they are read.
pub(super) struct Reading<'a> {
    roots: &'a Roots,
    desk: Arc<Desk>,
    ended: bool,
}

impl Iterator for Reading<'_> {
    type Item = Told;

    /// Of the texts that are read by now, the one with the first place, so
    /// a library of episodes takes no room before the films while the films
    /// can be read. There is none once every reader is done, or once none
    /// of them has answered for as long as a pass waits.
    fn next(&mut self) -> Option<Told> {
        if self.ended {
            return None;
        }
        let told = self.desk.next(self.roots.patience).unwrap_or_else(|()| {
            self.roots.roots.values().for_each(|root| root.give_up());
            None
        });
        self.ended = told.is_none();
        told
    }
}

impl Drop for Reading<'_> {
    fn drop(&mut self) {
        self.desk.close();
    }
}

// One text file. Nothing where it cannot be read, where the index already
// holds it, or where its path would leave the library's root.
fn text(root: &Path, relative: &str, known: Option<i64>) -> Option<Text> {
    let relative = Path::new(relative);
    let inside = relative
        .components()
        .all(|part| matches!(part, Component::Normal(_)));
    if !inside {
        return None;
    }
    let file = File::open(root.join(relative)).ok()?;
    let modified = file.metadata().ok()?.modified().ok()?;
    let modified = modified.duration_since(UNIX_EPOCH).ok()?.as_secs() as i64;
    if known == Some(modified) {
        return None;
    }
    let mut bytes = Vec::new();
    file.take(FILE_BYTES).read_to_end(&mut bytes).ok()?;
    Some(Text {
        modified,
        bytes: bytes.len(),
        lines: srt::lines(&bytes),
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_writer_takes_the_text_with_the_first_place_of_any_library() {
        let desk = Desk::default();
        for (library, place) in [
            ("serials", 7),
            ("serials", 8),
            ("features", 1),
            ("features", 9),
        ] {
            assert!(desk.put(library, Told { place, text: None }));
        }
        let mut taken = Vec::new();
        while let Ok(Some(told)) = desk.next(Duration::ZERO) {
            taken.push(told.place);
        }
        assert_eq!(taken, [1, 7, 8, 9]);
    }

    #[test]
    fn a_library_has_one_reader_until_the_read_of_it_comes_back() {
        let shared = Arc::new(Shared::default());
        let root = Root {
            library: "features".into(),
            state: Mutex::new(State::Idle),
            shared: shared.clone(),
        };
        assert!(root.take());
        root.give_up();
        assert!(!root.take());
        root.end();
        assert_eq!(*shared.revision.lock().unwrap(), 1);
        assert!(root.take());
        // One that nobody gave up on says nothing at its end.
        root.end();
        assert_eq!(*shared.revision.lock().unwrap(), 1);
    }

    #[test]
    fn a_path_that_leaves_the_root_is_not_read() {
        let dir = tempfile::TempDir::new().unwrap();
        std::fs::create_dir(dir.path().join("root")).unwrap();
        std::fs::write(dir.path().join("a.srt"), "").unwrap();
        let root = dir.path().join("root");
        let outside = dir.path().join("a.srt");
        assert!(text(&root, "../a.srt", None).is_none());
        assert!(text(&root, outside.to_str().unwrap(), None).is_none());
    }
}
