//! The end of the run. Each way to end it takes the same steps: the display's exit, a
//! stop or a home, mpv's own end, and SIGTERM.
//!
//! The ending goes to the bus first, with the last position. The operator then labels the
//! pod, and the compositor fades the film out. mpv must still draw it then, so the sidecar
//! waits before it tells mpv to quit.

use std::time::Duration;

use super::super::order;
use super::{Effect, Now, Playback, json};

/// How long mpv draws the film after the ending went out. The time belongs to the
/// compositor and not to the `Player`, so it is no setting.
const GRACE: Duration = Duration::from_millis(500);

/// How long the container stays after its last messages. mpv closes its socket a moment
/// before its process ends. If the sidecar were gone by then, the kubelet could start it
/// again, because its `restartPolicy` is `Always`, and the pod would hold its claims for
/// longer before the next film.
const LINGER: Duration = Duration::from_millis(500);

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Ending {
    /// The run goes on.
    None,
    /// The ending went out, and mpv still draws. `leaves` is whether the container exits
    /// afterwards, and not only when mpv closes its socket.
    Grace { until: Duration, leaves: bool },
    /// mpv got its quit, and the sidecar waits until it closes its socket.
    Quit,
    /// The last messages went out, and mpv's process ends.
    Linger { until: Duration },
    /// The container exits.
    Done,
}

impl Ending {
    pub fn deadline(self) -> Option<Duration> {
        match self {
            Self::Grace { until, .. } | Self::Linger { until } => Some(until),
            _ => None,
        }
    }
}

impl Playback {
    pub(super) fn has_ended(&self) -> bool {
        self.ending != Ending::None
    }

    /// Ends the run because somebody asked for it. In the grace of an earlier ending, it
    /// changes nothing.
    pub(super) fn end(&mut self, now: Now) {
        match self.ending {
            Ending::None => self.publish_ending(now, false),
            Ending::Quit => self.command(&order::quit()),
            Ending::Grace { .. } | Ending::Linger { .. } | Ending::Done => {}
        }
    }

    /// The kubelet asked the container to stop. mpv is in another container, which gets
    /// a SIGTERM too, so the sidecar doesn't wait for its socket.
    pub fn stop(&mut self, now: Now) {
        if let Ending::Grace { leaves: true, .. } | Ending::Linger { .. } | Ending::Done =
            self.ending
        {
            return;
        }
        self.log("command: the kubelet asked the pod to stop, so the run ends".to_string());
        if self.has_ended() {
            self.command(&order::quit());
            self.leave(now);
        } else {
            self.publish_ending(now, true);
        }
    }

    /// mpv closed its socket.
    pub(super) fn end_with_mpv(&mut self, now: Now) {
        if self.has_ended() {
            self.leave(now);
            return;
        }
        self.log("command: mpv closed its socket, so the run ends".to_string());
        self.publish_ending(now, true);
    }

    /// Takes the next step of the ending, if its time has come.
    pub(super) fn end_wait(&mut self, now: Now) {
        match self.ending {
            Ending::Grace { until, leaves } if now.elapsed >= until => {
                self.command(&order::quit());
                match leaves {
                    true => self.leave(now),
                    false => self.ending = Ending::Quit,
                }
            }
            Ending::Linger { until } if now.elapsed >= until => {
                self.ending = Ending::Done;
                self.effects.push(Effect::Done);
            }
            _ => {}
        }
    }

    // A run that mpv reported no item of has no ending to publish. The end of the pod
    // ends it.
    fn publish_ending(&mut self, now: Now, leaves: bool) {
        self.ending = Ending::Grace {
            until: now.elapsed + GRACE,
            leaves,
        };
        let Some(last) = self.last.take() else {
            return;
        };
        let mut ending = match self.last_with_position.take() {
            Some(with_position) if last.position.is_empty() => with_position,
            _ => last,
        };
        ending.ended = true;
        let topic = self.settings.topics.status.clone();
        self.effects.push(Effect::Record {
            topic: topic.clone(),
            payload: json(&ending),
        });
        self.log(format!(
            "command: run ended at item {}, {}, published the ending to {topic}",
            ending.item, ending.position
        ));
    }

    // An empty payload deletes the retained report, so a finished `Play` doesn't read as
    // playing.
    fn leave(&mut self, now: Now) {
        if let Ending::Linger { .. } | Ending::Done = self.ending {
            return;
        }
        self.ending = Ending::Linger {
            until: now.elapsed + LINGER,
        };
        let offline = self.settings.availability("offline");
        for (topic, payload) in [
            (&self.settings.topics.status, Vec::new()),
            (&self.settings.topics.availability, offline.into()),
        ] {
            self.effects.push(Effect::Record {
                topic: topic.clone(),
                payload,
            });
        }
    }
}
