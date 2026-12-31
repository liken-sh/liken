use std::time::Duration;

use clock::{MILLISECOND, Time};

/// How long no file may change before all are read again. Somebody who copies ten files
/// makes one new list.
const QUIET: Time = 1_000 * MILLISECOND;

/// A copy that never ends is read anyway after this.
const LONGEST: Time = 10_000 * MILLISECOND;

/// The files change, for as long as somebody copies some.
#[derive(Default)]
pub struct Copying(Option<Span>);

struct Span {
    began: Time,
    until: Time,
}

impl Copying {
    /// A file changed.
    pub fn goes_on(&mut self, now: Time) {
        let began = self.0.as_ref().map_or(now, |span| span.began);
        let until = (now + QUIET).min((began + LONGEST).max(now));
        self.0 = Some(Span { began, until });
    }

    /// Whether it's time to read the files. The next change begins a new copy then.
    pub fn ends(&mut self, now: Time) -> bool {
        self.0.take_if(|span| span.until <= now).is_some()
    }

    /// How long nothing may change until it ends.
    pub fn left(&self, now: Time) -> Option<Duration> {
        let span = self.0.as_ref()?;
        Some(Duration::from_nanos((span.until - now).max(0) as u64))
    }
}

#[cfg(test)]
mod tests;
