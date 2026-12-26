//! Which frame of the audio belongs to a time of the kernel's clock.
//!
//! Between two anchors, the frames and the time run evenly. That also follows
//! the drift between the clocks of the interface and of the machine. A gap in
//! the audio changes nothing, because the files have silence of the same
//! length there.

use super::Line;

/// One run of the recorder.
#[derive(Clone, Debug, Default, PartialEq)]
struct Run {
    /// The frames of the files that this run wrote.
    begin: u64,
    end: u64,
    /// A time in nanoseconds and its frame, in their order.
    anchors: Vec<(u64, u64)>,
}

#[derive(Clone, Debug)]
pub struct Timing {
    sample_rate: u32,
    frames: u64,
    runs: Vec<Run>,
}

impl Timing {
    /// `frames` is the length of the finished files.
    pub fn new(sample_rate: u32, frames: u64) -> Self {
        Self {
            sample_rate,
            frames,
            runs: Vec::new(),
        }
    }

    /// Takes the next line of the log.
    pub fn read(&mut self, line: &Line) {
        match *line {
            Line::Run { frame } => {
                // The audio of a run ends where the next one found it.
                if let Some(last) = self.runs.last_mut() {
                    last.end = last.end.min(frame);
                }
                self.runs.push(Run {
                    begin: frame,
                    end: self.frames,
                    anchors: Vec::new(),
                });
            }
            Line::Anchor { at, frame } => {
                let run = self.runs.last_mut().map(|run| &mut run.anchors);
                // Anchors that don't grow would turn the time around.
                if let Some(anchors) = run
                    && anchors
                        .last()
                        .is_none_or(|last| last.0 < at && last.1 <= frame)
                {
                    anchors.push((at, frame));
                }
            }
            Line::Message { .. } | Line::Lost { .. } => {}
        }
    }

    /// The frame at which a run ends, counted from 0.
    pub fn end_of(&self, run: usize) -> u64 {
        self.runs.get(run).map_or(self.frames, |run| run.end)
    }

    /// The frame of a time in this run, or `None` when the audio of the run
    /// has no such frame.
    pub fn frame_at(&self, run: usize, at: u64) -> Option<u64> {
        let run = self.runs.get(run)?;
        let after = run.anchors.partition_point(|(time, _)| *time <= at);
        let last = run.anchors.get(after.saturating_sub(1))?;
        // Before the first anchor and after the last one, the interface has
        // its nominal rate. That's at most a few seconds.
        let nominal = (last.0 + 1_000_000_000, last.1 + u64::from(self.sample_rate));
        let next = run
            .anchors
            .get(after)
            .filter(|_| after > 0)
            .unwrap_or(&nominal);
        let frames = i128::from(next.1 - last.1) * (i128::from(at) - i128::from(last.0));
        let time = i128::from(next.0 - last.0);
        // Rounds to the nearest frame, also before the anchor.
        let frame = i128::from(last.1) + (2 * frames + time).div_euclid(2 * time);
        let frame = u64::try_from(frame).ok()?;
        (run.begin..run.end).contains(&frame).then_some(frame)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    const SECOND: u64 = 1_000_000_000;

    fn timing(frames: u64, lines: &[Line]) -> Timing {
        let mut timing = Timing::new(48_000, frames);
        lines.iter().for_each(|line| timing.read(line));
        timing
    }

    fn anchor(at: u64, frame: u64) -> Line {
        Line::Anchor { at, frame }
    }

    #[test]
    fn a_time_between_two_anchors_follows_the_interfaces_clock() {
        // The interface is 100 ppm fast.
        let timing = timing(
            1_000_000,
            &[
                Line::Run { frame: 0 },
                anchor(10 * SECOND, 480),
                anchor(12 * SECOND, 480 + 96_010),
            ],
        );
        let frame = |at| timing.frame_at(0, at);
        assert_eq!(frame(10 * SECOND), Some(480));
        assert_eq!(frame(11 * SECOND), Some(480 + 48_005));
        assert_eq!(frame(12 * SECOND), Some(480 + 96_010));
        assert_eq!(frame(13 * SECOND), Some(480 + 96_010 + 48_000));
        assert_eq!(frame(10 * SECOND - 10_000_000), Some(0));
        assert_eq!(frame(10 * SECOND - 10_100_000), None);
        assert_eq!(frame(100 * SECOND), None);
    }

    #[test]
    fn each_run_has_its_own_clock_and_ends_where_the_next_one_starts() {
        let timing = timing(
            200_000,
            &[
                Line::Run { frame: 0 },
                anchor(500 * SECOND, 48_000),
                Line::Run { frame: 60_000 },
                // The machine started again.
                anchor(SECOND, 120_000),
                Line::Run { frame: 200_000 },
            ],
        );
        assert_eq!(timing.frame_at(0, 500 * SECOND + SECOND / 8), Some(54_000));
        assert_eq!(timing.frame_at(0, 501 * SECOND), None);
        assert_eq!(timing.frame_at(1, SECOND / 2), Some(96_000));
        assert_eq!(timing.frame_at(1, 0), Some(72_000));
        assert_eq!(timing.frame_at(2, SECOND), None);
        assert_eq!(timing.frame_at(3, SECOND), None);
        assert_eq!(
            [0, 1, 2].map(|run| timing.end_of(run)),
            [60_000, 200_000, 200_000]
        );
    }

    #[test]
    fn an_anchor_that_goes_back_is_ignored() {
        let timing = timing(
            1_000_000,
            &[
                Line::Run { frame: 0 },
                anchor(2 * SECOND, 96_000),
                anchor(2 * SECOND, 96_500),
                anchor(3 * SECOND, 90_000),
            ],
        );
        assert_eq!(timing.frame_at(0, 3 * SECOND), Some(144_000));
    }
}
