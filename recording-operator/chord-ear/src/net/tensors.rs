//! The arrays of a safetensors file: 8 bytes with the length of a header, the header in JSON, and
//! the numbers. The file comes from outside, so nothing in it is trusted.

use std::collections::HashMap;

use serde::Deserialize;
use serde_json::Value;

/// The header can't be larger than this.
const MOST_HEADER: usize = 256 << 10;

/// The largest weight that counts as one. A net that learned well has weights around 1, and the
/// arithmetic has to stay far from the end of `f32`.
const LARGEST: f32 = 1000.0;

// The types of numbers that the net can have. A half has 11 bits of precision, enough for a net,
// and makes a file half as large.
const HALF: &str = "F16";
const SINGLE: &str = "F32";

pub(crate) struct Tensors<'a> {
    header: HashMap<String, Value>,
    data: &'a [u8],
}

#[derive(Default, Deserialize)]
#[serde(default)]
struct About {
    #[serde(rename = "dtype")]
    kind: String,
    shape: Vec<i64>,
    #[serde(rename = "data_offsets")]
    offsets: [i64; 2],
}

impl<'a> Tensors<'a> {
    pub fn open(body: &'a [u8]) -> Result<Self, String> {
        let Some((length, rest)) = body.split_first_chunk() else {
            return Err("too short for a safetensors file".into());
        };
        let length = u64::from_le_bytes(*length);
        let header = usize::try_from(length)
            .ok()
            .filter(|&length| length <= MOST_HEADER);
        let Some((header, data)) = header.and_then(|length| rest.split_at_checked(length)) else {
            return Err(format!(
                "the header has {length} bytes, more than the file or than {MOST_HEADER}"
            ));
        };
        let header = serde_json::from_slice(header).map_err(|err| format!("the header: {err}"))?;
        Ok(Self { header, data })
    }

    /// Returns the numbers of one tensor. Its shape can't be other than the one asked for.
    pub fn array(&self, name: &str, shape: &[usize]) -> Result<Vec<f32>, String> {
        let about = self.about(name)?;
        if !about
            .shape
            .iter()
            .copied()
            .eq(shape.iter().map(|&size| size as i64))
        {
            return Err(format!(
                "{name} has the shape {}, want {}",
                listed(&about.shape),
                listed(shape)
            ));
        }
        let wide = if about.kind == HALF { 2 } else { 4 };
        let want = wide * shape.iter().product::<usize>();
        let [from, to] = about.offsets;
        let place = usize::try_from(from).ok().zip(usize::try_from(to).ok());
        let Some(bytes) = place
            .and_then(|(from, to)| self.data.get(from..to))
            .filter(|bytes| bytes.len() == want)
        else {
            let has = self.data.len();
            return Err(format!(
                "{name} has the offsets {from} to {to}, want {want} bytes of the file's {has}"
            ));
        };
        let number = |bytes: &[u8]| match *bytes {
            [a, b] => of_half(u16::from_le_bytes([a, b])),
            [a, b, c, d] => f32::from_le_bytes([a, b, c, d]),
            _ => f32::NAN,
        };
        let numbers: Vec<f32> = bytes.chunks_exact(wide).map(number).collect();
        // This also finds what isn't a number.
        match numbers
            .iter()
            .position(|value| !(-LARGEST..=LARGEST).contains(value))
        {
            Some(at) => Err(format!(
                "{name} has the number {} at {at}, want one between -{LARGEST} and {LARGEST}",
                numbers[at]
            )),
            None => Ok(numbers),
        }
    }

    /// Returns the length of a tensor with one dimension, from 1 to `most`.
    pub fn size(&self, name: &str, most: usize) -> Result<usize, String> {
        let about = self.about(name)?;
        match about.shape[..] {
            [size] if size >= 1 && size <= most as i64 => Ok(size as usize),
            _ => Err(format!(
                "{name} has the shape {}, want one size from 1 to {most}",
                listed(&about.shape)
            )),
        }
    }

    fn about(&self, name: &str) -> Result<About, String> {
        let raw = self
            .header
            .get(name)
            .ok_or_else(|| format!("{name} is missing"))?;
        let about = About::deserialize(raw).map_err(|err| format!("{name}: {err}"))?;
        if about.kind != SINGLE && about.kind != HALF {
            let kind: String = about.kind.chars().take(20).collect();
            return Err(format!(
                "{name} has numbers of the type {kind:?}, want {SINGLE} or {HALF}"
            ));
        }
        if about.shape.len() > 4 {
            return Err(format!(
                "{name} has {} dimensions, want at most 4",
                about.shape.len()
            ));
        }
        Ok(about)
    }
}

/// Writes a shape as `[80 3 3]`.
fn listed(shape: &[impl ToString]) -> String {
    format!(
        "[{}]",
        shape
            .iter()
            .map(ToString::to_string)
            .collect::<Vec<_>>()
            .join(" ")
    )
}

fn of_half(bits: u16) -> f32 {
    let bits = u32::from(bits);
    let (sign, exponent, rest) = (bits >> 15 << 31, bits >> 10 & 31, bits & 1023);
    f32::from_bits(match exponent {
        // Too small for a leading 1.
        0 => sign | (rest as f32 / (1 << 24) as f32).to_bits(),
        // Infinite, or no number.
        31 => sign | 255 << 23 | rest << 13,
        _ => sign | (exponent + 127 - 15) << 23 | rest << 13,
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_half_has_the_same_value_as_a_float() {
        for (bits, want) in [
            (0x0000, 0.0),
            (0x3c00, 1.0),
            (0xc000, -2.0),
            (0x3555, 0.333_251_95),
            (0x0001, 5.960_464_5e-8),
            (0x7bff, 65504.0),
        ] {
            assert_eq!(of_half(bits), want, "{bits:04x}");
        }
        assert_eq!(of_half(0xfc00), f32::NEG_INFINITY);
        assert!(of_half(0x7e00).is_nan());
    }
}
