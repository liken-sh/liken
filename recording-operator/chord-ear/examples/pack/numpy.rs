//! Reads the arrays of a .npz file, which is a ZIP file with a .npy file for each array.

use std::collections::BTreeMap;
use std::io::{Cursor, Read};

/// How many outputs of the last layer the net uses. The others are about more kinds of chords than
/// the ear knows.
const ANSWERS: usize = 73;

/// The start of a .npy file of the version 1.0.
const MAGIC: &[u8] = b"\x93NUMPY\x01\x00";

/// One array of float32 or float16, as the file has it.
#[derive(Debug, PartialEq)]
pub struct Array {
    pub kind: &'static str,
    pub shape: Vec<usize>,
    pub numbers: Vec<u8>,
}

/// Reads the arrays that the net uses.
pub fn arrays(archive: &[u8]) -> Result<BTreeMap<String, Array>, String> {
    let mut archive = zip::ZipArchive::new(Cursor::new(archive)).map_err(|err| err.to_string())?;
    let mut arrays = BTreeMap::new();
    for index in 0..archive.len() {
        let mut file = archive.by_index(index).map_err(|err| err.to_string())?;
        let path = file.name().map_err(|err| err.to_string())?.into_owned();
        let name = path
            .trim_end_matches(".npy")
            .trim_start_matches("audio_feature_block.");
        if !["conv", "lstm1.", "final_fc1."]
            .iter()
            .any(|used| name.starts_with(used))
        {
            continue;
        }
        let mut body = Vec::new();
        file.read_to_end(&mut body)
            .map_err(|err| format!("{path}: {err}"))?;
        let mut one = array(&body).map_err(|err| format!("{path}: {err}"))?;
        if name.starts_with("final_fc1.") && one.shape[0] > ANSWERS {
            one.numbers
                .truncate(one.numbers.len() / one.shape[0] * ANSWERS);
            one.shape[0] = ANSWERS;
        }
        arrays.insert(name.to_owned(), one);
    }
    Ok(arrays)
}

pub fn array(body: &[u8]) -> Result<Array, String> {
    let Some((length, rest)) = body.strip_prefix(MAGIC).and_then(<[u8]>::split_first_chunk) else {
        return Err("isn't a NumPy array of the version 1.0".into());
    };
    let Some((header, numbers)) = rest.split_at_checked(u16::from_le_bytes(*length).into()) else {
        return Err("ends in its header".into());
    };
    let header = String::from_utf8_lossy(header);
    let Some((kind, wide, shape)) = about(&header) else {
        return Err(format!(
            "has the header {header:?}, want float32 or float16 with the last dimension together"
        ));
    };
    let size = wide * shape.iter().product::<usize>();
    if size != numbers.len() {
        return Err(format!(
            "has {} bytes of numbers, want {size} for the shape {shape:?}",
            numbers.len()
        ));
    }
    Ok(Array {
        kind,
        shape,
        numbers: numbers.to_vec(),
    })
}

/// Reads the text before the numbers, a dictionary of Python: the type, its size, and the shape.
fn about(header: &str) -> Option<(&'static str, usize, Vec<usize>)> {
    let rest = header.strip_prefix("{'descr': '<f")?;
    let (kind, wide, rest) = match rest.split_at_checked(1)? {
        ("2", rest) => ("F16", 2, rest),
        ("4", rest) => ("F32", 4, rest),
        _ => return None,
    };
    let rest = rest.strip_prefix("', 'fortran_order': False, 'shape': (")?;
    let shape = rest.trim_end().strip_suffix("), }")?.trim_end_matches(',');
    Some((
        kind,
        wide,
        shape
            .split(", ")
            .map(str::parse)
            .collect::<Result<_, _>>()
            .ok()?,
    ))
}
