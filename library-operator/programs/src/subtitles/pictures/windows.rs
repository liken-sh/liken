//! The part of a file whose cues are measured: five minutes of the title, and five more for a stream
//! with too few cues in them.

use std::collections::BTreeMap;

use super::packets::Packet;
use super::pgs::Pgs;
use super::vobsub::VobSub;
use super::{Cues, FEWEST_LOWER, Measurement, Picture};

/// A read ends when every stream has this many lower cues. On the tracks that plan 97 has, they took
/// 33 to 249 seconds of the title, so most reads end before their window does.
const ENOUGH_LOWER: usize = 20;

/// The names that ffprobe has for the two formats.
pub const PGS: &str = "hdmv_pgs_subtitle";
pub const VOBSUB: &str = "dvd_subtitle";

/// A stream that is measured.
pub struct Stream {
    decoder: Decoder,
    cues: Cues,
}

enum Decoder {
    Pgs(Box<Pgs>),
    VobSub(VobSub),
}

impl Stream {
    /// A subtitle stream with this codec. None for one that has text, and for VobSub with no height,
    /// whose canvas nobody knows.
    pub fn of(codec: &str, height: i64) -> Option<Self> {
        let decoder = match codec {
            PGS => Decoder::Pgs(Box::default()),
            VOBSUB if height > 0 => Decoder::VobSub(VobSub::new(height)),
            _ => return None,
        };
        Some(Self {
            decoder,
            cues: Cues::default(),
        })
    }

    fn take(&mut self, packet: &[u8]) {
        let pictures: Vec<Picture> = match &mut self.decoder {
            Decoder::Pgs(pgs) => pgs.decode(packet),
            Decoder::VobSub(vobsub) => vobsub.decode(packet).into_iter().collect(),
        };
        pictures.iter().for_each(|picture| self.cues.add(picture));
    }

    /// Counts the cue that is on the screen when a window ends.
    fn finish(&mut self) {
        match &mut self.decoder {
            Decoder::Pgs(pgs) => pgs
                .finish()
                .iter()
                .for_each(|picture| self.cues.add(picture)),
            Decoder::VobSub(vobsub) => vobsub.finish(),
        }
    }
}

/// Reads the packets of a window that starts at a second of the title. It gives each one to the
/// closure, which says whether it needs more.
pub type Read<'a> = dyn FnMut(f64, &mut dyn FnMut(Packet) -> bool) -> Result<(), String> + 'a;

/// Measures the streams of a file, by their index in it. A stream with too few cues has no numbers.
///
/// The first window starts at a quarter of the title, after the opening titles. A stream with too few
/// lower cues has a second one in the middle, and the cues of both count. A file with no duration has
/// the one window at its start.
pub fn measure(
    mut streams: BTreeMap<i64, Stream>,
    duration: f64,
    read: &mut Read,
) -> Result<BTreeMap<i64, Option<Measurement>>, String> {
    if !streams.is_empty() {
        let last = read_window(
            &mut streams.iter_mut().collect(),
            duration / 4.0,
            f64::NEG_INFINITY,
            read,
        )?;
        let mut few: BTreeMap<&i64, &mut Stream> = streams
            .iter_mut()
            .filter(|(_, stream)| stream.cues.lower.len() < FEWEST_LOWER)
            .collect();
        if !few.is_empty() && duration > 0.0 {
            read_window(&mut few, duration / 2.0, last, read)?;
        }
    }
    Ok(streams
        .into_iter()
        .map(|(index, stream)| (index, stream.cues.measurement()))
        .collect())
}

/// Reads a window, and answers the time of its last packet. The windows of a short file overlap, so a
/// packet that isn't after `after` was in the window before. A packet whose bytes can't be read is
/// left out.
fn read_window(
    streams: &mut BTreeMap<&i64, &mut Stream>,
    start: f64,
    after: f64,
    read: &mut Read,
) -> Result<f64, String> {
    let mut last = after;
    let result = read(start, &mut |packet| {
        let time = packet.time.parse().ok().filter(|time: &f64| *time > after);
        let (Some(stream), Some(time)) = (streams.get_mut(&packet.stream), time) else {
            return true;
        };
        last = last.max(time);
        let Some(data) = packet.data else { return true };
        stream.take(&data);
        streams
            .values()
            .any(|stream| stream.cues.lower.len() < ENOUGH_LOWER)
    });
    streams.values_mut().for_each(|stream| stream.finish());
    result.map(|()| last)
}
