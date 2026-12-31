//! Finds the notes that explain a spectrum together with their overtones. No note is below zero, so
//! an overtone of one note isn't heard as another.

use std::sync::LazyLock;

use super::spectrum::{BINS, LOWEST_NOTE, NOTES, NOTES_HEARD, Spectrum, bin_note};

/// How many partials a note has, and each is this much weaker than the one below it. The width is in
/// semitones.
const OVERTONES: usize = 12;
const OVERTONE_FALL: f64 = 0.7;
const PARTIAL_WIDTH: f64 = 0.35;

/// How often the fit goes over all notes. After about ten, nothing changes.
const SWEEPS: usize = 25;

struct Sounds {
    /// What each note sounds like, as a row for each bin.
    sound: Vec<[f64; NOTES]>,
    /// How much two notes sound alike.
    overlap: Vec<[f64; NOTES]>,
    /// How much a note counts above, and in the bass.
    upper: [f64; NOTES],
    lower: [f64; NOTES],
}

/// These are the same for each fitter, and take a while to make.
static SOUNDS: LazyLock<Sounds> = LazyLock::new(Sounds::new);

impl Sounds {
    fn new() -> Self {
        let midi = |note: usize| (LOWEST_NOTE + note) as f64;
        let heard = |note: usize, bin: usize| {
            (1..=OVERTONES).fold(0.0, |sum, partial| {
                let distance =
                    (bin_note(bin) - midi(note) - 12.0 * (partial as f64).log2()) / PARTIAL_WIDTH;
                sum + OVERTONE_FALL.powi(partial as i32 - 1) * (-distance * distance / 2.0).exp()
            })
        };
        let mut sound = vec![[0.0; NOTES]; BINS];
        for note in 0..NOTES {
            let row: [f64; BINS] = std::array::from_fn(|bin| heard(note, bin));
            let length = row.iter().map(|value| value * value).sum::<f64>().sqrt();
            for (sound, value) in sound.iter_mut().zip(row) {
                sound[note] = value / length;
            }
        }
        let mut overlap = vec![[0.0; NOTES]; NOTES];
        for row in &sound {
            for (alike, a) in overlap.iter_mut().zip(row) {
                for (alike, b) in alike.iter_mut().zip(row) {
                    *alike += a * b;
                }
            }
        }
        Self {
            sound,
            overlap,
            upper: std::array::from_fn(|note| between(midi(note), 44.0, 54.0, 76.0, 92.0)),
            lower: std::array::from_fn(|note| between(midi(note), 27.0, 29.0, 46.0, 56.0)),
        }
    }
}

/// Is 1 from b to c, and falls to 0 at a and d.
fn between(x: f64, a: f64, b: f64, c: f64, d: f64) -> f64 {
    ((x - a) / (b - a)).min((d - x) / (d - c)).clamp(0.0, 1.0)
}

/// How much of each note a sound has.
pub(super) struct Fit {
    /// From C on, above and then in the bass. Both halves have the length 1.
    pub notes: [f64; NOTES_HEARD],
    /// From C on, wherever they are.
    pub classes: [f64; 12],
}

pub(super) fn fit(spectrum: &Spectrum) -> Fit {
    let sounds = &*SOUNDS;
    let mut wanted = [0.0; NOTES];
    for (sound, &much) in sounds.sound.iter().zip(spectrum) {
        for (wanted, sound) in wanted.iter_mut().zip(sound) {
            *wanted += sound * much;
        }
    }
    // `wanted` becomes what the notes don't explain yet. Most notes have nothing and get nothing,
    // so only those that change cost a pass over the others.
    let mut has = [0.0f64; NOTES];
    for _ in 0..SWEEPS {
        for note in 0..NOTES {
            let alike = &sounds.overlap[note];
            let before = has[note];
            has[note] = (before + wanted[note] / alike[note]).max(0.0);
            let more = has[note] - before;
            if more != 0.0 {
                for (wanted, alike) in wanted.iter_mut().zip(alike) {
                    *wanted -= more * alike;
                }
            }
        }
    }
    let mut out = Fit {
        notes: [0.0; NOTES_HEARD],
        classes: [0.0; 12],
    };
    for (note, much) in has.into_iter().enumerate() {
        let class = (LOWEST_NOTE + note) % 12;
        out.classes[class] += much;
        out.notes[class] += much * sounds.upper[note];
        out.notes[12 + class] += much * sounds.lower[note];
    }
    for half in out.notes.as_chunks_mut::<12>().0 {
        // The sum is the square of the length of the roots.
        let length = half.iter().sum::<f64>().sqrt() + 1e-6;
        for value in half {
            *value = value.sqrt() / length;
        }
    }
    out
}

#[cfg(test)]
mod tests {
    use super::*;

    /// The overtones of C and of E are in one spectrum with G, and only the three notes are heard.
    #[test]
    fn overtones_are_no_notes() {
        let sounds = &*SOUNDS;
        let chord = [48 - LOWEST_NOTE, 52 - LOWEST_NOTE, 55 - LOWEST_NOTE];
        let spectrum =
            std::array::from_fn(|bin| chord.iter().map(|&note| sounds.sound[bin][note]).sum());
        let heard = fit(&spectrum).classes;
        for (class, much) in heard.into_iter().enumerate() {
            let want = if [0, 4, 7].contains(&class) { 1.0 } else { 0.0 };
            assert!((much - want).abs() < 0.02, "{much} of note {class}");
        }
    }

    #[test]
    fn silence_has_no_notes() {
        let heard = fit(&[0.0; BINS]);
        assert_eq!(heard.classes, [0.0; 12]);
        assert_eq!(heard.notes, [0.0; NOTES_HEARD]);
    }
}
