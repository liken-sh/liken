//! The messages of the clock, from the MIDI specification.

pub const TICK: u8 = 0xF8;
pub const START: u8 = 0xFA;
pub const STOP: u8 = 0xFC;

/// The highest number that a Bar Marker can have, and the one that says that
/// the bars go on and nobody knows their number.
const MOST_BARS: i32 = 0x1FFE;
const UNKNOWN: i32 = 0x1FFF;

/// Time Signature (immediate), a Universal Real Time SysEx for all devices.
pub fn time_signature((beats, unit): (u8, u8)) -> [u8; 11] {
    let power = unit.trailing_zeros() as u8;
    // The metronome clicks once in each beat, and a quarter note has 8
    // thirty-seconds.
    [0xF0, 0x7F, 0x7F, 3, 2, 4, beats, power, 96 / unit, 8, 0xF7]
}

/// Bar Marker, with the number of the bar that begins at the next tick. It has
/// 14 bits with the low ones first. The last bar of a count-in has the number 0.
pub fn bar_marker(bar: i32) -> [u8; 8] {
    let number = if bar > MOST_BARS { UNKNOWN } else { bar };
    let low = (number & 0x7F) as u8;
    let high = (number >> 7 & 0x7F) as u8;
    [0xF0, 0x7F, 0x7F, 3, 1, low, high, 0xF7]
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_time_signature_has_the_unit_as_a_power_of_two() {
        assert_eq!(
            time_signature((6, 8)),
            [0xF0, 0x7F, 0x7F, 3, 2, 4, 6, 3, 12, 8, 0xF7]
        );
        assert_eq!(time_signature((3, 4))[6..9], [3, 2, 24]);
    }

    #[test]
    fn a_bar_marker_has_the_low_bits_first() {
        for (bar, bytes) in [
            (0, [0x00, 0x00]),
            (1, [0x01, 0x00]),
            (200, [0x48, 0x01]),
            (8_190, [0x7E, 0x3F]),
            (8_191, [0x7F, 0x3F]),
            (9_000, [0x7F, 0x3F]),
        ] {
            assert_eq!(bar_marker(bar)[5..7], bytes, "{bar}");
        }
    }
}
