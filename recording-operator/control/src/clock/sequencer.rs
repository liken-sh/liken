//! The Sequencers of midi-operator, as far as the page needs them. Each one is a program that
//! plays an instrument on a `MidiClock`.

use std::sync::Arc;

use recording::{Condition, Conditions, Pattern, Sequencer, Tempo};

use super::{Former, meter_of};

/// What a program can play, and why it doesn't.
pub trait Performer {
    fn name(&self) -> &str;
    fn ready(&self) -> Condition;
    /// Whether it can play a Synthesizer. With a selector, it can be any.
    fn can_play(&self, synthesizer: &str) -> bool;
    /// What it plays. Until somebody chooses, that is the first one of its list.
    fn pattern(&self, tempo: Tempo) -> &str;
    /// What somebody chose. Without a choice, a player of files plays the first one that fits
    /// the clock. Its `status.pattern` says so too, but in the meter of the last run while the
    /// clock stands.
    fn chosen(&self, tempo: Tempo) -> &str;
    fn fitting(&self, tempo: Tempo) -> Vec<&Pattern>;
    fn has(&self, pattern: &str, tempo: Tempo) -> bool;
    fn has_styles(&self) -> bool;
    /// Whether it plays the channel that drums have by an old custom.
    fn is_on_drums(&self) -> bool;
    /// The pattern that comes by steps after the chosen one among those that fit, if there is
    /// another one.
    fn another_pattern(&self, tempo: Tempo, by: isize) -> Option<&str>;
    /// The first pattern of the style that comes by steps after the chosen one, if there is
    /// another style.
    fn another_style(&self, tempo: Tempo, by: isize) -> Option<&str>;
    /// The words of the row for what the program plays, and none while nobody knows, as for
    /// drums without a choice. A name in the API has hyphens, and a person reads spaces.
    fn playing(&self, tempo: Tempo) -> Vec<String>;
    /// Whether it plays its channel, or will as soon as it has started. The channel of one
    /// that somebody has to repair is free for a person.
    fn holds_channel(&self, tempo: Tempo) -> bool;
    /// Why it doesn't play in a few words, and what to do about it. The `Ready` condition has
    /// the long form. `advice` adds how to get to a pattern that fits.
    fn unready(&self, tempo: Tempo, advice: impl FnOnce(&str) -> String) -> Unready;
}

/// Why a program doesn't play.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct Unready {
    /// It's empty for a program that plays.
    pub words: String,
    /// Nobody has to do anything.
    pub passing: bool,
}

fn fits(pattern: &Pattern, tempo: Tempo) -> bool {
    pattern.beats == 0 || pattern.beats == tempo.beats && pattern.unit == tempo.unit
}

/// Goes by steps around a list of this length.
pub(super) fn around(at: usize, by: isize, length: usize) -> usize {
    let length = length.cast_signed();
    (at.cast_signed() + by).rem_euclid(length).cast_unsigned()
}

impl Performer for Sequencer {
    fn name(&self) -> &str {
        &self.metadata.name
    }

    fn ready(&self) -> Condition {
        self.status
            .conditions
            .named("Ready")
            .cloned()
            .unwrap_or_default()
    }

    fn can_play(&self, synthesizer: &str) -> bool {
        let plays = &self.spec.plays;
        !plays.selector.is_empty()
            || !plays.synthesizer.is_empty() && plays.synthesizer == synthesizer
    }

    fn pattern(&self, tempo: Tempo) -> &str {
        let chosen = self.chosen(tempo);
        if chosen.is_empty() {
            self.status.patterns.first().map_or("", |first| &first.name)
        } else {
            chosen
        }
    }

    fn chosen(&self, tempo: Tempo) -> &str {
        if self.spec.pattern.is_empty()
            && self.spec.files.is_some()
            && let Some(first) = self.fitting(tempo).first()
        {
            return &first.name;
        }
        &self.spec.pattern
    }

    fn fitting(&self, tempo: Tempo) -> Vec<&Pattern> {
        self.status
            .patterns
            .iter()
            .filter(|pattern| fits(pattern, tempo))
            .collect()
    }

    fn has(&self, pattern: &str, tempo: Tempo) -> bool {
        self.fitting(tempo).iter().any(|each| each.name == pattern)
    }

    fn has_styles(&self) -> bool {
        self.status
            .patterns
            .iter()
            .any(|pattern| !pattern.style.is_empty())
    }

    fn is_on_drums(&self) -> bool {
        self.spec.plays.channel == 10
    }

    fn another_pattern(&self, tempo: Tempo, by: isize) -> Option<&str> {
        let fitting = self.fitting(tempo);
        let at = fitting
            .iter()
            .position(|each| each.name == self.pattern(tempo));
        let next = match at {
            _ if fitting.is_empty() => return None,
            Some(0) if fitting.len() == 1 => return None,
            Some(at) => around(at, by, fitting.len()),
            None if by > 0 => around(0, by - 1, fitting.len()),
            None => around(0, by, fitting.len()),
        };
        Some(&fitting[next].name)
    }

    fn another_style(&self, tempo: Tempo, by: isize) -> Option<&str> {
        let fitting = self.fitting(tempo);
        let mut styles: Vec<&str> = Vec::new();
        let mut style = "";
        for each in &fitting {
            if !styles.contains(&&*each.style) {
                styles.push(&each.style);
            }
            if each.name == self.pattern(tempo) {
                style = &each.style;
            }
        }
        if styles.len() < 2 {
            return None;
        }
        let next = match styles.iter().position(|each| *each == style) {
            Some(at) => around(at, by, styles.len()),
            None if by < 0 => around(0, by, styles.len()),
            None => around(0, by - 1, styles.len()),
        };
        fitting
            .iter()
            .find(|each| each.style == styles[next])
            .map(|each| &*each.name)
    }

    fn playing(&self, tempo: Tempo) -> Vec<String> {
        let name = self.chosen(tempo);
        if name.is_empty() {
            return Vec::new();
        }
        let styled = self
            .status
            .patterns
            .iter()
            .find(|each| each.name == name && !each.style.is_empty());
        let words = styled.map_or_else(
            || name.to_owned(),
            |each| format!("{} · {name}", each.style),
        );
        vec![words.replace('-', " ")]
    }

    fn holds_channel(&self, tempo: Tempo) -> bool {
        let unready = self.unready(tempo, str::to_owned);
        unready.words.is_empty() || unready.passing
    }

    fn unready(&self, tempo: Tempo, advice: impl FnOnce(&str) -> String) -> Unready {
        let ready = self.ready();
        if ready.is_true() || self.misses_its_form(tempo) {
            return Unready::default();
        }
        let starting = Unready {
            words: "starting".to_owned(),
            passing: true,
        };
        let plays = &self.spec.plays;
        let words = match &*ready.reason {
            "" | "Starting" => return starting,
            "ClockNotFound" => format!("can't find the MidiClock {}", self.spec.clock),
            "ClockNotReady" => format!("the MidiClock {} isn't ready", self.spec.clock),
            "SynthesizerNotFound" => format!(
                "no synthesizer has the name {}: correct it in the Sequencer",
                plays.synthesizer
            ),
            "InvalidSelector" | "NoMatch" => {
                "a MIDI port is missing: connect the instrument, or correct the Sequencer".into()
            }
            "SeveralMatches" => "several MIDI ports match: correct the Sequencer".into(),
            "DifferentMachines" => "its instruments and the clock aren't on one machine".into(),
            "NodeNotReady" => "its machine isn't ready".into(),
            "NoFreeCable" => "its machine has too few free virtual MIDI cables".into(),
            "ImagePullFailed" => "can't get its program: correct the image of the Sequencer".into(),
            "ContainerRestarting" => "its program keeps stopping: read the log of its pod".into(),
            "ChannelNotReceived" => {
                let target = if plays.synthesizer.is_empty() {
                    "the instrument"
                } else {
                    &plays.synthesizer
                };
                format!(
                    "{target} has no sound on MIDI channel {}: select one that does",
                    plays.channel
                )
            }
            // The status is behind the key.
            "PatternNotFound" | "MeterNotPlayed" if self.has(self.pattern(tempo), tempo) => {
                return starting;
            }
            "PatternNotFound" => advice("doesn't have this pattern"),
            "MeterNotPlayed" => advice(&format!("doesn't play in {}", meter_of(tempo))),
            _ => match ready.message.split(". ").next() {
                Some(first) if !first.is_empty() => first.to_owned(),
                _ => "isn't ready: read its Ready condition".into(),
            },
        };
        Unready {
            words,
            passing: false,
        }
    }
}

/// Returns the Sequencers of a namespace that follow a clock, by their names.
pub fn followers_of(clock: &str, namespace: &str, all: &[Arc<Sequencer>]) -> Vec<Arc<Sequencer>> {
    let follows = |each: &&Arc<Sequencer>| {
        let metadata = &each.metadata;
        each.spec.clock == clock
            && metadata.namespace == namespace
            && metadata.deletion_timestamp.is_none()
    };
    let mut found: Vec<_> = all.iter().filter(follows).cloned().collect();
    found.sort_by(|one, other| one.metadata.name.cmp(&other.metadata.name));
    found
}

/// Puts the Sequencers with these names first, in the order of the names. The others keep
/// theirs. A name that no Sequencer has does nothing.
pub fn in_order(mut all: Vec<Arc<Sequencer>>, names: &[String]) -> Vec<Arc<Sequencer>> {
    let place = |each: &Arc<Sequencer>| {
        names
            .iter()
            .position(|name| name == each.name())
            .unwrap_or(names.len())
    };
    all.sort_by_key(place);
    all
}
