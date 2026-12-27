use std::fs;
use std::io::Cursor;
use std::path::Path;
use std::sync::Arc;
use std::time::{SystemTime, UNIX_EPOCH};

use image::codecs::jpeg::JpegEncoder;
use image::codecs::png::{PngDecoder, PngEncoder};
use image::{
    ColorType, ExtendedColorType, ImageDecoder, ImageEncoder, ImageFormat, ImageReader, Limits,
};
use sha2::{Digest, Sha256};

use super::super::Fit;
use super::super::key::Key;
use super::super::store::Scaled;

const MAGIC: &[u8; 8] = b"LPSTRV1\0";
const FIXED_HEADER: usize = 89;
const MAX_HEADER: usize = 16 * 1024;
const ENCODED_OVERHEAD: u64 = 64 * 1024;

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(in crate::art) struct SourceStamp {
    pub(super) size: u64,
    pub(super) modified_ns: i128,
}

impl SourceStamp {
    pub(super) fn from_metadata(metadata: &fs::Metadata) -> Option<Self> {
        Some(Self {
            size: metadata.len(),
            modified_ns: system_time_ns(metadata.modified().ok()?)?,
        })
    }
}

fn system_time_ns(time: SystemTime) -> Option<i128> {
    match time.duration_since(UNIX_EPOCH) {
        Ok(after) => i128::try_from(after.as_nanos()).ok(),
        Err(before) => i128::try_from(before.duration().as_nanos())
            .ok()?
            .checked_neg(),
    }
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
enum Encoding {
    Jpeg = 0,
    Png = 1,
}

pub(super) enum ReadOutcome {
    Hit(Scaled),
    MetadataMiss,
    Invalid,
}

pub(super) enum FileRead {
    Bytes(Vec<u8>),
    Invalid,
}

pub(super) fn read_file(path: &Path, key: &Key) -> std::io::Result<FileRead> {
    let Some(max_payload) = max_payload(key) else {
        return Ok(FileRead::Invalid);
    };
    let metadata = path.symlink_metadata()?;
    if !metadata.file_type().is_file() {
        return Ok(FileRead::Invalid);
    }
    let max_file = u64::try_from(MAX_HEADER)
        .ok()
        .and_then(|header| header.checked_add(max_payload));
    if Some(metadata.len()) > max_file {
        return Ok(FileRead::Invalid);
    }
    Ok(FileRead::Bytes(fs::read(path)?))
}

pub(super) fn parse(bytes: &[u8], key: &Key, source: Option<SourceStamp>) -> ReadOutcome {
    let Some(max_payload) = max_payload(key) else {
        return ReadOutcome::Invalid;
    };
    let Some(fixed) = bytes.get(..FIXED_HEADER) else {
        return ReadOutcome::Invalid;
    };
    if &fixed[..8] != MAGIC {
        return ReadOutcome::Invalid;
    }
    let header_len = usize::try_from(u32::from_be_bytes(fixed[8..12].try_into().unwrap())).unwrap();
    let payload_len = u64::from_be_bytes(fixed[12..20].try_into().unwrap());
    if !(FIXED_HEADER..=MAX_HEADER).contains(&header_len) || payload_len > max_payload {
        return ReadOutcome::Invalid;
    }
    let Some(payload_len) = usize::try_from(payload_len).ok() else {
        return ReadOutcome::Invalid;
    };
    if header_len.checked_add(payload_len) != Some(bytes.len()) {
        return ReadOutcome::Invalid;
    }

    let stamp = SourceStamp {
        size: u64::from_be_bytes(fixed[20..28].try_into().unwrap()),
        modified_ns: i128::from_be_bytes(fixed[28..44].try_into().unwrap()),
    };
    if source.is_some_and(|current| current != stamp) {
        return ReadOutcome::MetadataMiss;
    }
    let width = u32::from_be_bytes(fixed[44..48].try_into().unwrap());
    let height = u32::from_be_bytes(fixed[48..52].try_into().unwrap());
    if !valid_dimensions(key, width, height) {
        return ReadOutcome::Invalid;
    }
    let encoding = match fixed[52] {
        0 => Encoding::Jpeg,
        1 => Encoding::Png,
        _ => return ReadOutcome::Invalid,
    };
    let key_len = usize::try_from(u32::from_be_bytes(fixed[53..57].try_into().unwrap())).unwrap();
    if FIXED_HEADER.checked_add(key_len) != Some(header_len) {
        return ReadOutcome::Invalid;
    }
    let expected_key = match key.bytes() {
        Some(bytes) => bytes,
        None => return ReadOutcome::Invalid,
    };
    if bytes.get(FIXED_HEADER..header_len) != Some(expected_key.as_slice()) {
        return ReadOutcome::Invalid;
    }
    let payload = &bytes[header_len..];
    let checksum = entry_checksum(&fixed[..57], &expected_key, payload);
    if fixed[57..89] != checksum {
        return ReadOutcome::Invalid;
    }
    let Some(scaled) = decode(payload, encoding, width, height, key) else {
        return ReadOutcome::Invalid;
    };
    ReadOutcome::Hit(scaled)
}

pub(super) fn encode(key: &Key, stamp: SourceStamp, scaled: &Scaled) -> Option<Vec<u8>> {
    if !valid_dimensions(key, scaled.width, scaled.height) {
        return None;
    }
    let expected_rgba = rgba_len(scaled.width, scaled.height)?;
    if scaled.rgba.len() != expected_rgba {
        return None;
    }
    let (encoding, payload) = encode_pixels(scaled, matches!(key.fit, Fit::Ground(_)))?;
    if u64::try_from(payload.len()).ok()? > max_payload(key)? {
        return None;
    }
    let key_bytes = key.bytes()?;
    let header_len = FIXED_HEADER.checked_add(key_bytes.len())?;
    if header_len > MAX_HEADER {
        return None;
    }
    let mut bytes = Vec::with_capacity(header_len.checked_add(payload.len())?);
    bytes.extend_from_slice(MAGIC);
    bytes.extend_from_slice(&u32::try_from(header_len).ok()?.to_be_bytes());
    bytes.extend_from_slice(&u64::try_from(payload.len()).ok()?.to_be_bytes());
    bytes.extend_from_slice(&stamp.size.to_be_bytes());
    bytes.extend_from_slice(&stamp.modified_ns.to_be_bytes());
    bytes.extend_from_slice(&scaled.width.to_be_bytes());
    bytes.extend_from_slice(&scaled.height.to_be_bytes());
    bytes.push(encoding as u8);
    bytes.extend_from_slice(&u32::try_from(key_bytes.len()).ok()?.to_be_bytes());
    let checksum = entry_checksum(&bytes, &key_bytes, &payload);
    bytes.extend_from_slice(&checksum);
    bytes.extend_from_slice(&key_bytes);
    bytes.extend_from_slice(&payload);
    Some(bytes)
}

fn entry_checksum(prefix: &[u8], key: &[u8], payload: &[u8]) -> [u8; 32] {
    let mut digest = Sha256::new();
    digest.update(prefix);
    digest.update(key);
    digest.update(payload);
    digest.finalize().into()
}

// JPEG has no alpha. It also blurs the dither of a composed page, which then
// draws as bands, so a page is stored exactly.
fn encode_pixels(scaled: &Scaled, exact: bool) -> Option<(Encoding, Vec<u8>)> {
    let mut payload = Vec::new();
    if exact
        || scaled
            .rgba
            .as_chunks::<4>()
            .0
            .iter()
            .any(|pixel| pixel[3] < u8::MAX)
    {
        PngEncoder::new(&mut payload)
            .write_image(
                &scaled.rgba,
                scaled.width,
                scaled.height,
                ExtendedColorType::Rgba8,
            )
            .ok()?;
        return Some((Encoding::Png, payload));
    }
    let rgb: Vec<u8> = scaled
        .rgba
        .as_chunks::<4>()
        .0
        .iter()
        .flat_map(|pixel| pixel[..3].iter().copied())
        .collect();
    JpegEncoder::new_with_quality(&mut payload, 90)
        .write_image(&rgb, scaled.width, scaled.height, ExtendedColorType::Rgb8)
        .ok()?;
    Some((Encoding::Jpeg, payload))
}

fn decode(
    payload: &[u8],
    encoding: Encoding,
    width: u32,
    height: u32,
    key: &Key,
) -> Option<Scaled> {
    let mut limits = Limits::default();
    limits.max_image_width = Some(key.width);
    limits.max_image_height = Some(key.height);
    limits.max_alloc = u64::try_from(rgba_len(width, height)?).ok();
    let rgba = match encoding {
        Encoding::Jpeg => decode_jpeg(payload, width, height, limits)?,
        Encoding::Png => decode_png(payload, width, height, limits)?,
    };
    Some(Scaled::new(width, height, rgba))
}

// A PNG entry has the four parts the screen draws, so it decodes into the
// buffer the cache keeps. A page at 4K is 33 MB, and each copy on the way
// would hold as much again.
fn decode_png(payload: &[u8], width: u32, height: u32, limits: Limits) -> Option<Arc<[u8]>> {
    let decoder = PngDecoder::with_limits(Cursor::new(payload), limits).ok()?;
    if decoder.dimensions() != (width, height) || decoder.color_type() != ColorType::Rgba8 {
        return None;
    }
    let mut rgba: Arc<[u8]> = std::iter::repeat_n(0, rgba_len(width, height)?).collect();
    decoder.read_image(Arc::get_mut(&mut rgba)?).ok()?;
    Some(rgba)
}

fn decode_jpeg(payload: &[u8], width: u32, height: u32, limits: Limits) -> Option<Arc<[u8]>> {
    let mut reader = ImageReader::new(Cursor::new(payload));
    reader.set_format(ImageFormat::Jpeg);
    reader.limits(limits);
    let decoded = reader.decode().ok()?;
    if decoded.width() != width || decoded.height() != height {
        return None;
    }
    let rgba = decoded.to_rgba8().into_raw();
    if rgba.len() != rgba_len(width, height)? {
        return None;
    }
    Some(Arc::from(rgba))
}

fn valid_dimensions(key: &Key, width: u32, height: u32) -> bool {
    match key.fit {
        Fit::Cover | Fit::Frame(_) | Fit::Ground(_) => width == key.width && height == key.height,
        Fit::Contain => width > 0 && height > 0 && width <= key.width && height <= key.height,
    }
}

fn rgba_len(width: u32, height: u32) -> Option<usize> {
    usize::try_from(
        u64::from(width)
            .checked_mul(u64::from(height))?
            .checked_mul(4)?,
    )
    .ok()
}

fn max_payload(key: &Key) -> Option<u64> {
    u64::from(key.width)
        .checked_mul(u64::from(key.height))?
        .checked_mul(4)?
        .checked_add(ENCODED_OVERHEAD)
}

#[cfg(test)]
mod tests;
