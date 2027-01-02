//! The pictures of a PGS stream. A packet has the segments of a display set: a composition that
//! places objects on the canvas, palettes, the code of each object, and an end that shows the
//! composition.
//!
//! mpv gets its pictures from FFmpeg (`libavcodec/pgssubdec.c`), so this does what FFmpeg does where
//! the two could differ: a composition with another state than normal drops every palette and every
//! object, and nothing crops an object, even where the composition asks for it.
//!
//! Of a palette this keeps only the alpha, and it keeps the code of the objects of the current epoch
//! and of the cue on the screen. So its memory doesn't grow with the number of cues.

use std::collections::HashMap;
use std::rc::Rc;

use super::{Picture, Row, u16_at};

const PALETTE: u8 = 0x14;
const OBJECT: u8 = 0x15;
const COMPOSITION: u8 = 0x16;
const END: u8 = 0x80;

/// The alpha of each entry.
type Palette = [u8; 256];

#[derive(Default)]
pub struct Pgs {
    palettes: HashMap<u8, Palette>,
    objects: HashMap<u16, Rc<Object>>,
    composition: Option<Composition>,
    shown: Option<Shown>,
}

#[derive(Clone)]
struct Object {
    width: u32,
    height: usize,
    /// The runs of pixels. They can come in several segments.
    code: Vec<u8>,
    /// How many bytes of the code are still to come.
    missing: usize,
}

/// An object on the canvas.
#[derive(Clone, Copy, PartialEq)]
struct Placement {
    id: u16,
    x: u16,
    y: u16,
}

struct Composition {
    canvas_height: i64,
    palette: u8,
    placements: Vec<Placement>,
}

/// The cue on the screen.
struct Shown {
    canvas_height: i64,
    objects: Vec<(Placement, Rc<Object>)>,
    /// The palette with the most alpha of those that the cue had.
    palette: Palette,
}

impl Pgs {
    /// Reads a packet. It answers the pictures of the cues that the packet took off the screen.
    pub fn decode(&mut self, mut packet: &[u8]) -> Vec<Picture> {
        let mut done = Vec::new();
        while let Some((head, rest)) = packet.split_first_chunk::<3>() {
            let length = usize::from(u16_at(head, 1));
            let Some((body, after)) = rest.split_at_checked(length) else {
                break;
            };
            packet = after;
            match head[0] {
                COMPOSITION => self.compose(body),
                PALETTE => self.paint(body),
                OBJECT => self.define(body),
                END => done.extend(self.show()),
                _ => {}
            }
        }
        done
    }

    /// The pictures of the cue that is still on the screen when a window ends. The next packet can be
    /// minutes away, so nothing of the epoch stays.
    pub fn finish(&mut self) -> Vec<Picture> {
        std::mem::take(self).release()
    }

    /// Any state but normal starts an epoch, or is a place where a player can start to read.
    fn compose(&mut self, body: &[u8]) {
        let Some((head, mut placed)) = body.split_first_chunk::<11>() else {
            return;
        };
        if head[7] >> 6 != 0 {
            self.palettes.clear();
            self.objects.clear();
        }
        let mut placements = Vec::new();
        for _ in 0..head[10] {
            let Some((one, rest)) = placed.split_first_chunk::<8>() else {
                break;
            };
            placements.push(Placement {
                id: u16_at(one, 0),
                x: u16_at(one, 4),
                y: u16_at(one, 6),
            });
            let is_cropped = one[3] & 0x80 != 0;
            placed = rest.get(8..).filter(|_| is_cropped).unwrap_or(rest);
        }
        self.composition = Some(Composition {
            canvas_height: u16_at(head, 2).into(),
            palette: head[9],
            placements,
        });
    }

    /// Sets some entries of a palette. Each has five bytes: the entry, Y, Cr, Cb, and alpha.
    fn paint(&mut self, body: &[u8]) {
        let Some((head, entries)) = body.split_first_chunk::<2>() else {
            return;
        };
        let palette = self.palettes.entry(head[0]).or_insert([0; 256]);
        for [entry, _, _, _, alpha] in entries.as_chunks().0 {
            palette[usize::from(*entry)] = *alpha;
        }
    }

    /// Starts the code of an object, or goes on with it. The length in the first segment counts the
    /// four bytes of the width and the height too.
    fn define(&mut self, body: &[u8]) {
        let Some((head, more)) = body.split_first_chunk::<4>() else {
            return;
        };
        let id = u16_at(head, 0);
        if head[3] & 0x80 == 0 {
            if let Some(object) = self
                .objects
                .get_mut(&id)
                .filter(|object| !more.is_empty() && more.len() <= object.missing)
            {
                let object = Rc::make_mut(object);
                object.code.extend_from_slice(more);
                object.missing -= more.len();
            }
            return;
        }
        let Some((size, code)) = more.split_first_chunk::<7>() else {
            return;
        };
        let length = u32::from_be_bytes([0, size[0], size[1], size[2]]) as usize;
        let (width, height) = (u16_at(size, 3).into(), u16_at(size, 5).into());
        let Some(missing) = length.checked_sub(code.len() + 4) else {
            return;
        };
        if width != 0 && height != 0 {
            self.objects.insert(
                id,
                Rc::new(Object {
                    width,
                    height,
                    code: code.to_vec(),
                    missing,
                }),
            );
        }
    }

    /// Shows the composition. One with the same objects as the cue on the screen is the same cue: a
    /// fade sends another palette, and a place where a player can start to read sends the objects
    /// again. Any other one takes the cue off the screen, and puts a new one there when all of its
    /// objects are complete.
    fn show(&mut self) -> Vec<Picture> {
        let Some(composition) = self.composition.take() else {
            return Vec::new();
        };
        let complete = |placement: &Placement| {
            let object = self
                .objects
                .get(&placement.id)
                .filter(|object| object.missing == 0)?;
            Some((*placement, object.clone()))
        };
        let objects: Vec<_> = composition
            .placements
            .iter()
            .map(complete)
            .collect::<Option<_>>()
            .unwrap_or_default();
        let palette = self
            .palettes
            .get(&composition.palette)
            .copied()
            .unwrap_or([0; 256]);
        if let Some(shown) = self.shown.as_mut().filter(|shown| shown.has(&objects)) {
            if palette.iter().max() > shown.palette.iter().max() {
                shown.palette = palette;
            }
            return Vec::new();
        }
        let done = self.release();
        if !objects.is_empty() {
            self.shown = Some(Shown {
                canvas_height: composition.canvas_height,
                objects,
                palette,
            });
        }
        done
    }

    /// Takes the cue off the screen, and answers a picture for each of its objects.
    fn release(&mut self) -> Vec<Picture> {
        let Some(shown) = self.shown.take() else {
            return Vec::new();
        };
        let picture = |(placement, object): &(Placement, Rc<Object>)| {
            Picture::of(
                shown.canvas_height,
                placement.y.into(),
                &object.rows(&shown.palette),
                false,
            )
        };
        shown.objects.iter().map(picture).collect()
    }
}

impl Shown {
    fn has(&self, objects: &[(Placement, Rc<Object>)]) -> bool {
        let is_same = |own: &(Placement, Rc<Object>), other: &(Placement, Rc<Object>)| {
            own.0 == other.0 && own.1.code == other.1.code
        };
        objects.len() == self.objects.len()
            && self
                .objects
                .iter()
                .zip(objects)
                .all(|(own, other)| is_same(own, other))
    }
}

impl Object {
    /// The rows of the object. A byte that isn't zero is one pixel of that entry. After a zero comes a
    /// byte of flags: zero ends the line, 0x40 gives the run a length of 14 bits, and 0x80 names an
    /// entry, which is 0 otherwise. Pixels after the width and lines after the height are dropped.
    fn rows(&self, palette: &Palette) -> Vec<Row> {
        let mut rows = vec![Row::default(); self.height];
        let (mut x, mut y) = (0_u32, 0);
        let mut code = self.code.iter().copied();
        while y < self.height {
            let Some(mut entry) = code.next() else { break };
            let mut run = 1;
            if entry == 0 {
                let Some(flags) = code.next() else { break };
                if flags == 0 {
                    (x, y) = (0, y + 1);
                    continue;
                }
                run = u32::from(flags & 0x3f);
                if flags & 0x40 != 0 {
                    run = code.next().map_or(run, |low| run << 8 | u32::from(low));
                }
                if flags & 0x80 != 0 {
                    entry = code.next().unwrap_or(entry);
                }
            }
            if x < self.width {
                rows[y].paint(x, run.min(self.width - x), palette[usize::from(entry)]);
            }
            x = x.saturating_add(run);
        }
        rows
    }
}
