//! Copies of the fonts whose subtitles would draw too small.
//!
//! libass scales a font until its box, usWinAscent plus usWinDescent in the OS/2 table, is as
//! tall as the size of the text. A font of a script with tall marks or deep stacks declares a
//! tall box, so its letters draw small beside those of Noto Sans: at 0.80 of the size in Hindi,
//! and at 0.54 in Tibetan. libass has no option for this. So a copy declares the box of Noto
//! Sans, the house font. Only those two numbers and the checksums differ from the file that
//! Noto publishes.

use std::fs;
use std::ops::Range;
use std::path::Path;

/// How much deeper the box of a stacked script is than the one of the house font, in font
/// sizes. The box is also the distance between two lines. In the house font's own box, the
/// stacks of one line touch the marks of the next.
const STACK_ROOM: f64 = 0.281;

/// The fonts of the scripts that put letters under each other.
const STACKED: [&str; 11] = [
    "NotoSansBalinese-Regular.ttf",
    "NotoSansGrantha-Regular.ttf",
    "NotoSansJavanese-Regular.ttf",
    "NotoSansKawi-Regular.ttf",
    "NotoSansMarchen-Regular.ttf",
    "NotoSansMyanmar-Regular.ttf",
    "NotoSansSoyombo-Regular.ttf",
    "NotoSansTaiTham-Regular.ttf",
    "NotoSansZanabazarSquare-Regular.ttf",
    "NotoSerifDivesAkuru-Regular.ttf",
    "NotoSerifTibetan-Regular.ttf",
];

/// The places of the fields in their tables, from the OpenType specification.
const HEAD_ADJUSTMENT: usize = 8;
const HEAD_UNITS: usize = 18;
const OS2_WIN_ASCENT: usize = 74;
const OS2_WIN_DESCENT: usize = 76;

/// What the checksum of a whole font is.
const WHOLE: u32 = 0xB1B0_AFBA;

/// Writes a copy of each font of `fonts` with a taller box than the house font to `copies`.
pub fn fit(house: &Path, fonts: &Path, copies: &Path) -> Result<(), String> {
    let want = read(house)?.reach();
    // Noto can rename a file. The build has to stop, or the script would draw small again.
    for name in STACKED {
        fs::metadata(fonts.join(name))
            .map_err(|error| format!("the font {name} of a stacked script: {error}"))?;
    }
    let listing = |error| format!("listing {}: {error}", fonts.display());
    for entry in fs::read_dir(fonts).map_err(listing)? {
        let path = entry.map_err(listing)?.path();
        if path.extension().is_none_or(|extension| extension != "ttf") {
            continue;
        }
        let mut font = read(&path)?;
        // A box that is 1% taller makes no difference on the screen.
        if font.reach().height() <= want.height() * 1.01 {
            continue;
        }
        let name = path.file_name().unwrap_or_default();
        let stacked = STACKED.iter().any(|known| name == *known);
        font.set_reach(Reach {
            ascent: want.ascent,
            descent: want.descent + if stacked { STACK_ROOM } else { 0.0 },
        });
        let copy = copies.join(name);
        fs::write(&copy, font.data)
            .map_err(|error| format!("writing {}: {error}", copy.display()))?;
    }
    Ok(())
}

fn read(path: &Path) -> Result<Font, String> {
    let named = |error: &dyn std::fmt::Display| format!("reading {}: {error}", path.display());
    let data = fs::read(path).map_err(|error| named(&error))?;
    Font::parse(data).map_err(|error| named(&error))
}

/// How far a font's box reaches over and under the baseline, in font sizes.
#[derive(Debug, Clone, Copy, PartialEq)]
struct Reach {
    ascent: f64,
    descent: f64,
}

impl Reach {
    fn height(self) -> f64 {
        self.ascent + self.descent
    }
}

/// A TrueType file with one font.
struct Font {
    data: Vec<u8>,
    head: Range<usize>,
    os2: Range<usize>,
    /// Where the directory at the start of the file has the checksum of the OS/2 table.
    os2_checksum: usize,
}

impl Font {
    fn parse(data: Vec<u8>) -> Result<Self, &'static str> {
        if data.len() < 12 || data[..4] != [0, 1, 0, 0] {
            return Err("the file is not a TrueType font");
        }
        let (mut head, mut os2, mut os2_checksum) = (0..0, 0..0, 0);
        for index in 0..usize::from(number(&data, 4)) {
            let record = 12 + 16 * index;
            if data.len() < record + 16 {
                return Err("the file ends in its table directory");
            }
            let start = word(&data[record + 8..]) as usize;
            let table = start..start + word(&data[record + 12..]) as usize;
            if data.len() < table.end {
                return Err("the file ends in one of its tables");
            }
            match &data[record..record + 4] {
                b"head" => head = table,
                b"OS/2" => (os2, os2_checksum) = (table, record + 4),
                _ => {}
            }
        }
        if head.len() < HEAD_UNITS + 2 || os2.len() < OS2_WIN_DESCENT + 2 {
            return Err("the font has no complete head and OS/2 tables");
        }
        Ok(Self {
            data,
            head,
            os2,
            os2_checksum,
        })
    }

    fn units(&self) -> f64 {
        number(&self.data, self.head.start + HEAD_UNITS).into()
    }

    fn reach(&self) -> Reach {
        let size = |field| f64::from(number(&self.data, self.os2.start + field)) / self.units();
        Reach {
            ascent: size(OS2_WIN_ASCENT),
            descent: size(OS2_WIN_DESCENT),
        }
    }

    /// Writes the box, and then the checksum of its table and the one of the whole file, which
    /// the head table has.
    fn set_reach(&mut self, reach: Reach) {
        let units = self.units();
        for (field, size) in [
            (OS2_WIN_ASCENT, reach.ascent),
            (OS2_WIN_DESCENT, reach.descent),
        ] {
            let value = (size * units).round() as u16;
            self.put(self.os2.start + field, &value.to_be_bytes());
        }
        let sum = checksum(&self.data[self.os2.clone()]);
        self.put(self.os2_checksum, &sum.to_be_bytes());

        let adjustment = self.head.start + HEAD_ADJUSTMENT;
        self.put(adjustment, &[0; 4]);
        let sum = WHOLE.wrapping_sub(checksum(&self.data));
        self.put(adjustment, &sum.to_be_bytes());
    }

    fn put(&mut self, at: usize, bytes: &[u8]) {
        self.data[at..at + bytes.len()].copy_from_slice(bytes);
    }
}

fn number(data: &[u8], at: usize) -> u16 {
    u16::from_be_bytes([data[at], data[at + 1]])
}

/// The first four bytes as a big-endian number, with zeros after the end of the data.
fn word(data: &[u8]) -> u32 {
    let mut bytes = [0; 4];
    let length = data.len().min(4);
    bytes[..length].copy_from_slice(&data[..length]);
    u32::from_be_bytes(bytes)
}

fn checksum(data: &[u8]) -> u32 {
    data.chunks(4)
        .fold(0, |sum, chunk| sum.wrapping_add(word(chunk)))
}

#[cfg(test)]
mod tests;
