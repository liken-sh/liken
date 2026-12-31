//! Tempos and meters, for the click of a song and for the clock of the room.

use recording::Tempo;

use crate::time::Span;

/// The limits of the CRDs, in beats of the meter. Where a beat is a quarter note, the keys go
/// to [`FASTEST_QUARTERS`].
pub const SLOWEST: f64 = 40.0;
pub const FASTEST: f64 = 480.0;
const FASTEST_QUARTERS: f64 = 240.0;

/// The longest time between two taps of a tempo, and how many of them count.
pub const TAPS_APART: Span = Span::seconds(2);
pub const TAPS_COUNT: usize = 9;

/// The tempo that a key sets in place of the present one. A faster one than the keys go, such
/// as from kubectl or from another meter, stays where it is, so that no key makes it jump.
pub fn tempo_of_keys(asked: f64, now: f64, unit: i64) -> f64 {
    let fastest = if unit >= 8 { FASTEST } else { FASTEST_QUARTERS };
    asked.round().max(SLOWEST).min(fastest.max(now))
}

/// The meter after the one with this number of beats.
pub fn next_meter(beats: i64) -> (i64, i64) {
    match beats {
        4 => (3, 4),
        3 => (6, 8),
        6 => (2, 4),
        _ => (4, 4),
    }
}

pub fn meter_of(tempo: Tempo) -> String {
    format!("{}/{}", tempo.beats, tempo.unit)
}

pub fn length_of_bar(tempo: Tempo) -> Span {
    if tempo.beats_per_minute <= 0.0 {
        return Span::ZERO;
    }
    Span::from_seconds(crate::numbers::real(tempo.beats) * 60.0 / tempo.beats_per_minute)
}
