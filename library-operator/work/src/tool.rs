//! A pass that runs as a process of its own.
//!
//! The libraries that run a model are not ours: one can wait without an end, and one can end its
//! process. In a child, the limit still ends the pass, and the worker records how it ended.

use std::ffi::OsStr;
use std::path::PathBuf;
use std::process::Command;

use crate::command::{self, ended};
use crate::limit::Limit;
use crate::pass::last_line;
use crate::words;

/// The program whose passes a worker runs.
pub struct Tool {
    name: &'static str,
    program: PathBuf,
}

/// Why a pass has no answer.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Failed {
    /// Everything that the pass wrote on stderr, for the ledger.
    pub reason: String,
    /// The pass, how it ended, and the last line that it wrote, for the log.
    pub error: String,
}

impl Failed {
    /// An error of the worker itself, which reads the same in both places.
    pub fn of(error: impl ToString) -> Self {
        let error = error.to_string();
        Failed {
            reason: error.clone(),
            error,
        }
    }
}

impl Tool {
    /// The program that runs now. The kernel finds its file, also after an upgrade replaced it.
    pub fn of_this_program(name: &'static str) -> Self {
        Self::at(name, "/proc/self/exe")
    }

    pub fn at(name: &'static str, program: impl Into<PathBuf>) -> Self {
        Tool {
            name,
            program: program.into(),
        }
    }

    /// Runs one pass to its end, and returns what it wrote on stdout. The limit kills it.
    pub fn run(
        &self,
        pass: &str,
        arguments: impl IntoIterator<Item = impl AsRef<OsStr>>,
        limit: &Limit,
    ) -> Result<Vec<u8>, Failed> {
        let mut command = Command::new(&self.program);
        command.arg(pass).args(arguments);
        let (end, stderr) = match command::run(&mut command, limit) {
            Ok(output) if output.status.success() => return Ok(output.stdout),
            Ok(output) => (ended(output.status), output.stderr),
            Err(failed) => (failed.to_string(), String::new()),
        };
        let error = format!("{} {pass}: {end}: {}", self.name, last_line(&stderr));
        let reason = match words::end_of(&stderr) {
            "" => error.clone(),
            said => said.into(),
        };
        Err(Failed { reason, error })
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use container::ending::Ending;
    use std::time::Duration;

    const LONG: Duration = Duration::from_secs(60);

    /// Runs a shell script as a pass of `titles` with the name `-c`.
    fn run(script: &str, time: Duration) -> Result<Vec<u8>, Failed> {
        let (ending, _end_now) = Ending::by_hand().unwrap();
        let arguments = [script, "read", "--device", "cpu"];
        Tool::at("titles", "/bin/sh").run("-c", arguments, &Limit::of(&ending, time))
    }

    #[test]
    fn a_pass_gets_its_arguments_and_returns_what_it_wrote() {
        let output = run("echo \"$*\"; echo measured >&2", LONG);

        assert_eq!(output.unwrap(), b"--device cpu\n");
    }

    #[test]
    fn a_pass_that_fails_leaves_its_words_and_its_end() {
        for (script, reason, error) in [
            (
                "echo Invalid data >&2; echo 'titles: no frame' >&2; exit 1",
                "Invalid data\ntitles: no frame",
                "titles -c: exit status 1: titles: no frame",
            ),
            (
                "echo compiling >&2; ulimit -c 0; kill -SEGV $$",
                "compiling",
                "titles -c: signal: segmentation fault: compiling",
            ),
            (
                "ulimit -c 0; kill -ABRT $$",
                "titles -c: signal: aborted: ",
                "titles -c: signal: aborted: ",
            ),
        ] {
            let failed = run(script, LONG).unwrap_err();

            // A machine that gives its cores to a program adds this, whatever
            // the limit of the shell says.
            let text = |said: &str| said.replace(" (core dumped)", "");
            assert_eq!(
                (&*text(&failed.reason), &*text(&failed.error)),
                (reason, error)
            );
        }
    }

    #[test]
    fn the_limit_kills_a_pass_that_hangs_and_keeps_its_words() {
        let hangs = "echo compiling >&2; exec sleep 600";

        let failed = run(hangs, Duration::from_millis(300)).unwrap_err();

        assert_eq!(failed.reason, "compiling");
        assert_eq!(failed.error, "titles -c: signal: killed: compiling");
    }

    #[test]
    fn the_end_of_the_container_kills_a_pass() {
        let (ending, end_now) = Ending::by_hand().unwrap();
        let folder = tempfile::tempdir().unwrap();
        let started = folder.path().join("started");
        let ends = std::thread::scope(|scope| {
            let pass = scope.spawn(|| {
                let script = format!("echo > '{}'; exec sleep 600", started.display());
                Tool::at("titles", "/bin/sh").run("-c", [script], &Limit::until_the_end(&ending))
            });
            while !started.exists() {
                std::thread::yield_now();
            }
            drop(end_now);
            pass.join().unwrap()
        });

        assert_eq!(ends.unwrap_err().error, "titles -c: signal: killed: ");
    }

    #[test]
    fn a_program_that_is_not_there_says_so() {
        let (ending, _end_now) = Ending::by_hand().unwrap();

        let failed = Tool::at("titles", "/no/such/program").run(
            "read",
            [""; 0],
            &Limit::until_the_end(&ending),
        );

        let failed = failed.unwrap_err();
        assert!(failed.error.starts_with("titles read: No such file"));
        assert_eq!(failed.reason, failed.error);
    }
}
