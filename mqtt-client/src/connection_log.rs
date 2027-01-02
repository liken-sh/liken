//! Chooses the lines that the client logs about its connection to the
//! broker. `rumqttc` reports each failed attempt, and a broker that is down
//! fails every attempt for the same reason, so a line for each one fills the
//! pod's log and hides the line that says when the client came back. The Go
//! clients of the bus in `library-operator` follow the same rule, which its
//! manual's page on the bus describes.

/// The state that decides whether an event of the connection gets a line.
/// `failing` is the reason of the last failure that got a line, and it is
/// `None` while a session is open and before the first failure.
#[derive(Debug, Default)]
pub(crate) struct ConnectionLog {
    session_open: bool,
    failing: Option<String>,
}

impl ConnectionLog {
    /// Returns the line for a failed attempt or an ended session, or `None`
    /// for an attempt that failed for the reason that the last line gave.
    pub(crate) fn failed(&mut self, reason: &str) -> Option<String> {
        if std::mem::take(&mut self.session_open) {
            self.failing = Some(reason.to_string());
            return Some(format!(
                "the connection to the broker ended, and the client connects again: {reason}"
            ));
        }
        if self.failing.as_deref() == Some(reason) {
            return None;
        }
        self.failing = Some(reason.to_string());
        Some(format!(
            "the client cannot connect to the broker, and tries again: {reason}"
        ))
    }

    /// Returns the line for a CONNACK that follows a line about a failure,
    /// and `None` for a first connect.
    pub(crate) fn connected(&mut self) -> Option<String> {
        self.session_open = true;
        self.failing
            .take()
            .map(|_| "the client connected to the broker again".to_string())
    }
}

#[cfg(test)]
mod tests;
