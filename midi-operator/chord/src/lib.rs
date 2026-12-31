//! Finds the chord that somebody holds on a keyboard, and reads and writes the
//! names of chords.
//!
//! ```
//! use chord::{Chord, Keys, begins};
//!
//! // The MIDI notes of C, E, and G, with a C two octaves below middle C.
//! let held = Keys::from_iter([36, 60, 64, 67]);
//! let found = held.chord().unwrap();
//! assert_eq!(found.to_string(), "C");
//!
//! let other: Chord = "F#m7/C#".parse().unwrap();
//! assert_eq!(other.bass.half_steps(), 1);
//!
//! assert!(begins("F#ma"));
//! ```

mod chord;
mod find;
mod keys;
mod kinds;
mod name;
mod pitch;
mod pitches;
mod shapes;
mod steps;

pub use chord::{Chord, Fifth, Seventh, Third};
pub use keys::Keys;
pub use name::{NoChord, begins};
pub use pitch::Pitch;
