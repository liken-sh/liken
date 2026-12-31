//! The history without the notes of the pads, which aren't music.
//!
//! The document of a long session has tens of megabytes. It goes through one instrument at a
//! time, and on another thread, because the page needs its next line meanwhile.

use std::fmt;
use std::io::{self, BufReader, BufWriter, Read, Write};

use bytes::{Buf, Bytes};
use futures::{Stream, stream};
use serde::Deserializer;
use serde::de::{DeserializeSeed, Error, MapAccess, SeqAccess, Visitor};
use serde_json::value::RawValue;
use tokio::sync::mpsc;

use super::Rest;
use crate::encoding;
use crate::room::pads::{PadWiring, PastInstrument};

/// How many parts wait on each side of the other thread.
const PARTS: usize = 4;
const PART: usize = 64 << 10;

type Part = io::Result<Bytes>;

/// Returns the document in parts. `begins` is what already came of it, and `opening` is an object
/// whose fields come before those of the document.
pub(super) fn without_pads(
    mut rest: Rest,
    begins: Bytes,
    opening: String,
    pads: PadWiring,
) -> impl Stream<Item = Part> + Send + 'static {
    let (arrives, document) = mpsc::channel(PARTS);
    let (out, parts) = mpsc::channel(PARTS);
    tokio::spawn(async move {
        // It ends when nobody reads the document any more.
        while let Some(part) = rest.part().await.transpose() {
            if arrives.send(part).await.is_err() {
                break;
            }
        }
    });
    tokio::task::spawn_blocking(move || {
        let document = BufReader::new(Arriving {
            document,
            part: begins,
        });
        let mut writer = BufWriter::with_capacity(PART, Leaving(out.clone()));
        let passed = pass(document, &mut writer, &opening, &pads);
        if let Err(why) = passed.and_then(|()| writer.flush()) {
            // The error breaks the connection. It fails when the screen has left already.
            let _ = out.blocking_send(Err(why));
        }
    });
    stream::unfold(parts, |mut parts| async move {
        let part = parts.recv().await?;
        Some((part, parts))
    })
}

fn pass(
    document: impl Read,
    out: &mut impl Write,
    opening: &str,
    pads: &PadWiring,
) -> io::Result<()> {
    out.write_all(opening.strip_suffix('}').unwrap_or(opening).as_bytes())?;
    let mut document = serde_json::Deserializer::from_reader(document);
    Fields { out, pads }.deserialize(&mut document)?;
    out.write_all(b"}")
}

struct Arriving {
    document: mpsc::Receiver<Part>,
    part: Bytes,
}

impl Read for Arriving {
    fn read(&mut self, buffer: &mut [u8]) -> io::Result<usize> {
        while self.part.is_empty() {
            match self.document.blocking_recv() {
                Some(part) => self.part = part?,
                None => return Ok(0),
            }
        }
        let length = buffer.len().min(self.part.len());
        self.part.copy_to_slice(&mut buffer[..length]);
        Ok(length)
    }
}

struct Leaving(mpsc::Sender<Part>);

impl Write for Leaving {
    fn write(&mut self, bytes: &[u8]) -> io::Result<usize> {
        let sent = self.0.blocking_send(Ok(Bytes::copy_from_slice(bytes)));
        sent.map_err(|_| io::ErrorKind::BrokenPipe)?;
        Ok(bytes.len())
    }

    fn flush(&mut self) -> io::Result<()> {
        Ok(())
    }
}

/// The fields of the document, each after a comma.
struct Fields<'a, W> {
    out: &'a mut W,
    pads: &'a PadWiring,
}

impl<'de, W: Write> DeserializeSeed<'de> for Fields<'_, W> {
    type Value = ();

    fn deserialize<D: Deserializer<'de>>(self, document: D) -> Result<(), D::Error> {
        document.deserialize_map(self)
    }
}

impl<'de, W: Write> Visitor<'de> for Fields<'_, W> {
    type Value = ();

    fn expecting(&self, text: &mut fmt::Formatter<'_>) -> fmt::Result {
        text.write_str("the history of a session")
    }

    fn visit_map<M: MapAccess<'de>>(self, mut fields: M) -> Result<(), M::Error> {
        while let Some(name) = fields.next_key::<String>()? {
            let quoted = encoding::to_string(&name).map_err(M::Error::custom)?;
            write!(self.out, ",{quoted}:").map_err(M::Error::custom)?;
            if name == "instruments" {
                let (out, pads) = (&mut *self.out, self.pads);
                fields.next_value_seed(Instruments { out, pads })?;
            } else {
                let value: Box<RawValue> = fields.next_value()?;
                let written = self.out.write_all(value.get().as_bytes());
                written.map_err(M::Error::custom)?;
            }
        }
        Ok(())
    }
}

struct Instruments<'a, W> {
    out: &'a mut W,
    pads: &'a PadWiring,
}

impl<'de, W: Write> DeserializeSeed<'de> for Instruments<'_, W> {
    type Value = ();

    fn deserialize<D: Deserializer<'de>>(self, list: D) -> Result<(), D::Error> {
        list.deserialize_any(self)
    }
}

impl<'de, W: Write> Visitor<'de> for Instruments<'_, W> {
    type Value = ();

    fn expecting(&self, text: &mut fmt::Formatter<'_>) -> fmt::Result {
        text.write_str("a list of instruments")
    }

    /// A recorder writes null when it has no notes yet.
    fn visit_unit<E: Error>(self) -> Result<(), E> {
        self.out.write_all(b"[]").map_err(E::custom)
    }

    fn visit_seq<S: SeqAccess<'de>>(self, mut list: S) -> Result<(), S::Error> {
        let mut between: &[u8] = b"[";
        while let Some(mut instrument) = list.next_element::<PastInstrument>()? {
            self.pads.take_past(&mut instrument);
            self.out.write_all(between).map_err(S::Error::custom)?;
            encoding::write(&mut *self.out, &instrument).map_err(S::Error::custom)?;
            between = b",";
        }
        let end: &[u8] = if between == b"[" { b"[]" } else { b"]" };
        self.out.write_all(end).map_err(S::Error::custom)
    }
}
