//! The log of a container.

use std::io::Write;
use std::sync::{Arc, Condvar, Mutex, PoisonError};
use std::time::Duration;

use crate::opaque::opaque_text;

/// Writes one line for each event. Each line goes through `opaque_text`, because people copy
/// log lines into public places: a path and the address of a request become a hash, in the
/// text of an error too. A line never has a title, a person, or the size of a library in words.
/// Name a title by `opaque_id`, and a path by `opaque_path` or by the path itself.
///
/// A clone writes to the same log.
#[derive(Clone)]
pub struct Log {
    into: Arc<dyn Fn(&str) + Send + Sync>,
    roots: Arc<[String]>,
}

impl Log {
    /// The log that `kubectl logs` shows.
    pub fn to_stdout() -> Self {
        // A program goes on when nobody reads its log any more, and `println!` would panic.
        Self::to(|line| {
            let _ = std::io::stdout()
                .lock()
                .write_all(format!("{line}\n").as_bytes());
        })
    }

    /// A log that gives each line to a function.
    pub fn to(into: impl Fn(&str) + Send + Sync + 'static) -> Self {
        Log {
            into: Arc::new(into),
            roots: Arc::new([]),
        }
    }

    /// A log for a test, and the lines that it got.
    pub fn in_memory() -> (Self, Lines) {
        let lines = Lines::default();
        let into = lines.clone();
        (Self::to(move |line| into.add(line)), lines)
    }

    /// The same log for a library at this root, so that the hash of a path is that of its place
    /// under the root.
    pub fn with_root(&self, root: &str) -> Self {
        let roots = self
            .roots
            .iter()
            .cloned()
            .chain([root.to_string()])
            .collect();
        Log {
            into: Arc::clone(&self.into),
            roots,
        }
    }

    pub fn line(&self, text: &str) {
        let roots: Vec<_> = self.roots.iter().map(String::as_str).collect();
        (self.into)(&format!("library.liken.sh: {}", opaque_text(text, &roots)));
    }
}

/// The lines of a log in memory.
#[derive(Clone, Default)]
pub struct Lines(Arc<(Mutex<Vec<String>>, Condvar)>);

impl Lines {
    fn held(&self) -> std::sync::MutexGuard<'_, Vec<String>> {
        self.0.0.lock().unwrap_or_else(PoisonError::into_inner)
    }

    fn add(&self, line: &str) {
        self.held().push(line.to_string());
        self.0.1.notify_all();
    }

    /// Waits for a line that has this text, and takes no line. It panics when none comes in a
    /// minute.
    pub fn until(&self, text: &str) {
        let has_none = |lines: &mut Vec<String>| !lines.iter().any(|line| line.contains(text));
        let (lines, waited) = self
            .0
            .1
            .wait_timeout_while(self.held(), Duration::from_secs(60), has_none)
            .unwrap_or_else(PoisonError::into_inner);
        assert!(!waited.timed_out(), "no line has {text:?}: {lines:?}");
    }

    /// Takes the lines since the last call.
    pub fn take(&self) -> Vec<String> {
        std::mem::take(&mut *self.held())
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::opaque::opaque_path;

    #[test]
    fn a_line_has_the_prefix_and_no_path() {
        let (log, lines) = Log::in_memory();
        let log = log.with_root("/library/films");
        log.line("could not read /library/films/The Long Survey (1982): permission denied");
        log.line("walking /library/films");
        let hash = opaque_path("/library/films", "The Long Survey (1982)");
        assert_eq!(
            lines.take(),
            [
                format!("library.liken.sh: could not read {hash}: permission denied"),
                "library.liken.sh: walking /library/films".to_string(),
            ]
        );
        assert!(lines.take().is_empty());
    }

    #[test]
    fn a_wait_for_a_line_ends_when_another_thread_writes_it() {
        let (log, lines) = Log::in_memory();
        std::thread::scope(|scope| {
            scope.spawn(|| {
                log.line("starting");
                log.line("ended");
            });
            lines.until("ended");
        });
        assert_eq!(lines.take().len(), 2);
    }

    #[test]
    fn stdout_takes_a_line() {
        Log::to_stdout().line("starting");
    }
}
