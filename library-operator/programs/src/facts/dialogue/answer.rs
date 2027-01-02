//! What the fact learned about one video, and how the ledger changes with it.

use std::fs::{self, File};
use std::io;
use std::os::unix::fs::MetadataExt;
use std::path::Path;

use volume::ledger::{Attempt, Dialogue};
use volume::{Ledger, Time};

use super::read::Failed;
use super::video::Video;
use crate::catalog::fact::result;
use crate::catalog::files::{FROM_SIDECAR, FROM_TRACK};

/// The reason of a video that took all the time there is. After a second one, the volume is too slow
/// for the track, and that is the answer.
const TOO_SLOW: &str = "the volume did not give the whole text in the time one video has";

pub struct Answer {
    pub texts: Vec<Dialogue>,
    /// The languages to look for, and those of them without an answer.
    pub asked: Vec<String>,
    pub unread: Vec<String>,
    /// Why the video has no text.
    pub missed: Option<String>,
    /// The video, where it was read. It stays open until the ledger has the answer, because a
    /// network file system that makes up the inode numbers keeps the one of an open file.
    pub opened: Option<(File, fs::Metadata)>,
    /// The files that this read wrote.
    pub written: Vec<String>,
}

impl Answer {
    pub fn to(asked: &[String]) -> Self {
        Self {
            texts: Vec::new(),
            asked: asked.to_vec(),
            unread: asked.to_vec(),
            missed: None,
            opened: None,
            written: Vec::new(),
        }
    }

    /// Whether the path still has the video that was read.
    pub fn is_still_at(&self, path: &Path) -> io::Result<bool> {
        let now = fs::metadata(path)?;
        let identity = |file: &fs::Metadata| {
            (
                file.dev(),
                file.ino(),
                file.size(),
                file.mtime(),
                file.mtime_nsec(),
            )
        };
        Ok(self
            .opened
            .as_ref()
            .is_none_or(|(_, was)| identity(was) == identity(&now)))
    }

    pub fn has(&self, language: &str) -> bool {
        self.texts.iter().any(|text| text.language == language)
    }

    /// Whether there is a text that this cluster looks for, which one in the language of another
    /// cluster isn't.
    pub fn has_own(&self) -> bool {
        let is_own = |text: &Dialogue| {
            text.source == FROM_SIDECAR
                || text.language.is_empty()
                || self.asked.contains(&text.language)
        };
        self.texts.iter().any(is_own)
    }

    /// Drops the text of a track without a language where there is one with a language, unless
    /// another cluster can want it.
    pub fn drop_the_unnamed(&mut self, video: &Video) {
        if video.asked_by_others(&self.asked).is_empty()
            && self.texts.iter().any(|text| !text.language.is_empty())
        {
            self.texts
                .retain(|text| !text.language.is_empty() || text.source != FROM_TRACK);
        }
    }

    /// The attempt for the ledger. Its languages are all that this video has an answer for, whichever
    /// cluster asked. So a cluster with a new language reads the video again, and no cluster reads it
    /// for the other one.
    pub fn attempt(
        &self,
        video: &Video,
        failed: Option<&Failed>,
        now: Time,
    ) -> (&'static str, Attempt) {
        let is_empty = self.texts.is_empty();
        let mut result = if is_empty {
            result::NOTHING
        } else {
            result::FOUND
        };
        let mut reason = self.missed.clone().filter(|_| is_empty).unwrap_or_default();
        let mut unread = self.unread.as_slice();
        if let Some(failed) = failed {
            let is_slow = matches!(failed, Failed::TooSlow);
            reason = if is_slow {
                TOO_SLOW.to_owned()
            } else {
                failed.to_string()
            };
            if is_slow && video.last.reason == TOO_SLOW {
                unread = &[];
            } else {
                result = if is_empty {
                    result::ERROR
                } else {
                    result::PARTIAL
                };
            }
        }
        let mut languages: Vec<String> = self
            .asked
            .iter()
            .filter(|language| !unread.contains(language))
            .cloned()
            .collect();
        // A text that left takes its answer with it, so the cluster that wants it reads the video
        // again. A text without a language is the answer to each language without a text.
        let unnamed_left = video.names("") && !self.has("");
        let others = video.asked_by_others(&self.asked).into_iter();
        languages.extend(
            others.filter(|language| self.has(language) || !video.names(language) && !unnamed_left),
        );
        let attempt = Attempt {
            path: video.entry.clone(),
            at: video.started.unwrap_or(now),
            result: result.to_owned(),
            reason,
            languages,
            ..Attempt::default()
        };
        (result, attempt)
    }
}

/// Puts the texts of a video in place of those that the ledger had when the read began. A text that
/// another cluster wrote since then stays, and after a read that isn't whole every text does. It
/// returns each file of this fact that no entry of the video names now.
pub fn note_texts(
    ledger: &mut Ledger,
    video: &Video,
    texts: &[Dialogue],
    is_whole: bool,
) -> Vec<String> {
    let mut dropped = Vec::new();
    ledger.dialogue.retain(|held| {
        if held.path != video.entry {
            return true;
        }
        let was_there = video
            .held
            .iter()
            .any(|entry| entry.text == held.text && entry.at == held.at);
        let is_replaced = texts.iter().any(|text| text.language == held.language);
        if !is_replaced && !(is_whole && was_there) {
            return true;
        }
        if held.source == FROM_TRACK && !texts.iter().any(|text| text.text == held.text) {
            dropped.push(held.text.clone());
        }
        false
    });
    ledger.dialogue.extend_from_slice(texts);
    dropped
}
