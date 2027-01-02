//! What arrives from the message bus: the keys of the remotes, the marks that say which
//! `Player` has each remote's focus, the level of the `Player`, and the commands of other
//! programs.

use media_screen::volume;
use mqtt_client::Message;

use super::super::keys::{self, Press};
use super::super::order::{Action, Order, script_message};
use super::super::settings::Remote;
use super::{Effect, Now, Playback, json};
use crate::topics;

impl Playback {
    /// One message. A topic that is not the level's and not a remote's is the commands
    /// topic.
    pub fn message(&mut self, now: Now, message: &Message) {
        let topic = message.topic.as_str();
        if topic == self.settings.volume {
            self.level(message);
            return;
        }
        let of_remote = |one: &&Remote| one.events == topic || one.focus == topic;
        if let Some(remote) = self.settings.remotes.iter().find(of_remote) {
            let remote = remote.clone();
            match remote.events == topic {
                true => self.key(now, &remote, &message.payload),
                false => {
                    let mark = String::from_utf8_lossy(&message.payload).into_owned();
                    self.marks.insert(remote.events, mark);
                }
            }
            return;
        }
        let cause = format!("a message on {topic}");
        match serde_json::from_slice::<Option<Order>>(&message.payload) {
            Ok(order) => self.carry_out(now, &cause, &order.unwrap_or_default(), false),
            Err(error) => self.log(format!(
                "command: {cause} ignored, because it does not decode: {error}"
            )),
        }
    }

    // mpv plays at its full level, and the sound device sets the level. So the display
    // draws the level of the device, and mpv's own stays as it is. The retained level is
    // the one from before this pod, which nobody changed just now.
    fn level(&mut self, message: &Message) {
        let Some(level) = volume::parse(&message.payload) else {
            return;
        };
        let draws = level.draws_after(self.volume);
        self.volume = level;
        if message.retained {
            return;
        }
        let word = |yes: bool| if yes { "yes" } else { "no" };
        let command = script_message(&[
            mpv_ipc::message::VOLUME_CHANGED,
            &level.level.to_string(),
            word(level.muted),
            word(draws),
        ]);
        self.command(&command);
    }

    // A press writes one line with what it did, or why it did nothing. A repeat writes
    // none, and the release of the key says how often it repeated.
    fn key(&mut self, now: Now, remote: &Remote, payload: &[u8]) {
        let Ok(event) = serde_json::from_slice::<Press>(payload) else {
            return;
        };
        if keys::is_volume(&event.key) {
            return;
        }
        let name = topics::remote_of(&remote.events);
        let cause = format!("{} from remote {name}", event.key);
        let held = (remote.events.clone(), event.key.clone());
        if event.value == keys::RELEASE {
            if let Some(count) = self.repeats.remove(&held) {
                let times = if count == 1 { "repeat" } else { "repeats" };
                self.log(format!("command: {cause} released after {count} {times}"));
            }
            return;
        }
        let mark = self.marks.get(&remote.events).map_or("", String::as_str);
        let order = if self.settings.player.is_empty() || mark != self.settings.player {
            Err(match mark {
                "" => "no focus mark names a player for this remote".to_string(),
                player => format!("focus is on player {player}"),
            })
        } else {
            keys::bound(&event).ok_or("the playback table has no row for it".to_string())
        };
        let order = match order {
            Ok(order) => order,
            Err(reason) => {
                if event.value == keys::PRESS {
                    self.log(format!("command: {cause} ignored, because {reason}"));
                }
                return;
            }
        };
        if order.action == Action::CYCLE_FOCUS {
            self.cycle_focus(&cause, &remote.focus);
            return;
        }
        let repeats = event.value == keys::REPEAT;
        if repeats {
            *self.repeats.entry(held).or_default() += 1;
        }
        let order = Order {
            remote: name,
            ..order
        };
        self.carry_out(now, &cause, &order, repeats);
    }

    // The operator moves the mark to the next `Player`.
    fn cycle_focus(&mut self, cause: &str, focus: &str) {
        if focus.is_empty() {
            self.log(format!(
                "command: {cause} ignored, because the remote has no focus topic"
            ));
            return;
        }
        let topic = topics::focus_cycle(focus);
        self.effects.push(Effect::Event {
            topic: topic.clone(),
            payload: Vec::new(),
        });
        self.log(format!(
            "command: {cause}: cycle focus, published the cycle request to {topic}"
        ));
    }

    fn carry_out(&mut self, now: Now, cause: &str, order: &Order, repeats: bool) {
        match order.action.as_str() {
            Action::HOME => return self.home(now, cause, order),
            Action::STOP => {
                self.log(format!("command: {cause}: stop, so the run ends"));
                return self.end(now);
            }
            _ => {}
        }
        let Some(command) = order.for_mpv() else {
            self.log(format!(
                "command: {cause} ignored, because this build has no command for the action {:?}",
                order.action
            ));
            return;
        };
        if repeats {
            self.command(&order.repeated(command));
        } else {
            let line = format!("command: {cause}: {}", order.describe());
            self.request(&line, command);
        }
        if let Some(feedback) = order.feedback() {
            self.command(&feedback);
        }
    }

    // The program that draws the screen between films shows its home page then. It gets
    // the command before the ending.
    fn home(&mut self, now: Now, cause: &str, order: &Order) {
        let ending = match self.settings.player_commands.clone() {
            Some(topic) => {
                let home = Order {
                    amount: 0,
                    ..order.clone()
                };
                let line = format!("published the home command to {topic}");
                self.effects.push(Effect::Event {
                    topic,
                    payload: json(&home),
                });
                line
            }
            None => "with no Player commands topic to publish on".to_string(),
        };
        self.log(format!("command: {cause}: home, {ending}, so the run ends"));
        self.end(now);
    }
}
