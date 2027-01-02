//! EBML, the binary form of Matroska (RFC 8794): a tree of elements. Each has an id, a size, and that
//! many bytes of data.

/// A number that has its length in its first byte, and that length. The first set bit says how many
/// bytes there are. An id keeps that bit, and a size drops it. None where there is no such number.
pub fn variable(data: &[u8], keep_marker: bool) -> Option<(u64, usize)> {
    let first = *data.first().filter(|first| **first != 0)?;
    let length = first.leading_zeros() as usize + 1;
    let rest = data.get(1..length)?;
    let marker = 0x80_u8 >> (length - 1);
    let first = if keep_marker {
        first
    } else {
        first & (marker - 1)
    };
    Some((
        rest.iter().fold(u64::from(first), |value, next| {
            value << 8 | u64::from(*next)
        }),
        length,
    ))
}

/// The start of an element.
pub struct Header {
    pub id: u64,
    /// The size of the data. An element with an unknown size, which a muxer of a live stream writes,
    /// has the largest one, so nothing reads it whole.
    pub size: u64,
    /// The length of the id and the size.
    pub length: usize,
}

impl Header {
    pub fn at(data: &[u8]) -> Option<Self> {
        let (id, id_length) = variable(data, true).filter(|(_, length)| *length <= 4)?;
        let (size, size_length) = variable(&data[id_length..], false)?;
        let unknown = (1 << (7 * size_length)) - 1;
        let size = if size == unknown { u64::MAX } else { size };
        Some(Self {
            id,
            size,
            length: id_length + size_length,
        })
    }
}

/// The elements in some data, with their ids. A damaged element, which doesn't fit, ends the list.
pub fn elements(mut data: &[u8]) -> impl Iterator<Item = (u64, &[u8])> {
    std::iter::from_fn(move || {
        let header = Header::at(data)?;
        let rest = &data[header.length..];
        let size = usize::try_from(header.size)
            .ok()
            .filter(|size| *size <= rest.len())?;
        let (own, after) = rest.split_at(size);
        data = after;
        Some((header.id, own))
    })
}

/// A number without a sign. One of more than 8 bytes is damage, and reads as the largest number,
/// which every check refuses.
pub fn number(data: &[u8]) -> u64 {
    if data.len() > 8 {
        return u64::MAX;
    }
    data.iter()
        .fold(0, |value, next| value << 8 | u64::from(*next))
}
