// The expensive pass: decode every frame of one video, find the faces in
// each sample (frames.rs), embed each face, and write the detections record. Nothing here
// knows who anyone is. The match reads the record later, so a new headshot
// or a new threshold never opens the video again.

use std::fs::{self, File};
use std::io::BufWriter;
use std::path::{Path, PathBuf};
use std::time::{Duration, Instant};

use work::pass::Pass;

use crate::frames::{self, Samples};
use crate::models;
use crate::record::{self, Detection, Header, SampleLine};
use crate::runtime::{Detector, Embedder, Engine, Error};

// The width of both pictures below, unless a person gives another.
pub const WIDTH: usize = 1280;

pub struct Settings {
    pub models: PathBuf,
    pub device: String,
    pub threads: usize,
    pub cache: Option<PathBuf>,
    // The widest frame ffmpeg decodes to. Faces are cropped for the
    // embedder from frames this size. At 1280 wide the matches named as
    // many faces as crops from 1920-wide frames, within 1% on a 1080p and
    // a 4K film, and ffmpeg does the scaling instead of this program.
    pub decode_width: usize,
    // The widest picture the detector sees. YuNet's cost grows with the
    // pixels it reads, and a face too small to find at this width is too
    // small for SFace to name: in the experiments, 1% of faces under 40
    // pixels tall were named.
    pub detect_width: usize,
    pub hwaccel: Option<String>,
    pub decode_threads: usize,
}

// Where the record of a video goes: in .liken/appearances/ beside it, one
// record per video file, named for the file.
pub fn record_path(video: &Path) -> PathBuf {
    let folder = video.parent().unwrap_or(Path::new("."));
    let name = video.file_name().unwrap_or_default().to_string_lossy();
    folder
        .join(".liken")
        .join("appearances")
        .join(format!("{name}.jsonl"))
}

#[derive(Default)]
struct Timing {
    samples: usize,
    keyframes: usize,
    faces: usize,
    resize: Duration,
    detect: Duration,
    embed: Duration,
}

pub fn run(video: &Path, settings: &Settings, pass: &Pass) -> Result<PathBuf, Error> {
    pass.limit.check()?;
    let started = Instant::now();
    // The size is read before the decode starts. If another file replaces
    // the video during the pass, the record holds the earlier file's size,
    // and the library reads the record as one for a different file.
    let size = fs::metadata(video)?.len();
    let detector_file = models::find(&settings.models, models::DETECTOR)?;
    let embedder_file = models::find(&settings.models, models::EMBEDDER)?;
    let probe = frames::probe(video, pass.limit)?;
    let (width, height) = frames::decoded_size(&probe, settings.decode_width);
    let detect_width = settings.detect_width.min(width);
    let detect_height = (height * detect_width / width).max(1);

    let mut engine = Engine::new(
        &settings.device,
        settings.threads,
        settings.cache.as_deref(),
    )?;
    let mut detector = Detector::new(
        &mut engine,
        &detector_file.path,
        detect_width,
        detect_height,
    )?;
    let mut embedder = Embedder::new(&mut engine, &embedder_file.path)?;
    let ready = started.elapsed();

    let path = record_path(video);
    let header = Header {
        format: record::FORMAT.into(),
        video: video
            .file_name()
            .unwrap_or_default()
            .to_string_lossy()
            .into(),
        size,
        duration: probe.duration,
        width,
        height,
        detector: detector_file.model,
        detect_width,
        embedder: embedder_file.model,
        device: engine.device.name().into(),
    };
    let timing = pass.write_lines(&path, |out| {
        record::write_line(out, &header)?;
        let size = (width, height);
        let samples = Samples::open(video, size, settings, pass)?;
        write_samples(
            samples,
            out,
            &mut detector,
            &mut embedder,
            (detect_width, detect_height),
        )
    })?;

    let per = |total: Duration, count: usize| total.as_secs_f64() * 1000.0 / count.max(1) as f64;
    pass.say(&format!(
        "{}: {} samples, {} of them keyframes, {} faces on {} at {}x{}, detect at {}x{}",
        header.video,
        timing.samples,
        timing.keyframes,
        timing.faces,
        header.device,
        width,
        height,
        detect_width,
        detect_height
    ));
    pass.say(&format!(
        "  startup {:.1}s, wall {:.1}s; resize {:.1} ms/frame, detect {:.1} ms/frame, embed {:.1} ms/face",
        ready.as_secs_f64(),
        started.elapsed().as_secs_f64(),
        per(timing.resize, timing.samples),
        per(timing.detect, timing.samples),
        per(timing.embed, timing.faces),
    ));
    Ok(path)
}

// Finds and embeds the faces of each sample, and writes the sample's line.
// The detector sees the picture at the size `small`.
fn write_samples(
    mut samples: Samples,
    out: &mut BufWriter<File>,
    detector: &mut Detector,
    embedder: &mut Embedder,
    small: (usize, usize),
) -> Result<Timing, Error> {
    let mut timing = Timing::default();
    for sample in samples.by_ref() {
        let sample = sample?;
        let scale = sample.picture.width as f32 / small.0 as f32;
        let clock = Instant::now();
        let picture = if small.0 == sample.picture.width {
            sample.picture.clone()
        } else {
            sample.picture.resize(small.0, small.1)
        };
        timing.resize += clock.elapsed();
        let clock = Instant::now();
        let found = detector.detect(&picture)?;
        timing.detect += clock.elapsed();
        let clock = Instant::now();
        let mut faces = Vec::with_capacity(found.len());
        for face in found {
            let face = face.scaled(scale);
            let vector = embedder.embed(&sample.picture, &face)?;
            faces.push(Detection {
                face,
                embedding: record::encode(&vector),
            });
        }
        timing.embed += clock.elapsed();
        timing.samples += 1;
        timing.keyframes += usize::from(sample.keyframe);
        timing.faces += faces.len();
        let line = SampleLine {
            time: sample.time,
            keyframe: sample.keyframe,
            faces,
        };
        record::write_line(out, &line)?;
    }
    samples.finish()?;
    Ok(timing)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_record_goes_into_liken_beside_the_video() {
        let path = record_path(Path::new("/m/Film [2015]/Film [2015, Bluray-1080p].mkv"));
        assert_eq!(
            path,
            Path::new("/m/Film [2015]/.liken/appearances/Film [2015, Bluray-1080p].mkv.jsonl")
        );
    }
}
