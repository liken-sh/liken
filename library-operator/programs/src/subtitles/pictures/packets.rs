//! The packets of the subtitle streams, as ffprobe writes them: a JSON document with a list. A window
//! has thousands of packets, so this reads them one at a time, and can stop after any.

use std::borrow::Cow;
use std::fmt;
use std::io::BufRead;

use serde::de::{DeserializeSeed, Deserializer, Error, IgnoredAny, MapAccess, SeqAccess, Visitor};
use serde::{Deserialize, de};

/// A packet of a subtitle stream.
#[derive(Default, Deserialize)]
#[serde(default)]
pub struct Packet {
    /// The index of the stream in the file.
    #[serde(rename = "stream_index")]
    pub stream: i64,
    /// In seconds.
    #[serde(rename = "pts_time")]
    pub time: String,
    /// None for a dump that can't be read.
    #[serde(deserialize_with = "dump")]
    pub data: Option<Vec<u8>>,
}

/// Gives each packet of an answer to `each` as it arrives, until that returns false. It says whether
/// it returned false. An answer with no list is a window with no packet.
pub fn read(
    answer: impl BufRead,
    each: &mut dyn FnMut(Packet) -> bool,
) -> Result<bool, serde_json::Error> {
    let mut list = List {
        each,
        is_stopped: false,
        is_read: false,
    };
    let mut answer = answer;
    if is_empty(&mut answer).map_err(serde_json::Error::io)? {
        return Ok(false);
    }
    let read = Document(&mut list).deserialize(&mut serde_json::Deserializer::from_reader(answer));
    // The error that stops the read, and the end of a document after its list, are no errors.
    if list.is_stopped || list.is_read {
        return Ok(list.is_stopped);
    }
    read.map(|()| false)
}

/// Whether there is nothing but white space.
fn is_empty(answer: &mut impl BufRead) -> std::io::Result<bool> {
    loop {
        let data = answer.fill_buf()?;
        if data.is_empty() {
            return Ok(true);
        }
        let space = data
            .iter()
            .take_while(|byte| byte.is_ascii_whitespace())
            .count();
        let is_all = space == data.len();
        answer.consume(space);
        if !is_all {
            return Ok(false);
        }
    }
}

struct List<'a> {
    each: &'a mut dyn FnMut(Packet) -> bool,
    is_stopped: bool,
    is_read: bool,
}

/// The document around the list.
struct Document<'l, 'a>(&'l mut List<'a>);

impl<'de> DeserializeSeed<'de> for Document<'_, '_> {
    type Value = ();

    fn deserialize<D: Deserializer<'de>>(self, from: D) -> Result<(), D::Error> {
        from.deserialize_map(self)
    }
}

impl<'de> Visitor<'de> for Document<'_, '_> {
    type Value = ();

    fn expecting(&self, text: &mut fmt::Formatter) -> fmt::Result {
        text.write_str("the answer of ffprobe")
    }

    fn visit_map<A: MapAccess<'de>>(self, mut map: A) -> Result<(), A::Error> {
        while let Some(key) = map.next_key::<String>()? {
            if key == "packets" {
                return map.next_value_seed(self.0);
            }
            map.next_value::<IgnoredAny>()?;
        }
        Ok(())
    }
}

impl<'de> DeserializeSeed<'de> for &mut List<'_> {
    type Value = ();

    fn deserialize<D: Deserializer<'de>>(self, from: D) -> Result<(), D::Error> {
        from.deserialize_seq(self)
    }
}

impl<'de> Visitor<'de> for &mut List<'_> {
    type Value = ();

    fn expecting(&self, text: &mut fmt::Formatter) -> fmt::Result {
        text.write_str("a list of packets")
    }

    fn visit_seq<A: SeqAccess<'de>>(self, mut list: A) -> Result<(), A::Error> {
        while let Some(packet) = list.next_element()? {
            if !(self.each)(packet) {
                self.is_stopped = true;
                return Err(A::Error::custom("stopped"));
            }
        }
        self.is_read = true;
        Ok(())
    }
}

/// Reads the bytes out of the text of the dump, so that no copy of the text stays.
fn dump<'de, D: Deserializer<'de>>(from: D) -> Result<Option<Vec<u8>>, D::Error> {
    struct Dump;

    impl Visitor<'_> for Dump {
        type Value = Option<Vec<u8>>;

        fn expecting(&self, text: &mut fmt::Formatter) -> fmt::Result {
            text.write_str("a dump of bytes")
        }

        fn visit_str<E: de::Error>(self, text: &str) -> Result<Option<Vec<u8>>, E> {
            Ok(bytes(text))
        }
    }

    from.deserialize_str(Dump)
}

/// The bytes of a dump. Each line has an offset of 8 digits and a colon, 16 bytes in groups of two up
/// to column 50, and then the bytes as text.
fn bytes(dump: &str) -> Option<Vec<u8>> {
    let mut data = Vec::with_capacity(dump.len() / 4);
    for line in dump.as_bytes().split(|byte| *byte == b'\n') {
        if line.len() < 10 || line[8] != b':' {
            continue;
        }
        let digits: Cow<[u8]> = line[10..line.len().min(50)]
            .iter()
            .copied()
            .filter(|byte| *byte != b' ')
            .collect();
        let (pairs, rest) = digits.trim_ascii().as_chunks::<2>();
        if !rest.is_empty() {
            return None;
        }
        for [high, low] in pairs {
            data.push((digit(*high)? << 4) | digit(*low)?);
        }
    }
    Some(data)
}

fn digit(letter: u8) -> Option<u8> {
    char::from(letter).to_digit(16).map(|digit| digit as u8)
}
