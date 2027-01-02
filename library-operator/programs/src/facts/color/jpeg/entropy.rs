//! The compressed data of a scan: the bytes up to the next marker, the bits in them, and the
//! Huffman codes.

use std::io::{self, BufRead, Read};

use super::Broken;

const LONGEST_CODE: usize = 16;
/// The codes up to this length are in a table of their own, because nearly every code is that short.
const SHORT: u32 = 8;

/// One Huffman table of a file.
pub struct Codes {
    /// For each value of the next 8 bits, the symbol and the length of its code. A length of 0 says
    /// that the code is longer.
    short: [(u8, u8); 1 << SHORT],
    symbols: Vec<u8>,
    /// For each length, the first code, the last one, and the place of the first one's symbol.
    /// Without a code of that length, the last one is -1.
    lengths: [(i32, i32, usize); LONGEST_CODE],
}

impl Codes {
    /// Makes the table from the number of codes of each length and the symbols in their order.
    pub fn new(counts: &[u8; LONGEST_CODE], symbols: Vec<u8>) -> Self {
        let mut codes = Codes {
            short: [(0, 0); 1 << SHORT],
            symbols,
            lengths: [(0, -1, 0); LONGEST_CODE],
        };
        let (mut code, mut place) = (0_i32, 0);
        for (at, &count) in counts.iter().enumerate() {
            let length = at as u32 + 1;
            if count > 0 {
                codes.lengths[at] = (code, code + i32::from(count) - 1, place);
            }
            for _ in 0..count {
                if length <= SHORT {
                    // A broken table can have more codes than bits for them.
                    let first = (code << (SHORT - length)) as usize & 0xff;
                    for entry in codes
                        .short
                        .iter_mut()
                        .skip(first)
                        .take(1 << (SHORT - length))
                    {
                        *entry = (codes.symbols[place], length as u8);
                    }
                }
                code += 1;
                place += 1;
            }
            code <<= 1;
        }
        codes
    }
}

/// The bytes of a file, and the bits of its scans.
pub struct Input<R> {
    from: R,
    /// The marker that ended the data of a scan, until someone takes it.
    marker: Option<u8>,
    /// The bits that were read and not used, in the lowest `count` bits.
    bits: u32,
    count: u32,
}

impl<R: BufRead> Input<R> {
    pub fn new(from: R) -> Self {
        Input {
            from,
            marker: None,
            bits: 0,
            count: 0,
        }
    }

    pub fn byte(&mut self) -> Result<u8, Broken> {
        let mut byte = [0];
        self.fill(&mut byte)?;
        Ok(byte[0])
    }

    pub fn fill(&mut self, into: &mut [u8]) -> Result<(), Broken> {
        self.from.read_exact(into).map_err(Broken::from)
    }

    pub fn skip(&mut self, count: u64) -> Result<(), Broken> {
        let skipped = io::copy(&mut self.from.by_ref().take(count), &mut io::sink())?;
        if skipped < count {
            return Err(Broken::from(io::Error::from(io::ErrorKind::UnexpectedEof)));
        }
        Ok(())
    }

    /// Reads on to the next marker, which is often the next two bytes. What is in between is no
    /// reason to refuse a file, and other decoders pass over it too.
    pub fn next_marker(&mut self) -> Result<u8, Broken> {
        self.drop_the_bits();
        loop {
            let mut marker = match self.marker.take() {
                Some(marker) => marker,
                None => {
                    while self.byte()? != 0xff {}
                    self.byte()?
                }
            };
            // A marker can have any number of these bytes before it.
            while marker == 0xff {
                marker = self.byte()?;
            }
            if marker != 0 {
                return Ok(marker);
            }
        }
    }

    /// The bits that fill up the last byte of a scan say nothing.
    fn drop_the_bits(&mut self) {
        (self.bits, self.count) = (0, 0);
    }

    /// Reads bytes until there are so many bits. A marker stays where it is.
    fn need(&mut self, count: u32) -> Result<(), Broken> {
        while self.count < count {
            if self.marker.is_some() {
                return Err(Broken::format("missing 0xff00 sequence"));
            }
            let byte = self.byte().map_err(short)?;
            if byte == 0xff {
                match self.byte().map_err(short)? {
                    0 => {}
                    marker => {
                        self.marker = Some(marker);
                        continue;
                    }
                }
            }
            self.bits = self.bits << 8 | u32::from(byte);
            self.count += 8;
        }
        Ok(())
    }

    /// The next bits as a number, at most 16 of them.
    pub fn number(&mut self, count: u32) -> Result<u32, Broken> {
        self.need(count)?;
        self.count -= count;
        Ok(self.bits >> self.count & ((1 << count) - 1))
    }

    /// The next bits as a coefficient. The lower half of the numbers stands for the negative ones.
    pub fn signed(&mut self, count: u32) -> Result<i32, Broken> {
        let number = self.number(count)? as i32;
        if count > 0 && number < 1 << (count - 1) {
            return Ok(number - (1 << count) + 1);
        }
        Ok(number)
    }

    /// The next symbol.
    pub fn symbol(&mut self, codes: &Codes) -> Result<u8, Broken> {
        // At the end of a scan there can be fewer bits than the table of the short codes takes.
        if self.need(SHORT).is_ok() {
            let next = self.bits >> (self.count - SHORT) & 0xff;
            let (symbol, length) = codes.short[next as usize];
            if length > 0 {
                self.count -= u32::from(length);
                return Ok(symbol);
            }
        }
        let mut code = 0;
        for (first, last, place) in codes.lengths {
            code = code << 1 | self.number(1)? as i32;
            if code <= last {
                return Ok(codes.symbols[place + (code - first) as usize]);
            }
        }
        Err(Broken::format("bad Huffman code"))
    }
}

/// A file that ends in the middle of a scan.
fn short(broken: Broken) -> Broken {
    match broken {
        Broken::Read(error) if error.kind() == io::ErrorKind::UnexpectedEof => {
            Broken::format("short Huffman data")
        }
        other => other,
    }
}
