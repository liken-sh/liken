//! The data of a scan: the coefficients of each block, and the samples that they make.

use std::io::BufRead;

use super::entropy::{Codes, Input};
use super::inverse::{Block, EMPTY, transform};
use super::{Broken, Component, FIRST_RESTART, Frame, Plane};

/// The place of each coefficient in its block, in the order of the file.
const PLACES: [u8; 64] = [
    0, 1, 8, 16, 9, 2, 3, 10, 17, 24, 32, 25, 18, 11, 4, 5, 12, 19, 26, 33, 40, 48, 41, 34, 27, 20,
    13, 6, 7, 14, 21, 28, 35, 42, 49, 56, 57, 50, 43, 36, 29, 22, 15, 23, 30, 37, 44, 51, 58, 59,
    52, 45, 38, 31, 39, 46, 53, 60, 61, 54, 47, 55, 62, 63,
];

/// One component as a scan names it.
pub struct Scanned {
    component: usize,
    first_codes: usize,
    other_codes: usize,
}

/// Reads which components a scan has.
pub fn scanned(frame: &Frame, segment: &[u8]) -> Result<Vec<Scanned>, Broken> {
    let count = usize::from(segment[0]);
    if segment.len() != 4 + 2 * count {
        return Err(Broken::format(
            "SOS length inconsistent with number of components",
        ));
    }
    let mut scanned: Vec<Scanned> = Vec::new();
    for stated in segment[1..=2 * count].as_chunks::<2>().0 {
        let component = frame
            .components
            .iter()
            .position(|component| component.id == stated[0])
            .ok_or(Broken::format("unknown component selector"))?;
        if scanned.iter().any(|earlier| earlier.component == component) {
            return Err(Broken::format("repeated component selector"));
        }
        let (first_codes, other_codes) =
            (usize::from(stated[1] >> 4), usize::from(stated[1] & 0x0f));
        let last = if frame.baseline { 1 } else { 3 };
        if first_codes > last {
            return Err(Broken::format("bad Td value"));
        }
        if other_codes > last {
            return Err(Broken::format("bad Ta value"));
        }
        scanned.push(Scanned {
            component,
            first_codes,
            other_codes,
        });
    }
    let blocks = |one: &Scanned| {
        let component = &frame.components[one.component];
        component.across * component.down
    };
    if frame.components.len() > 1 && scanned.iter().map(blocks).sum::<usize>() > 10 {
        return Err(Broken::format("total sampling factors too large"));
    }
    Ok(scanned)
}

/// The data of one scan.
pub struct Scan<'a> {
    pub frame: &'a Frame,
    pub scanned: &'a [Scanned],
    pub quantization: &'a [[i32; 64]; 4],
    pub codes: &'a [[Option<Codes>; 4]; 2],
    pub restart: usize,
    /// The first coefficient of the last block of each component. The file has the difference.
    pub firsts: [i32; 3],
    /// How many of the next blocks have a first coefficient alone.
    pub empty_blocks: u32,
}

impl Scan<'_> {
    pub fn read<R: BufRead>(
        mut self,
        input: &mut Input<R>,
        planes: &mut [Plane],
    ) -> Result<(), Broken> {
        let units = self.frame.units_across() * self.frame.units_down();
        for unit in 0..units {
            for one in self.scanned {
                self.blocks_of(one, unit, input, &mut planes[one.component])?;
            }
            let read = unit + 1;
            if self.restart > 0 && read % self.restart == 0 && read < units {
                let expected = FIRST_RESTART + ((read / self.restart - 1) % 8) as u8;
                if input.next_marker()? != expected {
                    return Err(Broken::format("bad RST marker"));
                }
                self.firsts = [0; 3];
                self.empty_blocks = 0;
            }
        }
        Ok(())
    }

    /// Reads the blocks that one unit has of one component.
    fn blocks_of<R: BufRead>(
        &mut self,
        one: &Scanned,
        unit: usize,
        input: &mut Input<R>,
        plane: &mut Plane,
    ) -> Result<(), Broken> {
        let units_across = self.frame.units_across();
        let Component {
            across,
            down,
            table,
            ..
        } = self.frame.components[one.component];
        for block in 0..across * down {
            let (column, row) = if self.scanned.len() > 1 {
                let (unit_column, unit_row) = (unit % units_across, unit / units_across);
                (
                    across * unit_column + block % across,
                    down * unit_row + block / across,
                )
            } else {
                // A scan of one component has its blocks row after row, and has none for those
                // outside of the picture.
                let block = unit * across * down + block;
                let (column, row) = (
                    block % (units_across * across),
                    block / (units_across * across),
                );
                if column * 8 >= self.frame.width || row * 8 >= self.frame.height {
                    continue;
                }
                (column, row)
            };
            let mut values = self.block(one, input, &self.quantization[table])?;
            transform(&mut values);
            let corner = 8 * (row * plane.stride + column);
            for (line, values) in values.as_chunks::<8>().0.iter().enumerate() {
                let start = corner + line * plane.stride;
                for (sample, value) in plane.samples[start..start + 8].iter_mut().zip(values) {
                    *sample = value.0.saturating_add(128).clamp(0, 255) as u8;
                }
            }
        }
        Ok(())
    }

    /// Reads the coefficients of one block.
    fn block<R: BufRead>(
        &mut self,
        one: &Scanned,
        input: &mut Input<R>,
        quantization: &[i32; 64],
    ) -> Result<Block, Broken> {
        const NO_CODES: Broken = Broken::Format("uninitialized Huffman table");
        let first_codes = self.codes[0][one.first_codes].as_ref().ok_or(NO_CODES)?;
        let mut block = EMPTY;
        let mut put = |at: usize, value: i32| {
            block[usize::from(PLACES[at])].0 = value.wrapping_mul(quantization[at]);
        };
        let size = input.symbol(first_codes)?;
        if size > 16 {
            return Err(Broken::Unsupported("excessive DC component"));
        }
        let first = &mut self.firsts[one.component];
        *first = first.wrapping_add(input.signed(u32::from(size))?);
        put(0, *first);
        if self.empty_blocks > 0 {
            self.empty_blocks -= 1;
            return Ok(block);
        }
        let other_codes = self.codes[1][one.other_codes].as_ref().ok_or(NO_CODES)?;
        let mut at = 1;
        while at < 64 {
            let symbol = input.symbol(other_codes)?;
            let (zeros, size) = (usize::from(symbol >> 4), u32::from(symbol & 0x0f));
            match (zeros, size) {
                (15, 0) => at += 16,
                // The rest of the block is 0, and so can be the blocks after it.
                (_, 0) => {
                    self.empty_blocks = (1 << zeros | input.number(zeros as u32)?) - 1;
                    break;
                }
                _ => {
                    at += zeros;
                    if at > 63 {
                        break;
                    }
                    put(at, input.signed(size)?);
                    at += 1;
                }
            }
        }
        Ok(block)
    }
}
