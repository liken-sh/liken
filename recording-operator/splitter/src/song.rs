//! The last part of a sound, addressed by its position since the start.

/// Frames of some channels, side by side, in a ring.
pub struct Tape {
    channels: usize,
    frames: usize,
    samples: Vec<f32>,
}

impl Tape {
    pub fn new(channels: usize, frames: usize) -> Self {
        Self {
            channels,
            frames,
            samples: vec![0.0; channels * frames],
        }
    }

    /// Where the frame at a position is, and how many frames follow it
    /// without a break, of `frames`.
    fn place(&self, at: u64, frames: usize) -> (usize, usize) {
        let start = (at % self.frames as u64) as usize;
        (start * self.channels, frames.min(self.frames - start))
    }

    /// Calls `visit` with each stretch of the frames from `at` on, and the
    /// number of frames before it.
    pub fn visit(&self, at: u64, frames: usize, mut visit: impl FnMut(usize, &[f32])) {
        let mut done = 0;
        while done < frames {
            let (start, count) = self.place(at + done as u64, frames - done);
            visit(done, &self.samples[start..][..count * self.channels]);
            done += count;
        }
    }

    pub fn change(&mut self, at: u64, frames: usize, mut change: impl FnMut(usize, &mut [f32])) {
        let mut done = 0;
        while done < frames {
            let (start, count) = self.place(at + done as u64, frames - done);
            change(done, &mut self.samples[start..][..count * self.channels]);
            done += count;
        }
    }

    pub fn write(&mut self, at: u64, samples: &[f32]) {
        let channels = self.channels;
        self.change(at, samples.len() / channels, |done, part| {
            part.copy_from_slice(&samples[done * channels..][..part.len()]);
        });
    }

    /// How many frames from `at` on have no sample above `limit`.
    pub fn quiet(&self, at: u64, frames: usize, limit: f32) -> usize {
        let mut quiet = None;
        self.visit(at, frames, |done, part| {
            if quiet.is_none() {
                quiet = part
                    .iter()
                    .position(|sample| sample.abs() > limit)
                    .map(|index| done + index / self.channels);
            }
        });
        quiet.unwrap_or(frames)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn read(tape: &Tape, at: u64, frames: usize) -> Vec<f32> {
        let mut samples = Vec::new();
        tape.visit(at, frames, |_, part| samples.extend_from_slice(part));
        samples
    }

    #[test]
    fn a_tape_keeps_the_newest_frames_across_its_end() {
        let mut tape = Tape::new(2, 4);
        tape.write(0, &[1.0, -1.0, 2.0, -2.0, 3.0, -3.0]);
        tape.write(3, &[4.0, -4.0, 5.0, -5.0]);
        assert_eq!(
            read(&tape, 1, 4),
            [2.0, -2.0, 3.0, -3.0, 4.0, -4.0, 5.0, -5.0]
        );
    }

    #[test]
    fn quiet_frames_end_at_the_first_loud_one() {
        let mut tape = Tape::new(2, 4);
        tape.write(2, &[0.0, 0.05, 0.0, 0.0, 0.0, -0.5]);
        assert_eq!(tape.quiet(2, 3, 0.1), 2);
        assert_eq!(tape.quiet(2, 2, 0.1), 2);
        assert_eq!(tape.quiet(2, 3, 0.01), 0);
    }
}
