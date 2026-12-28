//! The conversion from PipeWire's 32-bit floats to 24-bit samples.

/// The size of one sample in a WAV file, in bytes.
pub const SAMPLE_BYTES: u64 = 3;

/// PipeWire divides a 24-bit sample by 2^23 to make a float, so
/// multiplying by the same number gives back the sample. A scale of
/// 2^23 - 1, which some converters use so that 1.0 fits, would change
/// most samples by one step.
const SCALE: f32 = 8_388_608.0;

/// Converts one sample. A float outside the range of 24 bits becomes the
/// nearest value in the range, and NaN becomes zero.
pub fn to_24_bit(sample: f32) -> i32 {
    // An f32 has a 24-bit significand, so it holds both limits exactly.
    (sample * SCALE)
        .round_ties_even()
        .clamp(-SCALE, SCALE - 1.0) as i32
}

/// Replaces the contents of `bytes` with the samples as little-endian
/// 24-bit integers, the form of a WAV file's data.
pub fn encode(samples: &[f32], bytes: &mut Vec<u8>) {
    bytes.clear();
    for sample in samples {
        bytes.extend_from_slice(&to_24_bit(*sample).to_le_bytes()[..3]);
    }
}

/// How PipeWire makes a float from a 24-bit sample: S24_TO_F32 in
/// spa/plugins/audioconvert/fmt-ops.h.
pub fn from_24_bit(sample: i32) -> f32 {
    sample as f32 * (1.0 / SCALE)
}

/// Reads one sample of a WAV file's data.
pub fn decode([low, middle, high]: [u8; 3]) -> f32 {
    from_24_bit(i32::from_le_bytes([0, low, middle, high]) >> 8)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn every_24_bit_value_survives_the_round_trip() {
        let changed = (-8_388_608..=8_388_607).find(|s| to_24_bit(from_24_bit(*s)) != *s);
        assert_eq!(changed, None);
    }

    #[test]
    fn a_value_out_of_range_becomes_the_nearest_limit() {
        let converted = [
            1.0,
            1.5,
            -1.0,
            -1.5,
            f32::INFINITY,
            f32::NEG_INFINITY,
            f32::NAN,
        ]
        .map(to_24_bit);
        assert_eq!(
            converted,
            [
                8_388_607, 8_388_607, -8_388_608, -8_388_608, 8_388_607, -8_388_608, 0
            ]
        );
    }

    #[test]
    fn samples_are_written_as_little_endian_24_bit_integers() {
        let mut bytes = vec![9; 4];
        encode(&[from_24_bit(0x01_2345), from_24_bit(-2)], &mut bytes);
        assert_eq!(bytes, [0x45, 0x23, 0x01, 0xfe, 0xff, 0xff]);
        let samples = bytes.as_chunks::<3>().0.iter().map(|b| decode(*b));
        assert!(samples.eq([from_24_bit(0x01_2345), from_24_bit(-2)]));
    }
}
