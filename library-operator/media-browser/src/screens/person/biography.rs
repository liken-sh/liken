//! Reads the biographies off the library volumes. A volume can be a network
//! share that doesn't answer, and a read of it then waits for as long as the
//! server is away. So each read gets a thread of its own, the page draws
//! without its biography until the read is done, and one library that doesn't
//! answer never keeps the biographies of another one back.

use std::collections::HashMap;
use std::path::PathBuf;
use std::sync::mpsc::{self, Receiver, Sender};
use std::sync::{Arc, Mutex};

use crate::harness::Waker;

/// How much of a biography file the page keeps. The page draws a few lines
/// of it.
const CHARS: usize = 2_000;

/// The library and the path that a page names its biography by.
pub type Name = (String, String);

/// A biography that was read. The text is empty when there is no file, or
/// when it can't be read.
#[derive(Debug, PartialEq, Eq)]
pub struct Biography {
    pub name: Name,
    pub text: String,
}

pub struct Biographies {
    sender: Sender<Biography>,
    landed: Receiver<Biography>,
    // The reads that are running. When a page asks for one of them again,
    // the file it asks for is kept here, and read after the running read.
    // Without this, each visit to a page whose volume doesn't answer would
    // leave one more thread behind.
    reading: HashMap<Name, Option<PathBuf>>,
    wake: Arc<Mutex<Option<Waker>>>,
}

impl Default for Biographies {
    fn default() -> Self {
        let (sender, landed) = mpsc::channel();
        Self {
            sender,
            landed,
            reading: HashMap::new(),
            wake: Arc::default(),
        }
    }
}

impl Biographies {
    /// Takes the handle that wakes the loop when a read is done.
    pub fn wake_by(&mut self, wake: Waker) {
        *self.wake.lock().expect("the wake cell is never poisoned") = Some(wake);
    }

    /// Reads this file, and returns at once.
    pub fn ask(&mut self, name: Name, file: PathBuf) {
        if let Some(again) = self.reading.get_mut(&name) {
            *again = Some(file);
            return;
        }
        let sender = self.sender.clone();
        let wake = self.wake.clone();
        let key = name.clone();
        // Nothing joins the thread, so a read that never ends doesn't keep
        // the process from ending.
        let started = std::thread::Builder::new()
            .name("biography".into())
            .spawn(move || {
                let text = std::fs::read_to_string(file).unwrap_or_default();
                let text = text.chars().take(CHARS).collect();
                let _ = sender.send(Biography { name, text });
                let wake = wake.lock().expect("the wake cell is never poisoned");
                if let Some(wake) = wake.clone() {
                    wake();
                }
            });
        match started {
            Ok(_) => {
                self.reading.insert(key, None);
            }
            Err(error) => {
                eprintln!("media-browser: starting a thread to read a biography: {error}");
            }
        }
    }

    /// The biographies that arrived since the last call.
    pub fn take(&mut self) -> Vec<Biography> {
        let landed: Vec<Biography> = self.landed.try_iter().collect();
        for biography in &landed {
            if let Some(Some(file)) = self.reading.remove(&biography.name) {
                self.ask(biography.name.clone(), file);
            }
        }
        landed
    }
}

#[cfg(test)]
mod tests {
    use std::path::Path;
    use std::time::Duration;

    use super::*;

    fn biographies() -> (Biographies, Receiver<()>) {
        let (sender, wakes) = mpsc::channel();
        let mut biographies = Biographies::default();
        biographies.wake_by(Arc::new(move || {
            let _ = sender.send(());
        }));
        (biographies, wakes)
    }

    fn name(path: &str) -> Name {
        ("house/films".into(), path.into())
    }

    fn next(biographies: &mut Biographies, wakes: &Receiver<()>) -> Vec<Biography> {
        wakes
            .recv_timeout(Duration::from_secs(10))
            .expect("the read wakes the loop");
        biographies.take()
    }

    fn fifo(file: &Path) {
        rustix::fs::mknodat(
            rustix::fs::CWD,
            file,
            rustix::fs::FileType::Fifo,
            rustix::fs::Mode::RUSR | rustix::fs::Mode::WUSR,
            0,
        )
        .expect("making a FIFO");
    }

    #[test]
    fn a_biography_is_cut_and_a_missing_one_is_empty() {
        let dir = tempfile::TempDir::new().unwrap();
        let long = dir.path().join("long.txt");
        std::fs::write(&long, "é".repeat(CHARS + 1)).unwrap();
        let cases = [
            (long, "é".repeat(CHARS)),
            (dir.path().join("none.txt"), String::new()),
        ];
        for (file, text) in cases {
            let (mut biographies, wakes) = biographies();
            biographies.ask(name("one"), file);
            let expected = Biography {
                name: name("one"),
                text,
            };
            assert_eq!(next(&mut biographies, &wakes), [expected]);
        }
    }

    // A read of a FIFO waits until somebody opens it to write, the way a read
    // of a network share waits for its server.
    #[test]
    fn a_volume_that_doesnt_answer_keeps_no_other_biography_back() {
        let dir = tempfile::TempDir::new().unwrap();
        let stuck = dir.path().join("stuck.txt");
        fifo(&stuck);
        let quick = dir.path().join("quick.txt");
        std::fs::write(&quick, "One life.").unwrap();
        let (mut biographies, wakes) = biographies();

        biographies.ask(name("stuck"), stuck.clone());
        biographies.ask(name("quick"), quick.clone());
        let landed = next(&mut biographies, &wakes);
        assert_eq!(landed[0].name, name("quick"));
        assert_eq!(landed.len(), 1);

        // The second ask for the same name waits for the first read, and then
        // reads the file it named.
        biographies.ask(name("stuck"), quick);
        std::fs::write(&stuck, "Late.").unwrap();
        assert_eq!(next(&mut biographies, &wakes)[0].text, "Late.");
        assert_eq!(next(&mut biographies, &wakes)[0].text, "One life.");
    }
}
