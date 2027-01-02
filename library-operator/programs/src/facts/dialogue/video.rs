//! A video while the fact reads it, and its ledger. The folder can belong to another cluster too,
//! which can look for other languages. So nothing leaves the ledger unless it is known to be wrong.

use std::fs;
use std::io::ErrorKind;
use std::path::{Path, PathBuf};

use volume::ledger::{Attempt, Dialogue};
use volume::names::{LIKEN, liken_folder_for};
use volume::{Time, earlier_file_at, read_ledger};

use super::answer::{Answer, note_texts};
use super::read::Failed;
use super::{Left, NAME, Pass, refused, unless_gone};
use crate::catalog::fact::{Fact, result};
use crate::catalog::table::Statement;
use crate::catalog::titles::ATTEMPTS;
use crate::cells;
use crate::dialogue::files::refuse_links;
use crate::facts::Work;

/// The reason in the ledger while a video is read. A container that the kernel kills writes nothing
/// more, so this is what it leaves.
const UNFINISHED: &str = "the last read of this video did not finish";

#[derive(Default)]
pub struct Video {
    /// The path in the catalog, and the whole one.
    pub path: String,
    pub absolute: PathBuf,
    pub folder: PathBuf,
    /// The path in the ledger.
    pub entry: String,
    /// The texts that the ledger had at the start.
    pub held: Vec<Dialogue>,
    /// The last attempt at this same file. It is empty without one.
    pub last: Attempt,
    /// The second before which a text belongs to an earlier file at the path.
    pub earlier: i64,
    /// When the read began, once the ledger says so. A file that takes the path later is newer than
    /// the answer, so the walk drops the answer even where nobody saw the change.
    pub started: Option<Time>,
}

impl Video {
    pub fn at(work: &Work, path: &str) -> Result<Self, Left> {
        let absolute = work.folder(path);
        // Otherwise the ledger brings back the folder of a film that left.
        fs::metadata(&absolute).map_err(unless_gone)?;
        let (folder, entry) = liken_folder_for(work.kind, &absolute);
        match refuse_links(&folder, Path::new(LIKEN)) {
            Err(error) if error.kind() != ErrorKind::NotFound => {
                return Err(Left::Video(format!("the folder takes no write: {error}")));
            }
            _ => {}
        }
        let ledger = read_ledger(&folder, NAME)
            .map_err(|error| Left::Video(format!("the folder takes no write: {error}")))?;
        let earlier = earlier_file_at(work.kind, &absolute).map_err(|error| {
            if error.not_found() {
                Left::Video(error.to_string())
            } else {
                refused(&error)
            }
        })?;
        let of_this_file = |attempt: &&Attempt| attempt.at.unix() >= earlier;
        let last = ledger
            .attempt_at(&entry)
            .filter(of_this_file)
            .cloned()
            .unwrap_or_default();
        let held = ledger
            .dialogue
            .into_iter()
            .filter(|held| held.path == entry)
            .collect();
        Ok(Self {
            path: path.to_owned(),
            absolute,
            folder,
            entry,
            held,
            last,
            earlier,
            started: None,
        })
    }

    /// Whether the ledger has a text in a language, also where its file is gone.
    pub fn names(&self, language: &str) -> bool {
        self.held.iter().any(|held| held.language == language)
    }

    /// The languages with an answer that this cluster doesn't look for.
    pub fn asked_by_others(&self, asked: &[String]) -> Vec<String> {
        self.last
            .languages
            .iter()
            .filter(|language| !asked.contains(language))
            .cloned()
            .collect()
    }

    fn is_gone(&self) -> bool {
        fs::metadata(&self.absolute).is_err_and(|error| error.kind() == ErrorKind::NotFound)
    }
}

impl Pass<'_> {
    /// Notes that a read has begun, as an error, before anything is opened. A file that ends the
    /// container then has its error on the volume and in the catalog, so the next container goes on
    /// with the next video. It is also the test of whether the folder takes a write.
    pub fn start(&self, video: &mut Video) -> Result<(), Left> {
        let at = self.work.now();
        let started = Attempt {
            path: video.entry.clone(),
            at,
            result: result::ERROR.to_owned(),
            reason: UNFINISHED.to_owned(),
            languages: video.asked_by_others(&self.languages),
            ..Attempt::default()
        };
        let noted = self
            .work
            .volume
            .update_ledger(&video.folder, NAME, |ledger| {
                ledger.note_attempt(started.clone())
            });
        noted.map_err(|error| refused(&error))?;
        video.started = Some(at);
        self.note_unwritten(std::slice::from_ref(&video.path));
        Ok(())
    }

    /// Takes the attempt back, because the video did nothing wrong, and the next Job can read it at
    /// once.
    pub fn withdraw(&self, video: &Video) {
        let Some(started) = video.started else { return };
        // The write would bring back the folder of a film that left.
        if video.is_gone() {
            return;
        }
        let taken = self
            .work
            .volume
            .update_ledger(&video.folder, NAME, |ledger| {
                ledger
                    .attempts
                    .retain(|attempt| attempt.path != video.entry || attempt.at != started);
                if !video.last.at.is_zero() {
                    ledger.note_attempt(video.last.clone());
                }
            });
        match taken {
            Ok(()) => self.forget(video),
            Err(error) => {
                let named = self.work.named(&video.path);
                self.work.say(&format!(
                    "could not take back the dialogue attempt of {named}: {error}"
                ));
            }
        }
    }

    /// Removes the row of the attempt that `start` wrote, as soon as the ledger has the answer. The
    /// rows of the folder come at the end of the pass. A container that dies before that leaves the
    /// video in the gap, where the texts on the volume answer for it.
    fn forget(&self, video: &Video) {
        let key = cells![
            self.work.library.clone(),
            video.path.clone(),
            Fact::Dialogue.name().to_owned()
        ];
        if let Err(error) = self
            .work
            .catalog
            .apply(&[Statement::new(ATTEMPTS.delete(2), key)])
        {
            let named = self.work.named(&video.path);
            self.work.say(&format!(
                "could not remove the dialogue attempt row of {named}: {error}"
            ));
        }
    }

    /// Writes the texts and the attempt to the ledger, and removes each file that it names no more.
    pub fn finish(
        &self,
        video: &Video,
        mut answer: Answer,
        failed: Option<&Failed>,
    ) -> Result<&'static str, Left> {
        let (result, attempt) = answer.attempt(video, failed, self.work.now());
        match answer.is_still_at(&video.absolute) {
            Ok(false) => {
                self.withdraw(video);
                self.remove_texts(video, &answer.written);
                return Err(Left::Video(super::read::REPLACED.to_owned()));
            }
            Err(error) if error.kind() == ErrorKind::NotFound => return Err(unless_gone(error)),
            _ => {}
        }
        answer.drop_the_unnamed(video);
        let mut dropped = Vec::new();
        let noted = self
            .work
            .volume
            .update_ledger(&video.folder, NAME, |ledger| {
                dropped = note_texts(ledger, video, &answer.texts, failed.is_none());
                ledger.note_attempt(attempt.clone());
            });
        noted.map_err(|error| refused(&error))?;
        self.work.count(Fact::Dialogue, result);
        self.forget(video);
        self.remove_texts(video, &dropped);
        Ok(result)
    }

    fn remove_texts(&self, video: &Video, texts: &[String]) {
        for text in texts {
            match self.work.volume.remove_dialogue_text(&video.folder, text) {
                Err(error) if !error.not_found() => {
                    let named = self.work.named(&video.path);
                    self.work.say(&format!(
                        "could not remove an earlier text of {named}: {error}"
                    ));
                }
                _ => {}
            }
        }
    }
}
