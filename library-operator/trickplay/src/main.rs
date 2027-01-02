//! trickplay is the container of a worker Job's pod. It makes the thumbnails of one video.

use std::io::Write;
use std::process::ExitCode;

use container::clock::Clock;
use container::ending::Ending;
use container::environment::Environment;
use container::log::Log;
use trickplay::tiles::{self, Tools};

fn main() -> ExitCode {
    // The kernel drops a signal that process 1 of a container doesn't handle, so this comes
    // first.
    let ending = match Ending::on_signals() {
        Ok(ending) => ending,
        Err(error) => {
            let _ = writeln!(
                std::io::stderr(),
                "library.liken.sh: handling the signals: {error}"
            );
            return ExitCode::FAILURE;
        }
    };
    let log = Log::to_stdout();
    let ran = work::worker::run(
        &Environment::of_the_process(),
        &log,
        &ending,
        &Clock::of_the_machine(),
        tiles::FACT,
        |worker, video| tiles::tile(worker, video, &Tools::of_the_image()),
    );
    match ran {
        Ok(()) => ExitCode::SUCCESS,
        Err(error) => {
            log.line(&error);
            ExitCode::FAILURE
        }
    }
}
