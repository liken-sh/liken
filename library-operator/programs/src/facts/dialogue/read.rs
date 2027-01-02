//! How the text of a video is read: from a file on the volume, or from a track in the video, which
//! becomes a file.

use std::fmt;
use std::fs::{self, File};
use std::io::{self, ErrorKind};
use std::os::unix::fs::MetadataExt;
use std::path::Path;

use ::work::limit::{Cut, Limit};
use rustix::fs::{Advice, fadvise};
use volume::Time;
use volume::ledger::{Dialogue, Spread};

use super::Pass;
use super::answer::Answer;
use super::video::Video;
use crate::catalog::fact::Fact;
use crate::catalog::files::{FROM_SIDECAR, FROM_TRACK};
use crate::dialogue::files::{is_extracted, path_of, refuse_links};
use crate::dialogue::{evidence, track};
use crate::subtitles::tracks::{self, ReadAt, Track, sub_rip};
use crate::subtitles::{self, cues};

/// How many reads of a video are under way at once. The time of a read is the seek of a disk, and
/// more of them take that disk from somebody who watches a film.
const READS_AT_ONCE: usize = 4;

pub const REPLACED: &str = "another file took the path during the read";

/// Why a read of a video ended before it was whole.
#[derive(Debug)]
pub enum Failed {
    TooSlow,
    Other(String),
}

impl fmt::Display for Failed {
    fn fmt(&self, text: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            Self::TooSlow => text.write_str("the read took too long"),
            Self::Other(why) => text.write_str(why),
        }
    }
}

impl From<io::Error> for Failed {
    fn from(error: io::Error) -> Self {
        match error.get_ref().and_then(|inner| inner.downcast_ref()) {
            Some(Cut::TookTooLong(_)) => Self::TooSlow,
            _ => Self::Other(error.to_string()),
        }
    }
}

/// Why one track gave no text.
enum Missed {
    /// The track has none that can be read. The other tracks can have one.
    Track(String),
    Read(Failed),
}

impl From<io::Error> for Missed {
    fn from(error: io::Error) -> Self {
        Self::Read(error.into())
    }
}

/// A video whose reads the limit ends.
struct Bounded<'a> {
    file: &'a File,
    limit: &'a Limit,
}

impl ReadAt for Bounded<'_> {
    fn read_at(&self, data: &mut [u8], offset: u64) -> io::Result<usize> {
        self.limit.check().map_err(io::Error::other)?;
        ReadAt::read_at(self.file, data, offset)
    }
}

/// Reads a text file on the volume for its entry. The path is the one from the folder of the ledger.
fn read_text(
    video: &Video,
    text: &str,
    language: &str,
    source: &str,
    at: Time,
) -> io::Result<Dialogue> {
    let path = video.folder.join(text);
    let modified = fs::metadata(&path)?.mtime();
    let cues = cues::read(text, &subtitles::read_file(&path)?);
    let evidence = evidence::count(&cues);
    let spread = |spread: evidence::Spread| Spread {
        lines: spread.lines,
        tenths: spread.tenths,
    };
    Ok(Dialogue {
        path: video.entry.clone(),
        language: language.to_owned(),
        text: text.to_owned(),
        source: source.to_owned(),
        modified,
        lines: cues.len() as i64,
        at,
        vocabulary: evidence.vocabulary,
        themes: evidence
            .themes
            .into_iter()
            .map(|(theme, held)| (theme, spread(held)))
            .collect(),
    })
}

impl Pass<'_> {
    /// Takes the texts that the volume has: the files beside the video, and those that an earlier run
    /// wrote from this same video. It returns the languages that only the video can answer for. So a
    /// new count of the words, or a language that another cluster asked for, reads no video. A
    /// refresh does.
    pub fn held_texts(&self, video: &Video, answer: &mut Answer) -> Result<Vec<String>, String> {
        self.texts_beside(video, answer)?;
        let now = self.work.now().unix();
        let refresh = self
            .work
            .reopened(Fact::Dialogue)
            .refresh
            .map(|time| Time::from(time).unix());
        let refreshed = refresh.filter(|second| *second <= now).unwrap_or(0);
        let others = !video.asked_by_others(&answer.asked).is_empty();
        let mut ours = !answer.texts.is_empty();
        for held in &video.held {
            let is_asked = answer.asked.contains(&held.language);
            let is_unnamed = held.language.is_empty();
            let is_wanted = is_asked || others || is_unnamed && !ours;
            let is_old = held.at.unix() < video.earlier
                || (is_asked || is_unnamed) && held.at.unix() < refreshed;
            if held.source != FROM_TRACK || !is_wanted || is_old || answer.has(&held.language) {
                continue;
            }
            if !is_extracted(&held.text)
                || refuse_links(&video.folder, Path::new(&held.text)).is_err()
            {
                continue;
            }
            let Ok(text) = read_text(video, &held.text, &held.language, FROM_TRACK, held.at) else {
                continue;
            };
            answer.texts.push(text);
            ours = ours || is_asked || is_unnamed;
        }
        // This same video was asked for a language, and its ledger has no text in it, so the video
        // has none.
        let is_answered = ours && video.last.at.unix() >= refreshed;
        let has_none = |language: &String| {
            is_answered && video.last.languages.contains(language) && !video.names(language)
        };
        answer.unread = answer
            .asked
            .iter()
            .filter(|language| !answer.has(language) && !has_none(language))
            .cloned()
            .collect();
        Ok(answer.unread.clone())
    }

    /// Takes the files that the walk chose beside the video. One that left since then is no error,
    /// because the next walk drops its row.
    fn texts_beside(&self, video: &Video, answer: &mut Answer) -> Result<(), String> {
        let rows: Result<Vec<(String, String)>, _> = self.work.catalog.rows(
            "SELECT language, text FROM dialogue WHERE library = ? AND path = ? AND source = ? ORDER BY language",
            [&self.work.library, &video.path, FROM_SIDECAR],
            |row| Ok((row.get(0)?, row.get(1)?)),
        );
        let mut failed = None;
        for (language, text) in rows.map_err(|error| error.to_string())? {
            let absolute = self.work.folder(&text);
            let text = absolute
                .strip_prefix(&video.folder)
                .unwrap_or(&absolute)
                .to_string_lossy();
            match read_text(video, &text, &language, FROM_SIDECAR, self.work.now()) {
                Ok(text) => answer.texts.push(text),
                Err(error) if error.kind() == ErrorKind::NotFound => {}
                Err(error) => failed = Some(format!("reading {}: {error}", absolute.display())),
            }
        }
        failed.map_or(Ok(()), Err)
    }

    /// Writes a track of the video to a file for each language without a text. Many a file with one
    /// subtitle track doesn't name its language. So a video without any of the languages gives the
    /// text of such a track. What was finished before an error stays in the answer.
    pub fn extract(
        &self,
        video: &Video,
        missing: &[String],
        answer: &mut Answer,
        limit: &Limit,
    ) -> Result<(), Failed> {
        let file = File::open(&video.absolute)?;
        let was = file.metadata()?;
        let size = was.len().cast_signed();
        // Each read is a few hundred bytes at a new place, and the kernel would read a hundred times
        // as much ahead. A volume that refuses the advice can still be read.
        let _ = fadvise(&file, 0, None, Advice::Random);
        answer.opened = Some((file.try_clone()?, was));

        let reader = Bounded { file: &file, limit };
        let tracks = match tracks::Video::open(&reader, size) {
            Ok(tracks) => tracks,
            Err(tracks::Error::Miss(miss)) => {
                answer.missed = Some(miss.to_string());
                answer.unread.clear();
                return Ok(());
            }
            Err(tracks::Error::Read(error)) => return Err(error.into()),
        };
        answer.missed = Some(track::why_none(&tracks.tracks, missing));
        for (at, language) in missing.iter().enumerate() {
            self.take(&tracks, video, language, answer)?;
            answer.unread = missing[at + 1..].to_vec();
        }
        if answer.has_own() {
            Ok(())
        } else {
            self.take(&tracks, video, "", answer)
        }
    }

    /// Takes the text of the track in a language, where there is one.
    fn take(
        &self,
        tracks: &tracks::Video,
        video: &Video,
        language: &str,
        answer: &mut Answer,
    ) -> Result<(), Failed> {
        let Some(track) = track::of_a_language(&tracks.tracks, language) else {
            return Ok(());
        };
        match self.write_track(tracks, track, video, language, answer) {
            Ok(text) => answer.texts.push(text),
            Err(Missed::Track(why)) => answer.missed = Some(why),
            Err(Missed::Read(failed)) => return Err(failed),
        }
        Ok(())
    }

    /// Writes a track as a SubRip file. A film can leave the volume during the read, and the write
    /// would bring its folder back. Another one can take the path, and the words aren't of that one.
    /// So the path is checked just before the write.
    fn write_track(
        &self,
        tracks: &tracks::Video,
        track: &Track,
        video: &Video,
        language: &str,
        answer: &mut Answer,
    ) -> Result<Dialogue, Missed> {
        let cues = tracks
            .cues(track, READS_AT_ONCE)
            .map_err(|error| match error {
                tracks::Error::Miss(miss) => Missed::Track(miss.to_string()),
                tracks::Error::Read(error) => error.into(),
            })?;
        if cues.is_empty() {
            return Err(Missed::Track("the track has no text".to_owned()));
        }
        let text = path_of(&video.entry, language);
        let (directory, name) = text.rsplit_once('/').unwrap_or((".", &text));
        match refuse_links(&video.folder, Path::new(directory)) {
            Err(error) if error.kind() != ErrorKind::NotFound => return Err(error.into()),
            _ => {}
        }
        if !answer.is_still_at(&video.absolute)? {
            return Err(Missed::Read(Failed::Other(REPLACED.to_owned())));
        }
        let written = self.work.volume.write_into(
            &video.folder.join(directory),
            name,
            sub_rip(&cues).as_bytes(),
        );
        written.map_err(|error| Missed::Read(Failed::Other(error.to_string())))?;
        answer.written.push(text.clone());
        let at = video.started.unwrap_or_else(|| self.work.now());
        Ok(read_text(video, &text, language, FROM_TRACK, at)?)
    }
}
