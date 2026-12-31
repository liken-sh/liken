//! A drum kit with three microphones is one row of the live view, one key, and one layer of
//! a song.

use recording::Capture;

/// An instrument, a backing track, a group of the Studio, a pair of a left and a right
/// input, or one input.
#[derive(Clone, Debug, Default, PartialEq)]
#[cfg_attr(test, derive(serde::Deserialize), serde(default))]
pub struct InputRow {
    pub name: String,
    pub tracks: Vec<InputTrack>,
    /// A song that people play along to. Nobody records a layer with it.
    pub backing: bool,
    /// The splitter can play the song. The mute of its input is then the choice between the
    /// two, so only the key S changes it.
    pub split: bool,
}

/// One input of the audio interface.
#[derive(Clone, Debug, Default, PartialEq)]
#[cfg_attr(test, derive(serde::Deserialize), serde(default))]
pub struct InputTrack {
    pub name: String,
    pub number: i64,
    /// What a command mutes. `input` is empty for a signal that isn't an input of a Mixer.
    pub mixer: String,
    pub input: String,
    /// It's missing until the mixer reported it, and `tap` is empty until then.
    pub muted: Option<bool>,
    pub tap: Capture,
    /// What a key asked for, until the mixer did it.
    pub wanted: Option<bool>,
}

impl InputTrack {
    /// The mute that a key asked for, or else what the mixer says.
    pub fn muted_soon(&self) -> Option<bool> {
        self.wanted.or(self.muted)
    }
}

/// The small print of some inputs, such as "in 3·4".
pub fn print(tracks: &[&InputTrack]) -> String {
    if tracks.is_empty() {
        return String::new();
    }
    let numbers: Vec<_> = tracks
        .iter()
        .map(|track| track.number.to_string())
        .collect();
    format!("in {}", numbers.join("·"))
}

fn follows_mute(tap: &Capture) -> bool {
    tap.tap == "POST" || tap.tap.ends_with("+M")
}

impl InputRow {
    pub fn names(&self) -> Vec<String> {
        self.tracks.iter().map(|track| track.name.clone()).collect()
    }

    pub fn has(&self, track: &str) -> bool {
        self.tracks.iter().any(|each| each.name == track)
    }

    /// The name of the first track. A track has one row, but an instrument can have the name
    /// of an input.
    pub fn id(&self) -> &str {
        self.tracks.first().map_or("", |track| &track.name)
    }

    pub fn print(&self) -> String {
        if self.tracks.is_empty() {
            return "in ".to_owned();
        }
        print(&self.tracks.iter().collect::<Vec<_>>())
    }

    /// Whether the mixer can mute the row. Without that, the row has no key.
    pub fn is_mutable(&self) -> bool {
        let known = |track: &InputTrack| !track.input.is_empty() && track.muted.is_some();
        !self.split && !self.tracks.is_empty() && self.tracks.iter().all(known)
    }

    /// Whether nobody hears the row.
    pub fn is_muted(&self) -> bool {
        !self.split
            && !self.tracks.is_empty()
            && self.tracks.iter().all(|track| track.muted == Some(true))
    }

    /// What the next key does: the opposite of the last one, also when the mixer hasn't done
    /// that yet.
    pub fn muted_next(&self) -> bool {
        self.tracks
            .iter()
            .any(|track| track.muted_soon() == Some(false))
    }

    /// Why a mute would also change what is saved.
    pub fn unsafe_to_mute(&self) -> Option<String> {
        self.trouble(
            |name| format!("Can't mute {name} from here. It might silence the recording too"),
            |name| format!("Can't mute {name} from here. It would silence the recording too"),
        )
    }

    /// Why a mute of the phone would also keep the song from the splitter.
    pub fn deafens(&self) -> Option<String> {
        self.trouble(
            |name| format!("Can't mute {name} from here. It might cut off the splitter too. Check its USB tap at the mixer"),
            |name| format!("Can't mute {name} from here. It would cut off the splitter too. Move its USB tap before the mute"),
        )
    }

    /// The first track whose signal leaves the mixer after the mute, or that nobody knows it
    /// of, decides.
    fn trouble(
        &self,
        unknown: impl Fn(&str) -> String,
        follows: impl Fn(&str) -> String,
    ) -> Option<String> {
        self.tracks.iter().find_map(|track| match &track.tap {
            tap if tap.tap.is_empty() => Some(unknown(&self.name)),
            tap if follows_mute(tap) => Some(follows(&self.name)),
            _ => None,
        })
    }

    /// Whether people hear at least one input of the row, and nothing while the mixer hasn't
    /// said enough to know.
    pub fn is_heard(&self) -> Option<bool> {
        if self.tracks.iter().any(|track| track.muted == Some(false)) {
            return Some(true);
        }
        let known =
            !self.tracks.is_empty() && self.tracks.iter().all(|track| track.muted.is_some());
        known.then_some(false)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn whether_people_hear_a_row() {
        let (yes, no) = (Some(true), Some(false));
        for (muted, want) in [
            (vec![yes, yes], Some(false)),
            (vec![no, no], Some(true)),
            (vec![yes, no], Some(true)),
            (vec![None, no], Some(true)),
            (vec![yes, None], None),
            (vec![None, None], None),
            (vec![], None),
        ] {
            let track = |muted: &Option<bool>| InputTrack {
                muted: *muted,
                ..InputTrack::default()
            };
            let row = InputRow {
                tracks: muted.iter().map(track).collect(),
                ..InputRow::default()
            };
            assert_eq!(row.is_heard(), want, "{muted:?}");
        }
    }
}
