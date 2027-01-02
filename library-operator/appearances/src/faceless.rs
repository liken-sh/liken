// The end of a video with no face in it: the final run of the record's
// one-second samples without one. The estimate of the marks reads its start
// as the last clue to where the credits of a film start. A record has a
// vector for every face and runs to megabytes, so the walk never reads it.
// The worker reads it once and puts the run into the ledger, which the walk
// reads.

use std::fs::File;
use std::io::{BufRead, BufReader};
use std::path::Path;

use serde::Deserialize;
use serde::de::IgnoredAny;
use volume::ledger::Span;

use crate::runtime::Error;

// A line of the record after the header. Only the presence of a face
// matters here, so its vector stays unread.
#[derive(Deserialize)]
struct Sample {
    time: f64,
    #[serde(default)]
    keyframe: bool,
    #[serde(default)]
    faces: Option<Vec<IgnoredAny>>,
}

// The run in milliseconds, from its first sample to the last sample of the
// record. When the last sample has a face, the run is empty, and starts and
// ends there. A keyframe is left out: the record has it besides the sample
// of its second, and the limits of the estimate were measured without them.
pub fn end(record: &Path) -> Result<Span, Error> {
    let lines = BufReader::new(File::open(record)?).lines();
    let (mut start, mut end, mut open) = (0, 0, false);
    for line in lines.skip(1) {
        let sample: Sample = serde_json::from_str(&line?)
            .map_err(|error| format!("reading a sample of {}: {error}", record.display()))?;
        if sample.keyframe {
            continue;
        }
        let at = (sample.time * 1000.0).round() as i64;
        let face = sample.faces.is_some_and(|faces| !faces.is_empty());
        if face || !open {
            start = at;
        }
        end = at;
        open = !face;
    }
    Ok(Span { start, end })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_run_starts_after_the_last_face_and_counts_no_keyframe() {
        let folder = tempfile::tempdir().unwrap();
        let path = folder.path().join("film.mkv.jsonl");
        let face = r#""faces":[{"x":1,"embedding":"AA"}]"#;
        let none = r#""faces":[]"#;
        for (samples, run) in [
            (vec![], (0, 0)),
            (vec![format!("\"time\":1.0004,{none}")], (1000, 1000)),
            (
                vec![
                    format!("\"time\":1,{none}"),
                    format!("\"time\":2,{face}"),
                    format!("\"time\":3.5,{none}"),
                    format!("\"time\":4,\"keyframe\":true,{face}"),
                    format!("\"time\":4.5,{none}"),
                ],
                (3500, 4500),
            ),
            (
                vec![format!("\"time\":1,{none}"), format!("\"time\":2,{face}")],
                (2000, 2000),
            ),
        ] {
            let lines: String = samples.iter().map(|line| format!("{{{line}}}\n")).collect();
            std::fs::write(&path, format!("{{}}\n{lines}")).unwrap();

            let Span { start, end } = end(&path).unwrap();

            assert_eq!((start, end), run, "{samples:?}");
        }
    }
}
