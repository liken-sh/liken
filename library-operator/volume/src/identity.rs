//! Whether the file at a path is the one that a record or an output was made
//! from. People and download managers replace a film with a better copy, often
//! under the same name.

use std::fs;
use std::os::unix::fs::MetadataExt;
use std::path::Path;

use crate::error::{At, Error};
use crate::ledger::{Probe, Stream, read_ledger};
use crate::names::{Kind, extension, liken_folder_for};
use crate::time::Time;

const PROBE: &str = "probe";

/// The version of the measurement of image subtitles. A change that gives other
/// numbers raises it, and the files are measured again.
pub const IMAGE_MEASUREMENT: i64 = 2;
/// The version of the measurement of the black bars.
pub const ACTIVE_AREA_MEASUREMENT: i64 = 1;

/// What a file is, next to its probe record.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub struct Identity {
    /// The size in the record, and the size on the volume.
    pub recorded: i64,
    pub found: i64,
    /// The file is not the one that was probed.
    pub size_changed: bool,
    /// Attempts and outputs from before this second belong to an earlier file at
    /// the path. It is 0 when none is known.
    pub earlier: i64,
    /// The same for the probe itself, which also reads a file again that has a
    /// new modification time.
    pub probe_earlier: i64,
    /// The record lacks something that a probe writes now.
    pub incomplete: bool,
    /// The tiles of the file need a tone mapping.
    pub hdr: bool,
}

impl Identity {
    /// The second before which an attempt of this fact is about an earlier state
    /// of the file.
    pub fn cutoff(&self, fact: &str) -> i64 {
        if fact == PROBE {
            self.probe_earlier
        } else {
            self.earlier
        }
    }
}

/// Compares a file with its record. `changed` reads the change time of the file,
/// which is when it took its place. Only a file that differs needs it.
pub fn identity_of(
    record: &Probe,
    size: i64,
    modified: i64,
    mut changed: impl FnMut() -> i64,
) -> Identity {
    // A record with no size says nothing.
    let size_changed = record.size > 0 && record.size != size;
    let earlier = if size_changed {
        changed()
    } else if record.replaced.is_zero() {
        0
    } else {
        record.replaced.unix()
    };
    let probe_earlier = if !size_changed && record.modified != modified {
        earlier.max(changed())
    } else {
        earlier
    };
    Identity {
        recorded: record.size,
        found: size,
        size_changed,
        earlier,
        probe_earlier,
        incomplete: record.uncounted() || record.unmeasured() || record.lacks_active_area(),
        hdr: record
            .tile_stream()
            .is_some_and(|(_, stream)| stream.is_hdr()),
    }
}

/// When a file took its current state, in seconds since 1970.
pub fn change_time(path: &Path) -> Result<i64, Error> {
    fs::metadata(path).map(|found| found.ctime()).at(path)
}

/// [`change_time`] for [`identity_of`]. A file that can't be read has the present
/// second, so every fact asks about it again.
pub fn lazy_change_time(path: &Path) -> impl FnMut() -> i64 {
    move || change_time(path).unwrap_or_else(|_| Time::now().unix())
}

/// The second before which outputs at the path of a file belong to an earlier
/// file, or 0.
pub fn earlier_file_at(kind: Kind, absolute: &Path) -> Result<i64, Error> {
    let (folder, entry) = liken_folder_for(kind, absolute);
    let ledger = read_ledger(&folder, PROBE)?;
    let Some(record) = ledger.probe_at(&entry) else {
        return Ok(0);
    };
    let found = fs::metadata(absolute).at(absolute)?;
    let size = i64::try_from(found.len()).unwrap_or(i64::MAX);
    let identity = identity_of(record, size, found.mtime(), lazy_change_time(absolute));
    Ok(identity.earlier)
}

/// Whether an output was made before an earlier file left its path, so that it
/// shows that file.
pub fn made_before(path: &Path, earlier: i64) -> bool {
    earlier != 0 && fs::metadata(path).is_ok_and(|found| found.mtime() < earlier)
}

const TEXT_SUBTITLES: [&str; 4] = [".srt", ".ass", ".ssa", ".vtt"];

impl Probe {
    /// Whether there are subtitles in the file whose events nobody counted.
    pub fn uncounted(&self) -> bool {
        let extension = extension(&self.path).to_lowercase();
        !self.counted
            && (TEXT_SUBTITLES.contains(&extension.as_str())
                || self.streams.iter().any(|stream| stream.kind == "subtitle"))
    }

    /// Whether there are image subtitles in the file without the current
    /// measurement.
    pub fn unmeasured(&self) -> bool {
        self.streams.iter().any(Stream::is_image_subtitle)
            && (!self.measured || self.earlier_images())
    }

    /// Whether there is a video in the file without the current measurement of
    /// its black bars.
    pub fn lacks_active_area(&self) -> bool {
        self.active_area_measurement < ACTIVE_AREA_MEASUREMENT
            && self.streams.iter().any(|stream| stream.kind == "video")
    }

    /// Whether the record has a measurement of an image subtitle that an earlier
    /// version made, which nobody should use.
    pub fn earlier_images(&self) -> bool {
        self.measurement < IMAGE_MEASUREMENT
            && self.streams.iter().any(|stream| stream.image.is_some())
    }

    /// This new record with the time at which the file took the place of another
    /// one, from the record that it replaces.
    #[must_use]
    pub fn replacing(mut self, held: Option<&Self>, mut changed: impl FnMut() -> i64) -> Self {
        if let Some(held) = held {
            self.replaced = if held.size > 0 && held.size != self.size {
                Time::from_unix(changed())
            } else {
                held.replaced
            };
        }
        self
    }

    /// Takes the measurements that an earlier record of the same file has in
    /// their current version. It says whether it took those of the image
    /// subtitles and those of the black bars.
    pub fn keep_current_measurements(&mut self, held: Option<&Self>) -> (bool, bool) {
        let same_file = |held: &&Self| {
            held.size == self.size
                && held.modified == self.modified
                && held.streams.len() == self.streams.len()
                && held
                    .streams
                    .iter()
                    .zip(&self.streams)
                    .all(|(held, new)| held.kind == new.kind && held.codec == new.codec)
        };
        let Some(held) = held.filter(same_file) else {
            return (false, false);
        };
        let images = held.measured && held.measurement == IMAGE_MEASUREMENT;
        let areas = held.active_area_measurement == ACTIVE_AREA_MEASUREMENT;
        for (new, held) in self.streams.iter_mut().zip(&held.streams) {
            if images {
                new.image.clone_from(&held.image);
            }
            if areas {
                new.active_area.clone_from(&held.active_area);
            }
        }
        if images {
            (self.measured, self.measurement) = (true, IMAGE_MEASUREMENT);
        }
        if areas {
            self.active_area_measurement = ACTIVE_AREA_MEASUREMENT;
        }
        (images, areas)
    }

    /// The stream that the tiles are made from, and its place in the file: the
    /// video with the most pixels, and the first of two equal ones.
    pub fn tile_stream(&self) -> Option<(usize, &Stream)> {
        let videos = self.streams.iter().enumerate();
        videos
            .filter(|(_, stream)| stream.kind == "video" && stream.width * stream.height > 0)
            .rev()
            .max_by_key(|(_, stream)| stream.width * stream.height)
    }
}

impl Stream {
    /// Whether the colors need a tone mapping for a picture of normal range. A
    /// stream that does not say how its light is coded needs none, except Dolby
    /// Vision with more than 8 bits, which is how profile 5 is written.
    pub fn is_hdr(&self) -> bool {
        match self.color.transfer.as_str() {
            "smpte2084" | "arib-std-b67" => true,
            "" => self.dolby_vision && self.depth > 8,
            _ => false,
        }
    }

    fn is_image_subtitle(&self) -> bool {
        self.kind == "subtitle"
            && matches!(self.codec.as_str(), "hdmv_pgs_subtitle" | "dvd_subtitle")
    }
}
