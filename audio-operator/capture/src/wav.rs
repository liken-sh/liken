//! The header of a WAV file.

/// The bits of a sample.
const BITS: u16 = 16;

/// The bytes of a sample.
pub const SAMPLE: u32 = 2;

/// A size that a stream can't know before its end. Players read on to the end of the file.
const UNKNOWN: u32 = u32::MAX;

/// The 44 bytes in front of the samples.
pub fn header(rate: u32, channels: u32) -> Vec<u8> {
    let frame = channels * SAMPLE;
    let mut header = Vec::with_capacity(44);
    header.extend_from_slice(b"RIFF");
    header.extend_from_slice(&UNKNOWN.to_le_bytes());
    header.extend_from_slice(b"WAVEfmt ");
    header.extend_from_slice(&16_u32.to_le_bytes());
    // Samples with no compression.
    header.extend_from_slice(&1_u16.to_le_bytes());
    header.extend_from_slice(&(channels as u16).to_le_bytes());
    header.extend_from_slice(&rate.to_le_bytes());
    header.extend_from_slice(&rate.wrapping_mul(frame).to_le_bytes());
    header.extend_from_slice(&(frame as u16).to_le_bytes());
    header.extend_from_slice(&BITS.to_le_bytes());
    header.extend_from_slice(b"data");
    header.extend_from_slice(&UNKNOWN.to_le_bytes());
    header
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_header_has_the_format_and_no_length() {
        let header = header(44_100, 6);
        assert_eq!(header.len(), 44);
        assert_eq!(header[4..8], [0xFF; 4]);
        assert_eq!(header[22..24], [6, 0]);
        assert_eq!(header[24..28], 44_100_u32.to_le_bytes());
        assert_eq!(header[28..32], 529_200_u32.to_le_bytes());
        assert_eq!(header[32..36], [12, 0, 16, 0]);
        assert_eq!(header[40..], [0xFF; 4]);
    }
}
