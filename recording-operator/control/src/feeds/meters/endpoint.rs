//! The address of a mixer.

use std::fmt::{self, Display};
use std::io;
use std::net::IpAddr;

/// The port that a mixer listens on.
const PORT: &str = "10024";

/// The host and the port of a mixer. One IP address can be written in several ways, and has
/// one here.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Endpoint {
    /// An IPv6 address has no brackets.
    pub host: String,
    pub port: String,
}

impl Endpoint {
    /// Reads the address of a Mixer, which can leave out the port. An IPv6 address can have
    /// brackets or not.
    #[must_use]
    pub fn of(address: &str) -> Self {
        let (host, port) = divide(address).unwrap_or_else(|| {
            let host = match address.strip_prefix('[') {
                Some(inner) => inner.strip_suffix(']').unwrap_or(inner),
                None => address,
            };
            (host, "")
        });
        Self {
            host: one_way(host).to_lowercase(),
            port: if port.is_empty() { PORT } else { port }.to_owned(),
        }
    }

    pub(super) fn number(&self) -> io::Result<u16> {
        self.port
            .parse()
            .map_err(|_| io::Error::other(format!("unknown port {}", self.port)))
    }
}

impl Display for Endpoint {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        if self.host.contains(':') {
            write!(f, "[{}]:{}", self.host, self.port)
        } else {
            write!(f, "{}:{}", self.host, self.port)
        }
    }
}

/// Divides `host:port` and `[host]:port`, and returns `None` for any other form.
fn divide(address: &str) -> Option<(&str, &str)> {
    let (before, port) = address.rsplit_once(':')?;
    let host = match before.strip_prefix('[') {
        Some(inner) => inner.strip_suffix(']').filter(|host| !host.contains(']'))?,
        None if before.contains(':') => return None,
        None => before,
    };
    (!host.contains('[') && !(host.contains(']') || port.contains(['[', ']'])))
        .then_some((host, port))
}

/// Writes an IP address in the usual way, with its zone. Any other host stays.
fn one_way(host: &str) -> String {
    let (address, zone) = match host.split_once('%') {
        Some((address, zone)) => (address, Some(zone)),
        None => (host, None),
    };
    match (address.parse(), zone) {
        (Ok(IpAddr::V6(address)), Some(zone)) if !zone.is_empty() => format!("{address}%{zone}"),
        (Ok(address), None) => address.to_string(),
        _ => host.to_owned(),
    }
}
