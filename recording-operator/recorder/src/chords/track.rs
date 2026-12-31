//! The sound of some of the recorder's files (`README.md`): a whole session in the archive, or one
//! take in the outbox while the recorder still writes. It only reads, and it takes no lock.

use std::fs::File;
use std::io::{self, BufReader, Read, Seek, SeekFrom};

use super::folder::Folder;

const SAMPLE_BYTES: u64 = 3;
const FULL_SCALE: f32 = 8_388_608.0;

/// The longest part of a header before the samples.
const LONGEST_CHUNK: u32 = 64 * 1024;

/// A part of some tracks of one session, which together are one sound.
#[derive(Clone, Debug, PartialEq)]
pub struct Stretch {
    /// The names of the tracks, without `.wav`.
    pub tracks: Vec<String>,
    pub rate: u32,
    /// The first frame, and the length. The files must have all of it.
    pub from: u64,
    pub frames: u64,
}

/// A fault of one file.
#[derive(Debug)]
pub struct TrackError {
    pub file: String,
    pub fault: Fault,
}

#[derive(Debug)]
pub enum Fault {
    /// It's no track with this sample rate.
    NoTrack(String),
    /// It doesn't have all of the stretch. One that still grows can have it later.
    Short {
        has: u64,
        from: u64,
        to: u64,
    },
    Volume(io::Error),
}

impl std::fmt::Display for Fault {
    fn fmt(&self, out: &mut std::fmt::Formatter) -> std::fmt::Result {
        match self {
            Self::NoTrack(why) => {
                write!(out, "it isn't one of the recorder's WAV files")?;
                if why.is_empty() {
                    return Ok(());
                }
                write!(out, ": {why}")
            }
            Self::Short { has, from, to } => write!(
                out,
                "it doesn't have all of the audio: it has {has} frames, and the stretch is from {from} to {to}"
            ),
            Self::Volume(error) => error.fmt(out),
        }
    }
}

impl std::fmt::Display for TrackError {
    fn fmt(&self, out: &mut std::fmt::Formatter) -> std::fmt::Result {
        write!(out, "reading {}: {}", self.file, self.fault)
    }
}

impl From<io::Error> for Fault {
    fn from(error: io::Error) -> Self {
        Self::Volume(error)
    }
}

/// Reads the mix of the tracks.
pub struct Mix {
    tracks: Vec<(String, BufReader<File>)>,
    left: u64,
    bytes: Vec<u8>,
}

impl Mix {
    pub fn open(folder: &Folder, stretch: &Stretch) -> Result<Self, TrackError> {
        let mut tracks = Vec::new();
        for name in &stretch.tracks {
            let file = format!("{name}.wav");
            match open(folder, &file, stretch) {
                Ok(track) => tracks.push((file, track)),
                Err(fault) => return Err(TrackError { file, fault }),
            }
        }
        Ok(Self {
            tracks,
            left: stretch.frames,
            bytes: Vec::new(),
        })
    }

    /// Fills `sound` with the next samples, from -1 to 1, and returns how many there are. After
    /// the last one that is 0.
    pub fn read(&mut self, sound: &mut [f32]) -> Result<usize, TrackError> {
        let count = self.left.min(sound.len() as u64) as usize;
        let sound = &mut sound[..count];
        sound.fill(0.0);
        self.bytes.resize(count * SAMPLE_BYTES as usize, 0);
        let scale = 1.0 / FULL_SCALE / self.tracks.len() as f32;
        for (file, track) in &mut self.tracks {
            track
                .read_exact(&mut self.bytes)
                .map_err(|error| TrackError {
                    file: file.clone(),
                    fault: error.into(),
                })?;
            for (sum, bytes) in sound.iter_mut().zip(self.bytes.as_chunks::<3>().0) {
                let sample = i32::from_le_bytes([0, bytes[0], bytes[1], bytes[2]]) >> 8;
                *sum += sample as f32 * scale;
            }
        }
        self.left -= count as u64;
        Ok(count)
    }
}

/// Finds the first sample of the stretch in a mono 24-bit WAV file, which is RF64 from 4 GiB on.
fn open(folder: &Folder, name: &str, stretch: &Stretch) -> Result<BufReader<File>, Fault> {
    let mut file = folder.open_file(name)?;
    if !file.metadata()?.is_file() {
        return Err(Fault::NoTrack("it isn't a regular file".into()));
    }
    let samples = find_samples(BufReader::new(&mut file), stretch.rate)?;
    let has = file.metadata()?.len().saturating_sub(samples) / SAMPLE_BYTES;
    let (from, to) = (stretch.from, stretch.from + stretch.frames);
    if has < to {
        return Err(Fault::Short { has, from, to });
    }
    file.seek(SeekFrom::Start(samples + from * SAMPLE_BYTES))?;
    Ok(BufReader::with_capacity(1 << 18, file))
}

/// Reads up to the first sample, and returns its place in the file. The sizes in the header don't
/// count, because they have only 32 bits, and a recorder that runs is behind with them.
fn find_samples(mut file: impl Read, rate: u32) -> Result<u64, Fault> {
    let ends_early = |_| Fault::NoTrack("its header ends too early".into());
    let mut riff = [0; 12];
    let is_wave = file.read_exact(&mut riff).is_ok()
        && (riff.starts_with(b"RIFF") || riff.starts_with(b"RF64"))
        && riff.ends_with(b"WAVE");
    if !is_wave {
        return Err(Fault::NoTrack(String::new()));
    }
    let (mut at, mut has_format) = (riff.len() as u64, false);
    loop {
        let mut head = [0; 8];
        file.read_exact(&mut head).map_err(ends_early)?;
        at += head.len() as u64;
        let size = u32::from_le_bytes([head[4], head[5], head[6], head[7]]);
        if head.starts_with(b"data") {
            if has_format {
                return Ok(at);
            }
            return Err(Fault::NoTrack("its header has no format".into()));
        }
        if size > LONGEST_CHUNK {
            return Err(Fault::NoTrack(format!(
                "its header has a chunk of {size} bytes"
            )));
        }
        let mut body = vec![0; (size + size % 2) as usize];
        file.read_exact(&mut body).map_err(ends_early)?;
        at += body.len() as u64;
        if head.starts_with(b"fmt ") {
            // One channel, the rate, and 24 bits.
            has_format = body.len() >= 16
                && body[2..4] == [1, 0]
                && body[4..8] == rate.to_le_bytes()
                && body[14] == 24;
            if !has_format {
                return Err(Fault::NoTrack(format!(
                    "its format isn't one channel of 24 bits at {rate} Hz"
                )));
            }
        }
    }
}
