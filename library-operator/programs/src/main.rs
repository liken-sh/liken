//! library-operator-programs runs one mode, which the first argument names.

use std::io::Write;
use std::process::ExitCode;

use library_programs::clock::Clock;
use library_programs::ending::Ending;
use library_programs::environment::Environment;
use library_programs::log::Log;
use library_programs::modes::{self, Chosen};
use library_programs::{Program, allocator};

fn main() -> ExitCode {
    // The kernel drops a signal that process 1 of a container doesn't handle, so this comes
    // first.
    let ending = match Ending::on_signals() {
        Ok(ending) => ending,
        Err(error) => return fail(&format!("handling the signals: {error}")),
    };
    allocator::bound_the_arenas();
    let mode = match modes::chosen(std::env::args().skip(1)) {
        Chosen::Mode(mode) => mode,
        Chosen::Help => {
            let _ = std::io::stdout().write_all(modes::usage().as_bytes());
            return ExitCode::SUCCESS;
        }
        Chosen::Unknown => {
            let _ = std::io::stderr().write_all(modes::usage().as_bytes());
            return ExitCode::from(2);
        }
    };
    let program = Program {
        environment: Environment::of_the_process(),
        log: Log::to_stdout(),
        ending,
        clock: Clock::of_the_machine(),
    };
    match (mode.run)(&program) {
        Ok(()) => ExitCode::SUCCESS,
        Err(error) => {
            program.log.line(&error);
            ExitCode::FAILURE
        }
    }
}

fn fail(error: &str) -> ExitCode {
    let _ = writeln!(std::io::stderr(), "library.liken.sh: {error}");
    ExitCode::FAILURE
}
