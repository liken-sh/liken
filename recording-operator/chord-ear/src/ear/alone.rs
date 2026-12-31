//! Tells one note at a time from a chord, by the 12 notes that explain the sound.

/// Somebody plays one note at a time when the second one was, on average over so many frames, less
/// than this against the strongest. A chord that somebody picks has more, because its strings ring
/// on.
const MELODY_LASTS: usize = 10;
const MELODY_OTHER: f64 = 0.2;

/// How much it takes to end a melody, so that the screen doesn't go back and forth between a note
/// and a chord.
const MELODY_ENDS: f64 = 0.25;

/// How strong a second note is in a chord that was just struck.
const CHORD_OTHER: f64 = 0.25;

#[derive(Default)]
pub(super) struct Alone {
    /// How strong the second note was in each frame.
    other: [f64; MELODY_LASTS],
    count: usize,
    /// The newest strike was one of a chord.
    chord: bool,
    melody: bool,
}

impl Alone {
    pub fn reset(&mut self) {
        (self.count, self.chord, self.melody) = (0, false, false);
    }

    pub fn hear(&mut self, notes: &[f64; 12]) {
        self.other[self.count % MELODY_LASTS] = second(notes);
        self.count += 1;
        let frames = self.count.min(MELODY_LASTS);
        let others = self.other[..frames]
            .iter()
            .fold(0.0, |sum, other| sum + other / frames as f64);
        let limit = if self.melody {
            MELODY_ENDS
        } else {
            MELODY_OTHER
        };
        self.melody = !self.chord && others < limit;
    }

    /// Takes the sound since a strike. A chord ends the melody before it at once, and it stays a
    /// chord when only its lowest string still rings.
    pub fn struck(&mut self, notes: &[f64; 12]) {
        self.chord = second(notes) >= CHORD_OTHER;
        if self.chord {
            self.melody = false;
        }
    }

    pub fn now(&self) -> bool {
        self.melody
    }
}

/// How strong the second one of the notes is, against the strongest.
fn second(notes: &[f64; 12]) -> f64 {
    let (mut first, mut second) = (1e-9, 0.0f64);
    for &much in notes {
        if much > first {
            (first, second) = (much, first);
        } else {
            second = second.max(much);
        }
    }
    second / first
}
