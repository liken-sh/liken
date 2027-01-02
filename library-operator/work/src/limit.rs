//! How long a piece of work may take.

use std::fmt;
use std::io::{self, Read};
use std::os::fd::AsFd;
use std::time::{Duration, Instant};

use container::ending::Ending;

/// Ends a piece of work when the container is told to stop, or when its time is over. Each wait
/// of the work is a wait of the limit, and a long computation asks `check` between its steps.
#[derive(Clone)]
pub struct Limit {
    ending: Ending,
    until: Option<(Instant, Duration)>,
}

/// Why a limit ended the work.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Cut {
    Stopped,
    TookTooLong(Duration),
}

impl fmt::Display for Cut {
    fn fmt(&self, text: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            Cut::Stopped => text.write_str("the container was told to stop"),
            Cut::TookTooLong(time) => {
                write!(text, "it took longer than {}", crate::job::length(*time))
            }
        }
    }
}

impl std::error::Error for Cut {}

impl Limit {
    /// Only the end of the container ends the work.
    pub fn until_the_end(ending: &Ending) -> Self {
        Limit {
            ending: ending.clone(),
            until: None,
        }
    }

    pub fn of(ending: &Ending, time: Duration) -> Self {
        Limit {
            ending: ending.clone(),
            until: Some((Instant::now() + time, time)),
        }
    }

    pub fn check(&self) -> Result<(), Cut> {
        self.ending.check().map_err(|_| Cut::Stopped)?;
        match self.until {
            Some((until, time)) if Instant::now() >= until => Err(Cut::TookTooLong(time)),
            _ => Ok(()),
        }
    }

    /// Waits until there is something to read in a file.
    pub fn ready(&self, file: &impl AsFd) -> Result<(), Cut> {
        let left = self
            .until
            .map(|(until, _)| until.saturating_duration_since(Instant::now()));
        match self.ending.wait_for(&[file.as_fd()], left) {
            Err(_) => Err(Cut::Stopped),
            Ok(true) => Ok(()),
            Ok(false) => Err(Cut::TookTooLong(
                self.until.map(|(_, time)| time).unwrap_or_default(),
            )),
        }
    }

    /// Fills the buffer, and returns false when the input ends before that.
    pub fn fill(&self, input: &mut (impl Read + AsFd), buffer: &mut [u8]) -> io::Result<bool> {
        let mut filled = 0;
        while filled < buffer.len() {
            self.ready(input).map_err(io::Error::other)?;
            match input.read(&mut buffer[filled..]) {
                Ok(0) => return Ok(false),
                Ok(read) => filled += read,
                Err(error) if error.kind() == io::ErrorKind::Interrupted => {}
                Err(error) => return Err(error),
            }
        }
        Ok(true)
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::io::Write;

    #[test]
    fn work_goes_on_until_the_container_is_told_to_stop() {
        let (ending, end_now) = Ending::by_hand().unwrap();
        let limit = Limit::until_the_end(&ending);
        assert_eq!(limit.check(), Ok(()));

        drop(end_now);

        assert_eq!(limit.check(), Err(Cut::Stopped));
    }

    #[test]
    fn work_ends_when_its_time_is_over() {
        let (ending, _end_now) = Ending::by_hand().unwrap();
        let limit = Limit::of(&ending, Duration::ZERO);

        let cut = limit.check().unwrap_err();

        assert_eq!(cut, Cut::TookTooLong(Duration::ZERO));
        assert_eq!(cut.to_string(), "it took longer than 0s");
    }

    #[test]
    fn a_read_takes_a_whole_buffer_and_says_when_the_input_ends() {
        let (ending, _end_now) = Ending::by_hand().unwrap();
        let limit = Limit::until_the_end(&ending);
        let (mut input, mut output) = io::pipe().unwrap();
        output.write_all(b"abcde").unwrap();
        drop(output);
        let mut buffer = [0; 3];

        assert!(limit.fill(&mut input, &mut buffer).unwrap());
        assert_eq!(&buffer, b"abc");
        assert!(!limit.fill(&mut input, &mut buffer).unwrap());
    }

    #[test]
    fn a_read_of_an_input_that_says_nothing_ends_with_the_limit() {
        let (ending, end_now) = Ending::by_hand().unwrap();
        let (mut input, _output) = io::pipe().unwrap();
        let mut buffer = [0; 3];

        let late = Limit::of(&ending, Duration::ZERO).fill(&mut input, &mut buffer);
        assert!(late.unwrap_err().to_string().contains("longer"));
        drop(end_now);
        let stopped = Limit::until_the_end(&ending).fill(&mut input, &mut buffer);
        assert!(stopped.unwrap_err().to_string().contains("told to stop"));
    }
}
