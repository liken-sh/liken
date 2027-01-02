//! What a program says about its connection before it opens one.

use std::time::Duration;

use crate::address::{Address, AddressError};
use crate::backoff::Backoff;
use crate::log::Log;
use crate::tls::Files;

/// How many records wait for the broker before [`crate::Client::record`]
/// waits too.
const RECORD_LIMIT: usize = 1024;

/// The settings of one connection. Pass them to [`crate::open`].
#[derive(Debug)]
pub struct Options {
    pub(crate) address: Address,
    pub(crate) client_id: String,
    pub(crate) will: Option<(String, Vec<u8>)>,
    pub(crate) filters: Vec<String>,
    pub(crate) log: Log,
    pub(crate) record_limit: usize,
    pub(crate) backoff: Backoff,
    pub(crate) gives_up: bool,
    pub(crate) files: Files,
}

impl Options {
    /// `address` is the `mqtt://` or `mqtts://` URL of the broker. Build
    /// `client_id` with [`client_id`], because a broker closes the older
    /// connection when two connections use one identifier.
    pub fn new(address: &str, client_id: impl Into<String>) -> Result<Self, AddressError> {
        Ok(Self {
            address: Address::parse(address)?,
            client_id: client_id.into(),
            will: None,
            filters: Vec::new(),
            log: Log::default(),
            record_limit: RECORD_LIMIT,
            backoff: Backoff::default(),
            gives_up: false,
            files: Files::mounted(),
        })
    }

    /// The MQTT Last Will. The broker publishes it, retained, when the
    /// connection ends without [`crate::Client::close`], so the availability
    /// of a pod that was killed reads offline.
    pub fn will(mut self, topic: impl Into<String>, payload: impl Into<Vec<u8>>) -> Self {
        self.will = Some((topic.into(), payload.into()));
        self
    }

    /// The filters that each session subscribes to, at QoS 0. A filter that
    /// MQTT does not allow is logged and left out.
    pub fn subscribe(mut self, filters: impl IntoIterator<Item = impl Into<String>>) -> Self {
        self.filters.extend(filters.into_iter().map(Into::into));
        self
    }

    /// Where the client writes its lines. They have no prefix, so add the
    /// program's own. The default writes them to stderr.
    pub fn log(mut self, line: impl Fn(&str) + Send + Sync + 'static) -> Self {
        self.log = Log::new(line);
        self
    }

    /// How many records wait for the broker before [`crate::Client::record`]
    /// waits too.
    pub fn record_limit(mut self, records: usize) -> Self {
        self.record_limit = records;
        self
    }

    /// How long the client waits before it dials again: `shortest` after the
    /// end of a session, doubled with each failure up to `longest`.
    pub fn backoff(mut self, shortest: Duration, longest: Duration) -> Self {
        self.backoff = Backoff { shortest, longest };
        self
    }

    /// For a program that ends its work at the first failure. The first
    /// attempt to connect is short otherwise, because a second one follows.
    /// Here it has the 10 seconds of a later attempt, for a broker that is
    /// slow to answer.
    pub fn gives_up(mut self) -> Self {
        self.gives_up = true;
        self
    }

    /// Where the client reads its certificate and the broker's CA. The
    /// default is where the operators mount them in a pod.
    pub fn tls_files(mut self, files: Files) -> Self {
        self.files = files;
        self
    }
}

/// Builds the MQTT client identifier of a pod: its role, its namespace, and
/// the name of the object that it serves, joined with slashes, as in
/// `remote/den/tv-left`. One broker serves every namespace, and a name is
/// unique only in its namespace, so the identifier contains both. No
/// Kubernetes name contains a slash, so the parts cannot run together, as
/// `den-tv` and `left` would with a hyphen. Every client of the bus uses
/// this form, the ones in Go too.
pub fn client_id(role: &str, namespace: &str, name: &str) -> String {
    format!("{role}/{}/{}", namespace.trim(), name.trim())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_client_identifier_keeps_the_namespace_and_the_name_apart() {
        assert_eq!(client_id("idle", "den", "tv-left\n"), "idle/den/tv-left");
        assert_eq!(client_id("idle", "den-tv", "left"), "idle/den-tv/left");
    }

    #[test]
    fn an_address_with_no_scheme_gives_no_options() {
        assert!(Options::new("broker:1883", "idle/den/tv").is_err());
    }
}
