//! The ID3v2 tag at the start of a file: a header, and frames that each have a name, a size, and
//! some data. Of two frames with one name, the first one counts.
//!
//! One frame that cannot be read makes the whole tag unreadable, also a comment or a picture that
//! this program doesn't use. Frames after that one could start at the wrong place.

use std::io::Read;

use super::{Tags, trim};

/// The names of the frames in v2.2, v2.3, and v2.4 of the standard.
const NAMES: [&str; 3] = [
    "\
    BUF CNT COM CRA CRM ETC EQU GEO IPL LNK MCI MLL PIC POP REV RVA SLT STC TAL TBP TCM TCO \
    TCR TDA TDY TEN TFT TIM TKE TLA TLE TMT TOA TOF TOL TOR TOT TP1 TP2 TP3 TP4 TPA TPB TRC \
    TRD TRK TSI TSS TT1 TT2 TT3 TXT TXX TYE UFI ULT WAF WAR WAS WCM WCP WPB WXX",
    "\
    AENC APIC COMM COMR ENCR EQUA ETCO GEOB GRID IPLS LINK MCDI MLLT OWNE PRIV PCNT POPM POSS \
    RBUF RVAD RVRB SYLT SYTC TALB TBPM TCMP TCOM TCON TCOP TDAT TDLY TENC TEXT TFLT TIME TIT1 \
    TIT2 TIT3 TKEY TLAN TLEN TMED TOAL TOFN TOLY TOPE TORY TOWN TPE1 TPE2 TPE3 TPE4 TPOS TPUB \
    TRCK TRDA TRSN TRSO TSIZ TSO2 TSOC TSRC TSSE TYER TXXX UFID USER USLT WCOM WCOP WOAF WOAR \
    WOAS WORS WPAY WPUB WXXX",
    "\
    AENC APIC ASPI COMM COMR ENCR EQU2 ETCO GEOB GRID LINK MCDI MLLT OWNE PRIV PCNT POPM POSS \
    RBUF RVA2 RVRB SEEK SIGN SYLT SYTC TALB TBPM TCMP TCOM TCON TCOP TDEN TDLY TDOR TDRC TDRL \
    TDTG TENC TEXT TFLT TIPL TIT1 TIT2 TIT3 TKEY TLAN TLEN TMCL TMED TMOO TOAL TOFN TOLY TOPE \
    TOWN TPE1 TPE2 TPE3 TPE4 TPOS TPRO TPUB TRCK TRSN TRSO TSO2 TSOA TSOC TSOP TSOT TSRC TSSE \
    TSST TXXX UFID USER USLT WCOM WCOP WOAF WOAR WOAS WORS WPAY WPUB WXXX",
];

/// Reads the tag that a file starts with.
pub fn read(file: impl Read) -> Option<Tags> {
    let mut source = Source {
        file,
        unsynchronised: false,
        after_ff: false,
    };
    let header = source.take(10)?;
    let (version, flags) = (header[3], header[5]);
    let names = NAMES.get(usize::from(version).checked_sub(2)?)?;
    let wanted: [&[u8]; 4] = match version {
        2 => [b"TT2", b"TP1", b"TAL", b"TYE"],
        3 => [b"TIT2", b"TPE1", b"TALB", b"TYER"],
        _ => [b"TIT2", b"TPE1", b"TALB", b"TDRC"],
    };
    // Only the sizes of v2.4 have seven bits in each byte, as the size of the tag has.
    let bits = if version == 4 { 7 } else { 8 };
    let (size, mut offset) = (number(&header[6..], 7), 10);
    if flags & 0x40 != 0 && version > 2 {
        // In v2.4 the size includes its own four bytes.
        let included = if version == 4 { 4 } else { 0 };
        let length = number(&source.take(4)?, bits) - included;
        source.take(length)?;
        offset += length;
    }
    source.unsynchronised = flags & 0x80 != 0;

    let mut fields: [Option<Vec<u8>>; 4] = Default::default();
    while offset < size {
        // A name, a size, and two bytes of flags. v2.2 has three bytes for the first two each, and
        // no flags.
        let (width, header) = match version {
            2 => (3, source.take(6)?),
            _ => (4, source.take(10)?),
        };
        let name = &header[..width];
        let mut length = number(&header[width..2 * width], bits);
        let format = header.get(9).copied().unwrap_or(0);
        // Zeros fill the rest of the tag.
        if length == 0 {
            break;
        }
        offset += length + header.len() as i64;
        // Some programs fill the rest with other bytes, which give no real name.
        if offset > size && !names.split(' ').any(|known| known.as_bytes() == name) {
            break;
        }
        // A compressed or encrypted frame has more numbers in front of its data.
        let has = |v2_3: u8, v2_4: u8| format & if version == 3 { v2_3 } else { v2_4 } != 0;
        let (compressed, encrypted, measured) = (has(0x80, 0x08), has(0x40, 0x04), has(0, 0x01));
        if compressed && version == 3 {
            source.take(4)?;
            length -= 4;
        } else if measured {
            length = number(&source.take(4)?, 7);
        } else if compressed {
            return None;
        }
        if encrypted {
            source.take(1)?;
            length -= 1;
        }
        let data = source.take(length)?;
        if !is_valid(name, &data) {
            return None;
        }
        if let Some(index) = wanted.iter().position(|wanted| *wanted == name) {
            fields[index].get_or_insert_with(|| text(&data));
        }
    }
    let [title, artist, album, year] =
        fields.map(|field| trim(&field.unwrap_or_default()).to_vec());
    // The year of `1905-10-15` too.
    let year = match year.as_slice() {
        [year @ .., b'-', _, _, b'-', _, _] => super::number(year),
        year => super::number(year),
    };
    Some(Tags {
        title,
        artist,
        album,
        year,
    })
}

/// A file with an ID3v2 tag. In an unsynchronised tag, a zero follows each byte of 255, so that a
/// player of MPEG audio doesn't take the tag for sound. Those zeros are no part of the tag.
struct Source<File> {
    file: File,
    unsynchronised: bool,
    after_ff: bool,
}

impl<File: Read> Source<File> {
    /// The next bytes, or nothing when the file has fewer. A count below zero comes from a size
    /// that is too small for what it includes, and it takes no byte.
    fn take(&mut self, count: i64) -> Option<Vec<u8>> {
        let count = usize::try_from(count).unwrap_or(0);
        let mut bytes = Vec::new();
        while bytes.len() < count {
            let start = bytes.len();
            let missing = (count - start) as u64;
            if self
                .file
                .by_ref()
                .take(missing)
                .read_to_end(&mut bytes)
                .ok()?
                == 0
            {
                return None;
            }
            if self.unsynchronised {
                let read = bytes.split_off(start);
                for byte in read {
                    if !(self.after_ff && byte == 0) {
                        bytes.push(byte);
                    }
                    self.after_ff = byte == 0xff;
                }
            }
        }
        Some(bytes)
    }
}

/// A number with this many bits in each byte.
fn number(bytes: &[u8], bits: u8) -> i64 {
    let add = |number: i64, byte: &u8| number << bits | i64::from(*byte);
    bytes.iter().fold(0, add)
}

/// Whether the data of a frame has the parts that its name requires.
fn is_valid(name: &[u8], data: &[u8]) -> bool {
    let encoding = data.first().copied().unwrap_or(0);
    // A description and what follows it, from this byte on.
    let described = |start: usize| data.get(start..).map(|data| split(encoding, data));
    let decodes_both = |start: usize, value: u8| {
        described(start).is_some_and(|(description, text)| {
            decodes(encoding, description) && decodes(value, text.unwrap_or_default())
        })
    };
    let has_picture = |start: usize| {
        described(start).is_some_and(|(description, picture)| {
            decodes(encoding, description) && picture.is_some()
        })
    };
    match name {
        b"TXXX" | b"TXX" => decodes_both(1, encoding),
        b"WXXX" | b"WXX" => decodes_both(1, 0),
        b"COMM" | b"COM" | b"USLT" | b"ULT" => decodes_both(4, encoding),
        [b'T', ..] => decodes(encoding, data.get(1..).unwrap_or_default()),
        b"UFID" | b"UFI" => data.contains(&0),
        // The kind of file comes first, up to a zero, and then a byte for the kind of picture.
        b"APIC" => {
            let end = data.iter().skip(1).position(|&byte| byte == 0);
            end.is_some_and(|end| has_picture(end + 3))
        }
        b"PIC" => has_picture(5),
        _ => true,
    }
}

/// Splits a text from what follows it. One zero ends a text, or two when it is UTF-16. A third
/// zero belongs to the last character of the text.
fn split(encoding: u8, data: &[u8]) -> (&[u8], Option<&[u8]>) {
    let width = if is_utf16(encoding) { 2 } else { 1 };
    let Some(mut end) = data
        .windows(width)
        .position(|zeros| zeros.iter().all(|&byte| byte == 0))
    else {
        return (data, None);
    };
    let mut rest = &data[end + width..];
    let third = rest.first() == Some(&0);
    if third {
        rest = &rest[1..];
        end += 1;
    }
    (&data[..end], Some(rest))
}

fn is_utf16(encoding: u8) -> bool {
    encoding == 1 || encoding == 2
}

/// UTF-16 has two bytes for each unit. One single byte counts as an empty text.
fn decodes(encoding: u8, text: &[u8]) -> bool {
    !is_utf16(encoding) || text.len() < 2 || text.len().is_multiple_of(2)
}

/// The text of a frame in UTF-8. Its first byte is the encoding, and every zero goes away: some
/// programs end a text with one, and v2.4 puts one between two values.
fn text(data: &[u8]) -> Vec<u8> {
    let Some((&encoding, text)) = data.split_first() else {
        return Vec::new();
    };
    let mut text = match (encoding, text) {
        (1 | 2, [] | [_]) => Vec::new(),
        (1, [0xfe, 0xff, text @ ..]) | (2, text) => utf16(text, u16::from_be_bytes),
        (1, [0xff, 0xfe, text @ ..] | text) => utf16(text, u16::from_le_bytes),
        (3, text) => text.to_vec(),
        // ISO-8859-1 has the first 256 characters of Unicode.
        (_, text) => String::from_iter(text.iter().map(|&byte| char::from(byte))).into_bytes(),
    };
    text.retain(|&byte| byte != 0);
    text
}

fn utf16(text: &[u8], unit: fn([u8; 2]) -> u16) -> Vec<u8> {
    let units = text.as_chunks().0.iter().map(|&pair| unit(pair));
    char::decode_utf16(units)
        .map(|character| character.unwrap_or(char::REPLACEMENT_CHARACTER))
        .collect::<String>()
        .into_bytes()
}
