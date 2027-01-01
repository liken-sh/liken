//! What the spec of a Recorder asks of its screen. Without a screen, that is nothing.

use recording::{Layers, Live, PadKey, Pads, PlayAlong, RecorderSpec, RecordingSpec, Tuner};

use crate::time::Span;

/// The pitch of A4 when nobody chose one.
const USUAL_REFERENCE: i64 = 440;

/// Reads the parts of a spec that need a screen.
pub trait OnScreen {
    /// What the live view shows.
    fn shows(&self) -> Live;
    fn tunes(&self) -> Option<&Tuner>;
    fn plays_along(&self) -> Option<&PlayAlong>;
    fn plays_layers(&self) -> Option<&Layers>;
    fn reads_pads(&self) -> Option<&Pads>;
    /// The inputs whose chords the screen shows.
    fn chord_inputs(&self) -> &[String];
    /// How long the screen shows nothing but Ready until it goes black. Without an answer, it
    /// never does.
    fn dark_time(&self) -> Option<Span>;
}

impl OnScreen for RecorderSpec {
    fn shows(&self) -> Live {
        let live = self.screen.as_ref().and(self.live.as_ref());
        live.cloned().unwrap_or_default()
    }

    fn tunes(&self) -> Option<&Tuner> {
        self.screen.as_ref().and(self.tuner.as_ref())
    }

    fn plays_along(&self) -> Option<&PlayAlong> {
        let play = self.screen.as_ref().and(self.play_along.as_ref())?;
        Some(play).filter(|play| !play.backing_track.is_empty() && !play.model.image.is_empty())
    }

    fn plays_layers(&self) -> Option<&Layers> {
        let layers = self.screen.as_ref().and(self.layers.as_ref())?;
        Some(layers).filter(|layers| !layers.playback.is_empty())
    }

    fn reads_pads(&self) -> Option<&Pads> {
        self.screen.as_ref().and(self.pads.as_ref())
    }

    fn chord_inputs(&self) -> &[String] {
        let chords = self.screen.as_ref().and(self.chords.as_ref());
        chords.map_or(&[], |chords| &chords.inputs)
    }

    fn dark_time(&self) -> Option<Span> {
        Span::read(&self.screen.as_ref()?.dark_after).filter(|after| *after > Span::ZERO)
    }
}

/// How long after its first sound a session ends by itself. Without an answer, it never does.
pub fn time_limit(session: &RecordingSpec) -> Option<Span> {
    Span::read(&session.max_duration).filter(|limit| *limit > Span::ZERO)
}

/// The pitch of A4 in hertz.
pub fn reference_of(tuner: &Tuner) -> i64 {
    if tuner.reference_hertz <= 0 {
        return USUAL_REFERENCE;
    }
    tuner.reference_hertz
}

/// The pads and their keys. The usual ones are for 8 pads in two rows that send the notes
/// from 36 on, from the lower left one, and have the numbers 1 to 8 on them in that order.
pub fn mapped(pads: &Pads) -> Vec<PadKey> {
    if !pads.keys.is_empty() {
        return pads.keys.clone();
    }
    [
        (40, "space", "5"),
        (41, "enter", "6"),
        (42, "backspace", "7"),
        (43, "j", "8"),
        (36, "esc", "1"),
        (37, "\\", "2"),
        (38, "b", "3"),
        (39, "]", "4"),
    ]
    .map(|(note, key, label)| PadKey {
        note,
        key: key.into(),
        label: label.into(),
        ..PadKey::default()
    })
    .into()
}

/// How the pads lie, by their notes: the rows from the top, each one from the left. There are
/// none for a Recorder without rows that has a note outside the usual ones, because its pads are
/// the ones of another keyboard, and nobody knows how they lie.
pub fn rows_of(pads: &Pads) -> Vec<Vec<i64>> {
    if !pads.rows.is_empty() {
        return pads.rows.clone();
    }
    let usual = vec![vec![40, 41, 42, 43], vec![36, 37, 38, 39]];
    let has = |pad: &PadKey| usual.iter().flatten().any(|note| *note == pad.note);
    if mapped(pads).iter().all(has) {
        usual
    } else {
        Vec::new()
    }
}

#[cfg(test)]
mod tests {
    use serde_json::{from_value, json};

    use super::*;

    #[test]
    fn when_the_screen_goes_dark() {
        for (screen, want) in [
            (json!({"darkAfter": "10m"}), Some(Span::minutes(10))),
            (json!({"darkAfter": "0s"}), None),
            (json!({"darkAfter": "soon"}), None),
            // An older CRD has no field for it.
            (json!({}), None),
        ] {
            let spec: RecorderSpec = from_value(json!({"screen": screen})).expect("it is a spec");
            assert_eq!(spec.dark_time(), want, "{screen}");
        }
        assert_eq!(RecorderSpec::default().dark_time(), None);
    }
}
