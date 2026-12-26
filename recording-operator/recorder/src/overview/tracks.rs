//! How loud each track was in each second.

use std::iter;

use serde::ser::{Serialize, Serializer};

use super::Line;
use crate::gaps::Gap;
use crate::levels::{finite, to_dbfs};

/// The most seconds of all tracks together, at 4 bytes each. That's 36 hours
/// of 32 tracks, or 12 days of 4.
const MOST_VALUES: usize = 4 * 1024 * 1024;

/// A level in tenths of a dBFS.
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Tenths(i16);

impl Tenths {
    /// Digital silence, or no audio.
    const NONE: Self = Self(i16::MIN);

    fn new(level: f64) -> Self {
        // The highest finite float is 770.6 dBFS.
        Self::read((level > 0.0).then(|| to_dbfs(level)))
    }

    fn read(decibels: Option<f64>) -> Self {
        decibels.map_or(Self::NONE, |level| Self((level * 10.0).round() as i16))
    }

    fn decibels(self) -> Option<f64> {
        (self != Self::NONE).then(|| f64::from(self.0) / 10.0)
    }

    fn louder(self, other: Self) -> Self {
        Self(self.0.max(other.0))
    }
}

impl Serialize for Tenths {
    fn serialize<S: Serializer>(&self, serializer: S) -> Result<S::Ok, S::Error> {
        self.decibels().serialize(serializer)
    }
}

/// The peak and the mean of a second. The mean is of the squares.
type Loudness = [Tenths; 2];

const SILENT: Loudness = [Tenths::NONE; 2];

fn louder(one: Loudness, other: Loudness) -> Loudness {
    [one[0].louder(other[0]), one[1].louder(other[1])]
}

#[derive(Debug, Default)]
struct Track {
    seconds: Vec<Loudness>,
    /// The highest sample of the running second, and the sum of the squares.
    peak: f32,
    squares: f64,
}

/// The state at the last sync of the files, to which a failed one goes back.
#[derive(Debug, Default)]
struct Mark {
    running: usize,
    heard: u64,
    /// The peak and the squares of each track in the running second.
    levels: Vec<(f32, f64)>,
    end: u64,
    gaps: usize,
    last_gap: Option<(u64, u64)>,
}

/// The writer's thread adds each block that it saved.
#[derive(Debug)]
pub struct Tracks {
    tracks: Vec<Track>,
    /// The second that is running, and how many of its frames were heard.
    running: usize,
    heard: u64,
    /// What an earlier recorder saved of the second in which it ended. Its
    /// frames aren't known, so the louder of the two means counts.
    earlier: Vec<(usize, Vec<Loudness>)>,
    /// The first second that the journal doesn't have in full.
    unsaved: usize,
    /// The seconds for which the journal can have a line, also an outdated
    /// one.
    written: usize,
    /// The seconds of the files that this recorder found. An earlier one can
    /// have saved the levels of more, which its files then lost.
    found: usize,
    mark: Mark,
    /// The end of the audio, in frames.
    end: u64,
    /// Where audio is missing: the first second, and how many seconds the
    /// gap touches.
    gaps: Vec<(u64, u64)>,
    /// The first second that didn't fit.
    until: Option<u32>,
    most_values: usize,
}

impl Tracks {
    pub fn new(tracks: usize) -> Self {
        Self {
            tracks: (0..tracks).map(|_| Track::default()).collect(),
            running: 0,
            heard: 0,
            earlier: Vec::new(),
            unsaved: 0,
            written: 0,
            found: usize::MAX,
            mark: Mark::default(),
            end: 0,
            gaps: Vec::new(),
            until: None,
            most_values: MOST_VALUES,
        }
    }

    #[cfg(test)]
    pub fn with_room_for(mut self, values: usize) -> Self {
        self.most_values = values;
        self
    }

    /// Goes on where an earlier recorder ended.
    pub fn begin(&mut self, frames: u64, sample_rate: u32, gaps: &[Gap]) {
        let mut gaps = gaps.to_vec();
        gaps.sort_by_key(|gap| gap.offset);
        for gap in gaps {
            self.miss(gap.offset, gap.end(), sample_rate);
        }
        self.end = frames;
        let rate = u64::from(sample_rate.max(1));
        self.running = (frames / rate) as usize;
        self.unsaved = self.running;
        self.found = frames.div_ceil(rate) as usize;
        self.mark();
    }

    /// Notes that the storage has all the audio so far.
    pub fn mark(&mut self) {
        self.mark = Mark {
            running: self.running,
            heard: self.heard,
            levels: self.tracks.iter().map(|t| (t.peak, t.squares)).collect(),
            end: self.end,
            gaps: self.gaps.len(),
            last_gap: self.gaps.last().copied(),
        };
    }

    /// Forgets the audio since the last mark, because the files lost it. The
    /// next block then makes a gap of it.
    pub fn cut(&mut self) {
        let mark = std::mem::take(&mut self.mark);
        (self.running, self.heard, self.end) = (mark.running, mark.heard, mark.end);
        self.gaps.truncate(mark.gaps);
        if let (Some(last), Some(was)) = (self.gaps.last_mut(), mark.last_gap) {
            *last = was;
        }
        let levels = mark.levels.iter().copied().chain(iter::repeat((0.0, 0.0)));
        for (track, level) in self.tracks.iter_mut().zip(levels) {
            (track.peak, track.squares) = level;
            track.seconds.truncate(self.running);
        }
        self.unsaved = self.unsaved.min(self.running);
        let earlier = self.earlier.iter().find(|(at, _)| *at == self.running);
        if self.heard > 0 {
            self.settle();
        } else if let Some((second, values)) = earlier.cloned() {
            self.put(second, &values);
        }
        self.mark();
    }

    fn miss(&mut self, start: u64, end: u64, sample_rate: u32) {
        let rate = u64::from(sample_rate.max(1));
        let (first, end) = (start / rate, end.div_ceil(rate));
        match self.gaps.last_mut() {
            Some((last, seconds)) if first < *last + *seconds => {
                *seconds = (*seconds).max(end.saturating_sub(*last));
            }
            _ if end > first => self.gaps.push((first, end - first)),
            _ => {}
        }
    }

    /// Adds one block that starts at `offset`. `samples` has the frames of
    /// the first track, then those of the second, and so on. Returns the sum
    /// of the squares of each track.
    pub fn hear(&mut self, offset: u64, rate: u32, frames: usize, samples: &[f32]) -> Vec<f64> {
        let mut sums = vec![0.0; self.tracks.len()];
        if offset > self.end {
            self.miss(self.end, offset, rate);
        }
        self.end = offset + frames as u64;
        let rate = u64::from(rate.max(1));
        let mut done = 0;
        // A block can have the end of one second and the start of another.
        while done < frames {
            let position = offset + done as u64;
            self.go_to((position / rate) as usize);
            let part = (rate - position % rate).min((frames - done) as u64) as usize;
            for (index, (track, sum)) in self.tracks.iter_mut().zip(&mut sums).enumerate() {
                let start = index * frames + done;
                let mut squares = 0.0;
                for sample in samples.get(start..start + part).unwrap_or_default() {
                    let level = finite(*sample);
                    track.peak = track.peak.max(level);
                    squares += f64::from(level) * f64::from(level);
                }
                track.squares += squares;
                *sum += squares;
            }
            self.heard += part as u64;
            done += part;
        }
        self.settle();
        sums
    }

    fn go_to(&mut self, second: usize) {
        if second != self.running {
            self.settle();
            (self.running, self.heard) = (second, 0);
            for track in &mut self.tracks {
                (track.peak, track.squares) = (0.0, 0.0);
            }
        }
    }

    /// Gives the running second its values so far.
    fn settle(&mut self) {
        if self.heard == 0 {
            return;
        }
        let heard = self.heard as f64;
        let mut values: Vec<Loudness> = self
            .tracks
            .iter()
            .map(|track| {
                let mean = (track.squares / heard).sqrt();
                [Tenths::new(track.peak.into()), Tenths::new(mean)]
            })
            .collect();
        for (_, earlier) in self.earlier.iter().filter(|(at, _)| *at == self.running) {
            for (value, earlier) in values.iter_mut().zip(earlier) {
                *value = louder(*value, *earlier);
            }
        }
        self.put(self.running, &values);
    }

    fn put(&mut self, second: usize, values: &[Loudness]) {
        if (second + 1) * self.tracks.len() > self.most_values {
            if self.until.is_none_or(|until| until > second as u32) {
                self.until = Some(second as u32);
            }
            return;
        }
        for (track, value) in self.tracks.iter_mut().zip(values) {
            if track.seconds.len() <= second {
                track.seconds.resize(second + 1, SILENT);
            }
            if let Some(there) = track.seconds.get_mut(second) {
                *there = *value;
            }
        }
    }

    /// Takes a line that an earlier recorder wrote.
    pub fn restore(&mut self, line: &Line) {
        let Line::Tracks {
            second,
            peaks,
            means,
        } = line
        else {
            return;
        };
        let values: Vec<Loudness> = peaks
            .iter()
            .zip(means)
            .map(|(peak, mean)| [Tenths::read(*peak), Tenths::read(*mean)])
            .collect();
        let second = *second as usize;
        self.written = self.written.max(second + 1);
        if second >= self.found {
            return;
        }
        // The writer can be ahead of the thread that restores, so only the
        // second in which the earlier recorder ended can have both.
        self.earlier
            .retain(|(at, _)| *at + 1 >= second && *at != second);
        self.earlier.push((second, values.clone()));
        if second == self.running && self.heard > 0 {
            self.settle();
        } else {
            self.put(second, &values);
        }
    }

    /// Returns a line for each second that the journal doesn't have yet. The
    /// running one comes again when it has ended.
    pub fn unsaved(&mut self) -> Vec<Line> {
        let level = |value: Loudness| (value[0].decibels(), value[1].decibels());
        let end = self.seconds();
        let lines = (self.unsaved..end.max(self.written))
            .filter_map(|second| {
                let value = |track: &Track| track.seconds.get(second).copied();
                let values = self.tracks.iter().map(|t| value(t).unwrap_or(SILENT));
                let values: Vec<Loudness> = values.collect();
                // A gap can have a day of these. They only have to replace
                // what the journal said before the files lost it.
                if second >= self.written && values.iter().all(|value| *value == SILENT) {
                    return None;
                }
                let (peaks, means) = values.into_iter().map(level).unzip();
                Some(Line::Tracks {
                    second: second as u32,
                    peaks,
                    means,
                })
            })
            .collect();
        self.unsaved = self.unsaved.max(self.running);
        self.written = end;
        lines
    }

    pub fn gaps(&self) -> &[(u64, u64)] {
        &self.gaps
    }

    pub fn until(&self) -> Option<u32> {
        self.until
    }

    /// The seconds for which there is a value.
    pub fn seconds(&self) -> usize {
        self.tracks
            .iter()
            .map(|t| t.seconds.len())
            .max()
            .unwrap_or(0)
    }

    /// The first `seconds` peaks and means of one track.
    pub fn copy(&self, track: usize, seconds: usize) -> (Vec<Tenths>, Vec<Tenths>) {
        let values = self.tracks.get(track).map_or(&[][..], |t| &t.seconds);
        (0..seconds)
            .map(|second| values.get(second).copied().unwrap_or(SILENT))
            .map(|[peak, mean]| (peak, mean))
            .unzip()
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn copy(tracks: &Tracks, track: usize) -> [Vec<Option<f64>>; 2] {
        let (peaks, means) = tracks.copy(track, tracks.seconds());
        [peaks, means].map(|values| values.iter().map(|value| value.decibels()).collect())
    }

    #[test]
    fn a_block_over_the_end_of_a_second_counts_in_both() {
        let mut tracks = Tracks::new(2);
        let samples = [0.5, 0.5, 0.1, 0.1, 0.0, 0.0, 0.0, -1.0];
        let sums = tracks.hear(8, 10, 4, &samples);
        assert_eq!(copy(&tracks, 0)[0], [Some(-6.0), Some(-20.0)]);
        assert_eq!(copy(&tracks, 1), [[None, Some(0.0)], [None, Some(-3.0)]]);
        assert!((sums[0] - 0.52).abs() < 1e-6 && sums[1] == 1.0, "{sums:?}");
    }

    #[test]
    fn a_mean_covers_all_blocks_of_its_second() {
        let mut tracks = Tracks::new(1);
        tracks.hear(0, 10, 5, &[1.0; 5]);
        assert_eq!(copy(&tracks, 0), [[Some(0.0)], [Some(0.0)]]);
        tracks.hear(5, 10, 5, &[0.0; 5]);
        assert_eq!(copy(&tracks, 0), [[Some(0.0)], [Some(-3.0)]]);
    }

    #[test]
    fn a_second_without_audio_has_no_level_and_is_a_gap() {
        let mut tracks = Tracks::new(1);
        tracks.hear(0, 10, 10, &[1.0; 10]);
        tracks.hear(35, 10, 5, &[1.0; 5]);
        assert_eq!(copy(&tracks, 0)[0], [Some(0.0), None, None, Some(0.0)]);
        assert_eq!(tracks.gaps(), [(1, 3)]);
        // Another gap in the same second is the same entry.
        tracks.hear(42, 10, 1, &[1.0]);
        tracks.hear(45, 10, 5, &[1.0; 5]);
        assert_eq!(tracks.gaps(), [(1, 3), (4, 1)]);
    }

    #[test]
    fn each_second_is_saved_again_until_it_has_ended() {
        let mut tracks = Tracks::new(1);
        let mut seconds = |offset| {
            tracks.hear(offset, 10, 5, &[1.0; 5]);
            let second = |line| match line {
                Line::Tracks { second, .. } => second,
                Line::Notes { .. } => unreachable!("tracks have no notes"),
            };
            tracks.unsaved().into_iter().map(second).collect::<Vec<_>>()
        };
        assert_eq!(seconds(0), [0]);
        assert_eq!(seconds(5), [0]);
        // The second between them has no audio.
        assert_eq!(seconds(20), [0, 2]);
    }

    #[test]
    fn a_cut_brings_back_the_second_and_the_gaps_of_the_last_mark() {
        let mut tracks = Tracks::new(1);
        tracks.hear(0, 10, 10, &[1.0; 10]);
        tracks.hear(15, 10, 1, &[0.1]);
        tracks.mark();
        let (levels, gaps) = (copy(&tracks, 0), tracks.gaps().to_vec());
        let mut journal = tracks.unsaved();
        for _ in 0..2 {
            tracks.hear(18, 10, 22, &[1.0; 22]);
            assert_eq!(tracks.gaps(), [(1, 1)]);
            tracks.hear(55, 10, 5, &[1.0; 5]);
            journal.extend(tracks.unsaved());
            tracks.cut();
            assert_eq!(
                (copy(&tracks, 0), tracks.gaps()),
                (levels.clone(), &gaps[..])
            );
        }
        tracks.hear(80, 10, 10, &[1.0; 10]);
        assert_eq!(tracks.gaps(), [(1, 7)]);
        journal.extend(tracks.unsaved());

        // A later recorder finds the same in the journal.
        let mut later = Tracks::new(1);
        later.begin(90, 10, &[]);
        journal.iter().for_each(|line| later.restore(line));
        assert_eq!(copy(&later, 0), copy(&tracks, 0));
    }

    #[test]
    fn audio_that_the_files_do_not_have_is_not_restored() {
        let line = |second| Line::Tracks {
            second,
            peaks: vec![Some(0.0)],
            means: vec![Some(0.0)],
        };
        let journal = [line(0), line(1), line(2)];
        let mut tracks = Tracks::new(1);
        // The recorder before this one lost its last two seconds.
        tracks.begin(10, 10, &[]);
        journal.iter().for_each(|line| tracks.restore(line));
        assert_eq!(tracks.seconds(), 1);
        tracks.hear(40, 10, 10, &[1.0; 10]);
        let more = tracks.unsaved();

        let mut later = Tracks::new(1);
        later.begin(50, 10, &[]);
        journal
            .iter()
            .chain(&more)
            .for_each(|line| later.restore(line));
        let want = [Some(0.0), None, None, None, Some(0.0)];
        assert_eq!(copy(&later, 0)[0], want);
    }

    #[test]
    fn a_second_that_two_recorders_heard_has_the_louder_values() {
        let line = Line::Tracks {
            second: 1,
            peaks: vec![Some(-3.0)],
            means: vec![Some(-40.0)],
        };
        let want = [[None, Some(-3.0)], [None, Some(-20.0)]];
        // The writer's thread doesn't wait for the restore.
        for restore_first in [true, false] {
            let mut tracks = Tracks::new(1);
            tracks.begin(12, 10, &[]);
            if restore_first {
                tracks.restore(&line);
            }
            tracks.hear(15, 10, 2, &[0.1; 2]);
            if !restore_first {
                tracks.restore(&line);
            }
            tracks.hear(17, 10, 2, &[0.1; 2]);
            assert_eq!(copy(&tracks, 0), want);
        }
    }
}
