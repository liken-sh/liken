//! The time of a program, and its pauses.

use std::sync::{Arc, Mutex, PoisonError};
use std::time::{Duration, Instant, SystemTime};

use crate::ending::{Ended, Ending};

/// Where a program has the time from. A test moves its own clock, and waits for nothing.
#[derive(Clone)]
pub struct Clock(Source);

#[derive(Clone)]
enum Source {
    Machine(Instant),
    Hand(Arc<Mutex<Hand>>),
}

struct Hand {
    began: SystemTime,
    passed: Duration,
    waited: Vec<Duration>,
}

impl Clock {
    pub fn of_the_machine() -> Self {
        Clock(Source::Machine(Instant::now()))
    }

    /// A clock that stands still until something waits on it, or a test calls `pass`.
    pub fn by_hand(now: SystemTime) -> Self {
        Clock(Source::Hand(Arc::new(Mutex::new(Hand {
            began: now,
            passed: Duration::ZERO,
            waited: Vec::new(),
        }))))
    }

    /// The time of day.
    pub fn now(&self) -> SystemTime {
        match &self.0 {
            Source::Machine(_) => SystemTime::now(),
            Source::Hand(hand) => {
                let hand = held(hand);
                hand.began + hand.passed
            }
        }
    }

    /// How long the program runs. It never goes back, so a measurement takes the difference of two.
    pub fn running(&self) -> Duration {
        match &self.0 {
            Source::Machine(began) => began.elapsed(),
            Source::Hand(hand) => held(hand).passed,
        }
    }

    /// Waits for the time to pass, and returns an error when the end comes first.
    pub fn wait(&self, ending: &Ending, time: Duration) -> Result<(), Ended> {
        match &self.0 {
            Source::Machine(_) => ending.wait(time),
            Source::Hand(hand) => {
                ending.check()?;
                let mut hand = held(hand);
                hand.passed += time;
                hand.waited.push(time);
                Ok(())
            }
        }
    }

    /// Moves a clock of a test. That of the machine goes on by itself.
    pub fn pass(&self, time: Duration) {
        if let Source::Hand(hand) = &self.0 {
            held(hand).passed += time;
        }
    }

    /// Takes the waits of a test's clock, in their order.
    pub fn waited(&self) -> Vec<Duration> {
        match &self.0 {
            Source::Machine(_) => Vec::new(),
            Source::Hand(hand) => std::mem::take(&mut held(hand).waited),
        }
    }
}

fn held(hand: &Mutex<Hand>) -> std::sync::MutexGuard<'_, Hand> {
    hand.lock().unwrap_or_else(PoisonError::into_inner)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_clock_by_hand_moves_with_its_waits() {
        let (ending, end) = Ending::by_hand().unwrap();
        let began = SystemTime::UNIX_EPOCH + Duration::from_secs(1_000);
        let clock = Clock::by_hand(began);
        clock.pass(Duration::from_secs(5));
        clock.wait(&ending, Duration::from_secs(10)).unwrap();
        assert_eq!(clock.now(), began + Duration::from_secs(15));
        assert_eq!(clock.running(), Duration::from_secs(15));
        assert_eq!(clock.waited(), [Duration::from_secs(10)]);
        drop(end);
        assert_eq!(clock.wait(&ending, Duration::from_secs(10)), Err(Ended));
        assert!(clock.waited().is_empty());
    }

    #[test]
    fn the_clock_of_the_machine_goes_on() {
        let (ending, _end) = Ending::by_hand().unwrap();
        let clock = Clock::of_the_machine();
        let before = clock.running();
        clock.wait(&ending, Duration::from_millis(1)).unwrap();
        clock.pass(Duration::from_secs(1_000));
        assert!(clock.running() >= before + Duration::from_millis(1));
        assert!(clock.running() < Duration::from_secs(900));
        assert!(clock.now() > SystemTime::UNIX_EPOCH + Duration::from_secs(1_700_000_000));
        assert!(clock.waited().is_empty());
    }
}
