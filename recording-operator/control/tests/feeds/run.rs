//! Runs one script.

use std::sync::atomic::Ordering;
use std::time::Duration;

use tokio::task::yield_now;
use tokio::time::{Instant, sleep, sleep_until};

use super::observe::{self, Room};
use super::program::Program;
use super::script::{Script, Seen, plain};

/// Runs a script, and returns what the feed knew after each step.
pub async fn run(feed: &str, script: &Script) -> Vec<Seen> {
    let began = Instant::now();
    let program = Program::new(script.setup.up, script.setup.say.clone());
    let room = Room::new(program.client());
    let mut feed = observe::start(feed, &script.setup, room.clone());
    let mut seen = vec![];
    for step in &script.steps {
        sleep_until(began + Duration::from_millis(step.at)).await;
        settle().await;
        program.act(step);
        feed.act(step);
        sleep(Duration::from_millis(1)).await;
        settle().await;
        let mut taken = feed.take();
        plain(&mut taken);
        seen.push(Seen {
            at: step.at,
            told: room.told.swap(false, Ordering::Relaxed),
            taken,
            requests: program.requests(),
            logs: std::mem::take(&mut room.logs.lock().unwrap()),
        });
    }
    seen
}

/// Lets the others do everything that they can do at this moment.
async fn settle() {
    for _ in 0..100 {
        yield_now().await;
    }
}
