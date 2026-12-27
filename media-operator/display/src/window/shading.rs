//! Tells the scrims when to show and what the scene needs. This code is in
//! `Display` because the focus, the open panel, the film's position, and
//! its thumbnails are its fields, and `Display::update` runs it after every
//! message.

use iced::Task;

use super::{Display, Message};
use crate::art::trickplay::{self, ALL, Missing};
use crate::scrim::glance::Sheet;

/// One moment of a film: the item, and the number of the thumbnail nearest
/// the moment.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct Scene {
    item: u64,
    index: i64,
}

/// One sheet of thumbnails to read, for the scene that needs it.
#[derive(Debug, Clone)]
pub struct Reading {
    scene: Scene,
    dir: String,
}

/// The answer to a reading: the sheet, or the thumbnails that are missing.
pub type Answer = Result<Sheet, Missing>;

impl Reading {
    pub fn run(self) -> Message {
        Message::Scene(self.scene, Sheet::read(&self.dir, self.scene.index))
    }
}

/// What is known of the thumbnails of the film that plays.
#[derive(Debug, Default)]
pub struct Watch {
    /// The item that everything here belongs to.
    item: u64,
    /// The last sheet that was read.
    sheet: Option<Sheet>,
    /// Whether a read is running. One runs at a time, so a held seek key
    /// queues none.
    reading: bool,
    /// The thumbnails that the last failed read found missing, so none of
    /// them is asked for again.
    missing: Option<Missing>,
}

impl Display {
    /// The bands show with the words that stand on the bare film. A track
    /// panel is a card of its own and hides those words, so it takes the
    /// bands away too.
    ///
    /// Returns the sheet to read when the film has moved onto another one,
    /// whether or not the overlay is up.
    pub(super) fn follow_scene(&mut self) -> Option<Reading> {
        self.scrims.show(self.showing());
        if !self.focus.visible() {
            self.scrims.release();
        }
        // The next film starts afresh. A read of the last one that hangs is
        // left behind with it.
        if self.scene.item != self.art.item() {
            self.scene = Watch {
                item: self.art.item(),
                ..Watch::default()
            };
            self.scrims.forget();
        }
        let Some(dir) = self.art.thumbnails().map(str::to_string) else {
            self.guess();
            return None;
        };
        let scene = self.scene_now()?;
        let need = self
            .scene
            .sheet
            .as_ref()
            .and_then(|sheet| sheet.need(scene.index, &self.canvas, self.film.screen.as_ref()));
        if let Some(need) = need {
            if self.focus.visible() {
                self.scrims.need(need);
            }
            return None;
        }
        let missing = self.scene.missing.as_ref();
        if missing.is_some_and(|missing| missing.contains(&scene.index)) {
            self.guess();
            return None;
        }
        if self.scene.reading {
            return None;
        }
        self.scene.reading = true;
        Some(Reading { scene, dir })
    }

    fn guess(&mut self) {
        if self.focus.visible() {
            self.scrims.guess();
        }
    }

    fn scene_now(&self) -> Option<Scene> {
        let interval = trickplay::interval_ms();
        let ms = (self.film.position? * 1000.0) as i64;
        // The film's last thumbnail is of the last whole interval, and a
        // sheet is black past it.
        let end = self.film.duration.unwrap_or(f64::MAX);
        let last = ((end * 1000.0) as i64 - 1).max(0) / interval;
        Some(Scene {
            item: self.scene.item,
            index: ((ms + interval / 2) / interval).min(last),
        })
    }

    /// Takes an answer. `follow_scene` runs after this and reads the scene
    /// on the sheet, or asks again when the film has moved on. An answer for
    /// an earlier film changes nothing.
    pub(super) fn on_sheet(&mut self, scene: Scene, answer: Answer) {
        if scene.item != self.scene.item {
            return;
        }
        self.scene.reading = false;
        match answer {
            Ok(sheet) => self.scene.sheet = Some(sheet),
            Err(missing) => self.scene.missing = Some(missing),
        }
    }
}

/// Reads a sheet on the blocking pool. After a read that panics, the film is
/// taken to have no thumbnails.
pub fn read(reading: Reading) -> Task<Message> {
    let scene = reading.scene;
    Task::future(async move { tokio::task::spawn_blocking(move || reading.run()).await })
        .then(move |answer| Task::done(answer.unwrap_or(Message::Scene(scene, Err(ALL)))))
}
