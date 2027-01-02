//! What mpv says on its socket, and the messages of the display that come through it.

use std::time::Duration;

use mpv_ipc::{Line, message};
use serde::Serialize;
use serde_json::Value;
use serde_json::value::RawValue;
use std::collections::HashMap;

use super::super::order::{Action, script_message};
use super::super::report::{OBSERVED, Report};
use super::super::subtitles;
use super::{Effect, Now, Playback, json};

/// The shortest time between two reports that change only the position. mpv sends the
/// position several times a second.
const INTERVAL: Duration = Duration::from_secs(1);

/// What the sidecar publishes when a person accepts the up-next offer. The program that
/// created the `Play` reads its own request back from it.
#[derive(Serialize)]
struct PlayNext<'a> {
    clock: String,
    action: &'a str,
    #[serde(skip_serializing_if = "Option::is_none")]
    request: Option<&'a RawValue>,
}

impl Playback {
    /// mpv's socket is open.
    pub fn opened(&mut self, now: Now) {
        self.connected = true;
        for (id, name) in (1..).zip(OBSERVED) {
            self.command(&mpv_ipc::observe(id, name));
        }
        self.log("command: connected to mpv's socket".to_string());
        self.choose_subtitles(now, subtitles::CONNECTED);
    }

    /// mpv closed its socket, or never opened one that the sidecar could read.
    pub fn closed(&mut self, now: Now) {
        self.connected = false;
        for line in self.requests.close() {
            self.log(line);
        }
        self.with_decode(super::Decode::clear);
        self.end_with_mpv(now);
        if let Some(choices) = &mut self.choices {
            let next = choices.close();
            self.choose(now, next);
        }
    }

    /// One line from mpv.
    pub fn line(&mut self, now: Now, line: &str) {
        match mpv_ipc::decode(line) {
            Some(Line::Property { name, value }) => self.property(now, &name, &value),
            Some(Line::Message(words)) => match words.first().map(String::as_str) {
                Some(message::EXIT) => {
                    self.log("command: the display asked to end the run, because back was pressed at the bare film".to_string());
                    self.end(now);
                }
                Some(message::NEXT_REQUEST) => self.play_next(now),
                Some(message::PRESENTATION_REQUEST) if self.playing.item > 0 => {
                    self.present();
                    self.offer();
                }
                _ => {}
            },
            Some(Line::FileLoaded) => self.choose_subtitles(now, subtitles::LOADED),
            Some(Line::Reply { id, data, error }) => {
                if let Some(line) = self.requests.answered(id, &error) {
                    self.log(line);
                } else if let Some(choices) = &mut self.choices
                    && let Some(next) = choices.answered(id, data, &error)
                {
                    self.choose(now, next);
                }
            }
            None => {}
        }
    }

    fn choose_subtitles(&mut self, now: Now, cause: &'static str) {
        if let Some(choices) = &mut self.choices {
            choices.add(cause);
            let next = choices.start();
            self.choose(now, next);
        }
    }

    // The positions that mpv sends while the film fades out don't count, so the ending
    // stays the last report.
    fn property(&mut self, now: Now, name: &str, value: &Value) {
        if !OBSERVED.contains(&name) {
            return;
        }
        let before = self.playing.clone();
        let report = match self.has_ended() {
            true => None,
            false => self.observe(now, name, value),
        };
        self.with_decode(|decode| decode.observe(name, value));
        let Some((report, at_once)) = report else {
            return;
        };
        if let Some(change) = self.playing.since(&before) {
            self.log(format!("command: mpv reports {change}"));
        }
        if self.playing.item != before.item {
            self.present();
            // The offer is for the whole run, so it goes out once.
            if before.item == 0 {
                self.offer();
            }
            self.with_decode(super::Decode::clear);
        }
        let waits = |last: Duration| now.elapsed < last + INTERVAL;
        if !at_once && self.reported.is_some_and(waits) {
            return;
        }
        self.reported = Some(now.elapsed);
        self.effects.push(Effect::State {
            topic: self.settings.topics.status.clone(),
            payload: json(&report),
        });
    }

    // The report after a change of a property, and whether to publish it at once. A
    // position that cannot have a version changes nothing.
    fn observe(&mut self, now: Now, name: &str, value: &Value) -> Option<(Report, bool)> {
        let mut playing = self.playing.clone();
        let at_once = playing.apply(name, value);
        if playing.position.is_empty() {
            self.version = None;
        } else if playing.position != self.playing.position {
            match self.versions.next(now.unix) {
                Ok(version) => self.version = Some(version),
                Err(error) => {
                    self.log(format!("command: cannot save the progress clock: {error}"));
                    return None;
                }
            }
        }
        self.playing = playing;
        if self.playing.item == 0 {
            return None;
        }
        let report = Report {
            play_uid: self.settings.play_uid.clone(),
            attempt: self.settings.attempt,
            pod: self.settings.pod_uid.clone(),
            position_version: self.version,
            ..self.playing.report()
        };
        self.last = Some(report.clone());
        if !report.position.is_empty() {
            self.last_with_position = Some(report.clone());
        }
        Some((report, at_once))
    }

    // An item with no block gets an empty one, and the display then shows what mpv reads
    // from the file.
    fn present(&mut self) {
        let blocks = &self.settings.presentations;
        let at = usize::try_from(self.playing.item - 1).ok();
        let block = at.and_then(|at| blocks.get(at));
        let block = block.map_or("{}", |block| block.get());
        let command = script_message(&[message::PRESENTATION, block]);
        self.command(&command);
    }

    fn offer(&mut self) {
        if let Some(next) = &self.settings.next {
            let command = script_message(&[message::NEXT, next.get()]);
            self.command(&command);
        }
    }

    fn play_next(&mut self, now: Now) {
        const CAUSE: &str = "command: the display accepted the up-next offer";
        let Some(next) = &self.settings.next else {
            self.log(format!(
                "{CAUSE}, ignored, because the Play has no next block"
            ));
            return;
        };
        let Some(topic) = self.settings.player_commands.clone() else {
            self.log(format!(
                "{CAUSE}, ignored, because the pod has no Player commands topic to publish on"
            ));
            return;
        };
        let clock = match self.versions.next(now.unix) {
            Ok(version) => version.to_string(),
            Err(error) => {
                self.log(format!("command: cannot save the up-next clock: {error}"));
                return;
            }
        };
        let fields: HashMap<String, &RawValue> =
            serde_json::from_str(next.get()).unwrap_or_default();
        let payload = json(&PlayNext {
            clock,
            action: Action::PLAY_NEXT,
            request: fields.get("request").copied(),
        });
        self.effects.push(Effect::Event {
            topic: topic.clone(),
            payload,
        });
        self.log(format!("{CAUSE}, published play-next to {topic}"));
    }
}
