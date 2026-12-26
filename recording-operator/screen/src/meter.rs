//! The scale of a level in dBFS, and the levels that mean something.

/// The lowest level that counts as sound.
pub const FLOOR: f64 = -60.0;

/// Somebody plays into an input above this level. The other inputs of the
/// room hear the same music below it.
pub const PLAYED: f64 = -40.0;

/// Above this level, an input comes near the end of its range.
pub const HOT: f64 = -12.0;

/// The level at which a track clips. A converter that runs out of range
/// repeats its highest value, which is 0 dBFS or a hair below it.
pub const CLIP: f64 = -0.1;

/// How long a clip is shown while nothing is recorded, in seconds. It is
/// long enough to see for someone who looks up from an instrument.
pub const CLIP_SHOWN: f64 = 10.0;

/// An input whose level stays below this gives nothing at all.
pub const SIGNAL: f64 = -80.0;

/// How long an input has to be below [`SIGNAL`] to count as dead, in seconds.
pub const SILENCE: f64 = 10.0;

/// The place of a level on the scale, from 0 at -70 dBFS to 1 at 0 dBFS.
pub fn along(level: f64) -> f32 {
    let points = [
        (-70.0, 0.0),
        (-60.0, 0.025),
        (-50.0, 0.075),
        (-40.0, 0.15),
        (-30.0, 0.30),
        (-20.0, 0.50),
        (0.0, 1.0),
    ];
    for [(low, bottom), (high, top)] in points.array_windows() {
        if level <= *high {
            return (bottom + (top - bottom) * (level - low).max(0.0) / (high - low)) as f32;
        }
    }
    1.0
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_scale_runs_from_the_floor_to_full_scale() {
        let cases = [
            (f64::NEG_INFINITY, 0.0),
            (-144.5, 0.0),
            (-70.0, 0.0),
            (-60.0, 0.025),
            (-30.0, 0.3),
            (-25.0, 0.4),
            (0.0, 1.0),
            (3.0, 1.0),
        ];
        for (level, want) in cases {
            assert_eq!(along(level), want, "{level} dBFS");
        }
    }
}
