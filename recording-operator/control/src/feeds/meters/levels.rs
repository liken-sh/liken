//! The packets of the levels. A packet is one message of Open Sound Control 1.0: an
//! address, a text with the types, and the arguments. Each text ends with a zero byte and
//! is padded with zeros to a multiple of four bytes.
//! <https://opensoundcontrol.stanford.edu/spec-1_0.html>
//!
//! A message with an argument is also how a person changes a setting of this mixer. So the
//! one request is a constant, and nothing here can write another one.

/// How many levels a packet has. Behringer's document lists them as 16 mono inputs, 5
/// stereo effect returns and Aux, 6 buses, 4 effect sends, the main mix, and the monitor.
/// All but the last two are before the fader.
pub const BANK_SIZE: usize = 40;

/// Asks for the bank for the next 10 seconds. The mixer then sends it about 20 times a
/// second, with the name of the bank as the address.
pub(super) const REQUEST: [u8; 24] = *b"/meters\0,s\0\0/meters/1\0\0\0";

/// Where the parts of a packet are, and what they are: the address, one argument of bytes,
/// how many those are, and in them how many levels there are. Between them is padding, whose
/// bytes don't matter.
const HEAD: [(usize, &[u8]); 4] = [
    (0, b"/meters/1\0"),
    (12, b",b\0"),
    (16, &[0, 0, 0, 84]),
    (20, &[40, 0, 0, 0]),
];
const HEAD_SIZE: usize = 24;

/// The levels of the bank in dBFS.
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Levels(pub [f64; BANK_SIZE]);

impl Levels {
    /// Returns the levels of a packet, and `None` for a packet that isn't the bank. Each level
    /// has steps of 1/256 dB. Unlike every other number of the protocol, these are
    /// little-endian.
    #[must_use]
    pub fn read(packet: &[u8]) -> Option<Self> {
        let (head, bank) = packet.split_at_checked(HEAD_SIZE)?;
        if !HEAD.iter().all(|(at, part)| head[*at..].starts_with(part)) {
            return None;
        }
        let bank = bank.get(..2 * BANK_SIZE)?.as_chunks::<2>().0;
        let mut levels = [0.0; BANK_SIZE];
        for (level, bytes) in levels.iter_mut().zip(bank) {
            *level = f64::from(i16::from_le_bytes(*bytes)) / 256.0;
        }
        Some(Self(levels))
    }
}

/// Returns the place in the bank of a signal of a Studio's capture, such as `Ch07`, `AuxL`,
/// or `Bus1`, and `None` for a signal that has no level. The levels of the monitor come
/// last, and no USB channel carries it.
#[must_use]
pub fn place(signal: &str) -> Option<usize> {
    let numbered = |prefix: &str, width: usize, most: usize| {
        let digits = signal.strip_prefix(prefix)?;
        let number: usize = digits.parse().ok()?;
        let is_whole = digits.len() == width && digits.bytes().all(|byte| byte.is_ascii_digit());
        (is_whole && (1..=most).contains(&number)).then(|| number - 1)
    };
    match signal {
        "AuxL" => return Some(16),
        "AuxR" => return Some(17),
        "L" => return Some(36),
        "R" => return Some(37),
        _ => {}
    }
    if let Some(effect) = signal.strip_prefix("Fx") {
        return match effect.as_bytes() {
            [number @ b'1'..=b'4', side @ (b'L' | b'R')] => {
                Some(18 + 2 * usize::from(number - b'1') + usize::from(*side == b'R'))
            }
            _ => None,
        };
    }
    numbered("Ch", 2, 16)
        .or_else(|| numbered("Bus", 1, 6).map(|at| 26 + at))
        .or_else(|| numbered("Send", 1, 4).map(|at| 32 + at))
}
