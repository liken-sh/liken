//! The lines that the program writes about its work.

use std::io::Write;
use std::time::Instant;

/// Takes one line of the log.
pub type Log = Box<dyn Fn(&str) + Send + Sync>;

pub fn to_standard_error() -> Log {
    Box::new(|line| {
        // Nobody is left to tell when this fails.
        let _ = std::io::stderr().write_all(format!("{line}\n").as_bytes());
    })
}

/// How long something took, such as `12ms` or `3.214s`.
pub fn took(since: Instant) -> String {
    match since.elapsed().as_millis() {
        ms @ 0..1000 => format!("{ms}ms"),
        ms => format!("{}s", ms as f64 / 1000.0),
    }
}

/// Runs a function when it's dropped before its work is done. The server
/// drops the future of a request when the client closes the connection, and
/// no other code runs then.
pub struct Abandoned<F: Fn()> {
    say: F,
    done: bool,
}

impl<F: Fn()> Abandoned<F> {
    pub fn new(say: F) -> Self {
        Self { say, done: false }
    }

    pub fn done(mut self) {
        self.done = true;
    }
}

impl<F: Fn()> Drop for Abandoned<F> {
    fn drop(&mut self) {
        if !self.done {
            (self.say)();
        }
    }
}

#[cfg(test)]
mod tests {
    use std::time::Duration;

    use super::*;

    #[test]
    fn a_time_has_milliseconds_until_it_is_a_second() {
        let ago = |ms| Instant::now() - Duration::from_millis(ms);
        assert!(took(ago(12)).ends_with("ms"));
        assert!(took(ago(3214)).starts_with("3.2"));
        assert!(took(ago(3214)).ends_with("s"));
    }
}
