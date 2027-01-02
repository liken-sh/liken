//! The active area of a video: the part of its frame that has a picture. A film in a wide format
//! often has black rows above and below the picture in the frame itself. The player puts a subtitle
//! into them. Plan 102 has the measurements behind each number here.

use volume::ledger::ActiveArea;

/// How many frames are read, at equal distances, so that none is in the opening titles or the
/// credits.
const SAMPLES: u32 = 8;

/// Each edge of the area must be within `TOLERANCE` pixels of the same edge of `AGREEMENT` samples.
/// Dark scenes end on other rows, and then there is no area.
const AGREEMENT: usize = 2;
const TOLERANCE: i64 = 2;

/// The area of a stream, from the output of ffmpeg for a frame at each of these seconds. None for a
/// file with no duration, and for samples that don't agree.
pub fn measure(
    duration: f64,
    mut sample: impl FnMut(f64) -> Result<String, String>,
) -> Result<Option<ActiveArea>, String> {
    if duration <= 0.0 {
        return Ok(None);
    }
    let mut boxes = Vec::new();
    for number in 1..=SAMPLES {
        let at = duration * f64::from(number) / f64::from(SAMPLES + 1);
        boxes.extend(Bounds::of_a_sample(&sample(at)?));
    }
    Ok(agreed(&boxes))
}

/// The first and the last column and row with a picture.
#[derive(Clone, Copy)]
struct Bounds {
    left: i64,
    top: i64,
    right: i64,
    bottom: i64,
}

impl Bounds {
    /// The smallest bounds around both.
    fn with(self, other: Self) -> Self {
        Self {
            left: self.left.min(other.left),
            top: self.top.min(other.top),
            right: self.right.max(other.right),
            bottom: self.bottom.max(other.bottom),
        }
    }

    /// The box of a sample. ffmpeg can write a second frame before it stops, and the box is around
    /// both. None when every frame was black.
    fn of_a_sample(output: &str) -> Option<Self> {
        let mut frames = Vec::new();
        for line in output.lines().map(str::trim) {
            if line.starts_with("frame:") {
                frames.push([None; 4]);
                continue;
            }
            let field = line
                .strip_prefix("lavfi.cropdetect.")
                .and_then(|field| field.split_once('='));
            let (Some((key, value)), Some(frame)) = (field, frames.last_mut()) else {
                continue;
            };
            let Some(edge) = ["x1", "y1", "x2", "y2"]
                .iter()
                .position(|edge| *edge == key)
            else {
                continue;
            };
            if let Ok(number) = value.parse::<i64>() {
                frame[edge] = Some(number);
            }
        }
        frames
            .into_iter()
            .filter_map(Self::of_a_frame)
            .reduce(Self::with)
    }

    /// The box of a frame. A black one has its first column after its last one.
    fn of_a_frame(edges: [Option<i64>; 4]) -> Option<Self> {
        let [Some(left), Some(top), Some(right), Some(bottom)] = edges else {
            return None;
        };
        (left <= right && top <= bottom).then_some(Self {
            left,
            top,
            right,
            bottom,
        })
    }
}

/// The box around every sample, when enough of them agree with each of its edges. A dark scene has
/// less of the picture, so the box is the one of the bright scenes.
fn agreed(boxes: &[Bounds]) -> Option<ActiveArea> {
    let area = boxes.iter().copied().reduce(Bounds::with)?;
    let edges: [fn(&Bounds) -> i64; 4] = [
        |each| each.left,
        |each| each.top,
        |each| each.right,
        |each| each.bottom,
    ];
    let is_agreed = |edge: &fn(&Bounds) -> i64| {
        let near = boxes
            .iter()
            .filter(|each| edge(each).abs_diff(edge(&area)) <= TOLERANCE.unsigned_abs());
        near.count() >= AGREEMENT
    };
    edges.iter().all(is_agreed).then(|| ActiveArea {
        left: area.left,
        top: area.top,
        width: area.right.saturating_sub(area.left).saturating_add(1),
        height: area.bottom.saturating_sub(area.top).saturating_add(1),
    })
}

#[cfg(test)]
mod tests {
    use serde::Deserialize;

    use super::*;
    use crate::recorded;

    #[derive(Deserialize)]
    struct Case {
        duration: f64,
        samples: Option<Vec<String>>,
        times: Option<Vec<String>>,
        failed: bool,
        area: Option<Area>,
    }

    #[derive(Deserialize)]
    #[serde(rename_all = "PascalCase")]
    struct Area {
        left: i64,
        top: i64,
        width: i64,
        height: i64,
    }

    #[test]
    fn samples_give_the_recorded_area() {
        recorded::each("probe/areas.jsonl", |case: Case| {
            let mut samples = case.samples.iter().flatten().cloned();
            let mut times = Vec::new();

            let area = measure(case.duration, |at| {
                times.push(format!("{at:.3}"));
                samples.next().ok_or_else(|| "no sample".to_owned())
            });

            assert_eq!(times, case.times.unwrap_or_default());
            assert_eq!(area.is_err(), case.failed);
            let want = case.area.map(|area| ActiveArea {
                left: area.left,
                top: area.top,
                width: area.width,
                height: area.height,
            });
            assert_eq!(area.unwrap_or_default(), want, "{:?}", case.samples);
        });
    }
}
