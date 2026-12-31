//! The two ways to hear a song that people play along to: from the phone itself, or from the
//! splitter, some seconds later and without some of its parts. The mute of the phone at the
//! mixer is the switch, and nothing else stores the choice. So the key S, kubectl, and the
//! mixer's own app do the same, and nobody hears the song twice.

use super::{InputRow, Playback};
use crate::facts::Facts;
use crate::keys::KeyPress;
use crate::pages::Pages;

/// What the mixer says about the two ways.
#[derive(Clone, Debug, Default, PartialEq)]
#[cfg_attr(test, derive(serde::Deserialize), serde(default))]
pub struct SongSwitch {
    /// The inputs of the backing track. It's empty without a splitter that could play the
    /// song.
    pub phone: InputRow,
    /// Where the splitter plays.
    pub playback: Playback,
    /// People hear the phone itself. It's what the mixer said last, and missing until it said
    /// something.
    pub direct: Option<bool>,
}

impl SongSwitch {
    /// Names what the key S does.
    pub fn other_way(&self) -> &'static str {
        if self.phone.muted_next() {
            "split"
        } else {
            "direct"
        }
    }
}

impl Pages {
    /// Mutes the phone, so that people hear the split song, or ends that mute. On the way to
    /// the split song, it also ends the mute of the inputs on which the song comes back,
    /// because the key asks to hear it. It never mutes those, because the layers of a song and
    /// the click are there too.
    pub(crate) fn switch_song(&mut self, f: &Facts, _: &KeyPress) {
        let phone = &f.song.phone;
        if !phone.muted_next() {
            self.mute(&phone.tracks, false);
            return;
        }
        if let Some(why) = phone.deafens() {
            self.complain(f, why);
            return;
        }
        self.mute(&phone.tracks, true);
        self.mute(&f.song.playback.silenced(), false);
    }

    /// The message about a mixer that mutes what somebody is about to need, or an empty text.
    pub fn silence(&self, f: &Facts) -> String {
        let runs = self.song.as_ref().is_some_and(|song| song.run.is_some());
        if runs && f.layers_at.is_silent() {
            return format!(
                "You can't hear the layers or click because {} is muted at the mixer",
                f.layers_at.name
            );
        }
        if self.is_live_view() && f.splits && f.song.playback.is_silent() {
            return format!(
                "You can't hear the song because {} is muted at the mixer",
                f.song.playback.name
            );
        }
        String::new()
    }
}
