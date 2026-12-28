//! What a layer sounds like at a stretch of the song: its pieces, their edges,
//! and their rates.

use std::collections::HashMap;

use playback::resample::Resampler;

use crate::player::contract::{Layer, Load, Track};
use crate::player::tape::Frame;

/// How long a piece takes to fade in, and to fade out after its end. A jump
/// from one take to another one would click.
const EDGE_SECONDS: f64 = 0.005;

/// How many frames an edge has.
pub fn edge(sample_rate: u32) -> i64 {
    (f64::from(sample_rate) * EDGE_SECONDS) as i64
}

/// A piece of a layer, with what the player needs of its recording.
#[derive(Clone, Debug, PartialEq)]
pub struct Cut {
    pub uid: String,
    pub sample_rate: u32,
    pub tracks: Vec<Track>,
    /// The first frame in the files.
    pub from: u64,
    /// How many frames of the files it has.
    pub frames: u64,
    /// The place of that frame.
    pub at: i64,
    /// The place after the last frame, and the one after it has faded out.
    pub end: i64,
    pub faded: i64,
    /// Nothing reads the files from this frame on.
    pub limit: u64,
}

/// The pieces of a layer.
pub fn cuts(load: &Load, layer: &Layer) -> Vec<Cut> {
    let cut = |piece: &crate::player::contract::Piece| {
        let recording = load.recordings.iter().find(|r| r.uid == piece.recording)?;
        let ratio = f64::from(load.sample_rate) / f64::from(recording.sample_rate);
        let place = |frames: u64| piece.at + (frames as f64 * ratio).round_ties_even() as i64;
        let end = place(piece.frames);
        let last = place(recording.frames.saturating_sub(piece.from));
        Some(Cut {
            uid: recording.uid.clone(),
            sample_rate: recording.sample_rate,
            tracks: piece.tracks.clone(),
            from: piece.from,
            frames: piece.frames,
            at: piece.at,
            end,
            faded: last.min(end + edge(load.sample_rate)).max(piece.at),
            // A recording that goes on doesn't make another piece of this one.
            // The filter of a conversion needs some frames more.
            limit: recording
                .frames
                .min(piece.from + piece.frames + u64::from(recording.sample_rate) / 50),
        })
    };
    layer.pieces.iter().filter_map(cut).collect()
}

/// Reads frames of a track into a slice of silence, and returns how many of
/// them the file has. `None` means that there is no file.
pub type Read<'a> = dyn FnMut(&Cut, &Track, u64, &mut [f32]) -> Option<usize> + 'a;

/// A stretch of a layer.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct Stretch {
    pub frames: Vec<Frame>,
    /// The places from which something is missing, and up to which.
    pub missing: Vec<(i64, i64)>,
}

/// Renders the stretches of layers.
pub struct Renderer {
    sample_rate: u32,
    edge: i64,
    resamplers: HashMap<u32, Resampler>,
}

impl Renderer {
    pub fn new(sample_rate: u32) -> Self {
        Self {
            sample_rate,
            edge: edge(sample_rate),
            resamplers: HashMap::new(),
        }
    }

    pub fn sample_rate(&self) -> u32 {
        self.sample_rate
    }

    pub fn render(&mut self, cuts: &[Cut], first: i64, count: usize, read: &mut Read) -> Stretch {
        let mut stretch = Stretch {
            frames: vec![[0.0; 2]; count],
            missing: Vec::new(),
        };
        for cut in cuts {
            let (from, to) = (first.max(cut.at), (first + count as i64).min(cut.faded));
            if from >= to {
                continue;
            }
            let mut samples = vec![0.0; (to - from) as usize];
            let mut is_whole = true;
            for track in &cut.tracks {
                samples.fill(0.0);
                is_whole &= self.track(cut, track, from, &mut samples, read);
                let out = &mut stretch.frames[(from - first) as usize..];
                for (index, (frame, sample)) in out.iter_mut().zip(&samples).enumerate() {
                    let sample = sample * self.gain(cut, from + index as i64);
                    frame[0] += sample * track.left;
                    frame[1] += sample * track.right;
                }
            }
            if !is_whole && from < cut.end {
                stretch.missing.push((from, to.min(cut.end)));
            }
        }
        stretch
    }

    /// How loud a piece is at a place. Where two pieces meet, the sum of both
    /// is 1.
    fn gain(&self, cut: &Cut, place: i64) -> f32 {
        let coming = place - cut.at;
        let going = cut.faded - place;
        coming.min(going).min(self.edge) as f32 / self.edge as f32
    }

    /// Reads a track at the rate of the song, and returns whether all of it is
    /// there.
    fn track(
        &mut self,
        cut: &Cut,
        track: &Track,
        place: i64,
        samples: &mut [f32],
        read: &mut Read,
    ) -> bool {
        let done = (place - cut.at) as u64;
        if cut.sample_rate == self.sample_rate {
            return read_up_to(cut, track, (cut.from + done) as i64, samples, read);
        }
        let resampler = self
            .resamplers
            .entry(cut.sample_rate)
            .or_insert_with(|| Resampler::new(cut.sample_rate, self.sample_rate));
        // The input has to begin at a frame that is a frame of both rates,
        // and before the first one that the filter needs.
        let (phases, step) = resampler.period();
        let period = done / phases as u64;
        let before = resampler.reach().div_ceil(step) as u64;
        let begin = (cut.from + period * step as u64) as i64 - (before * step as u64) as i64;
        let skipped = (before * phases as u64 + done % phases as u64) as usize;
        let last = (skipped + samples.len()) * step / phases;
        let mut input = vec![0.0; last + resampler.reach() + 1];
        let is_whole = read_up_to(cut, track, begin, &mut input, read);
        resampler.run(&input, skipped, samples);
        is_whole
    }
}

/// Reads the frames of a track that are between its start and the limit.
fn read_up_to(cut: &Cut, track: &Track, first: i64, samples: &mut [f32], read: &mut Read) -> bool {
    let before = (first.min(0).unsigned_abs() as usize).min(samples.len());
    let first = first.max(0) as u64;
    let there = cut.limit.saturating_sub(first) as usize;
    let end = (before + there).min(samples.len());
    let samples = &mut samples[before..end];
    samples.is_empty() || read(cut, track, first, samples) == Some(samples.len())
}

#[cfg(test)]
pub(super) mod tests {
    use super::*;
    use crate::player::contract::{Piece, Recording};

    pub fn piece(from: u64, frames: u64, at: i64) -> Piece {
        Piece {
            recording: "session".into(),
            tracks: vec![Track {
                name: "guitar".into(),
                left: 1.0,
                right: 0.5,
            }],
            from,
            frames,
            at,
        }
    }

    /// A song at 48 kHz with one layer from one session.
    pub fn song(pieces: Vec<Piece>, sample_rate: u32, frames: u64) -> Load {
        Load {
            song: "song".into(),
            generation: 1,
            sample_rate: 48_000,
            recordings: vec![Recording {
                uid: "session".into(),
                sample_rate,
                frames,
                directory: None,
            }],
            layers: vec![Layer {
                id: "l1".into(),
                pieces,
            }],
        }
    }

    fn cuts_of(load: &Load) -> Vec<Cut> {
        cuts(load, &load.layers[0])
    }

    /// The left side of a stretch, from a file with a function of its frames.
    fn left(cuts: &[Cut], first: i64, count: usize, file: impl Fn(u64) -> f32) -> Vec<f32> {
        let mut read = |cut: &Cut, _: &Track, first: u64, samples: &mut [f32]| {
            assert!(first + samples.len() as u64 <= cut.limit);
            for (index, sample) in samples.iter_mut().enumerate() {
                *sample = file(first + index as u64);
            }
            Some(samples.len())
        };
        let stretch = Renderer::new(48_000).render(cuts, first, count, &mut read);
        assert_eq!(stretch.missing, []);
        stretch.frames.iter().map(|frame| frame[0]).collect()
    }

    #[test]
    fn a_piece_is_at_its_place_to_the_frame() {
        let cuts = cuts_of(&song(vec![piece(1_000, 4_800, -500)], 48_000, 100_000));
        let impulse = |frame| f32::from(u8::from(frame == 3_000));
        let heard = left(&cuts, -1_000, 6_000, impulse);
        let at = heard.iter().position(|sample| *sample != 0.0);
        // Frame 3000 is 2000 after the start, which is at -500.
        assert_eq!(at, Some(1_000 + 1_500));
        assert_eq!(heard[2_500], 1.0);
    }

    #[test]
    fn two_pieces_that_meet_cross_over_and_the_sum_stays_the_same() {
        let pieces = vec![piece(1_000, 2_400, 0), piece(9_000, 2_400, 2_400)];
        let cuts = cuts_of(&song(pieces, 48_000, 100_000));
        let heard = left(&cuts, 0, 6_000, |_| 1.0);
        assert_eq!((heard[0], heard[120], heard[240]), (0.0, 0.5, 1.0));
        for (at, sample) in heard[240..4_800].iter().enumerate() {
            assert!((sample - 1.0).abs() < 1e-6, "{sample} at {at}");
        }
        // After the last end, it fades out for 5 ms.
        assert_eq!((heard[4_920], heard[5_040]), (0.5, 0.0));
        let second = left(&cuts, 0, 6_000, |frame| f32::from(u8::from(frame >= 9_000)));
        assert_eq!(
            (second[2_399], second[2_520], second[2_640]),
            (0.0, 0.5, 1.0)
        );
    }

    #[test]
    fn a_piece_at_the_end_of_the_files_fades_out_before_it() {
        let cuts = cuts_of(&song(vec![piece(0, 2_400, 0)], 48_000, 2_400));
        let heard = left(&cuts, 0, 3_000, |_| 1.0);
        assert_eq!((heard[2_160], heard[2_280], heard[2_400]), (1.0, 0.5, 0.0));
    }

    #[test]
    fn a_stretch_is_the_same_as_that_part_of_a_longer_one() {
        for rate in [44_100, 48_000, 96_000] {
            let cuts = cuts_of(&song(vec![piece(500, 20_000, 300)], rate, 100_000));
            let tone = |frame: u64| (frame as f32 * 0.05).sin();
            let whole = left(&cuts, 0, 12_000, tone);
            for first in [0, 301, 4_096, 7_001] {
                let part = left(&cuts, first, 1_000, tone);
                let want = &whole[first as usize..][..1_000];
                let off = part.iter().zip(want).map(|(a, b)| (a - b).abs());
                assert!(off.fold(0.0, f32::max) < 1e-6, "{rate} from {first}");
            }
        }
    }

    #[test]
    fn a_file_at_another_rate_is_at_its_place_too() {
        for rate in [44_100, 88_200, 96_000] {
            let pieces = vec![piece(u64::from(rate), 2 * u64::from(rate), 10_000)];
            let cuts = cuts_of(&song(pieces, rate, 10 * u64::from(rate)));
            assert_eq!(cuts[0].end, 10_000 + 96_000);
            // An impulse half a second after the start of the piece.
            let when = u64::from(rate) * 3 / 2;
            let heard = left(&cuts, 0, 60_000, |frame| f32::from(u8::from(frame == when)));
            let highest = (0..heard.len()).max_by(|a, b| heard[*a].total_cmp(&heard[*b]));
            assert_eq!(highest, Some(10_000 + 24_000), "{rate}");
        }
    }

    #[test]
    fn what_a_file_does_not_have_is_missing() {
        let cuts = cuts_of(&song(vec![piece(0, 4_800, 1_000)], 48_000, 100_000));
        let mut short = |_: &Cut, _: &Track, first: u64, samples: &mut [f32]| {
            Some(samples.len().min(2_000usize.saturating_sub(first as usize)))
        };
        let mut renderer = Renderer::new(48_000);
        assert_eq!(renderer.render(&cuts, 0, 2_000, &mut short).missing, []);
        let missing = renderer.render(&cuts, 0, 4_000, &mut short).missing;
        assert_eq!(missing, [(1_000, 4_000)]);
        let mut absent = |_: &Cut, _: &Track, _: u64, _: &mut [f32]| None;
        let missing = renderer.render(&cuts, 4_000, 4_000, &mut absent).missing;
        assert_eq!(missing, [(4_000, 5_800)]);
    }
}
