//! Runs weston in the display-operator pod.

use std::process::exit;

use display_compositor::{Paths, run};
use supervise::signals::Signals;

fn main() {
    exit(match Signals::install() {
        Ok(signals) => run(&Paths::default(), &signals, |name| std::env::var(name).ok()),
        Err(error) => {
            supervise::warn!("installing the handlers of SIGTERM and SIGINT: {error}");
            1
        }
    });
}
