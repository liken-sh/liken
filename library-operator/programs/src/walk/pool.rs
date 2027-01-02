//! The threads that read folders side by side. Nearly all of a walk is a wait for the network volume,
//! and the order of the folders changes nothing, because each row has its own key.

use std::path::PathBuf;
use std::sync::mpsc::sync_channel;
use std::sync::{Condvar, Mutex, MutexGuard, PoisonError};
use std::thread;

use super::Rows;
use crate::ending::Ending;

/// How many folders are read at once. That keeps the volume busy, and leaves room for the players
/// that read the same server.
const READERS: usize = 8;

/// A folder that waits for a reader, and how far it is below the one where the walk began.
#[derive(Clone, Debug, PartialEq)]
pub(super) struct Folder {
    pub path: PathBuf,
    pub depth: usize,
}

impl Folder {
    /// A folder in this one.
    pub fn below(&self, name: &str) -> Self {
        Self {
            path: self.path.join(name),
            depth: self.depth + 1,
        }
    }
}

/// What a reader finds in a folder: its rows, and the folders in it that are to be read too.
pub(super) type Found = (Option<Rows>, Vec<Folder>);

struct Queue {
    state: Mutex<State>,
    changed: Condvar,
}

struct State {
    waiting: Vec<Folder>,
    /// The folders that wait and those that a reader has. A reader adds the folders in its own before
    /// it is done, so there is nothing left at 0.
    open: usize,
}

impl Queue {
    fn lock(&self) -> MutexGuard<'_, State> {
        self.state.lock().unwrap_or_else(PoisonError::into_inner)
    }

    fn take(&self) -> Option<Folder> {
        let idle = |state: &mut State| state.waiting.is_empty() && state.open > 0;
        self.changed
            .wait_while(self.lock(), idle)
            .unwrap_or_else(PoisonError::into_inner)
            .waiting
            .pop()
    }

    fn done(&self, below: Vec<Folder>) {
        let mut state = self.lock();
        // A stop sets the count to 0 while the readers still have folders.
        if state.open > 0 {
            state.open = state.open + below.len() - 1;
            state.waiting.extend(below);
        }
        drop(state);
        self.changed.notify_all();
    }

    fn stop(&self) {
        let mut state = self.lock();
        state.waiting.clear();
        state.open = 0;
        drop(state);
        self.changed.notify_all();
    }
}

/// Reads a folder and every folder that `read` finds below it, and gives the rows of each to `take`
/// on the thread of the caller. It stops at the first error of `take`, and at the end of the
/// container, which is an error too.
pub(super) fn read_all(
    start: PathBuf,
    ending: &Ending,
    read: impl Fn(&Folder) -> Found + Sync,
    mut take: impl FnMut(Rows) -> Result<(), String>,
) -> Result<(), String> {
    let first = Folder {
        path: start,
        depth: 0,
    };
    let queue = Queue {
        state: Mutex::new(State {
            waiting: vec![first],
            open: 1,
        }),
        changed: Condvar::new(),
    };
    // A reader waits until its rows are taken, so no more than one folder of each is in memory.
    let (sender, receiver) = sync_channel(0);
    let taken = thread::scope(|scope| {
        for _ in 0..READERS {
            let (sender, queue, read) = (sender.clone(), &queue, &read);
            scope.spawn(move || {
                while let Some(folder) = queue.take() {
                    if ending.came() {
                        return queue.stop();
                    }
                    let (rows, below) = read(&folder);
                    if rows.is_some_and(|rows| sender.send(rows).is_err()) {
                        return queue.stop();
                    }
                    queue.done(below);
                }
            });
        }
        drop(sender);
        // The receiver goes at the end of this, and then no reader waits for it.
        receiver.into_iter().try_for_each(&mut take)
    });
    taken?;
    ending.check().map_err(String::from)
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::collections::BTreeSet;
    use std::path::Path;

    fn titles(count: usize) -> Option<Rows> {
        Some(Rows {
            titles: count,
            ..Rows::default()
        })
    }

    // Each folder above the third level has three in it.
    fn three_below(folder: &Folder) -> Found {
        let below = if folder.depth < 3 {
            ["a", "b", "c"].map(|name| folder.below(name)).to_vec()
        } else {
            Vec::new()
        };
        (titles(1), below)
    }

    #[test]
    fn every_folder_is_read_once() {
        let (ending, _end) = Ending::by_hand().unwrap();
        let read = Mutex::new(Vec::new());
        let mut taken = 0;
        let note = |folder: &Folder| {
            read.lock().unwrap().push(folder.path.clone());
            three_below(folder)
        };
        read_all("films".into(), &ending, note, |rows| {
            taken += rows.titles;
            Ok(())
        })
        .unwrap();
        let read = read.into_inner().unwrap();
        let different: BTreeSet<&PathBuf> = read.iter().collect();
        assert_eq!((taken, read.len(), different.len()), (40, 40, 40));
        assert!(different.contains(&Path::new("films/a/b/c").to_owned()));
    }

    #[test]
    fn a_folder_without_rows_ends_too() {
        let (ending, _end) = Ending::by_hand().unwrap();
        read_all(
            "films".into(),
            &ending,
            |_| (None, Vec::new()),
            |_| Err("rows".to_owned()),
        )
        .unwrap();
    }

    #[test]
    fn the_first_error_ends_the_walk() {
        let (ending, _end) = Ending::by_hand().unwrap();
        let mut taken = 0;
        let error = read_all("films".into(), &ending, three_below, |_| {
            taken += 1;
            Err(format!("error {taken}"))
        });
        assert_eq!(error, Err("error 1".to_owned()));
    }

    #[test]
    fn the_end_of_the_container_ends_the_walk() {
        let (ending, end) = Ending::by_hand().unwrap();
        drop(end);
        let ended = read_all("films".into(), &ending, three_below, |_| Ok(()));
        assert_eq!(ended, Err("the container was told to stop".to_owned()));
    }
}
