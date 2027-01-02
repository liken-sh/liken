//! Where the client writes its lines. Each program gives its own prefix, so
//! a line in a pod's log names the program and not this crate.

use std::sync::Arc;

#[derive(Clone)]
pub(crate) struct Log(Arc<dyn Fn(&str) + Send + Sync>);

impl Log {
    pub(crate) fn new(line: impl Fn(&str) + Send + Sync + 'static) -> Self {
        Self(Arc::new(line))
    }

    pub(crate) fn line(&self, line: &str) {
        (self.0)(line);
    }
}

impl Default for Log {
    fn default() -> Self {
        Self::new(|line| eprintln!("mqtt-client: {line}"))
    }
}

/// The TLS types that have a log must be `Debug`, and a function is not.
impl std::fmt::Debug for Log {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.write_str("Log")
    }
}
