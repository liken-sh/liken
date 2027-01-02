//! Tells the webhooks of a Library which videos a walk added or replaced, with one document for all
//! of them. It happens after the hand-off, so a receiver can ask any screen for a title of the
//! document. A receiver that refuses does not fail the Job, because the catalog has the titles.

mod changes;
mod document;
mod post;

use std::time::SystemTime;

use self::changes::Changes;
use self::post::Receiver;
use super::{Close, counted};
use crate::catalog::days::seconds;
use crate::catalog::handoff::hand_off;
use crate::catalog::runs::{RunRow, WEBHOOKS};
use crate::http::Transport;
use crate::phases::Board;

/// The note with the document. It can be large, so it goes to the receivers from the file.
const DOCUMENT: &str = "webhook-body.json";

impl Close<'_> {
    /// Posts the document, and writes a run of its own that says who refused it. A walk that changed
    /// no video has neither.
    pub(super) fn tell_webhooks(
        &self,
        transport: &dyn Transport,
        started: SystemTime,
        finished: SystemTime,
    ) {
        let receivers = post::receivers(&self.program.environment);
        if receivers.is_empty() {
            return;
        }
        let Some(board) = &self.board else {
            return self.post_nothing(changes::NO_NOTE);
        };
        let titles = match self.write_document(board, started, finished) {
            Ok(titles) => titles,
            Err(why) => return self.post_nothing(&why),
        };
        let mut delivery = RunRow {
            worker: WEBHOOKS.to_owned(),
            job: self.job.clone(),
            started: seconds(self.now()),
            ..RunRow::default()
        };
        let refusals = self.post_to_all(transport, board, &receivers);
        delivery.finished = seconds(self.now());
        delivery.failure = refusals.join("; ");
        self.log.line(&format!(
            "posted {} to {}, and {} refused it",
            counted(titles, "title"),
            counted(receivers.len(), "webhook"),
            refusals.len()
        ));
        let (catalog, library) = (&self.catalog, &self.library);
        if let Err(error) = hand_off(catalog, library, &delivery, &self.log, self.hand_off) {
            self.log.line(&format!(
                "could not hand off the delivery of the webhooks: {error}"
            ));
        }
    }

    fn post_nothing(&self, why: &str) {
        self.log.line(&format!("posts no webhook: {why}"));
    }

    /// Writes the document into its note, and returns how many titles it has.
    fn write_document(
        &self,
        board: &Board,
        started: SystemTime,
        finished: SystemTime,
    ) -> Result<usize, String> {
        let changes = Changes::read(board, &self.catalog, &self.library)?;
        let changes = changes.by_item();
        if changes.files.is_empty() {
            return Err("the walk added or replaced no video".to_owned());
        }
        let mut titles = 0;
        board.write_note(DOCUMENT, |note| {
            titles = self.write_titles(note, &changes, started, finished)?;
            Ok(())
        })?;
        Ok(titles)
    }

    /// Posts to every receiver at once, so one that does not answer does not hold up the others.
    /// Returns what each that refused said.
    fn post_to_all(
        &self,
        transport: &dyn Transport,
        board: &Board,
        receivers: &[Receiver],
    ) -> Vec<String> {
        let (document, program) = (board.note_path(DOCUMENT), self.program);
        std::thread::scope(|threads| {
            let posts: Vec<_> = receivers
                .iter()
                .map(|receiver| {
                    threads.spawn(|| {
                        receiver.post(transport, &document, &program.clock, &program.ending)
                    })
                })
                .collect();
            let answers = posts.into_iter().zip(receivers).map(|(post, receiver)| {
                let answer = post
                    .join()
                    .unwrap_or_else(|_| Err("the program failed".to_owned()));
                answer.map_err(|why| receiver.refusal(&why))
            });
            answers.filter_map(Result::err).collect()
        })
    }
}

#[cfg(test)]
pub(super) mod tests;
