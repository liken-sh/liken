//! The fact `probe`: what is in each media file. It is the phase that reads the files themselves, and
//! its answer goes into the ledger first, and then into the `.nfo` file of a main video. So a new
//! catalog reads the ledger and no file.

use std::collections::BTreeMap;
use std::collections::hash_map::{Entry, HashMap};
use std::fs;
use std::os::unix::fs::MetadataExt;
use std::path::{Path, PathBuf};
use std::sync::Arc;

use ::work::limit::Limit;
use volume::identity::{ACTIVE_AREA_MEASUREMENT, IMAGE_MEASUREMENT, lazy_change_time};
use volume::ledger::{Image, Probe, Span, Speech};
use volume::names::{Kind, liken_folder_for};
use volume::{Ledger, read_ledger};

use super::{FactRun, Work};
use crate::catalog::fact::{Fact, result};
use crate::catalog::files::{SUBTITLE, VIDEO};
use crate::ending::Ending;
use crate::probe::commands::{LONGEST, Tools};
use crate::probe::{active_area, answer};
use crate::subtitles::pictures::windows;
use crate::subtitles::quiet::Dialogue;
use crate::subtitles::{self, cues};
use crate::walk::classes::{class_at, role};
use crate::walk::names::{container_of, title_and_year};

pub const RUNS: &[FactRun] = &[FactRun {
    fact: Fact::Probe,
    run,
}];

/// The name of the ledger.
const NAME: &str = "probe";

fn run(work: &Arc<Work>) -> Result<(), String> {
    run_with(work, &Tools::default())
}

fn run_with(work: &Work, tools: &Tools) -> Result<(), String> {
    let paths = new_files_first(work, work.gap(Fact::Probe)?);
    let mut probed = 0;
    for path in &paths {
        work.ending.check()?;
        if !work.in_scope(path) {
            continue;
        }
        if !work.may_start() {
            break;
        }
        let file = work.folder(path);
        let mut result = result::FOUND;
        if let Err(error) = record(work, tools, &file) {
            // A read that the end of the container stopped says nothing about the file.
            work.ending.check()?;
            work.say(&format!("could not probe {}: {error}", work.named(path)));
            result = result::ERROR;
        }
        let (folder, entry) = liken_folder_for(work.kind, &file);
        work.attempt(&folder, Fact::Probe, &entry, result);
        probed += 1;
    }
    work.say(&format!(
        "probed {probed} of the {} files with no current probe",
        paths.len()
    ));
    Ok(())
}

/// Puts the files with a record of the file as it is now after the others. They are in the gap for a
/// measurement that is new in this version, which every video of a library lacks at once, and a new
/// film doesn't wait for them.
fn new_files_first(work: &Work, paths: Vec<String>) -> Vec<String> {
    let mut ledgers: HashMap<PathBuf, Ledger> = HashMap::new();
    let (again, mut first): (Vec<String>, Vec<String>) = paths.into_iter().partition(|path| {
        let file = work.folder(path);
        let (folder, entry) = liken_folder_for(work.kind, &file);
        let ledger = match ledgers.entry(folder) {
            Entry::Occupied(held) => held.into_mut(),
            Entry::Vacant(free) => {
                let ledger = read_ledger(free.key(), NAME).unwrap_or_default();
                free.insert(ledger)
            }
        };
        let (Some(held), Ok(size_and_time)) = (ledger.probe_at(&entry), size_and_time(&file))
        else {
            return false;
        };
        (held.size, held.modified) == size_and_time
    });
    first.extend(again);
    first
}

fn size_and_time(file: &Path) -> Result<(i64, i64), String> {
    let found = fs::metadata(file).map_err(|error| error.to_string())?;
    Ok((found.len().cast_signed(), found.mtime()))
}

/// Reads a file and writes its record. Where a measurement fails, the record has the rest, and the
/// probe reads the file again after the time for an error.
fn record(work: &Work, tools: &Tools, file: &Path) -> Result<(), String> {
    let mut record = read_file(tools, file, &work.ending)?;
    let (folder, entry) = liken_folder_for(work.kind, file);
    let (mut has_images, mut has_areas) = (false, false);
    if let Ok((size, modified)) = size_and_time(file) {
        (record.size, record.modified) = (size, modified);
        // A measurement in its current version is still right, and a read that fails must not take
        // it away.
        let ledger = read_ledger(&folder, NAME).unwrap_or_default();
        (has_images, has_areas) = record.keep_current_measurements(ledger.probe_at(&entry));
    }
    let mut faults = Vec::new();
    if !has_images {
        faults.extend(measure_images(tools, file, &work.ending, &mut record).err());
    }
    if !has_areas {
        faults.extend(measure_active_areas(tools, file, &work.ending, &mut record).err());
    }
    write(work, file, &folder, entry, record)?;
    if faults.is_empty() {
        Ok(())
    } else {
        Err(faults.join("\n"))
    }
}

/// What is in a file, without the path, the time, and the size of the file. A text subtitle is read
/// for the times of its cues, which ffprobe doesn't have.
pub fn read_file(tools: &Tools, file: &Path, ending: &Ending) -> Result<Probe, String> {
    if subtitles::is_text_subtitle(&file.to_string_lossy()) {
        return read_subtitle(file);
    }
    let answer = tools.header(file, &Limit::of(ending, LONGEST))?;
    answer::read(&answer)
        .map_err(|error| format!("reading the probe of {}: {error}", file.display()))
}

fn read_subtitle(file: &Path) -> Result<Probe, String> {
    let data = subtitles::read_file(file)
        .map_err(|error| format!("reading {}: {error}", file.display()))?;
    let cues = cues::read(&file.to_string_lossy(), &data);
    let events = Some(cues.len() as i64);
    let spoken = cues
        .iter()
        .filter(|cue| cue.spoken)
        .map(|cue| cue.span)
        .collect();
    let speech = |dialogue: Dialogue| Speech {
        first: dialogue.first,
        last: dialogue.last,
        gaps: dialogue
            .gaps
            .iter()
            .map(|gap| Span {
                start: gap.start,
                end: gap.end,
            })
            .collect(),
    };
    Ok(Probe {
        events,
        counted: true,
        dialogue: Dialogue::of(spoken).map(speech),
        ..Probe::default()
    })
}

fn measure_images(
    tools: &Tools,
    file: &Path,
    ending: &Ending,
    record: &mut Probe,
) -> Result<(), String> {
    let of_a_stream = |(at, stream): (usize, &volume::ledger::Stream)| {
        let is_subtitle = stream.kind == SUBTITLE;
        Some((
            at as i64,
            is_subtitle.then(|| windows::Stream::of(&stream.codec, stream.height))??,
        ))
    };
    let streams: BTreeMap<i64, windows::Stream> = record
        .streams
        .iter()
        .enumerate()
        .filter_map(of_a_stream)
        .collect();
    let measured = windows::measure(streams, record.duration, &mut |start, each| {
        tools.window(file, start, &Limit::of(ending, LONGEST), each)
    })?;
    for (at, measurement) in measured {
        record.streams[at as usize].image = measurement.map(|measurement| Image {
            canvas_height: measurement.canvas_height,
            line_height: measurement.line_height,
            ink_bottom: measurement.ink_bottom,
        });
    }
    (record.measured, record.measurement) = (true, IMAGE_MEASUREMENT);
    Ok(())
}

/// The samples of a file have one limit together.
fn measure_active_areas(
    tools: &Tools,
    file: &Path,
    ending: &Ending,
    record: &mut Probe,
) -> Result<(), String> {
    let limit = Limit::of(ending, LONGEST);
    for (at, stream) in record
        .streams
        .iter_mut()
        .enumerate()
        .filter(|(_, stream)| stream.kind == VIDEO)
    {
        stream.active_area = active_area::measure(record.duration, |second| {
            tools.sample(file, at, second, &limit)
        })?;
    }
    record.active_area_measurement = ACTIVE_AREA_MEASUREMENT;
    Ok(())
}

fn write(
    work: &Work,
    file: &Path,
    folder: &Path,
    entry: String,
    record: Probe,
) -> Result<(), String> {
    let (size, modified) = size_and_time(file)?;
    let container = container_of(&file.to_string_lossy());
    let record = Probe {
        path: entry,
        at: work.now(),
        size,
        modified,
        container,
        ..record
    };
    let written = work.volume.update_ledger(folder, NAME, |ledger| {
        let held = ledger.probe_at(&record.path);
        let record = record.clone().replacing(held, lazy_change_time(file));
        ledger.note_probe(record);
    });
    written.map_err(|error| error.to_string())?;
    // Jellyfin takes an .nfo file beside a trailer or an extra for a movie.
    let class = class_at(work.kind, file);
    if class.category != VIDEO || class.role != role::PRIMARY {
        return Ok(());
    }
    write_stream_details(work, file, &record).map_err(|error| error.to_string())
}

fn write_stream_details(work: &Work, file: &Path, record: &Probe) -> Result<(), volume::Error> {
    let element = nfo::file_info_element(&answer::file_info(record));
    let (path, root, title) = nfo_of(work.kind, file);
    work.edit_nfo(&path, root, &title, |document| {
        let edited = nfo::edit_element(document, &nfo::Element::named("fileinfo"), &element);
        edited
            .map(Some)
            .map_err(|error| volume::Error::other(format!("editing the .nfo file: {error}")))
    })
}

/// The `.nfo` file with the stream details of a video, its root element, and the title for a new
/// one. The first video of a film's folder has the one of the film, and any other has its own.
fn nfo_of(kind: Kind, file: &Path) -> (PathBuf, &'static str, String) {
    let text =
        |name: Option<&std::ffi::OsStr>| name.unwrap_or_default().to_string_lossy().into_owned();
    let (folder, name) = (
        file.parent().unwrap_or(Path::new(".")),
        text(file.file_name()),
    );
    if kind == Kind::Movies && first_video(folder).as_deref() == Some(&name) {
        let (title, _) = title_and_year(&text(folder.file_name()));
        return (folder.join("movie.nfo"), nfo::ROOT_MOVIE, title);
    }
    let root = if kind == Kind::Movies {
        nfo::ROOT_MOVIE
    } else {
        nfo::ROOT_EPISODE
    };
    (file.with_extension("nfo"), root, title_and_year(&name).0)
}

/// The first video of a folder by its name. None for an extras folder, which has none of a film.
fn first_video(folder: &Path) -> Option<String> {
    use volume::names::{extras_folder_name, is_video, skip_name};
    if extras_folder_name(&folder.file_name()?.to_string_lossy()).is_some() {
        return None;
    }
    let files = fs::read_dir(folder).ok()?.filter_map(Result::ok);
    let files = files.filter(|file| file.file_type().is_ok_and(|kind| !kind.is_dir()));
    let names = files.map(|file| file.file_name().to_string_lossy().into_owned());
    names
        .filter(|name| !skip_name(name) && is_video(name))
        .min()
}

#[cfg(test)]
mod tests;
