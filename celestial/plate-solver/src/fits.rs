//! Reads the pixels of the first image of a FITS file, a window at a
//! time, so the memory of a frame doesn't depend on the frame's size.

use std::fs::File;
use std::io;
use std::os::unix::fs::FileExt;

/// A FITS file is a sequence of blocks of this many bytes, and a header
/// is text cards of 80 characters.
const BLOCK: usize = 2880;
const CARD: usize = 80;

/// A header longer than this is not from a camera.
const MOST_HEADER_BLOCKS: usize = 200;

/// The longest side of a frame, in pixels, here and in a question to
/// `solve`. A search reads whole rows, so this bounds its memory.
pub const LONGEST_SIDE: usize = 100_000;

/// The most pixels of a frame. The time to read a frame grows with its
/// size, and the largest camera sensors have about 150 megapixels.
const MOST_PIXELS: u64 = 1 << 28;

/// Why a file is not a frame that this program can read.
#[derive(Debug)]
pub enum Error {
    Read(io::Error),
    /// The text says what is wrong with the file.
    Bad(String),
    /// The file ends before the frame that its header describes does.
    Unfinished(String),
}

impl From<io::Error> for Error {
    fn from(error: io::Error) -> Self {
        Self::Read(error)
    }
}

#[derive(Debug, Clone, Copy, PartialEq)]
enum Sample {
    U8,
    I16,
    I32,
    I64,
    F32,
    F64,
}

impl Sample {
    fn of(bitpix: i64) -> Option<Self> {
        Some(match bitpix {
            8 => Self::U8,
            16 => Self::I16,
            32 => Self::I32,
            64 => Self::I64,
            -32 => Self::F32,
            -64 => Self::F64,
            _ => return None,
        })
    }

    fn bytes(self) -> usize {
        match self {
            Self::U8 => 1,
            Self::I16 => 2,
            Self::I32 | Self::F32 => 4,
            Self::I64 | Self::F64 => 8,
        }
    }
}

/// The first image of a FITS file. Pixel (0, 0) is the first pixel in the
/// file, x is along `NAXIS1`, and y is along `NAXIS2`.
#[derive(Debug)]
pub struct Image {
    file: File,
    data: u64,
    sample: Sample,
    zero: f64,
    scale: f64,
    /// The integer that marks a pixel with no value.
    blank: Option<i64>,
    pub width: usize,
    pub height: usize,
}

/// A rectangle of an image, whose last column and row are excluded.
#[derive(Debug, Clone, Copy)]
pub struct Window {
    pub left: usize,
    pub top: usize,
    pub right: usize,
    pub bottom: usize,
}

impl Window {
    pub fn width(&self) -> usize {
        self.right - self.left
    }

    pub fn height(&self) -> usize {
        self.bottom - self.top
    }
}

impl Image {
    pub fn open(file: File) -> Result<Self, Error> {
        let header = Header::read(&file)?;
        let bitpix = header.integer("BITPIX")?;
        let sample = Sample::of(bitpix)
            .ok_or_else(|| Error::Bad(format!("BITPIX is {bitpix}, which FITS does not define")))?;
        let axes = header.integer("NAXIS")?;
        if !(2..=3).contains(&axes) {
            // A compressed frame has its image in an extension, and an empty
            // primary header.
            let error = format!("NAXIS is {axes}, so the first header does not describe an image");
            return Err(Error::Bad(error));
        }
        let (width, height) = (header.side("NAXIS1")?, header.side("NAXIS2")?);
        // A color image has a plane for each color, and the first is enough
        // to find the stars in.
        let planes = if axes == 3 { header.axis("NAXIS3")? } else { 1 };
        if width * height > MOST_PIXELS {
            let error = format!("{width} x {height} pixels is more than {MOST_PIXELS}");
            return Err(Error::Bad(error));
        }
        // The header can name any count of planes.
        let bytes = (width * height * sample.bytes() as u64).saturating_mul(planes);
        let needed = header.length.saturating_add(bytes);
        let length = file.metadata()?.len();
        if length < needed {
            let error = format!(
                "the file is truncated: it has {length} bytes, and its header describes {needed}"
            );
            return Err(Error::Unfinished(error));
        }
        Ok(Self {
            file,
            data: header.length,
            sample,
            zero: header.number("BZERO")?.unwrap_or(0.0),
            scale: header.number("BSCALE")?.unwrap_or(1.0),
            blank: header.number("BLANK")?.map(|blank| blank as i64),
            width: width as usize,
            height: height as usize,
        })
    }

    /// Reads the pixels of a window, row by row. A pixel with no value is NaN.
    pub fn read(&self, window: Window) -> io::Result<Vec<f32>> {
        let mut pixels = Vec::with_capacity(window.width() * window.height());
        let bytes = self.sample.bytes();
        let mut row = vec![0; window.width() * bytes];
        for y in window.top..window.bottom {
            let at = self.data + ((y * self.width + window.left) * bytes) as u64;
            self.file.read_exact_at(&mut row, at)?;
            pixels.extend(row.chunks_exact(bytes).map(|sample| self.value(sample)));
        }
        Ok(pixels)
    }

    fn value(&self, bytes: &[u8]) -> f32 {
        // chunks_exact gives every slice the length of the sample.
        fn array<const N: usize>(bytes: &[u8]) -> [u8; N] {
            let mut array = [0; N];
            array.copy_from_slice(bytes);
            array
        }
        let integer = match self.sample {
            Sample::U8 => i64::from(bytes[0]),
            Sample::I16 => i64::from(i16::from_be_bytes(array(bytes))),
            Sample::I32 => i64::from(i32::from_be_bytes(array(bytes))),
            Sample::I64 => i64::from_be_bytes(array(bytes)),
            Sample::F32 => {
                let value = f64::from(f32::from_be_bytes(array(bytes)));
                return (value * self.scale + self.zero) as f32;
            }
            Sample::F64 => {
                let value = f64::from_be_bytes(array(bytes));
                return (value * self.scale + self.zero) as f32;
            }
        };
        if self.blank == Some(integer) {
            return f32::NAN;
        }
        (integer as f64 * self.scale + self.zero) as f32
    }
}

struct Header {
    text: Vec<u8>,
    /// Where the data starts, in bytes.
    length: u64,
}

impl Header {
    fn read(file: &File) -> Result<Self, Error> {
        let mut text = Vec::new();
        let mut block = [0; BLOCK];
        for n in 0..MOST_HEADER_BLOCKS {
            match file.read_exact_at(&mut block, (n * BLOCK) as u64) {
                Ok(()) => {}
                Err(error) if error.kind() == io::ErrorKind::UnexpectedEof => {
                    let error = "the file ends before its FITS header does";
                    return Err(Error::Unfinished(error.into()));
                }
                Err(error) => return Err(error.into()),
            }
            if n == 0 && !block.starts_with(b"SIMPLE  =") {
                return Err(Error::Bad("the file is not FITS".into()));
            }
            text.extend_from_slice(&block);
            if cards(&block).any(|card| keyword(card) == b"END") {
                let length = text.len() as u64;
                return Ok(Self { text, length });
            }
        }
        let error = format!("the header has no END in its first {MOST_HEADER_BLOCKS} blocks");
        Err(Error::Bad(error))
    }

    /// The text of a card's value, without its comment.
    fn value(&self, key: &str) -> Option<String> {
        let card = cards(&self.text)
            .take_while(|card| keyword(*card) != b"END")
            .find(|card| keyword(*card) == key.as_bytes() && card[8..10] == *b"= ")?;
        let value = String::from_utf8_lossy(&card[10..]);
        Some(value.split('/').next()?.trim().to_string())
    }

    fn integer(&self, key: &str) -> Result<i64, Error> {
        let value = self.value(key);
        let value = value.ok_or_else(|| Error::Bad(format!("the header has no {key}")))?;
        value
            .parse()
            .map_err(|_| Error::Bad(format!("{key} is {value:?}, which is not an integer")))
    }

    fn axis(&self, key: &str) -> Result<u64, Error> {
        let pixels = self.integer(key)?;
        match u64::try_from(pixels) {
            Ok(pixels) if pixels > 0 => Ok(pixels),
            _ => Err(Error::Bad(format!(
                "{key} is {pixels}, and an image needs at least 1"
            ))),
        }
    }

    /// The length of a side of the frame.
    fn side(&self, key: &str) -> Result<u64, Error> {
        let pixels = self.axis(key)?;
        if pixels > LONGEST_SIDE as u64 {
            let error = format!("{key} is {pixels}, and a side has at most {LONGEST_SIDE} pixels");
            return Err(Error::Bad(error));
        }
        Ok(pixels)
    }

    fn number(&self, key: &str) -> Result<Option<f64>, Error> {
        let Some(value) = self.value(key) else {
            return Ok(None);
        };
        // FITS also allows a D for the exponent.
        match value.replace(['D', 'd'], "E").parse::<f64>() {
            Ok(number) if number.is_finite() => Ok(Some(number)),
            _ => Err(Error::Bad(format!(
                "{key} is {value:?}, which is not a number"
            ))),
        }
    }
}

/// The cards of whole blocks.
fn cards(blocks: &[u8]) -> impl Iterator<Item = &[u8; CARD]> {
    blocks.as_chunks().0.iter()
}

fn keyword(card: &[u8]) -> &[u8] {
    card[..8].trim_ascii_end()
}
