//! The MIDI ports that a listener reads, and the names that their requests have in its claim.

use std::collections::BTreeSet;

use recording::InstrumentStatus;
use sha2::{Digest, Sha256};

use super::PLAYED_FROM;

/// How long the part of a request before its number can be.
const LONGEST_REQUEST: usize = 50;

/// What selects the device of a port.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct Device {
    pub class: String,
    pub selector: String,
}

/// A port that the listener reads. Two instruments that are played from one keyboard share it.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct HeardPort {
    /// The name that the listener has for it.
    pub request: String,
    pub device: Device,
    /// The machine that has the device. It's empty while there is none.
    pub node: String,
    /// The instruments that it plays, each with the name that the instrument has for the port.
    pub plays: Vec<(String, String)>,
}

/// Returns the ports whose notes play the instruments of a Studio. The names of the requests
/// don't depend on which ports are there.
pub fn heard_ports(instruments: &[InstrumentStatus]) -> Vec<HeardPort> {
    let mut names = RequestNames::default();
    let mut ports: Vec<HeardPort> = Vec::new();
    for instrument in instruments {
        for port in instrument
            .ports
            .iter()
            .filter(|port| port.role == PLAYED_FROM)
        {
            let device = Device {
                class: port.class.clone(),
                selector: port.selector.clone(),
            };
            let at = ports.iter().position(|known| known.device == device);
            let at = at.unwrap_or_else(|| {
                ports.push(HeardPort {
                    request: names.next(&port.name),
                    device,
                    node: if port.midi_port.is_empty() {
                        String::new()
                    } else {
                        port.node.clone()
                    },
                    plays: Vec::new(),
                });
                ports.len() - 1
            });
            let plays = (instrument.name.clone(), port.name.clone());
            ports[at].plays.push(plays);
        }
    }
    ports
}

/// The names of the requests in one claim.
#[derive(Debug, Default)]
pub struct RequestNames(BTreeSet<String>);

impl RequestNames {
    /// Returns a DNS label for a port, and adds a number when an earlier port has it. No two
    /// names differ only in their hyphens and capitals, because the environment variable of a
    /// device has neither.
    ///
    /// No name ends with a hyphen and a number. `midi-operator`'s driver also sets
    /// `MIDI_DEVICE_KEYS_1` for the first device of the request `keys`, and the request
    /// `keys-1` would have the same variable. So the port keys-1 gets the request `keys1`.
    pub fn next(&mut self, port: &str) -> String {
        let port = port.to_lowercase();
        let words =
            port.split(|letter: char| !letter.is_ascii_lowercase() && !letter.is_ascii_digit());
        let words: Vec<_> = words.filter(|word| !word.is_empty()).collect();
        let name = if words.is_empty() {
            "port".into()
        } else {
            words.join("-")
        };
        let wanted = join_last_numbers(&shorten(&name, LONGEST_REQUEST));
        let mut name = wanted.clone();
        for count in 2.. {
            if self.0.insert(name.clone()) {
                break;
            }
            name = format!("{wanted}{count}");
        }
        name
    }
}

/// Takes the hyphens before the numbers at the end of a name out.
fn join_last_numbers(name: &str) -> String {
    let mut words: Vec<_> = name.split('-').collect();
    let mut numbers = Vec::new();
    while words.len() > 1 {
        let Some(last) = words.pop_if(|word| is_number(word)) else {
            break;
        };
        numbers.push(last);
    }
    numbers.reverse();
    words.join("-") + &numbers.concat()
}

fn is_number(word: &str) -> bool {
    !word.is_empty() && word.bytes().all(|letter| letter.is_ascii_digit())
}

/// Cuts a name that is too long for Kubernetes, and puts a part of its hash at the end.
fn shorten(name: &str, limit: usize) -> String {
    use std::fmt::Write;

    if name.len() <= limit {
        return name.into();
    }
    let mut hash = String::from("-");
    for byte in Sha256::digest(name).iter().take(4) {
        // Writing into a text can't fail.
        let _ = write!(hash, "{byte:02x}");
    }
    let start = name.get(..limit - hash.len()).unwrap_or_default();
    start.trim_end_matches(['.', '-']).to_owned() + &hash
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn each_port_has_a_request_of_its_own() {
        let long = "k".repeat(80);
        let mut names = RequestNames::default();
        for (port, want) in [
            ("keys", "keys"),
            ("keys", "keys2"),
            ("Keys", "keys3"),
            ("keys-2", "keys22"),
            ("Grand Piano (left)", "grand-piano-left"),
            ("", "port"),
        ] {
            assert_eq!(names.next(port), want);
        }
        assert!(names.next(&long).len() <= LONGEST_REQUEST);
    }

    #[test]
    fn no_request_has_the_variable_of_another() {
        for ports in [
            &["keys-1", "keys"][..],
            &["keys", "keys-1"],
            &["keys", "keys", "keys-2"],
            &["keys-1-2", "keys-1", "keys 1"],
            &["1", "2"],
            &["-1", "keys-1-"],
        ] {
            let mut names = RequestNames::default();
            let mut seen = BTreeSet::new();
            for port in ports {
                let name = names.next(port);
                let last = name.rsplit_once('-').map_or("", |(_, last)| last);
                let is_number = last.parse::<u64>().is_ok();
                assert!(!is_number, "{ports:?} gives {name}");
                assert!(
                    seen.insert(name.replace('-', "_")),
                    "{ports:?} gives {name}"
                );
            }
        }
    }
}
