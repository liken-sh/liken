//! The broker address in `MEDIA_BUS_ADDRESS`. It is an `mqtts://` URL for a
//! broker that takes TLS, and an `mqtt://` URL for one in plaintext. A value
//! with no scheme, such as `bus.liken-system.svc:1883`, is a plaintext
//! address, so a pod whose operator sets the address in that form still
//! connects.

use std::fmt;

/// The port of a broker that the address names with no port, from the
/// MQTT specification's registration of 1883 and 8883 with IANA.
const MQTT_PORT: u16 = 1883;
const MQTTS_PORT: u16 = 8883;

/// Whether the connection to the broker is in plaintext or in TLS.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Scheme {
    Mqtt,
    Mqtts,
}

/// A broker address. `host` is the name that the client dials and, for
/// `mqtts://`, the name that the broker's certificate must have. An IPv6
/// host has no brackets here.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Address {
    pub scheme: Scheme,
    pub host: String,
    pub port: u16,
}

/// A bus address that the client cannot dial. The client then opens no
/// connection, so the screen runs with no bus.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct AddressError {
    address: String,
    problem: Problem,
}

#[derive(Debug, Clone, PartialEq, Eq)]
enum Problem {
    Scheme(String),
    NoHost,
    Port(String),
    Path,
    Query,
    Fragment,
    User,
    UnclosedBracket,
    AfterBracket(String),
    UnbracketedIpv6,
}

impl fmt::Display for AddressError {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        write!(f, "the bus address {:?} ", self.address)?;
        match &self.problem {
            Problem::Scheme(scheme) => write!(
                f,
                "has the scheme {scheme:?}, and a bus address is an mqtt:// or mqtts:// URL"
            ),
            Problem::NoHost => write!(f, "has no host"),
            Problem::Port(port) => write!(
                f,
                "has the port {port:?}, which is not a number from 1 to 65535"
            ),
            Problem::Path => write!(
                f,
                "has a path, and a bus address has only a scheme, a host, and a port"
            ),
            Problem::Query => write!(
                f,
                "has a query after ?, and a bus address has only a scheme, a host, and a port"
            ),
            Problem::Fragment => write!(
                f,
                "has a fragment after #, and a bus address has only a scheme, a host, and a port"
            ),
            Problem::User => write!(
                f,
                "names a user, and the screen sends no user name or password to a broker"
            ),
            Problem::UnclosedBracket => {
                write!(f, "opens an IPv6 address with [ and does not close it")
            }
            Problem::AfterBracket(text) => write!(
                f,
                "has {text:?} after the IPv6 address, where only a colon and a port can follow"
            ),
            Problem::UnbracketedIpv6 => write!(
                f,
                "has an IPv6 address with no brackets, and a URL puts it in brackets, as in mqtts://[fd00::1]:8883"
            ),
        }
    }
}

impl std::error::Error for AddressError {}

impl Address {
    /// Reads a bus address. Spaces around the value are ignored, and the
    /// scheme is read in any case, as RFC 3986 section 3.1 requires. A host
    /// name or an IPv6 address cannot contain `?` or `#`, so the address
    /// is refused when it has either, before the host and port are read.
    pub fn parse(address: &str) -> Result<Self, AddressError> {
        let text = address.trim();
        let fail = |problem| AddressError {
            address: address.to_string(),
            problem,
        };
        if text.contains('?') {
            return Err(fail(Problem::Query));
        }
        if text.contains('#') {
            return Err(fail(Problem::Fragment));
        }
        let Some((scheme, rest)) = text.split_once("://") else {
            return legacy(text).map_err(fail);
        };
        let scheme = match scheme.to_ascii_lowercase().as_str() {
            "mqtt" => Scheme::Mqtt,
            "mqtts" => Scheme::Mqtts,
            _ => return Err(fail(Problem::Scheme(scheme.to_string()))),
        };
        let (authority, path) = rest.split_once('/').unwrap_or((rest, ""));
        if !path.is_empty() {
            return Err(fail(Problem::Path));
        }
        if authority.contains('@') {
            return Err(fail(Problem::User));
        }
        let default_port = match scheme {
            Scheme::Mqtt => MQTT_PORT,
            Scheme::Mqtts => MQTTS_PORT,
        };
        let (host, port) = if authority.starts_with('[') {
            bracketed(authority, default_port)
        } else if authority.matches(':').count() > 1 {
            Err(Problem::UnbracketedIpv6)
        } else {
            host_and_port(authority, default_port)
        }
        .map_err(fail)?;
        Ok(Self { scheme, host, port })
    }
}

/// A value with no scheme, as `host`, `host:port`, or `[ipv6]:port`. An
/// IPv6 address with no brackets is the whole host, with the default port,
/// because its last colon cannot be told apart from a port.
fn legacy(text: &str) -> Result<Address, Problem> {
    let (host, port) = if text.starts_with('[') {
        bracketed(text, MQTT_PORT)?
    } else if text.matches(':').count() > 1 {
        (text.to_string(), MQTT_PORT)
    } else {
        host_and_port(text, MQTT_PORT)?
    };
    Ok(Address {
        scheme: Scheme::Mqtt,
        host,
        port,
    })
}

/// An IPv6 address in brackets, with an optional `:port` after them.
fn bracketed(text: &str, default_port: u16) -> Result<(String, u16), Problem> {
    let rest = &text[1..];
    let (host, after) = rest.split_once(']').ok_or(Problem::UnclosedBracket)?;
    if host.is_empty() {
        return Err(Problem::NoHost);
    }
    let port = match after {
        "" => default_port,
        after => match after.strip_prefix(':') {
            Some(port) => port_number(port)?,
            None => return Err(Problem::AfterBracket(after.to_string())),
        },
    };
    Ok((host.to_string(), port))
}

fn host_and_port(text: &str, default_port: u16) -> Result<(String, u16), Problem> {
    let (host, port) = match text.split_once(':') {
        Some((host, port)) => (host, port_number(port)?),
        None => (text, default_port),
    };
    if host.is_empty() {
        return Err(Problem::NoHost);
    }
    Ok((host.to_string(), port))
}

fn port_number(text: &str) -> Result<u16, Problem> {
    match text.parse::<u16>() {
        Ok(port) if port > 0 => Ok(port),
        _ => Err(Problem::Port(text.to_string())),
    }
}

#[cfg(test)]
mod tests;
