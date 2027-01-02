//! The people that a document names.

use crate::fields::{ActorFields, Fields, Wanted, trimmed};
use crate::tokens::Tokens;

/// A person on the screen and the part that they played.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct CastMember {
    pub name: String,
    pub role: String,
}

/// An actor as the credits are read and written.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct Actor {
    pub name: String,
    pub role: String,
    /// The place in the billing, from 0.
    pub order: i64,
    /// The address of a picture.
    pub thumb: String,
}

/// The people behind the camera, in the order of the document.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct Crew {
    pub directors: Vec<String>,
    pub writers: Vec<String>,
}

/// The actors of any document in the order of their billing. An actor with no
/// billing comes after every one that has it. A document that can't be read
/// has none.
pub fn cast(document: &[u8]) -> Vec<Actor> {
    let wanted = Wanted {
        root: None,
        elements: &["actor"],
    };
    let Ok(mut fields) = wanted.read(&mut Tokens::new(document)) else {
        return Vec::new();
    };
    fields
        .actors
        .sort_by_key(|actor| actor.order.unwrap_or(i64::MAX));
    let named = cast_of(&fields.actors);
    named
        .zip(0..)
        .map(|(actor, order)| Actor {
            name: actor.name.trim().to_owned(),
            role: actor.role.trim().to_owned(),
            order,
            thumb: actor.thumb.trim().to_owned(),
        })
        .collect()
}

/// The directors and the writers of any document. One that can't be read has
/// none.
pub fn crew(document: &[u8]) -> Crew {
    let wanted = Wanted {
        root: None,
        elements: &["director", "writer", "credits"],
    };
    wanted
        .read(&mut Tokens::new(document))
        .map(|fields| Crew {
            directors: trimmed(&fields.directors),
            writers: writers(&fields),
        })
        .unwrap_or_default()
}

// The actors with a name, in the order of the document.
fn cast_of(actors: &[ActorFields]) -> impl Iterator<Item = &ActorFields> {
    actors.iter().filter(|actor| !actor.name.trim().is_empty())
}

pub(crate) fn cast_members(actors: &[ActorFields]) -> Vec<CastMember> {
    cast_of(actors)
        .map(|actor| CastMember {
            name: actor.name.trim().to_owned(),
            role: actor.role.trim().to_owned(),
        })
        .collect()
}

// Jellyfin names a writer in a `writer` element and Kodi in a `credits`
// element, and a file can have both. Each name counts once.
pub(crate) fn writers(fields: &Fields) -> Vec<String> {
    let mut writers = trimmed(&fields.writers);
    writers.extend(trimmed(&fields.credits));
    let mut held = std::collections::HashSet::new();
    writers.retain(|writer| held.insert(writer.clone()));
    writers
}
