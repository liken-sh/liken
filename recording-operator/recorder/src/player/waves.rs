//! The wave of a layer for the screen: the highest level of each step.

use std::io;
use std::path::Path;
use std::sync::Arc;
use std::time::Duration;

use crate::player::archived;
use crate::player::contract::Waves;
use crate::player::piece::{Cut, Renderer};
use crate::player::shelf::{BLOCK, Shelf, Strip};
use crate::player::tape::Frame;

/// How long one stretch waits for the layers that play.
const PATIENCE: Duration = Duration::from_secs(2);

/// Below this level, a wave has no height.
const FLOOR: f64 = -120.0;

const FEWEST_FRAMES: u32 = 480;
/// More than an hour at every rate, so no sum of places overflows.
const MOST_FRAMES: u32 = 1 << 31;
const MOST_STEPS: u32 = 4_096;
const FARTHEST: i64 = 1 << 48;

/// What a client asked for.
#[derive(Clone, Debug, PartialEq)]
pub struct Request {
    pub layer: String,
    pub from: i64,
    pub step: u32,
    pub count: u32,
}

impl Request {
    pub fn parse(query: &str) -> Result<Self, String> {
        let value = |name: &str| parameter(query, name).ok_or_else(|| format!("{name} is missing"));
        let within = |name: &str, from: i64, to: i64| {
            let found = value(name)?.parse::<i64>().ok();
            found
                .filter(|number| (from..=to).contains(number))
                .ok_or_else(|| format!("{name}: want a number from {from} to {to}"))
        };
        Ok(Self {
            layer: value("layer")?,
            from: within("from", -FARTHEST, FARTHEST)?,
            step: within("step", FEWEST_FRAMES.into(), MOST_FRAMES.into())? as u32,
            count: within("count", 1, MOST_STEPS.into())? as u32,
        })
    }

    /// The end of the stretch.
    fn to(&self) -> i64 {
        self.from + i64::from(self.step) * i64::from(self.count)
    }

    fn line(&self, first: usize, peaks: Vec<Option<f64>>) -> Waves {
        Waves {
            layer: self.layer.clone(),
            from: self.from + first as i64 * i64::from(self.step),
            step: self.step,
            peaks,
        }
    }
}

/// One value of a query.
pub fn parameter(query: &str, name: &str) -> Option<String> {
    let mut pairs = query.split('&').filter_map(|pair| pair.split_once('='));
    let (_, value) = pairs.find(|(found, _)| *found == name)?;
    Some(decode(value))
}

/// Undoes the percent signs of a URL.
fn decode(value: &str) -> String {
    let bytes = value.as_bytes();
    let mut decoded = Vec::with_capacity(bytes.len());
    let mut at = 0;
    while at < bytes.len() {
        let code = value.get(at + 1..at + 3);
        match code.and_then(|code| u8::from_str_radix(code, 16).ok()) {
            Some(byte) if bytes[at] == b'%' => {
                decoded.push(byte);
                at += 3;
            }
            _ => {
                decoded.push(if bytes[at] == b'+' { b' ' } else { bytes[at] });
                at += 1;
            }
        }
    }
    String::from_utf8_lossy(&decoded).into_owned()
}

/// Sends the wave line by line, and ends early when a load changed the layer.
pub fn stream(
    shelf: &Shelf,
    strip: &Arc<Strip>,
    request: &Request,
    mut send: impl FnMut(&Waves) -> io::Result<()>,
) -> io::Result<()> {
    let sample_rate = shelf.sample_rate();
    if let Some(peaks) = overview(shelf, strip, request, sample_rate) {
        send(&request.line(0, peaks))?;
    }
    let mut renderer = Renderer::new(sample_rate);
    let step = i64::from(request.step);
    let mut place = request.from;
    let mut highest = 0f32;
    let mut done = 0;
    while place < request.to() {
        let is_loaded = shelf
            .strip(&request.layer)
            .is_some_and(|now| Arc::ptr_eq(&now, strip));
        if !is_loaded {
            return Ok(());
        }
        // The end of a file's block, so that the reads are as long as the
        // ones of the layers.
        let to = ((place.div_euclid(BLOCK) + 1) * BLOCK).min(request.to());
        let frames = if strip.sounds(place, to) {
            shelf.wait_for_quiet(PATIENCE);
            shelf
                .peek(strip, place, (to - place) as usize, &mut renderer)
                .frames
        } else {
            Vec::new()
        };
        let mut peaks = Vec::new();
        let begin = place;
        while place < to {
            let end = (request.from + (done as i64 + peaks.len() as i64 + 1) * step).min(to);
            let part = (place - begin) as usize..(end - begin) as usize;
            highest = highest.max(peak(frames.get(part).unwrap_or_default()));
            if (end - request.from) % step == 0 {
                peaks.push(decibels(highest.into()));
                highest = 0.0;
            }
            place = end;
        }
        if !peaks.is_empty() {
            let count = peaks.len();
            send(&request.line(done, peaks))?;
            done += count;
        }
    }
    Ok(())
}

fn peak(frames: &[Frame]) -> f32 {
    let levels = frames.iter().flatten().map(|sample| sample.abs());
    levels.fold(0.0, f32::max)
}

fn decibels(level: f64) -> Option<f64> {
    let decibels = 20.0 * level.log10();
    (decibels > FLOOR).then(|| (decibels * 10.0).round() / 10.0)
}

/// The levels of the archive's overviews, or `None` when no piece has one.
fn overview(
    shelf: &Shelf,
    strip: &Strip,
    request: &Request,
    sample_rate: u32,
) -> Option<Vec<Option<f64>>> {
    let mut levels = vec![0f64; request.count as usize];
    let mut is_known = false;
    for cut in strip.cuts() {
        if cut.at >= request.to() || cut.end <= request.from {
            continue;
        }
        let Some(seconds) = shelf
            .archived(&cut.uid)
            .and_then(|directory| read_overview(&directory, cut))
        else {
            continue;
        };
        is_known = true;
        let ratio = f64::from(cut.sample_rate) / f64::from(sample_rate);
        let second = |place: i64| {
            let frame = cut.from as f64 + (place - cut.at) as f64 * ratio;
            (frame / f64::from(cut.sample_rate)) as usize
        };
        for (index, level) in levels.iter_mut().enumerate() {
            let begin = request.from + index as i64 * i64::from(request.step);
            let end = (begin + i64::from(request.step)).min(cut.end);
            let begin = begin.max(cut.at);
            if begin >= end {
                continue;
            }
            let last = second(end - 1).min(seconds.len().saturating_sub(1));
            let found = seconds.get(second(begin)..=last).unwrap_or_default();
            *level = found.iter().copied().fold(*level, f64::max);
        }
    }
    is_known.then(|| levels.into_iter().map(decibels).collect())
}

/// The level of a piece in each second of its session.
fn read_overview(directory: &Path, cut: &Cut) -> Option<Vec<f64>> {
    let loudness: Vec<f64> = archived::summary(directory)?
        .tracks
        .iter()
        .map(|named| {
            let tracks = cut.tracks.iter().filter(|track| track.name == named.name);
            tracks
                .map(|track| f64::from(track.left.max(track.right)))
                .sum::<f64>()
        })
        .collect();
    let levels = archived::levels(directory);
    let (last, _) = levels.last_key_value()?;
    let mut seconds = vec![0.0; last + 1];
    for (second, peaks) in &levels {
        let level = |(peak, loudness): (&Option<f64>, &f64)| {
            peak.map_or(0.0, |peak| 10f64.powf(peak / 20.0) * loudness)
        };
        seconds[*second] = peaks.iter().zip(&loudness).map(level).fold(0.0, f64::max);
    }
    Some(seconds)
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::player::files::Store;
    use crate::player::files::tests::{Disk, disk};
    use crate::player::piece::tests::{piece, song};
    use crate::player::tape::Bell;
    use std::fs;

    fn request(from: i64, step: u32, count: u32) -> Request {
        Request {
            layer: "l1".into(),
            from,
            step,
            count,
        }
    }

    /// A shelf with one layer whose first second is at -6 dBFS and whose next
    /// ones are at -12 dBFS. It begins at the place 4800.
    fn shelf(store: Store) -> (Shelf, Disk) {
        let disk = disk();
        let mut samples = vec![0.5; 48_000];
        samples.resize(4 * 48_000, 0.25);
        let directory = match store {
            Store::Outbox => "session",
            Store::Archive => "room/monday",
        };
        disk.track(store, directory, "guitar", 48_000, &samples);
        let shelf = Shelf::new(disk.files.clone(), Bell::new().unwrap());
        let mut load = song(vec![piece(0, 3 * 48_000, 4_800)], 48_000, 4 * 48_000);
        load.recordings[0].directory = Some("room/monday".into());
        shelf.load(&load, 0);
        shelf.read_all();
        (shelf, disk)
    }

    fn lines(shelf: &Shelf, request: &Request) -> Vec<Waves> {
        let mut lines = Vec::new();
        let strip = shelf.strip("l1").unwrap();
        stream(shelf, &strip, request, |line| {
            lines.push(line.clone());
            Ok(())
        })
        .unwrap();
        lines
    }

    /// The values that a client has in the end.
    fn whole(lines: &[Waves], request: &Request) -> Vec<Option<f64>> {
        let mut peaks = vec![Some(1.0); request.count as usize];
        for line in lines {
            let first = (line.from - request.from) as usize / request.step as usize;
            peaks[first..first + line.peaks.len()].clone_from_slice(&line.peaks);
        }
        peaks
    }

    #[test]
    fn each_step_has_its_highest_level_and_silence_has_none() {
        let (shelf, _disk) = shelf(Store::Outbox);
        for step in [480, 4_800, 24_000] {
            let request = request(-48_000, step, 240_000 / step);
            let lines = lines(&shelf, &request);
            assert!(lines.len() > 1);
            let peaks = whole(&lines, &request);
            for (index, peak) in peaks.iter().enumerate() {
                let from = -48_000 + index as i64 * i64::from(step);
                let to = from + i64::from(step);
                let want = match from {
                    _ if to <= 4_800 || from >= 4_800 + 144_240 => None,
                    ..52_800 => Some(-6.0),
                    _ => Some(-12.0),
                };
                // The piece fades out in its last step.
                if from < 148_800 {
                    assert_eq!(*peak, want, "{from} of {step}");
                }
            }
        }
    }

    #[test]
    fn an_archived_session_first_has_its_overview() {
        let (shelf, disk) = shelf(Store::Archive);
        let directory = disk.files.archive.join("room/monday");
        let request = request(0, 24_000, 4);
        assert_eq!(lines(&shelf, &request)[0].peaks.len(), 1);
        fs::write(
            directory.join("session.yaml"),
            "tracks:\n- name: vocal\n- name: guitar\nframes: 5\n",
        )
        .unwrap();
        let overview = [
            r#"{"tracks":{"second":0,"peaks":[0,-20.0],"means":[0,0]}}"#,
            r#"{"tracks":{"second":0,"peaks":[0,-7.0],"means":[0,0]}}"#,
            r#"{"notes":{"second":0}}"#,
            r#"{"tracks":{"second":1,"peaks":[0,null],"means":[0,0]}}"#,
            r#"{"tracks":{"sec"#,
        ];
        fs::write(directory.join("overview.jsonl"), overview.join("\n")).unwrap();
        let lines = lines(&shelf, &request);
        // The first second of the session ends at 52,800.
        let want = [Some(-7.0), Some(-7.0), Some(-7.0), None];
        assert_eq!(lines[0].peaks, want);
        let want = [Some(-6.0), Some(-6.0), Some(-6.0), Some(-12.0)];
        assert_eq!(whole(&lines, &request), want);
    }

    #[test]
    fn a_load_that_changes_the_layer_ends_the_answer() {
        let (shelf, _disk) = shelf(Store::Outbox);
        let strip = shelf.strip("l1").unwrap();
        let mut count = 0;
        stream(&shelf, &strip, &request(0, 4_800, 30), |_| {
            count += 1;
            shelf.load(&song(vec![piece(0, 48_000, 0)], 48_000, 48_000), 0);
            Ok(())
        })
        .unwrap();
        assert_eq!(count, 1);
    }

    #[test]
    fn a_request_has_all_four_values() {
        let whole = "layer=l%2D1&from=-480&step=4800&count=600";
        let want = Request {
            layer: "l-1".into(),
            from: -480,
            step: 4_800,
            count: 600,
        };
        assert_eq!(Request::parse(whole), Ok(want));
        for wrong in [
            "",
            "from=0&step=4800&count=600",
            "layer=l1&from=x&step=4800&count=600",
            "layer=l1&from=0&step=479&count=600",
            "layer=l1&from=0&step=4800&count=4097",
            "layer=l1&from=0&step=4800&count=0",
        ] {
            assert!(Request::parse(wrong).is_err(), "{wrong}");
        }
    }
}
