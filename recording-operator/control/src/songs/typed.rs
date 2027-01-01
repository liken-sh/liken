//! What somebody types or puts into a song: its title, the names of its layers, and its sections.
//! Unlike a mute or a tempo, it is still worth having when the API server is back after a while.
//! It is written then, unless somebody else changed the same thing since.

use recording::SongSpec;

use super::SongEdit;
use crate::song::places;

/// What such an edit changes.
#[derive(Clone, Copy, PartialEq)]
pub(super) enum Typed<'a> {
    Title,
    Layer(&'a str),
    Section(&'a str),
}

/// What a song has there. A layer or a section can be missing.
pub(super) type Text = Option<(String, i64)>;

impl SongEdit {
    pub(super) fn typed(&self) -> Option<Typed<'_>> {
        Some(match self {
            Self::Title(_) => Typed::Title,
            Self::NameLayer { layer, .. } => Typed::Layer(layer),
            Self::AddSection(section) => Typed::Section(&section.letter),
            Self::NameSection { letter, .. } | Self::RemoveSection { letter } => {
                Typed::Section(letter)
            }
            _ => return None,
        })
    }

    /// Whether a song has what somebody typed already. Two sections from two people can have the
    /// same letter.
    pub(super) fn is_in(&self, spec: &SongSpec) -> bool {
        if let Self::AddSection(section) = self {
            return places(spec).contains(section);
        }
        let Some(typed) = self.typed() else {
            return false;
        };
        let now = typed.in_song(spec);
        if now.is_none() {
            // The name of something that somebody took away is nowhere.
            return matches!(self, Self::RemoveSection { .. });
        }
        let mut next = spec.clone();
        self.apply(&mut next);
        typed.in_song(&next) == now
    }
}

impl Typed<'_> {
    pub fn in_song(self, spec: &SongSpec) -> Text {
        match self {
            Self::Title => Some((spec.title.clone(), 0)),
            Self::Layer(id) => {
                let layer = spec.layers.iter().find(|layer| layer.id == id)?;
                Some((layer.name.clone(), 0))
            }
            Self::Section(letter) => {
                let section = places(spec)
                    .iter()
                    .find(|section| section.letter == letter)?;
                Some((section.name.clone(), section.at))
            }
        }
    }

    pub fn was_changed(self) -> &'static str {
        match self {
            Self::Section(_) => "Section not saved: somebody else changed it",
            _ => "Name not saved: somebody else changed it",
        }
    }
}
