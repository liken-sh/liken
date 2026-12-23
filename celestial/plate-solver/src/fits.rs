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

    /// Reads the pixels of a window, row by row, in place of what `pixels`
    /// has. A caller that reads many windows needs the memory of one. A pixel
    /// with no value is NaN.
    pub fn read(&self, window: Window, pixels: &mut Vec<f32>) -> io::Result<()> {
        pixels.clear();
        pixels.reserve(window.width() * window.height());
        let bytes = self.sample.bytes();
        let mut row = vec![0; window.width() * bytes];
        for y in window.top..window.bottom {
            let at = self.data + ((y * self.width + window.left) * bytes) as u64;
            self.file.read_exact_at(&mut row, at)?;
            self.decode(&row, pixels);
        }
        Ok(())
    }

    /// Adds the values of a row's samples to `pixels`. The first two are the
    /// formats of most frames, and the compiler converts several of their
    /// samples at once, because the loop has nothing to decide.
    fn decode(&self, row: &[u8], pixels: &mut Vec<f32>) {
        match (self.sample, self.blank, self.scale, self.zero) {
            // The unsigned 16-bit integers of a camera. An f32 has the sum
            // exactly.
            (Sample::I16, None, 1.0, 32768.0) => {
                let (samples, _) = row.as_chunks::<2>();
                let value = |sample| (i32::from(i16::from_be_bytes(sample)) + 32768) as f32;
                pixels.extend(samples.iter().map(|sample| value(*sample)));
            }
            (Sample::F32, _, 1.0, 0.0) => {
                let (samples, _) = row.as_chunks::<4>();
                pixels.extend(samples.iter().map(|sample| f32::from_be_bytes(*sample)));
            }
            _ => {
                let samples = row.chunks_exact(self.sample.bytes());
                pixels.extend(samples.map(|sample| self.value(sample)));
            }
        }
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

#[cfg(test)]
mod tests {
    use std::io::Write;

    use super::*;

    /// The pixels of an image 3 wide and 1 high with these cards and samples.
    fn pixels(cards: &[&str], samples: &[u8]) -> Vec<f32> {
        let size = ["SIMPLE  = T", "NAXIS   = 2", "NAXIS1  = 3", "NAXIS2  = 1"];
        let cards = size.iter().chain(cards).chain(&["END"]);
        let header: String = cards.map(|card| format!("{card:80}")).collect();
        let mut file = tempfile::tempfile().unwrap();
        write!(file, "{header:BLOCK$}").unwrap();
        file.write_all(samples).unwrap();
        let image = Image::open(file).unwrap();
        let window = Window {
            left: 0,
            top: 0,
            right: 3,
            bottom: 1,
        };
        // What it has from another window is gone.
        let mut pixels = vec![9.0];
        image.read(window, &mut pixels).unwrap();
        pixels
    }

    #[test]
    fn samples_have_the_offset_and_the_scale_of_the_header() {
        let integers = [-32768_i16, 0, 32767].map(i16::to_be_bytes).concat();
        let bitpix = "BITPIX  = 16";
        assert_eq!(
            pixels(&[bitpix, "BZERO   = 32768"], &integers),
            [0.0, 32768.0, 65535.0]
        );
        assert_eq!(
            pixels(&[bitpix, "BZERO   = 1", "BSCALE  = 2"], &integers),
            [-65535.0, 1.0, 65535.0]
        );
        let floats = [-1.5_f32, 0.0, 7.25].map(f32::to_be_bytes).concat();
        let bitpix = "BITPIX  = -32";
        assert_eq!(pixels(&[bitpix], &floats), [-1.5, 0.0, 7.25]);
        assert_eq!(pixels(&[bitpix, "BSCALE  = 2"], &floats), [-3.0, 0.0, 14.5]);
    }

    #[test]
    fn the_blank_integer_has_no_value() {
        let integers = [-32768_i16, 0, 5].map(i16::to_be_bytes).concat();
        let cards = ["BITPIX  = 16", "BZERO   = 32768", "BLANK   = -32768"];
        let pixels = pixels(&cards, &integers);
        assert!(pixels[0].is_nan());
        assert_eq!(pixels[1..], [32768.0, 32773.0]);
    }
}
