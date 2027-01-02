//! The subtitle streams that are pictures: PGS of a Blu-ray, and VobSub of a DVD. A player puts such
//! a picture where the disc put it, so these numbers say on which row the last line of a stream is,
//! and how tall a line is. media-operator then draws it on the same row and in the same size as every
//! other subtitle.
//!
//! The decoders make the top row and the lines of text out of each picture. So a measurement keeps a
//! few numbers for each cue and no picture.

pub mod packets;
mod pgs;
mod vobsub;
pub mod windows;

/// A pixel with at least this alpha, of 255, is ink. A pixel of VobSub has 4 bits of alpha, which the
/// decoder multiplies by 17, so 8 of 15 is ink.
const INK: u8 = 128;
/// The fewest cues in the lower half that give the numbers of a stream. On the tracks that plan 97
/// has, the bottom of the ink of any 10 of them was within a row of that of ten minutes of cues.
const FEWEST_LOWER: usize = 10;
/// A run of rows with ink that has this many tenths of the median line is two or more lines that
/// touch. They touch only where a letter that goes down meets one that goes up, so the run has nearly
/// the height of two lines. A line of a script with marks above and below it, such as Thai, is less
/// tall than that.
const TOUCHING: i64 = 17;

/// A row of a picture: the largest alpha, the number of pixels with ink, and the first and the last
/// of them.
#[derive(Clone, Copy, Default)]
struct Row {
    alpha: u8,
    ink: u32,
    first: u32,
    last: u32,
}

impl Row {
    /// Adds a run of pixels with one alpha.
    fn paint(&mut self, x: u32, run: u32, alpha: u8) {
        if run == 0 {
            return;
        }
        self.alpha = self.alpha.max(alpha);
        if alpha < INK {
            return;
        }
        if self.ink == 0 {
            self.first = x;
        }
        self.ink += run;
        self.last = self.last.max(x + run - 1);
    }

    /// Whether there is only ink between the first and the last pixel with ink. A row of letters has
    /// clear pixels between them. A row of a picture, or of a box behind the text, usually has none.
    fn has_no_gap(self) -> bool {
        self.ink > 0 && self.ink == self.last - self.first + 1
    }
}

/// A line of text in a picture, in rows of the canvas: its first one, and the one after its last.
#[derive(Clone, Copy, Debug, PartialEq)]
struct Line {
    start: i64,
    end: i64,
}

/// A picture as mpv gets it, as far as the measurement needs it.
#[derive(Debug, PartialEq)]
struct Picture {
    canvas_height: i64,
    /// The row of the canvas that its first row is on.
    top: i64,
    /// Its lines of text, from the top down.
    lines: Vec<Line>,
}

impl Picture {
    /// The rows are those of the canvas from `y` on. FFmpeg crops a picture of VobSub to the first row
    /// with any alpha before mpv gets it, so such a picture starts there. One of PGS keeps its clear
    /// rows.
    fn of(canvas_height: i64, y: i64, rows: &[Row], is_cropped: bool) -> Self {
        let clear = rows
            .iter()
            .position(|row| row.alpha > 0)
            .filter(|_| is_cropped);
        let mut lines = Vec::new();
        let mut at = 0;
        for run in rows.chunk_by(|a, b| (a.ink > 0) == (b.ink > 0)) {
            if run[0].ink > 0 && is_text(run, canvas_height) {
                lines.push(Line {
                    start: y + at,
                    end: y + at + run.len() as i64,
                });
            }
            at += run.len() as i64;
        }
        Self {
            canvas_height,
            top: y + clear.unwrap_or_default() as i64,
            lines,
        }
    }
}

/// Whether a run of rows with ink can be a line of text. It is a picture, or a box behind the text,
/// when three of each four of its rows have no gap, or when it is taller than a quarter of the canvas.
/// A line of letters has gaps in most of its rows, also with a thick outline. Plan 97 has the tracks
/// that set the limits.
fn is_text(run: &[Row], canvas_height: i64) -> bool {
    let rows = run.len() as i64;
    let without_gap = run.iter().filter(|row| row.has_no_gap()).count() as i64;
    4 * rows <= canvas_height && 4 * without_gap < 3 * rows
}

/// What a stream is measured as, in rows of its own canvas.
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Measurement {
    pub canvas_height: i64,
    pub line_height: i64,
    /// The row under the last line.
    pub ink_bottom: i64,
}

/// The cues of a stream that were read: the height of every line, and the last line of each cue in
/// the lower half.
#[derive(Default)]
struct Cues {
    /// That of the first cue.
    canvas_height: i64,
    heights: Vec<i64>,
    lower: Vec<Line>,
}

impl Cues {
    /// Counts a picture. One with no line of text is no cue. mpv moves only a picture that starts in
    /// the lower half of the canvas (`get_bitmaps` in its `sub/sd_lavc.c`), so only those count as
    /// lower cues.
    fn add(&mut self, picture: &Picture) {
        let Some(last) = picture.lines.last() else {
            return;
        };
        if self.canvas_height == 0 {
            self.canvas_height = picture.canvas_height;
        }
        self.heights
            .extend(picture.lines.iter().map(|line| line.end - line.start));
        if picture.top >= picture.canvas_height / 2 {
            self.lower.push(*last);
        }
    }

    /// The numbers of the stream. None with too few lower cues.
    ///
    /// Lines that touch are in neither number. The height of a line is the 90th percentile of the
    /// others. The bottom of the ink is the median of the last lines that are that tall, less a row,
    /// because about a third of the last lines have no letter that goes down, and end 11 to 14 rows
    /// higher. With that rule the median settles after about 10 cues, and without it after about 80.
    /// Every last line counts when there is no such one.
    fn measurement(&self) -> Option<Measurement> {
        if self.lower.len() < FEWEST_LOWER || self.canvas_height <= 0 {
            return None;
        }
        let mut heights = self.heights.clone();
        heights.sort_unstable();
        let median = heights[heights.len() / 2];
        let is_one_line = |height: i64| 10 * height < TOUCHING * median;
        heights.retain(|height| is_one_line(*height));
        let line_height = heights[(9 * heights.len()).div_ceil(10) - 1];
        let is_full = |line: &&Line| {
            (line_height - 1..).contains(&(line.end - line.start))
                && is_one_line(line.end - line.start)
        };
        let mut bottoms: Vec<i64> = self
            .lower
            .iter()
            .filter(is_full)
            .map(|line| line.end)
            .collect();
        if bottoms.is_empty() {
            bottoms = self.lower.iter().map(|line| line.end).collect();
        }
        bottoms.sort_unstable();
        Some(Measurement {
            canvas_height: self.canvas_height,
            line_height,
            ink_bottom: bottoms[bottoms.len() / 2],
        })
    }
}

/// A number of 16 bits. The caller knows that the data has it.
fn u16_at(data: &[u8], at: usize) -> u16 {
    u16::from_be_bytes([data[at], data[at + 1]])
}

#[cfg(test)]
mod tests;
