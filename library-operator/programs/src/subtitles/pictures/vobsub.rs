//! The pictures of a VobSub stream. A packet has a unit: a picture in two interlaced fields of runs
//! with 2 bits for a pixel, and control sequences that name its area, the place of each field, and
//! the alpha of each of the four codes of a pixel.
//!
//! mpv gets its pictures from FFmpeg (`libavcodec/dvdsubdec.c`), so this does what FFmpeg does: a unit
//! with no alpha has that of the unit before, and a damaged one gives no picture. This reads the
//! units of a DVD. Those of an HD DVD give no picture.

use std::borrow::Cow;

use super::{Picture, Row, u16_at};

/// FFmpeg drops a unit that doesn't fit in 64 KiB.
const LARGEST: usize = 0x1_0000;

pub struct VobSub {
    /// ffprobe has it as the height of the stream, from the line `size` in the stream's extra data.
    canvas_height: i64,
    alpha: [u8; 4],
    /// The start of a unit that goes on in the next packet.
    pending: Vec<u8>,
}

/// The area that a control sequence names, and where the two fields start.
#[derive(Default)]
struct Area {
    x1: u32,
    y1: u32,
    x2: u32,
    y2: u32,
    fields: Option<[usize; 2]>,
}

impl VobSub {
    pub fn new(canvas_height: i64) -> Self {
        Self {
            canvas_height,
            alpha: [0; 4],
            pending: Vec::new(),
        }
    }

    /// Reads a packet, and answers the picture of the unit that it ends.
    pub fn decode(&mut self, packet: &[u8]) -> Option<Picture> {
        let mut pending = std::mem::take(&mut self.pending);
        let unit = if pending.is_empty() {
            Cow::Borrowed(packet)
        } else {
            pending.extend_from_slice(packet);
            Cow::Owned(pending)
        };
        if unit.len() >= 2 && usize::from(u16_at(&unit, 0)) > unit.len() {
            if unit.len() < LARGEST {
                self.pending = unit.into_owned();
            }
            return None;
        }
        self.picture(&unit)
    }

    /// Drops a unit whose end didn't come before the window ended.
    pub fn finish(&mut self) {
        self.pending = Vec::new();
    }

    /// Reads the control sequences in their order. Each one that names an area and both fields decodes
    /// the picture again, and the last one counts.
    fn picture(&mut self, unit: &[u8]) -> Option<Picture> {
        if unit.len() < 10 || u16_at(unit, 0) == 0 {
            return None;
        }
        let (mut rows, mut top) = (Vec::new(), 0);
        let mut at = usize::from(u16_at(unit, 2));
        while at > 0 && at < unit.len() - 4 {
            let next = usize::from(u16_at(unit, at + 2));
            let area = self.control(&unit[at + 4..])?;
            let fields = area.fields.unwrap_or_default();
            if fields.iter().any(|start| *start >= unit.len()) {
                return None;
            }
            if area.fields.is_some() && area.x2 >= area.x1 && area.y2 > area.y1 {
                rows = vec![Row::default(); (area.y2 - area.y1 + 1) as usize];
                for (first, start) in fields.into_iter().enumerate() {
                    self.field(
                        unit,
                        start,
                        area.x2 - area.x1 + 1,
                        rows.iter_mut().skip(first).step_by(2),
                    )?;
                }
                top = area.y1;
            }
            if next <= at {
                break;
            }
            at = next;
        }
        let is_shown = rows.iter().any(|row| row.alpha > 0);
        is_shown.then(|| Picture::of(self.canvas_height, top.into(), &rows, true))
    }

    /// Reads the commands of a sequence up to its end. None for a command that is cut short, which
    /// FFmpeg reads as a damaged unit. An unknown command ends the sequence.
    fn control(&mut self, mut commands: &[u8]) -> Option<Area> {
        let mut area = Area::default();
        while let Some((command, rest)) = commands.split_first() {
            let length = match command {
                0x00..=0x02 => 0,
                0x03 => 2,
                0x04 => 2,
                0x05 => 6,
                0x06 => 4,
                _ => break,
            };
            let (values, after) = rest.split_at_checked(length)?;
            match (command, values) {
                (0x04, [high, low]) => self.alpha = [low & 0x0f, low >> 4, high & 0x0f, high >> 4],
                (0x05, [a, b, c, d, e, f]) => {
                    let [a, b, c, d, e, f] = [a, b, c, d, e, f].map(|value| u32::from(*value));
                    (area.x1, area.x2) = (a << 4 | b >> 4, (b & 0x0f) << 8 | c);
                    (area.y1, area.y2) = (d << 4 | e >> 4, (e & 0x0f) << 8 | f);
                }
                (0x06, values) if values.len() == 4 => {
                    area.fields = Some([u16_at(values, 0).into(), u16_at(values, 2).into()]);
                }
                _ => {}
            }
            commands = after;
        }
        Some(area)
    }

    /// Decodes a field into its rows, which are every second one of the picture. Each row starts on a
    /// byte. A run has one to four nibbles: its length, and the code of the pixel in the low two bits.
    /// A run with no length fills the rest of the row. None for a run that is longer than that, and
    /// for a field that ends too early.
    fn field<'r>(
        &self,
        unit: &[u8],
        start: usize,
        width: u32,
        rows: impl Iterator<Item = &'r mut Row>,
    ) -> Option<()> {
        let mut nibbles = Nibbles {
            data: unit,
            at: start * 2,
        };
        for row in rows {
            let mut x = 0;
            while x < width {
                if nibbles.at > unit.len() * 2 {
                    return None;
                }
                let mut value = 0;
                for limit in [0x01, 0x04, 0x10, 0x40] {
                    if value >= limit {
                        break;
                    }
                    value = value << 4 | nibbles.next();
                }
                let run = match value >> 2 {
                    0 => width - x,
                    run if run > width - x => return None,
                    run => run,
                };
                row.paint(x, run, self.alpha[(value & 3) as usize] * 17);
                x += run;
            }
            nibbles.at = nibbles.at.next_multiple_of(2);
        }
        Some(())
    }
}

/// The nibbles of a unit, the high one of a byte first. After the end there are zeros, as in
/// FFmpeg's reader.
struct Nibbles<'a> {
    data: &'a [u8],
    /// The place, in nibbles.
    at: usize,
}

impl Nibbles<'_> {
    fn next(&mut self) -> u32 {
        let byte = self.data.get(self.at / 2).copied().unwrap_or_default();
        let is_high = self.at.is_multiple_of(2);
        self.at += 1;
        u32::from(if is_high { byte >> 4 } else { byte & 0x0f })
    }
}
