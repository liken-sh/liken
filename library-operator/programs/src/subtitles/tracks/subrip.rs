use std::fmt::Write;

use super::Cue;

/// The lines as a SubRip file, the plain form that every player takes.
pub fn sub_rip(cues: &[Cue]) -> String {
    let mut file = String::with_capacity(cues.iter().map(|cue| cue.text.len() + 40).sum());
    for (at, cue) in cues.iter().enumerate() {
        // A write to a String can't fail.
        let _ = write!(
            file,
            "{}\n{} --> {}\n{}\n\n",
            at + 1,
            time(cue.start),
            time(cue.end),
            cue.text
        );
    }
    file
}

fn time(milliseconds: i64) -> String {
    let seconds = milliseconds / 1000;
    format!(
        "{:02}:{:02}:{:02},{:03}",
        seconds / 3600,
        seconds / 60 % 60,
        seconds % 60,
        milliseconds % 1000
    )
}
