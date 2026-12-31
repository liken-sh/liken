//! Finds the chord in some keys. The rules follow what players do most, so a chord
//! can get another name than a book of theory gives it.

use crate::pitches::Pitches;
use crate::shapes::{ON_THE_LOWEST_KEY, SHAPES, Shape, TRIADS};
use crate::{Chord, Fifth, Pitch, Seventh, Third};

/// It divides the hands. A melody is above it.
const MIDDLE_C: u8 = 60;

/// An octave, in half steps.
const OCTAVE: u8 = 12;

/// The chord of some keys, from the lowest one up.
pub(crate) fn chord(held: &[u8]) -> Option<Chord> {
    // With three keys, the left hand has a chord, and the right one plays over it.
    let low = held.partition_point(|&key| key < MIDDLE_C);
    let held = if low >= 3 { &held[..low] } else { held };
    let (&first, rest) = held.split_first()?;

    let (all, above) = (pitches(held), pitches(rest));
    let lowest = Pitch::of(first);
    let alone = Chord {
        root: lowest,
        bass: lowest,
        third: None,
        fifth: Some(Fifth::Perfect),
        seventh: None,
    };
    // A left hand plays the bass when it's an octave or more below the rest.
    let apart = rest.first().is_some_and(|next| next - first >= OCTAVE);
    if all.len() < 3 {
        return match rest {
            _ if first >= MIDDLE_C => None,
            [] => Some(alone),
            _ if apart => Some(alone),
            _ => Some(pair(lowest, all)),
        };
    }

    let found = name(all, lowest).or_else(|| crowded(held, all, above));
    if let Some(below) = under_melody(held)
        && found.is_none_or(|found| found.root != below.root)
    {
        // A chord of one hand never has a key more than a fourth above the
        // others. Closer than that, all four can be a seventh chord.
        let far = held[3] - held[2] > 5;
        let has_third = |found: Chord| matches!(found.third, Some(Third::Minor | Third::Major));
        if far || !found.is_some_and(has_third) {
            return Some(below);
        }
    }
    let over_lowest = |found: Chord| Chord {
        bass: lowest,
        ..found
    };
    match found {
        Some(found) if apart => Some(over_lowest(found)),
        Some(found) => Some(found),
        None => name(above, Pitch::of(rest[0]))
            .map(over_lowest)
            .or((apart && first < MIDDLE_C).then_some(alone)),
    }
}

fn pitches(keys: &[u8]) -> Pitches {
    keys.iter().copied().map(Pitch::of).collect()
}

/// The triad of the three lowest keys, when they lie together and have others above
/// them, which can be a melody.
fn under_melody(held: &[u8]) -> Option<Chord> {
    if held.len() < 4 || held[2] - held[0] >= OCTAVE {
        return None;
    }
    anywhere(&SHAPES[..TRIADS], pitches(&held[..3]), Pitch::of(held[0]))
}

/// The chord of one or two pitches, by the half steps between them.
fn pair(lowest: Pitch, both: Pitches) -> Chord {
    let interval = (1..OCTAVE).find(|&each| both.has(lowest.up(each)));
    let (root, third) = match interval {
        Some(3) => (lowest, Some(Third::Minor)),
        Some(4) => (lowest, Some(Third::Major)),
        Some(5) => (lowest.up(5), None),
        // A third, turned around.
        Some(8) => (lowest.up(8), Some(Third::Major)),
        Some(9) => (lowest.up(9), Some(Third::Minor)),
        _ => (lowest, None),
    };
    Chord {
        root,
        bass: root,
        third,
        fifth: Some(Fifth::Perfect),
        seventh: None,
    }
}

/// The chord of exactly these notes. The lowest one is the root if it can be.
fn name(notes: Pitches, lowest: Pitch) -> Option<Chord> {
    // A ninth has a name only above its root. Below it, it's another bass.
    let ninth = lowest.up(2);
    on(notes, lowest)
        .or_else(|| on(notes.without(ninth), lowest))
        .or_else(|| anywhere(&SHAPES, notes, lowest))
}

fn on(notes: Pitches, root: Pitch) -> Option<Chord> {
    let found = SHAPES.iter().find(|shape| shape.on(root) == notes)?;
    Some(found.chord(root))
}

/// The first of the shapes that fits on any root. An augmented triad fits on each of
/// its three notes, and the lowest one is its root.
fn anywhere(shapes: &[Shape], notes: Pitches, lowest: Pitch) -> Option<Chord> {
    shapes.iter().find_map(|shape| {
        let root = (0..OCTAVE)
            .map(|each| lowest.up(each))
            .find(|&root| shape.on(root) == notes)?;
        Some(shape.chord(root))
    })
}

/// The chord of more notes than a shape has.
fn crowded(held: &[u8], notes: Pitches, above: Pitches) -> Option<Chord> {
    let lowest = Pitch::of(held[0]);
    // The top key is a melody when it's far away, and the others are a chord on the
    // lowest one.
    let (others, top) = held.split_at(held.len() - 1);
    if top[0] - others[others.len() - 1] > 5
        && let Some(found) = name(pitches(others), lowest)
        && found.root == lowest
    {
        return Some(found);
    }
    let own = ON_THE_LOWEST_KEY
        .iter()
        .find(|(shape, extra)| shape.on(lowest).with(lowest.up(*extra)) == notes);
    if let Some((shape, _)) = own {
        return Some(shape.chord(lowest));
    }
    // A key a fifth or more below a chord is another bass.
    if held[1] - held[0] >= 7 && name(above, Pitch::of(held[1])).is_some() {
        return None;
    }
    extended(notes, lowest)
}

/// A note on top of a chord, in half steps above the root, and the third and the seventh
/// that the chord has to have. With no seventh here, the chord can have any or none.
struct Tension(u8, Third, Option<Seventh>);

const TENSIONS: [Tension; 6] = [
    // A ninth.
    Tension(2, Third::Major, None),
    Tension(2, Third::Minor, None),
    // A flat and a sharp one.
    Tension(1, Third::Major, Some(Seventh::Minor)),
    Tension(3, Third::Major, Some(Seventh::Minor)),
    // An eleventh.
    Tension(5, Third::Minor, Some(Seventh::Minor)),
    // A thirteenth.
    Tension(9, Third::Major, Some(Seventh::Minor)),
];

impl Tension {
    fn is_in(&self, notes: Pitches, root: Pitch) -> bool {
        let &Self(_, third, seventh) = self;
        let has = |half_steps: u8| notes.has(root.up(half_steps));
        has(third as u8)
            && (third == Third::Major || !has(Third::Major as u8))
            && seventh.is_none_or(|seventh| has(seventh as u8))
    }
}

/// The chord below its tensions. The lowest note is never one of them, because it's
/// another bass.
fn extended(notes: Pitches, lowest: Pitch) -> Option<Chord> {
    (0..OCTAVE).find_map(|each| {
        let root = lowest.up(each);
        let rest = TENSIONS
            .iter()
            .filter(|tension| tension.is_in(notes, root))
            .map(|tension| root.up(tension.0))
            .filter(|&top| top != lowest)
            .fold(notes, Pitches::without);
        // Without this, E7 with a flat ninth would be a diminished seventh.
        on(rest, root).filter(|found| found.fifth != Some(Fifth::Diminished))
    })
}
