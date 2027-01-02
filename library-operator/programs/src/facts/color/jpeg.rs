//! Reads the JPEG of a sheet of tiles into the samples that `image/jpeg` of Go reads from it.
//!
//! The measurement of the colors counts how many pictures are under a limit, and another decoder
//! can move a picture that is close to it. What the catalog and the ledgers have was counted from
//! these samples, so they have to stay the same. A usual decoder also keeps the picture two or three
//! times over, and this one holds the samples alone.
//!
//! It reads the JPEG that programs write for tiles: sequential, with 8 bits for each sample, gray or
//! in three components. A progressive one or one in four inks is an error.

mod entropy;
mod inverse;
mod scan;

use std::fmt;
use std::io::{self, BufRead};

use entropy::{Codes, Input};
use scan::{Scan, scanned};

// The second bytes of the markers.
const BASELINE: u8 = 0xc0;
const EXTENDED: u8 = 0xc1;
const PROGRESSIVE: u8 = 0xc2;
const HUFFMAN_TABLES: u8 = 0xc4;
const FIRST_RESTART: u8 = 0xd0;
const LAST_RESTART: u8 = 0xd7;
const START: u8 = 0xd8;
const END: u8 = 0xd9;
const SCAN: u8 = 0xda;
const QUANTIZATION_TABLES: u8 = 0xdb;
const RESTART_INTERVAL: u8 = 0xdd;
const FIRST_APPLICATION: u8 = 0xe0;
const ADOBE: u8 = 0xee;
const LAST_APPLICATION: u8 = 0xef;
const COMMENT: u8 = 0xfe;

/// Why a file is no picture.
#[derive(Debug)]
pub enum Broken {
    Read(io::Error),
    Format(&'static str),
    Unsupported(&'static str),
    /// A progressive one, or one in four inks.
    Costly,
}

impl Broken {
    fn format(what: &'static str) -> Self {
        Broken::Format(what)
    }
}

impl From<io::Error> for Broken {
    fn from(error: io::Error) -> Self {
        Broken::Read(error)
    }
}

impl fmt::Display for Broken {
    fn fmt(&self, text: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            Broken::Read(error) if error.kind() == io::ErrorKind::UnexpectedEof => {
                text.write_str("unexpected EOF")
            }
            Broken::Read(error) => error.fmt(text),
            Broken::Format(what) => write!(text, "invalid JPEG format: {what}"),
            Broken::Unsupported(what) => write!(text, "unsupported JPEG feature: {what}"),
            Broken::Costly => text.write_str("the sheet is a progressive JPEG or one in four inks"),
        }
    }
}

/// What the three numbers of a pixel are.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Colors {
    Gray,
    /// Light, and the two differences of blue and red from it.
    YCbCr,
    Rgb,
}

/// The samples of a picture.
pub struct Picture {
    pub width: usize,
    pub height: usize,
    pub colors: Colors,
    /// One for a gray picture, and three for the others.
    planes: Vec<Plane>,
}

impl Picture {
    /// One component at one pixel.
    pub fn sample(&self, plane: usize, x: usize, y: usize) -> u8 {
        let plane = &self.planes[plane];
        plane.samples[y / plane.high * plane.stride + x / plane.wide]
    }
}

/// The samples of one component. A sample covers a rectangle of pixels.
struct Plane {
    samples: Vec<u8>,
    stride: usize,
    wide: usize,
    high: usize,
}

/// One component as the frame states it.
struct Component {
    id: u8,
    /// How many blocks of it a unit of the file has, side by side and one above the other.
    across: usize,
    down: usize,
    table: usize,
}

struct Frame {
    baseline: bool,
    width: usize,
    height: usize,
    /// The most blocks of a component in a unit.
    across: usize,
    down: usize,
    components: Vec<Component>,
}

impl Frame {
    fn units_across(&self) -> usize {
        self.width.div_ceil(8 * self.across)
    }

    fn units_down(&self) -> usize {
        self.height.div_ceil(8 * self.down)
    }

    fn planes(&self) -> Vec<Plane> {
        let plane = |component: &Component| {
            let stride = 8 * component.across * self.units_across();
            Plane {
                samples: vec![0; stride * 8 * component.down * self.units_down()],
                stride,
                wide: self.across / component.across,
                high: self.down / component.down,
            }
        };
        self.components.iter().map(plane).collect()
    }
}

/// Reads a whole picture. Nothing bounds its size here, so look at the frame header first.
pub fn read(from: impl BufRead) -> Result<Picture, Broken> {
    Reader {
        input: Input::new(from),
        frame: None,
        planes: Vec::new(),
        quantization: [[0; 64]; 4],
        codes: Default::default(),
        restart: 0,
        jfif: false,
        adobe: None,
    }
    .read()
}

struct Reader<R> {
    input: Input<R>,
    frame: Option<Frame>,
    /// None until the first scan.
    planes: Vec<Plane>,
    quantization: [[i32; 64]; 4],
    /// The tables for the first coefficient of a block, and those for the others.
    codes: [[Option<Codes>; 4]; 2],
    /// After how many units the file starts anew, or 0.
    restart: usize,
    jfif: bool,
    /// What the block of a program by Adobe says of the components. 0 is RGB.
    adobe: Option<u8>,
}

impl<R: BufRead> Reader<R> {
    fn read(mut self) -> Result<Picture, Broken> {
        let mut start = [0; 2];
        self.input.fill(&mut start)?;
        if start != [0xff, START] {
            return Err(Broken::format("missing SOI marker"));
        }
        loop {
            let marker = self.input.next_marker()?;
            match marker {
                END => return self.picture(),
                // One after the last scan is a mistake that does no harm.
                FIRST_RESTART..=LAST_RESTART => continue,
                _ => {}
            }
            let mut length = [0; 2];
            self.input.fill(&mut length)?;
            let length = usize::from(u16::from_be_bytes(length))
                .checked_sub(2)
                .ok_or(Broken::format("short segment length"))?;
            match marker {
                PROGRESSIVE if self.frame.is_none() => return Err(Broken::Costly),
                BASELINE | EXTENDED | PROGRESSIVE => self.frame(marker == BASELINE, length)?,
                HUFFMAN_TABLES => self.huffman_tables(length)?,
                QUANTIZATION_TABLES => self.quantization_tables(length)?,
                SCAN => self.scan(length)?,
                RESTART_INTERVAL => self.restart_interval(length)?,
                FIRST_APPLICATION if length >= 5 => {
                    self.jfif = self.segment(length)?.starts_with(b"JFIF\0");
                }
                ADOBE if length >= 12 => {
                    let segment = self.segment(length)?;
                    if segment.starts_with(b"Adobe") {
                        self.adobe = Some(segment[11]);
                    }
                }
                FIRST_APPLICATION..=LAST_APPLICATION | COMMENT => {
                    self.input.skip(length as u64)?;
                }
                0..BASELINE => return Err(Broken::format("unknown marker")),
                _ => return Err(Broken::Unsupported("unknown marker")),
            }
        }
    }

    /// The bytes of a segment, which are fewer than 65,536.
    fn segment(&mut self, length: usize) -> Result<Vec<u8>, Broken> {
        let mut segment = vec![0; length];
        self.input.fill(&mut segment)?;
        Ok(segment)
    }

    fn picture(self) -> Result<Picture, Broken> {
        let Some(frame) = self.frame.filter(|_| !self.planes.is_empty()) else {
            return Err(Broken::format("missing SOS marker"));
        };
        let colors = match &frame.components[..] {
            [red, green, blue] => {
                let named = [red.id, green.id, blue.id] == *b"RGB";
                if self.jfif || !(self.adobe == Some(0) || named) {
                    Colors::YCbCr
                } else if (green.across, green.down) != (blue.across, blue.down)
                    || red.across % green.across != 0
                    || red.down % green.down != 0
                {
                    return Err(Broken::Unsupported("luma/chroma subsampling ratio"));
                } else {
                    Colors::Rgb
                }
            }
            _ => Colors::Gray,
        };
        Ok(Picture {
            width: frame.width,
            height: frame.height,
            colors,
            planes: self.planes,
        })
    }

    fn frame(&mut self, baseline: bool, length: usize) -> Result<(), Broken> {
        if self.frame.is_some() {
            return Err(Broken::format("multiple SOF markers"));
        }
        let count = match length {
            9 => 1,
            15 => 3,
            18 => return Err(Broken::Costly),
            _ => return Err(Broken::Unsupported("number of components")),
        };
        let segment = self.segment(length)?;
        if segment[0] != 8 {
            return Err(Broken::Unsupported("precision"));
        }
        if segment[5] != count {
            return Err(Broken::format("SOF has wrong length"));
        }
        let mut components: Vec<Component> = Vec::new();
        for stated in segment[6..].as_chunks::<3>().0 {
            let [id, factors, table] = [stated[0], stated[1], stated[2]];
            if components.iter().any(|earlier| earlier.id == id) {
                return Err(Broken::format("repeated component identifier"));
            }
            if table > 3 {
                return Err(Broken::format("bad Tq value"));
            }
            let (across, down) = (usize::from(factors >> 4), usize::from(factors & 0x0f));
            if !(1..=4).contains(&across) || !(1..=4).contains(&down) {
                return Err(Broken::format("luma/chroma subsampling ratio"));
            }
            if across == 3 || down == 3 {
                return Err(Broken::Unsupported("luma/chroma subsampling ratio"));
            }
            // The blocks of a single component come row after row, whatever it states.
            let (across, down) = if count == 1 { (1, 1) } else { (across, down) };
            components.push(Component {
                id,
                across,
                down,
                table: usize::from(table),
            });
        }
        // Each factor is 1, 2, or 4, so the largest is a multiple of every other.
        let most = |of: fn(&Component) -> usize| components.iter().map(of).max().unwrap_or(1);
        self.frame = Some(Frame {
            baseline,
            width: usize::from(u16::from_be_bytes([segment[3], segment[4]])),
            height: usize::from(u16::from_be_bytes([segment[1], segment[2]])),
            across: most(|component| component.across),
            down: most(|component| component.down),
            components,
        });
        Ok(())
    }

    fn quantization_tables(&mut self, length: usize) -> Result<(), Broken> {
        let segment = self.segment(length)?;
        let mut left = &segment[..];
        while let Some((&kind, rest)) = left.split_first() {
            let table = self
                .quantization
                .get_mut(usize::from(kind & 0x0f))
                .ok_or(Broken::format("bad Tq value"))?;
            let width = match kind >> 4 {
                0 => 1,
                1 => 2,
                _ => return Err(Broken::format("bad Pq value")),
            };
            let (values, rest) = rest
                .split_at_checked(64 * width)
                .ok_or(Broken::format("DQT has wrong length"))?;
            for (into, value) in table.iter_mut().zip(values.chunks_exact(width)) {
                *into = value
                    .iter()
                    .fold(0, |sum, &byte| sum << 8 | i32::from(byte));
            }
            left = rest;
        }
        Ok(())
    }

    fn huffman_tables(&mut self, length: usize) -> Result<(), Broken> {
        const WRONG: Broken = Broken::Format("DHT has wrong length");
        let segment = self.segment(length)?;
        let mut left = &segment[..];
        while !left.is_empty() {
            let (head, rest) = left.split_first_chunk::<17>().ok_or(WRONG)?;
            let (kind, place) = (usize::from(head[0] >> 4), usize::from(head[0] & 0x0f));
            if kind > 1 {
                return Err(Broken::format("bad Tc value"));
            }
            let baseline = self.frame.as_ref().is_some_and(|frame| frame.baseline);
            if place > 3 || (baseline && place > 1) {
                return Err(Broken::format("bad Th value"));
            }
            let counts = head.last_chunk::<16>().ok_or(WRONG)?;
            let count: usize = counts.iter().copied().map(usize::from).sum();
            if count == 0 {
                return Err(Broken::format("Huffman table has zero length"));
            }
            if count > 256 {
                return Err(Broken::format("Huffman table has excessive length"));
            }
            let (symbols, rest) = rest.split_at_checked(count).ok_or(WRONG)?;
            self.codes[kind][place] = Some(Codes::new(counts, symbols.to_vec()));
            left = rest;
        }
        Ok(())
    }

    fn restart_interval(&mut self, length: usize) -> Result<(), Broken> {
        if length != 2 {
            return Err(Broken::format("DRI has wrong length"));
        }
        let segment = self.segment(length)?;
        self.restart = usize::from(u16::from_be_bytes([segment[0], segment[1]]));
        Ok(())
    }

    fn scan(&mut self, length: usize) -> Result<(), Broken> {
        let Some(frame) = &self.frame else {
            return Err(Broken::format("missing SOF marker"));
        };
        if length < 6 || length > 4 + 2 * frame.components.len() || !length.is_multiple_of(2) {
            return Err(Broken::format("SOS has wrong length"));
        }
        let mut segment = vec![0; length];
        self.input.fill(&mut segment)?;
        let scanned = scanned(frame, &segment)?;
        if self.planes.is_empty() {
            self.planes = frame.planes();
        }
        Scan {
            frame,
            scanned: &scanned,
            quantization: &self.quantization,
            codes: &self.codes,
            restart: self.restart,
            firsts: [0; 3],
            empty_blocks: 0,
        }
        .read(&mut self.input, &mut self.planes)
    }
}
