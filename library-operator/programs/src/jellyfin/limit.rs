//! How long a piece of work with several requests may go on.

use std::time::Duration;

use crate::clock::Clock;
use crate::ending::Ending;

/// The time that one request may take, with the reading of its answer. A Jellyfin that stops
/// answering holds up the bus or the next pass for no longer.
pub const REQUEST: Duration = Duration::from_secs(10);

/// The time that one reading of the whole index may take, over all of its pages. It is many times
/// what a reading needs.
const INDEX: Duration = Duration::from_secs(2 * 60);

/// The end of some work: a time, the end of the program, or whichever comes first.
#[derive(Clone)]
pub struct Limit {
    clock: Clock,
    until: Option<Duration>,
    ending: Option<Ending>,
}

impl Limit {
    /// The work that one message or one webhook causes. It also finishes while the program ends.
    pub fn of_one_event(clock: &Clock) -> Self {
        let until = Some(clock.running() + REQUEST);
        Limit {
            clock: clock.clone(),
            until,
            ending: None,
        }
    }

    /// Work of the program's own, which goes on until the program ends.
    pub fn until_the_end(clock: &Clock, ending: &Ending) -> Self {
        Limit {
            clock: clock.clone(),
            until: None,
            ending: Some(ending.clone()),
        }
    }

    /// The limit of a reading of the index, whoever asked for it. The time of one event is for one
    /// request, and a reading has one for each page.
    pub fn for_the_index(&self) -> Self {
        let until = Some(self.clock.running() + INDEX);
        Limit {
            clock: self.clock.clone(),
            until,
            ending: self.ending.clone(),
        }
    }

    /// Returns how long the next request may take, or why there can't be one.
    pub fn left(&self) -> Result<Duration, String> {
        if let Some(ending) = &self.ending {
            ending.check()?;
        }
        let left = match self.until {
            Some(until) => until.saturating_sub(self.clock.running()),
            None => REQUEST,
        };
        match left.min(REQUEST) {
            Duration::ZERO => Err("the time for it ran out".to_string()),
            left => Ok(left),
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::time::SystemTime;

    #[test]
    fn an_event_has_the_time_of_one_request_in_all() {
        let clock = Clock::by_hand(SystemTime::UNIX_EPOCH);
        let limit = Limit::of_one_event(&clock);
        clock.pass(Duration::from_secs(7));
        assert_eq!(limit.left(), Ok(Duration::from_secs(3)));
        clock.pass(Duration::from_secs(3));
        assert_eq!(limit.left(), Err("the time for it ran out".to_string()));
    }

    #[test]
    fn work_of_the_program_ends_with_it_and_not_before() {
        let clock = Clock::by_hand(SystemTime::UNIX_EPOCH);
        let (ending, end) = Ending::by_hand().unwrap();
        let limit = Limit::until_the_end(&clock, &ending);
        clock.pass(Duration::from_secs(3600));
        assert_eq!(limit.left(), Ok(REQUEST));
        drop(end);
        assert!(limit.left().is_err());
    }

    #[test]
    fn a_reading_of_the_index_has_its_own_time() {
        let clock = Clock::by_hand(SystemTime::UNIX_EPOCH);
        let limit = Limit::of_one_event(&clock);
        clock.pass(Duration::from_secs(7));
        let reading = limit.for_the_index();
        clock.pass(Duration::from_secs(115));
        assert!(limit.left().is_err());
        assert_eq!(reading.left(), Ok(Duration::from_secs(5)));
    }

    #[test]
    fn a_reading_for_the_program_ends_with_it() {
        let clock = Clock::by_hand(SystemTime::UNIX_EPOCH);
        let (ending, end) = Ending::by_hand().unwrap();
        let reading = Limit::until_the_end(&clock, &ending).for_the_index();
        assert!(reading.left().is_ok());
        drop(end);
        assert!(reading.left().is_err());
    }
}
