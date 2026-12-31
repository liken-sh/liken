//! The history without the notes of the pads, which aren't music.
//!
//! The document of a long session has tens of megabytes, and the container has little memory. So
//! only one track or one second of the notes is in memory at a time. A track still grows with the
//! session, to about half a megabyte in 12 hours. All of it is on another thread, because the page
//! needs its next line meanwhile.

use std::fmt;
use std::io::{self, BufReader, BufWriter, Read, Write};

use bytes::{Buf, Bytes};
use futures::{Stream, stream};
use serde::Deserializer;
use serde::de::{DeserializeSeed, Error, MapAccess, SeqAccess, Visitor};
use serde_json::from_str;
use serde_json::value::RawValue;
use tokio::sync::mpsc;

use super::Rest;
use crate::encoding;
use crate::room::pads::{PadWiring, PastSecond};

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

pub(super) fn pass(
    document: impl Read,
    out: &mut impl Write,
    opening: &str,
    pads: &PadWiring,
) -> io::Result<()> {
    let mut passing = Passing {
        out,
        pads,
        held: opening.strip_suffix('}').unwrap_or(opening).to_owned(),
        written: 0,
        instrument: String::new(),
        channel: 0,
    };
    let mut document = serde_json::Deserializer::from_reader(document);
    let to = &mut passing;
    let place = Place::Document;
    Piece { place, to }.deserialize(&mut document)?;
    passing.write("")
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

/// The places of the document where much can come.
#[derive(Clone, Copy, PartialEq, Eq)]
enum Place {
    Document,
    Tracks,
    Instruments,
    Instrument,
    Channels,
    Channel,
    Seconds,
}

impl Place {
    /// Returns the place of a field. The other fields are short.
    fn field(self, name: &str) -> Option<Self> {
        match (self, name) {
            (Self::Document, "tracks") => Some(Self::Tracks),
            (Self::Document, "instruments") => Some(Self::Instruments),
            (Self::Instrument, "channels") => Some(Self::Channels),
            (Self::Channel, "seconds") => Some(Self::Seconds),
            _ => None,
        }
    }
}

/// The document on its way out.
struct Passing<'a, W> {
    out: &'a mut W,
    pads: &'a PadWiring,
    /// What goes out before the next track or second. Of a channel that has only pads, nothing
    /// ever does.
    held: String,
    /// Counts the tracks and the seconds that went out.
    written: usize,
    /// The instrument and the channel that the next second is of. The recorder writes both
    /// before the seconds.
    instrument: String,
    channel: i64,
}

impl<W: Write> Passing<'_, W> {
    fn write(&mut self, text: &str) -> io::Result<()> {
        self.held.push_str(text);
        self.out.write_all(self.held.as_bytes())?;
        self.held.clear();
        self.written += 1;
        Ok(())
    }

    fn has_pads(&self) -> bool {
        self.pads.plays.contains(&self.instrument)
    }

    /// Writes a second, unless only pads were hit in it.
    fn write_second(&mut self, mut second: PastSecond) -> io::Result<bool> {
        if self.has_pads() && self.channel == self.pads.channel {
            self.pads.take_past(&mut second);
            if second.1.is_empty() {
                return Ok(false);
            }
        }
        self.write("")?;
        encoding::write(&mut *self.out, &second)?;
        Ok(true)
    }
}

/// Reads what is at a place, and passes it on. The value says whether anything of it stays.
struct Piece<'p, 'a, W> {
    place: Place,
    to: &'p mut Passing<'a, W>,
}

impl<'de, W: Write> DeserializeSeed<'de> for Piece<'_, '_, W> {
    type Value = bool;

    fn deserialize<D: Deserializer<'de>>(self, place: D) -> Result<bool, D::Error> {
        place.deserialize_any(self)
    }
}

impl<'de, W: Write> Visitor<'de> for Piece<'_, '_, W> {
    type Value = bool;

    fn expecting(&self, text: &mut fmt::Formatter<'_>) -> fmt::Result {
        text.write_str("the history of a session")
    }

    /// A recorder writes null when it has no notes yet.
    fn visit_unit<E: Error>(self) -> Result<bool, E> {
        self.to.held.push_str("[]");
        Ok(true)
    }

    fn visit_map<M: MapAccess<'de>>(self, mut fields: M) -> Result<bool, M::Error> {
        let Self { place, to } = self;
        let (began, written) = (to.held.len(), to.written);
        match place {
            Place::Instrument => to.instrument.clear(),
            Place::Channel => to.channel = 0,
            _ => {}
        }
        // The opening of the document is there already.
        let mut between = if place == Place::Document { "," } else { "{" };
        while let Some(name) = fields.next_key::<String>()? {
            let quoted = encoding::to_string(&name).map_err(M::Error::custom)?;
            to.held.extend([between, &quoted, ":"]);
            between = ",";
            if let Some(place) = place.field(&name) {
                let to = &mut *to;
                fields.next_value_seed(Piece { place, to })?;
                continue;
            }
            let value: Box<RawValue> = fields.next_value()?;
            to.held.push_str(value.get());
            let known = match (place, &*name) {
                (Place::Instrument, "name") => {
                    from_str(value.get()).map(|name| to.instrument = name)
                }
                (Place::Channel, "channel") => {
                    from_str(value.get()).map(|number| to.channel = number)
                }
                _ => Ok(()),
            };
            known.map_err(M::Error::custom)?;
        }
        if place == Place::Channel && to.written == written && to.has_pads() {
            to.held.truncate(began);
            return Ok(false);
        }
        to.held.push('}');
        Ok(true)
    }

    fn visit_seq<S: SeqAccess<'de>>(self, mut list: S) -> Result<bool, S::Error> {
        let Self { place, to } = self;
        to.held.push('[');
        let mut between = "";
        loop {
            let began = to.held.len();
            to.held.push_str(between);
            let stays = match place {
                Place::Tracks => {
                    let track = list.next_element::<Box<RawValue>>()?;
                    track.map(|track| to.write(track.get()).map(|()| true))
                }
                Place::Seconds => {
                    let second = list.next_element::<PastSecond>()?;
                    second.map(|second| to.write_second(second))
                }
                _ => {
                    let place = if place == Place::Instruments {
                        Place::Instrument
                    } else {
                        Place::Channel
                    };
                    let to = &mut *to;
                    list.next_element_seed(Piece { place, to })?.map(Ok)
                }
            };
            let stays = stays.transpose().map_err(S::Error::custom)?;
            if stays == Some(true) {
                between = ",";
                continue;
            }
            // Nothing of it went out.
            to.held.truncate(began);
            if stays.is_none() {
                to.held.push(']');
                return Ok(true);
            }
        }
    }
}
