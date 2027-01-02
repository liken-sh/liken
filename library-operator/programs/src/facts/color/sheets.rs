//! The sheets of tiles beside a video, and what their pictures show.

use std::ffi::OsString;
use std::fmt;
use std::fs::{self, File};
use std::io::{self, BufRead, BufReader, Seek, SeekFrom};
use std::path::{Path, PathBuf};

use super::jpeg::{self, Broken, Picture};
use super::tint::{Area, CELLS_HIGH, CELLS_WIDE, tint_of};
use crate::ending::{Ended, Ending};

/// The most pixels one sheet may have. A sheet comes from any program that can write to the volume,
/// and its size is known before it is decoded. This takes a ten by ten sheet of thumbnails 320
/// pixels wide in any shape up to a square.
const MOST_PIXELS: usize = 3200 * 3200;
const MOST_COMPONENTS: u8 = 3;

// The second byte of the marker that starts the frame header, for the first and the last of the
// kinds that a decoder can read.
const BASELINE: u8 = 0xc0;
const PROGRESSIVE: u8 = 0xc2;

/// How many pictures of a video are lit enough to count, and how many of those have no color.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub struct Measured {
    pub pictures: i64,
    pub colorless: i64,
}

/// Why the tiles of a video have no measurement.
#[derive(Debug)]
pub enum Unmeasured {
    /// The directory can't be read.
    Directory(io::Error),
    /// No folder in it has a sheet.
    NoSheets,
    Sheet {
        name: OsString,
        why: Why,
    },
    Ended(Ended),
}

/// What is wrong with one sheet.
#[derive(Debug)]
pub enum Why {
    Broken(Broken),
    /// The file ends before its frame header.
    NoFrame,
    Large {
        width: usize,
        height: usize,
    },
    Small {
        width: usize,
        height: usize,
        columns: usize,
        rows: usize,
    },
}

impl From<io::Error> for Why {
    fn from(error: io::Error) -> Self {
        Why::Broken(Broken::Read(error))
    }
}

impl From<Broken> for Why {
    fn from(broken: Broken) -> Self {
        Why::Broken(broken)
    }
}

impl fmt::Display for Why {
    fn fmt(&self, text: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            Why::Broken(broken) => broken.fmt(text),
            Why::NoFrame => text.write_str("EOF"),
            Why::Large { width, height } => {
                write!(
                    text,
                    "the sheet is larger than any tile layout: {width}x{height} pixels"
                )
            }
            Why::Small {
                width,
                height,
                columns,
                rows,
            } => write!(
                text,
                "a sheet of {width}x{height} pixels is too small for a grid of {columns}x{rows}"
            ),
        }
    }
}

impl fmt::Display for Unmeasured {
    fn fmt(&self, text: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            Unmeasured::Directory(error) => error.fmt(text),
            Unmeasured::NoSheets => text.write_str("the tile directory has no sheets"),
            Unmeasured::Sheet { name, why } => write!(text, "sheet {}: {why}", name.display()),
            Unmeasured::Ended(ended) => ended.fmt(text),
        }
    }
}

/// A folder of sheets, whose name is `<width> - <columns>x<rows>`.
#[derive(Debug, PartialEq, Eq)]
struct Layout {
    folder: PathBuf,
    width: usize,
    columns: usize,
    rows: usize,
}

/// Reads every sheet of one video, one at a time.
pub fn measure(directory: &Path, ending: &Ending) -> Result<Measured, Unmeasured> {
    let layout = narrowest(directory)?;
    let sheets = sheets_in(&layout.folder).map_err(Unmeasured::Directory)?;
    if sheets.is_empty() {
        return Err(Unmeasured::NoSheets);
    }
    let mut measured = Measured::default();
    for name in sheets {
        ending.check().map_err(Unmeasured::Ended)?;
        if let Err(why) = add(&mut measured, &layout.folder.join(&name), &layout) {
            return Err(Unmeasured::Sheet { name, why });
        }
    }
    Ok(measured)
}

/// The narrowest layout in a tile directory, because the measurement averages the pictures down and
/// a wider one says no more.
fn narrowest(directory: &Path) -> Result<Layout, Unmeasured> {
    let mut entries = fs::read_dir(directory)
        .and_then(Iterator::collect::<io::Result<Vec<_>>>)
        .map_err(Unmeasured::Directory)?;
    entries.sort_by_key(fs::DirEntry::file_name);
    let mut best: Option<Layout> = None;
    for entry in entries {
        let name = entry.file_name();
        let Some((width, columns, rows)) = layout_named(&name.to_string_lossy()) else {
            continue;
        };
        if !entry.file_type().is_ok_and(|kind| kind.is_dir()) {
            continue;
        }
        if best.as_ref().is_none_or(|best| width < best.width) {
            best = Some(Layout {
                folder: entry.path(),
                width,
                columns,
                rows,
            });
        }
    }
    best.ok_or(Unmeasured::NoSheets)
}

/// Reads the name of a layout. What comes after the numbers doesn't matter.
fn layout_named(name: &str) -> Option<(usize, usize, usize)> {
    let (width, rest) = number(name)?;
    let (columns, rest) = number(rest.strip_prefix(" - ")?)?;
    let (rows, _) = number(rest.strip_prefix('x')?)?;
    Some((width, columns, rows))
}

/// The number at the start of a text, if it isn't 0.
fn number(text: &str) -> Option<(usize, &str)> {
    let end = text
        .find(|letter: char| !letter.is_ascii_digit())
        .unwrap_or(text.len());
    let number = text[..end]
        .parse::<u32>()
        .ok()
        .filter(|number| *number > 0)?;
    Some((number as usize, &text[end..]))
}

/// The sheets of one folder in the order of the film. Their names are numbers.
fn sheets_in(folder: &Path) -> io::Result<Vec<OsString>> {
    let mut sheets = Vec::new();
    for entry in fs::read_dir(folder)? {
        let entry = entry?;
        let name = entry.file_name();
        let number = name
            .to_str()
            .and_then(|name| name.strip_suffix(".jpg")?.parse::<i64>().ok());
        if let Some(number) = number
            && !entry.file_type().is_ok_and(|kind| kind.is_dir())
        {
            sheets.push((number, name));
        }
    }
    sheets.sort();
    Ok(sheets.into_iter().map(|(_, name)| name).collect())
}

fn add(measured: &mut Measured, path: &Path, layout: &Layout) -> Result<(), Why> {
    let sheet = open(path)?;
    let (width, height) = (sheet.width / layout.columns, sheet.height / layout.rows);
    if width < CELLS_WIDE || height < CELLS_HIGH {
        return Err(Why::Small {
            width: sheet.width,
            height: sheet.height,
            columns: layout.columns,
            rows: layout.rows,
        });
    }
    for row in 0..layout.rows {
        for column in 0..layout.columns {
            let area = Area {
                x: column * width,
                y: row * height,
                width,
                height,
            };
            if let Some(tint) = tint_of(&sheet, area) {
                measured.pictures += 1;
                measured.colorless += i64::from(tint.is_colorless());
            }
        }
    }
    Ok(())
}

/// Reads a sheet, once its frame header says that it fits in memory.
fn open(path: &Path) -> Result<Picture, Why> {
    let mut file = File::open(path)?;
    let frame = frame_of(&mut BufReader::new(&file)).map_err(|error| match error.kind() {
        io::ErrorKind::UnexpectedEof => Why::NoFrame,
        _ => error.into(),
    })?;
    if frame.progressive || frame.components > MOST_COMPONENTS {
        return Err(Broken::Costly.into());
    }
    if frame.width > MOST_PIXELS / frame.height.max(1) {
        return Err(Why::Large {
            width: frame.width,
            height: frame.height,
        });
    }
    file.seek(SeekFrom::Start(0))?;
    Ok(jpeg::read(BufReader::new(file))?)
}

/// What the frame header of a JPEG states.
#[derive(Debug, PartialEq, Eq)]
struct Frame {
    progressive: bool,
    width: usize,
    height: usize,
    /// One for gray, three for color, and four for the inks of a printer.
    components: u8,
}

/// Reads the markers of a JPEG up to its frame header. Each segment before it states its length.
fn frame_of(sheet: &mut impl BufRead) -> io::Result<Frame> {
    sheet.read_exact(&mut [0; 2])?;
    loop {
        let mut marker = [0];
        while marker != [0xff] {
            sheet.read_exact(&mut marker)?;
        }
        while marker == [0xff] {
            sheet.read_exact(&mut marker)?;
        }
        let mut length = [0; 2];
        sheet.read_exact(&mut length)?;
        if (BASELINE..=PROGRESSIVE).contains(&marker[0]) {
            // One byte of precision, the height, the width, and the components.
            let mut stated = [0; 6];
            sheet.read_exact(&mut stated)?;
            return Ok(Frame {
                progressive: marker[0] == PROGRESSIVE,
                height: usize::from(u16::from_be_bytes([stated[1], stated[2]])),
                width: usize::from(u16::from_be_bytes([stated[3], stated[4]])),
                components: stated[5],
            });
        }
        let rest = u64::from(u16::from_be_bytes(length)).saturating_sub(2);
        io::copy(&mut io::Read::take(&mut *sheet, rest), &mut io::sink())?;
    }
}

#[cfg(test)]
mod tests;
