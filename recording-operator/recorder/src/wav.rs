//! The header of a mono 24-bit WAV file that grows while it's recorded.
//!
//! The length of the file gives the amount of audio, and the header only
//! repeats it. So a header can always be written again from the length,
//! whatever a crash left in it.

use crate::samples::SAMPLE_BYTES;

/// The size of the header, in bytes. The audio starts here.
///
/// The header is a RIFF chunk, a chunk that reserves the space of an
/// RF64 file's `ds64` chunk, the format, and the start of the data
/// chunk.
pub const HEADER_BYTES: u64 = 80;

const DS64_BYTES: u32 = 28;
const FORMAT_BYTES: u32 = 16;
const PCM: u16 = 1;
const CHANNELS: u16 = 1;

/// The length of a file with this many frames, in bytes, without the
/// padding byte of a finished file.
pub fn file_bytes(frames: u64) -> u64 {
    HEADER_BYTES + frames * SAMPLE_BYTES
}

/// The number of whole frames in a file of this length. A crash can
/// leave part of a sample at the end, and a finished file can end with a
/// padding byte. Neither one counts.
pub fn frames_in(file_bytes: u64) -> u64 {
    file_bytes.saturating_sub(HEADER_BYTES) / SAMPLE_BYTES
}

/// The number of padding bytes after the audio. A RIFF chunk starts at
/// an even offset, so one with an odd length ends with a byte that its
/// size doesn't count.
pub fn padding_bytes(frames: u64) -> u64 {
    (frames * SAMPLE_BYTES) % 2
}

/// Returns the header of a file with this many frames.
///
/// A RIFF size has 32 bits. A longer file becomes RF64 (EBU Tech 3306),
/// which writes -1 in those sizes and gives 64-bit sizes in a `ds64`
/// chunk. A shorter file has a `JUNK` chunk in that place, which readers
/// skip, so the audio never has to move.
pub fn header(sample_rate: u32, frames: u64) -> [u8; HEADER_BYTES as usize] {
    let data = frames * SAMPLE_BYTES;
    // Everything after the RIFF chunk's own id and size.
    let riff = HEADER_BYTES - 8 + data + padding_bytes(frames);
    let (id, reserved, riff_32, data_32) = match u32::try_from(riff) {
        // An RF64 reader takes u32::MAX as "see ds64", so a RIFF file
        // stays below it. The data is always shorter than the whole.
        Ok(size) if size < u32::MAX => (b"RIFF", b"JUNK", size, data as u32),
        _ => (b"RF64", b"ds64", u32::MAX, u32::MAX),
    };

    let mut header = Vec::with_capacity(HEADER_BYTES as usize);
    header.extend_from_slice(id);
    header.extend_from_slice(&riff_32.to_le_bytes());
    header.extend_from_slice(b"WAVE");

    header.extend_from_slice(reserved);
    header.extend_from_slice(&DS64_BYTES.to_le_bytes());
    let sizes = if id == b"RF64" {
        [riff, data, frames]
    } else {
        [0; 3]
    };
    for size in sizes {
        header.extend_from_slice(&size.to_le_bytes());
    }
    // The ds64 chunk's table of other long chunks, which is empty.
    header.extend_from_slice(&0u32.to_le_bytes());

    let frame_bytes = CHANNELS * SAMPLE_BYTES as u16;
    header.extend_from_slice(b"fmt ");
    header.extend_from_slice(&FORMAT_BYTES.to_le_bytes());
    header.extend_from_slice(&PCM.to_le_bytes());
    header.extend_from_slice(&CHANNELS.to_le_bytes());
    header.extend_from_slice(&sample_rate.to_le_bytes());
    header.extend_from_slice(&(sample_rate * u32::from(frame_bytes)).to_le_bytes());
    header.extend_from_slice(&frame_bytes.to_le_bytes());
    header.extend_from_slice(&(SAMPLE_BYTES as u16 * 8).to_le_bytes());

    header.extend_from_slice(b"data");
    header.extend_from_slice(&data_32.to_le_bytes());

    let mut fixed = [0; HEADER_BYTES as usize];
    fixed.copy_from_slice(&header);
    fixed
}

#[cfg(test)]
pub mod reader {
    //! A WAV reader that follows the chunks and knows nothing about the
    //! fixed layout that this crate writes, so the tests check a file the
    //! way another program would.

    use std::fs::File;
    use std::os::unix::fs::FileExt;
    use std::path::Path;

    #[derive(Debug, PartialEq)]
    pub struct Wav {
        pub id: String,
        pub sample_rate: u32,
        pub channels: u16,
        pub bits: u16,
        pub data_offset: u64,
        pub data_bytes: u64,
        /// The length of the file that the RIFF or ds64 size gives.
        pub claimed_bytes: u64,
    }

    fn at<const N: usize>(file: &File, offset: u64) -> [u8; N] {
        let mut bytes = [0; N];
        file.read_exact_at(&mut bytes, offset).unwrap();
        bytes
    }

    pub fn read(path: &Path) -> Wav {
        let file = File::open(path).unwrap();
        let id = String::from_utf8(at::<4>(&file, 0).to_vec()).unwrap();
        assert_eq!(&at::<4>(&file, 8), b"WAVE");
        let mut wav = Wav {
            claimed_bytes: u64::from(u32::from_le_bytes(at(&file, 4))) + 8,
            id,
            sample_rate: 0,
            channels: 0,
            bits: 0,
            data_offset: 0,
            data_bytes: 0,
        };
        let mut long_data = 0;
        let mut offset = 12;
        while wav.data_offset == 0 {
            let chunk = at::<4>(&file, offset);
            let size = u32::from_le_bytes(at(&file, offset + 4));
            let body = offset + 8;
            match &chunk {
                b"ds64" => {
                    wav.claimed_bytes = u64::from_le_bytes(at(&file, body)) + 8;
                    long_data = u64::from_le_bytes(at(&file, body + 8));
                }
                b"fmt " => {
                    assert_eq!(u16::from_le_bytes(at(&file, body)), 1, "the format is PCM");
                    wav.channels = u16::from_le_bytes(at(&file, body + 2));
                    wav.sample_rate = u32::from_le_bytes(at(&file, body + 4));
                    wav.bits = u16::from_le_bytes(at(&file, body + 14));
                }
                b"data" => {
                    wav.data_offset = body;
                    wav.data_bytes = match size {
                        u32::MAX => long_data,
                        size => u64::from(size),
                    };
                }
                _ => {}
            }
            offset = body + u64::from(size) + u64::from(size % 2);
        }
        wav
    }

    /// Every sample of a short file.
    pub fn samples(path: &Path) -> Vec<i32> {
        let wav = read(path);
        let mut bytes = vec![0; wav.data_bytes as usize];
        File::open(path)
            .unwrap()
            .read_exact_at(&mut bytes, wav.data_offset)
            .unwrap();
        bytes
            .as_chunks::<3>()
            .0
            .iter()
            .map(|b| i32::from_le_bytes([0, b[0], b[1], b[2]]) >> 8)
            .collect()
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::fs::{self, File};

    fn file_with(frames: u64) -> tempfile::NamedTempFile {
        let file = tempfile::NamedTempFile::new().unwrap();
        fs::write(file.path(), header(48_000, frames)).unwrap();
        // The file is sparse, so a file past 4 GiB takes no space.
        file.as_file()
            .set_len(file_bytes(frames) + padding_bytes(frames))
            .unwrap();
        file
    }

    #[test]
    fn a_short_file_is_a_plain_wav_file() {
        let file = file_with(1000);
        assert_eq!(
            reader::read(file.path()),
            reader::Wav {
                id: "RIFF".into(),
                sample_rate: 48_000,
                channels: 1,
                bits: 24,
                data_offset: HEADER_BYTES,
                data_bytes: 3000,
                claimed_bytes: 3080,
            }
        );
    }

    #[test]
    fn a_file_with_an_odd_length_counts_its_padding_byte_only_in_the_riff_size() {
        let file = file_with(1001);
        let wav = reader::read(file.path());
        assert_eq!((wav.data_bytes, wav.claimed_bytes), (3003, 3084));
        assert_eq!(wav.claimed_bytes, fs::metadata(file.path()).unwrap().len());
    }

    /// The largest number of frames whose RIFF size still fits below the
    /// value that marks an RF64 file.
    const LAST_RIFF: u64 = (u32::MAX as u64 - 1 - 72) / 3;

    #[test]
    fn a_file_becomes_rf64_at_the_first_frame_that_a_riff_size_cannot_describe() {
        let ids = [LAST_RIFF, LAST_RIFF + 1].map(|n| header(48_000, n)[..4].to_vec());
        assert_eq!(ids, [b"RIFF".to_vec(), b"RF64".to_vec()]);
    }

    #[test]
    fn an_rf64_file_gives_its_sizes_in_64_bits() {
        let frames = 2 * 1024 * 1024 * 1024;
        let file = file_with(frames);
        let wav = reader::read(file.path());
        assert_eq!(
            (
                wav.id.as_str(),
                wav.data_offset,
                wav.data_bytes,
                wav.claimed_bytes
            ),
            ("RF64", HEADER_BYTES, frames * 3, file_bytes(frames)),
        );
    }

    #[test]
    fn the_length_of_a_cut_file_gives_the_whole_frames_that_it_holds() {
        let frames = [0, 79, 80, 82, 83, 85, 86, 87].map(frames_in);
        assert_eq!(frames, [0, 0, 0, 0, 1, 1, 2, 2]);
    }

    #[test]
    fn the_header_has_the_size_that_the_audio_offset_assumes() {
        let file = File::open(file_with(0).path()).map(|f| f.metadata().unwrap().len());
        assert_eq!(file.unwrap(), HEADER_BYTES);
    }
}
