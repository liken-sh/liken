//! The process setup of `studio-screen`.

use studio_screen::client::Client;
use studio_screen::harness::options::HELP;
use studio_screen::harness::{self, Invocation, Options, respawn};

fn main() {
    let options = match Options::from_process() {
        Ok(Invocation::Help) => return print!("{HELP}"),
        Ok(Invocation::Run(options)) => options,
        Err(error) => {
            eprintln!("studio-screen: {error}");
            std::process::exit(2);
        }
    };
    // In a pod, `supervise` runs this program again as a child process, and
    // starts the child again after each restart of the compositor.
    if let Some(status) = respawn::supervise(options.window_grace.is_some()) {
        std::process::exit(status);
    }
    if let Err(error) = harness::run(Client::new(options.url.clone()), options) {
        eprintln!("studio-screen: {error}");
        std::process::exit(1);
    }
}
