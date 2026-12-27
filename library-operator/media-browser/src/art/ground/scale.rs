// Scales one part of a picture to rows of linear light, one row at a time,
// so a large picture never needs a second large buffer. A smaller picture is
// the mean of the pixels it covers, and a larger one is a smooth curve
// through them. The mean is taken in linear light, which keeps small bright
// points as bright as they are.

use image::RgbImage;

use super::tone;

/// One part of a picture, in its own pixels.
#[derive(Clone, Copy, Debug, PartialEq)]
pub(super) struct Part {
    pub(super) x: f32,
    pub(super) y: f32,
    pub(super) width: f32,
    pub(super) height: f32,
}

impl Part {
    /// The largest part of a picture of this ratio, at its center.
    pub(super) fn centered(art: &RgbImage, ratio: f32) -> Self {
        let (width, height) = (art.width() as f32, art.height() as f32);
        let (across, down) = (width.min(height * ratio), height.min(width / ratio));
        Self {
            x: (width - across) / 2.0,
            y: (height - down) / 2.0,
            width: across,
            height: down,
        }
    }
}

// The source pixels one drawn pixel reads, and the share of each.
struct Tap {
    from: usize,
    shares: Vec<f32>,
}

fn taps(from: f32, length: f32, source: usize, drawn: usize) -> Vec<Tap> {
    let ratio = length / drawn as f32;
    (0..drawn)
        .map(|at| match ratio >= 1.0 {
            true => mean(from + at as f32 * ratio, ratio, source),
            false => curve(from + (at as f32 + 0.5) * ratio - 0.5, source),
        })
        .collect()
}

fn mean(from: f32, ratio: f32, source: usize) -> Tap {
    let to = (from + ratio).min(source as f32);
    let first = (from as usize).min(source - 1);
    let last = (to.ceil() as usize).clamp(first + 1, source);
    let mut shares: Vec<f32> = (first..last)
        .map(|pixel| (to.min(pixel as f32 + 1.0) - from.max(pixel as f32)).max(0.0))
        .collect();
    let whole: f32 = shares.iter().sum();
    shares.iter_mut().for_each(|share| *share /= whole);
    Tap {
        from: first,
        shares,
    }
}

// A Catmull-Rom curve. A pixel past the edge is the edge's own pixel, so its
// share adds to that pixel's.
fn curve(center: f32, source: usize) -> Tap {
    let first = center.floor();
    let t = center - first;
    let shares = [
        t * (-0.5 + t * (1.0 - 0.5 * t)),
        1.0 + t * t * (1.5 * t - 2.5),
        t * (0.5 + t * (2.0 - 1.5 * t)),
        t * t * (0.5 * t - 0.5),
    ];
    let held =
        |offset: usize| (first as i64 + offset as i64 - 1).clamp(0, source as i64 - 1) as usize;
    let from = held(0);
    let mut folded = vec![0.0; held(3) - from + 1];
    for (offset, share) in shares.into_iter().enumerate() {
        folded[held(offset) - from] += share;
    }
    Tap {
        from,
        shares: folded,
    }
}

/// The rows of one part of a picture at a drawn size.
pub(super) struct Rows<'a> {
    art: &'a RgbImage,
    across: Vec<Tap>,
    down: Vec<Tap>,
    // The source rows already scaled across, each in the slot of its own
    // number. Two drawn rows can read one source row, and it is scaled once.
    held: Vec<(usize, Vec<f32>)>,
    row: Vec<f32>,
}

impl<'a> Rows<'a> {
    pub(super) fn new(art: &'a RgbImage, part: Part, width: usize, height: usize) -> Self {
        let across = taps(part.x, part.width, art.width() as usize, width);
        let down = taps(part.y, part.height, art.height() as usize, height);
        let deepest = down.iter().map(|tap| tap.shares.len()).max().unwrap_or(0);
        Self {
            art,
            across,
            down,
            held: vec![(usize::MAX, vec![0.0; width * 3]); deepest],
            row: vec![0.0; width * 3],
        }
    }

    /// One drawn row, as red, green, and blue in linear light.
    pub(super) fn row(&mut self, at: usize) -> &[f32] {
        let Tap { from, shares } = &self.down[at];
        let slots = self.held.len();
        self.row.fill(0.0);
        for (source, share) in (*from..).zip(shares) {
            let (number, held) = &mut self.held[source % slots];
            if *number != source {
                across(self.art, source, &self.across, held);
                *number = source;
            }
            for (sum, value) in self.row.iter_mut().zip(held.iter()) {
                *sum += value * share;
            }
        }
        &self.row
    }
}

fn across(art: &RgbImage, row: usize, taps: &[Tap], into: &mut [f32]) {
    let linear = tone::linear();
    let stride = art.width() as usize * 3;
    let source = &art.as_raw()[row * stride..(row + 1) * stride];
    for (tap, pixel) in taps.iter().zip(into.as_chunks_mut::<3>().0) {
        let read = source[tap.from * 3..][..tap.shares.len() * 3]
            .as_chunks::<3>()
            .0;
        let mut sum = [0.0; 3];
        for (codes, share) in read.iter().zip(&tap.shares) {
            sum[0] += linear[codes[0] as usize] * share;
            sum[1] += linear[codes[1] as usize] * share;
            sum[2] += linear[codes[2] as usize] * share;
        }
        *pixel = sum;
    }
}
