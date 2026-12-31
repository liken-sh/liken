//! Why the clock doesn't start, or stopped although nobody stopped it.

use recording::Condition;

use super::{CLOCK_READY, ClockHearing, PLAYBACK_NOT_READY};

pub fn cant_start(ready: &Condition) -> String {
    if ready.message.is_empty() {
        return format!(
            "The clock can't start: the Recorder has no {CLOCK_READY} condition yet. Check that recording-operator runs the same release as this screen"
        );
    }
    if ready.reason == PLAYBACK_NOT_READY {
        return "The clock can't start: the computer can't play to the mixer. Check that the mixer is on and that its USB cable is in".into();
    }
    format!("The clock can't start. {}", ready.message)
}

pub fn fault_of(heard: &ClockHearing) -> String {
    let words = match &*heard.reason {
        "StartExpired" => {
            "The clock didn't start: the start arrived too late. Press J to try again"
        }
        "StartTooEarly" => {
            "The clock didn't start: the clocks of the machines differ by more than 10 seconds. Set the time of the machines"
        }
        "SinkMissing" => {
            "The clock didn't start: the mixer doesn't answer. Check that it's on and that its USB cable is in, and press J"
        }
        "SinkLost" => {
            "The clock stopped: the mixer went away. Check that it's on and that its USB cable is in, and press J"
        }
        "ConductorRestarted" | "Ending" => {
            "The clock stopped because its program started again. Press J to start it"
        }
        reason if heard.message.is_empty() => {
            return format!("The clock stopped: {reason}. Press J to start it");
        }
        _ if heard.message.starts_with(char::is_uppercase) => {
            return format!("The clock stopped. {}", heard.message);
        }
        _ => return format!("The clock stopped: {}", heard.message),
    };
    words.into()
}
