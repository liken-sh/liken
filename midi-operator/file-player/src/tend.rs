use std::cell::{Cell, RefCell};
use std::io::{ErrorKind, Read, Write};
use std::os::unix::net::UnixStream;
use std::path::Path;
use std::sync::Arc;
use std::sync::mpsc::{Receiver, Sender, channel};
use std::thread::{self, JoinHandle};
use std::time::{Duration, Instant};

use clock::{Time, error_text, log};
use rustix::event::{PollFd, PollFlags, Timespec, poll};

use crate::copying::Copying;
use crate::player::Songs;
use crate::shelf::{Ready, Shelf};
use crate::watch::Watch;

/// What the player has of a shelf in another thread. The player waits for nothing here.
pub struct FromShelf {
    ready: Receiver<Arc<Ready>>,
    last: RefCell<Option<Arc<Ready>>>,
    wanted: Cell<usize>,
    asks: UnixStream,
}

impl Songs for FromShelf {
    fn ready(&self) -> Option<Arc<Ready>> {
        let mut last = self.last.borrow_mut();
        if let Some(newest) = self.ready.try_iter().last() {
            *last = Some(newest);
        }
        last.clone()
    }

    fn choose(&self, number: usize) {
        // The operator says the number again in each bar.
        if self.wanted.replace(number) != number {
            // The numbers go up to 128. A shelf that is so busy that this one doesn't fit
            // gets it when the operator says it again.
            if (&self.asks).write(&[number as u8]).is_err() {
                self.wanted.set(0);
            }
        }
    }
}

/// Reads the files in a thread, again when they change, and loads the one that is asked
/// for. The thread ends when the player is gone.
pub fn start(shelf: Shelf) -> Result<(FromShelf, JoinHandle<()>), String> {
    let failed = |error| format!("starting to read the files: {}", error_text(&error));
    let (asks, asked) = UnixStream::pair().map_err(failed)?;
    for each in [&asks, &asked] {
        each.set_nonblocking(true).map_err(failed)?;
    }
    let (sender, ready) = channel();
    let tender = Tender {
        shelf,
        asked,
        watch: start_watch(),
        ready: sender,
    };
    let thread = thread::Builder::new()
        .name("files".into())
        .spawn(|| tender.run())
        .map_err(failed)?;
    Ok((
        FromShelf {
            ready,
            last: RefCell::new(None),
            wanted: Cell::new(0),
            asks,
        },
        thread,
    ))
}

fn start_watch() -> Option<Watch> {
    Watch::start()
        .inspect_err(|error| {
            log::warn(
                "Files that change are read only when the program starts again",
                &[("error", error)],
            );
        })
        .ok()
}

struct Tender {
    shelf: Shelf,
    asked: UnixStream,
    watch: Option<Watch>,
    ready: Sender<Arc<Ready>>,
}

impl Tender {
    fn run(mut self) {
        let begun = Instant::now();
        let now = || begun.elapsed().as_nanos() as Time;
        let mut copying = Copying::default();
        self.read();
        loop {
            if copying.ends(now()) {
                self.read();
                continue;
            }
            let (asked, changed) = self.wait(copying.left(now()));
            if changed {
                copying.goes_on(now());
            }
            if asked {
                match self.take_number() {
                    Asked::Gone => return,
                    Asked::Number => self.load(false),
                    Asked::Nothing => {}
                }
            }
        }
    }

    fn read(&mut self) {
        let watch = &self.watch;
        self.shelf.read(&mut |directory: &Path| {
            if let Some(Err(error)) = watch.as_ref().map(|watch| watch.add(directory)) {
                let message =
                    "Files that change in a directory are read only when the program starts again";
                log::warn(message, &[("error", &error)]);
            }
        });
        self.take_number();
        self.load(true);
    }

    fn load(&mut self, again: bool) {
        self.shelf.load(again);
        // Without a player, nobody needs it.
        self.shelf
            .ready
            .iter()
            .for_each(|ready| drop(self.ready.send(ready.clone())));
    }

    /// Waits until the player asks for something or a file changes.
    fn wait(&self, left: Option<Duration>) -> (bool, bool) {
        let mut fds = vec![PollFd::new(&self.asked, PollFlags::IN)];
        fds.extend(
            self.watch
                .as_ref()
                .map(|watch| PollFd::new(watch, PollFlags::IN)),
        );
        let left = left.map(|left| Timespec {
            tv_sec: left.as_secs() as i64,
            tv_nsec: i64::from(left.subsec_nanos()),
        });
        let _ = poll(&mut fds, left.as_ref());
        let asked = !fds[0].revents().is_empty();
        (asked, self.watch.as_ref().is_some_and(Watch::changed))
    }

    /// Takes the number of the last Program Change.
    fn take_number(&mut self) -> Asked {
        let mut numbers = [0; 64];
        let mut asked = Asked::Nothing;
        loop {
            match self.asked.read(&mut numbers) {
                Ok(0) => return Asked::Gone,
                Ok(length) => {
                    self.shelf.wanted = Some(numbers[length - 1].into());
                    asked = Asked::Number;
                }
                Err(error) if error.kind() == ErrorKind::Interrupted => {}
                Err(_) => return asked,
            }
        }
    }
}

enum Asked {
    Nothing,
    Number,
    /// The player is gone.
    Gone,
}

#[cfg(test)]
mod tests;
