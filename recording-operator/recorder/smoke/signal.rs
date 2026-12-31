//! The two ends of the smoke check.
//!
//! `signal play` is a virtual audio interface: a PipeWire source whose
//! every sample says which channel and which frame it is. `signal check`
//! reads the archived tracks, and compares each sample with the one that
//! was played. `signal levels` compares the lines of `GET /levels`
//! with the levels that the channels had.
//!
//! `signal tones` is another source, for a tuner. Channel 1 plays 110 Hz, channel 2 220 Hz,
//! and so on.

use std::cell::Cell;
use std::error::Error;
use std::fs;
use std::path::Path;
use std::process::ExitCode;
use std::{env, io};

use pipewire as pw;
use pw::context::ContextRc;
use pw::main_loop::MainLoopRc;
use pw::properties::properties;
use pw::spa::param::ParamType;
use pw::spa::param::audio::{AudioFormat, AudioInfoRaw, AudioInfoRawFlags};
use pw::spa::pod::serialize::PodSerializer;
use pw::spa::pod::{Object, Pod, Value};
use pw::spa::utils::{Direction, SpaTypes};
use pw::stream::{Stream, StreamBox, StreamFlags};

use recorder::copy;
use recorder::gaps::{Cause, Gap};
use recorder::levels::Line;
use recorder::session::Session;
use recorder::summary::{self, Earlier, Sum};

const CHANNELS: u64 = 18;
const SAMPLE_RATE: u32 = 48_000;

/// The most zeros that a track may have right before a `signalLost` or
/// `clockChanged` gap:
/// two of PipeWire's cycles, which have 1024 frames here.
const MOST_ZEROS: usize = 2 * 1024;

/// Whether PipeWire can deliver zeros before the recorder hears why the gap
/// begins.
fn can_follow_zeros(cause: Cause) -> bool {
    matches!(cause, Cause::SignalLost | Cause::ClockChanged)
}

/// The frames after which the signal repeats: as many as 24 bits can
/// number for every channel. That's 19 seconds, so a mistake would have
/// to be a whole multiple of 19 seconds to go unseen.
const PERIOD: u64 = (1 << 24) / CHANNELS;

/// Where a channel is in the period of the signal. In one period, the
/// signal rises from the lowest sample to the highest. Each channel starts
/// at another point, so the channels differ in level at any moment.
fn phase(channel: u64, frame: u64) -> u64 {
    (frame + channel * PERIOD / CHANNELS) % PERIOD
}

/// The 24-bit sample that a channel, from 0, plays in a frame.
fn signal(channel: u64, frame: u64) -> i32 {
    (phase(channel, frame) * CHANNELS + channel) as i32 - (1 << 23)
}

/// The frame, from 0 to the period, in which a channel plays a sample.
fn frame_of(channel: u64, sample: i32) -> u64 {
    let phase = (sample + (1 << 23)) as u64 / CHANNELS;
    (phase + PERIOD - channel * PERIOD / CHANNELS) % PERIOD
}

fn main() -> ExitCode {
    let arguments: Vec<String> = env::args().skip(1).collect();
    let words: Vec<&str> = arguments.iter().map(String::as_str).collect();
    let result = match words[..] {
        ["play", node] => {
            play(node, |channel, frame| signal(channel, frame) as f32 / (1 << 23) as f32)
        }
        ["tones", node] => play(node, tone),
        ["check", session, archive, causes] => check(session.as_ref(), archive.as_ref(), causes),
        ["levels", lines] => check_levels(lines.as_ref()),
        _ => Err(
            "usage: signal play <node> | signal tones <node> | signal check <session.json> <archive> <gap causes> | signal levels <lines>"
                .into(),
        ),
    };
    match result {
        Ok(()) => ExitCode::SUCCESS,
        Err(error) => {
            eprintln!("signal: {error}");
            ExitCode::FAILURE
        }
    }
}

/// The sample of a tone at -23 dBFS.
fn tone(channel: u64, frame: u64) -> f32 {
    // Every tone repeats after a second.
    let second = u64::from(SAMPLE_RATE);
    let turns = (110 * (channel + 1) * frame % second) as f64 / second as f64;
    (0.1 * (std::f64::consts::TAU * turns).sin()) as f32
}

/// Plays a sound until the process is killed. `sample` returns the sample of a channel, from
/// 0, in a frame.
fn play(node: &str, sample: fn(u64, u64) -> f32) -> Result<(), Box<dyn Error>> {
    pw::init();
    let main_loop = MainLoopRc::new(None)?;
    let context = ContextRc::new(&main_loop, None)?;
    let core = context.connect_rc(None)?;
    let stream = StreamBox::new(
        &core,
        node,
        properties! {
            *pw::keys::MEDIA_CLASS => "Audio/Source",
            *pw::keys::NODE_NAME => node,
        },
    )?;
    let _listener = stream
        .add_local_listener_with_user_data(Cell::new(0))
        .process(move |stream, frame| fill(stream, frame, sample))
        .register()?;

    // An audio interface without a declared layout has no positions
    // either.
    let mut info = AudioInfoRaw::new();
    info.set_format(AudioFormat::F32P);
    info.set_rate(SAMPLE_RATE);
    info.set_channels(CHANNELS as u32);
    info.set_flags(AudioInfoRawFlags::UNPOSITIONED);
    let object = Value::Object(Object {
        type_: SpaTypes::ObjectParamFormat.as_raw(),
        id: ParamType::EnumFormat.as_raw(),
        properties: info.into(),
    });
    let (format, _) = PodSerializer::serialize(io::Cursor::new(Vec::new()), &object)?;
    let format = format.into_inner();
    let format = Pod::from_bytes(&format).ok_or("the format isn't a valid pod")?;
    stream.connect(
        Direction::Output,
        None,
        StreamFlags::MAP_BUFFERS | StreamFlags::RT_PROCESS,
        &mut [format],
    )?;
    main_loop.run();
    Ok(())
}

fn fill(stream: &Stream, next: &Cell<u64>, sound: fn(u64, u64) -> f32) {
    // SAFETY: a dequeued buffer belongs to this function until it is
    // queued again. MAP_BUFFERS makes each data pointer valid for maxsize
    // bytes. The crate's safe buffer doesn't have `requested`.
    unsafe {
        let buffer = stream.dequeue_raw_buffer();
        if buffer.is_null() {
            return;
        }
        let wanted = (*buffer).requested;
        let spa = &*(*buffer).buffer;
        let mut played = 0;
        for channel in 0..spa.n_datas {
            let data = &mut *spa.datas.add(channel as usize);
            let frames = wanted.min(u64::from(data.maxsize) / 4);
            let samples = std::slice::from_raw_parts_mut(data.data.cast::<f32>(), frames as usize);
            for (sample, frame) in samples.iter_mut().zip(next.get()..) {
                *sample = sound(u64::from(channel), frame);
            }
            let chunk = &mut *data.chunk;
            (chunk.offset, chunk.stride, chunk.size) = (0, 4, frames as u32 * 4);
            played = frames;
        }
        next.set(next.get() + played);
        stream.queue_raw_buffer(buffer);
    }
}

/// Compares every sample of every track. `causes` is the gaps that the
/// recording should have, in order and separated by commas. A cause with a
/// plus sign stands for one gap or more.
fn check(session: &Path, archive: &Path, causes: &str) -> Result<(), Box<dyn Error>> {
    let session = Session::parse(&fs::read(session)?)?;
    let directory = archive.join(&session.directory);
    let Earlier { audio, sums, .. } =
        summary::parse(&fs::read(directory.join(summary::FILE_NAME))?)?;
    let mut gaps = audio.gaps.clone();
    gaps.sort_by_key(|gap| gap.offset);
    for gap in &gaps {
        println!("gap: {}", serde_json::to_string(gap)?);
    }
    let found: Vec<String> = gaps
        .iter()
        .map(|gap| {
            Ok(serde_json::to_value(gap.cause)?
                .as_str()
                .unwrap_or("")
                .into())
        })
        .collect::<Result<_, serde_json::Error>>()?;
    let expected = match causes.strip_suffix('+') {
        Some(cause) => !found.is_empty() && found.iter().all(|found| found == cause),
        None => found.join(",") == causes,
    };
    if !expected {
        return Err(format!("got gaps {:?}, want {causes:?}", found.join(",")).into());
    }

    let stretches = stretches(audio.frames, &gaps);
    let mut compared = 0;
    // The most zeros that a track has right before each gap, and how many
    // tracks have some.
    let mut zeros = vec![(0, 0); gaps.len()];
    // The first frame of each stretch, which every track must share.
    let mut starts: Vec<Option<u64>> = vec![None; stretches.len()];
    for track in &session.tracks {
        let path = directory.join(track.file_name());
        let samples = read_wav(&fs::read(&path)?).ok_or("not a WAV file")?;
        let found = Sum {
            bytes: fs::metadata(&path)?.len(),
            sha256: copy::to_hex(&copy::hash_file(&path)?),
        };
        let want = sums.get(&track.file_name());
        if want != Some(&found) {
            return Err(format!("{}: got {found:?}, want {want:?}", path.display()).into());
        }
        let at = |frame: usize| format!("{} at frame {frame}", path.display());
        if samples.len() as u64 != audio.frames {
            let (got, want) = (samples.len(), audio.frames);
            return Err(format!("{}: got {got} frames, want {want}", path.display()).into());
        }
        for gap in &gaps {
            let range = gap.offset as usize..gap.end() as usize;
            if let Some(index) = samples[range].iter().position(|sample| *sample != 0) {
                return Err(
                    format!("{} has audio in a gap", at(gap.offset as usize + index)).into(),
                );
            }
        }
        for (index, ((from, to), start)) in stretches.iter().zip(&mut starts).enumerate() {
            // A recording can end with a gap.
            if from == to {
                continue;
            }
            let channel = u64::from(track.channel) - 1;
            let converted = gaps[..index]
                .iter()
                .any(|gap| gap.cause == Cause::ClockChanged);
            let wrong = if converted {
                find_wrong_converted(&samples[*from..*to], channel)
            } else {
                let start = *start.get_or_insert(frame_of(channel, samples[*from]));
                find_wrong(&samples[*from..*to], channel, start)
            };
            // When a link goes away or the rate changes, PipeWire delivers
            // zeros until the recorder hears of it. The gap log doesn't
            // have them.
            if let Some((first, _)) = wrong
                && gaps
                    .get(index)
                    .is_some_and(|gap| can_follow_zeros(gap.cause))
                && samples[from + first..*to].iter().all(|sample| *sample == 0)
                && to - from - first <= MOST_ZEROS
            {
                let (most, tracks) = &mut zeros[index];
                *most = (*most).max(to - from - first);
                *tracks += 1;
                compared += first;
                continue;
            }
            if let Some((index, want)) = wrong {
                let (place, got) = (at(from + index), samples[from + index]);
                return Err(format!("{place}: got sample {got}, want {want}").into());
            }
            compared += to - from;
        }
    }
    for (gap, (most, tracks)) in gaps.iter().zip(&zeros) {
        if can_follow_zeros(gap.cause) {
            println!(
                "{most} zeros right before the gap at frame {}, in {tracks} tracks",
                gap.offset
            );
        }
    }
    // The clock counts an exact gap, so the signal must continue where
    // the count says.
    for ((gap, pair), start) in gaps.iter().zip(stretches.windows(2)).zip(starts.windows(2)) {
        let played = (pair[1].0 - pair[0].0) as u64;
        if let (true, [Some(before), Some(after)]) = (gap.exact, start)
            && (before + played) % PERIOD != *after
        {
            return Err(format!("the exact gap at frame {} has a wrong length", gap.offset).into());
        }
    }
    println!(
        "{} tracks of {} frames: all {compared} samples outside the gaps are the ones that were played",
        session.tracks.len(),
        audio.frames
    );
    Ok(())
}

/// Finds the first sample that isn't the one that was played, and returns
/// its index and what it should be.
fn find_wrong(samples: &[i32], channel: u64, start: u64) -> Option<(usize, i32)> {
    (start..)
        .map(|frame| signal(channel, frame))
        .enumerate()
        .zip(samples)
        .find(|((_, want), got)| want != *got)
        .map(|(wrong, _)| wrong)
}

/// Does the same for audio that PipeWire converted from one sample rate to
/// another and back, which changes each sample a little.
///
/// The signal rises by the same amount in every frame. So audio that has
/// the wrong rate leaves this signal within a few frames.
fn find_wrong_converted(samples: &[i32], channel: u64) -> Option<(usize, i32)> {
    // PipeWire's converter starts with silence, and it needs some frames
    // on both sides of each sample. That matters where the signal falls
    // back from its highest value to its lowest.
    const SETTLED: usize = 1000;
    const MOST_FRAMES_OFF: i32 = 4;
    let start = frame_of(channel, *samples.get(SETTLED)?) + PERIOD - SETTLED as u64;
    (start..)
        .map(|frame| (phase(channel, frame), signal(channel, frame)))
        .enumerate()
        .zip(samples)
        .skip(SETTLED)
        .filter(|((_, (phase, _)), _)| (SETTLED as u64..PERIOD - SETTLED as u64).contains(phase))
        .find(|((_, (_, want)), got)| (want - *got).abs() > MOST_FRAMES_OFF * CHANNELS as i32)
        .map(|((index, (_, want)), _)| (index, want))
}

/// Compares consecutive lines of `GET /levels`, from track 1 on channel 1 to
/// track 18 on channel 18, with the signal.
///
/// The first line says where in its period the signal is. From there, every
/// line must be 50 ms further. That also shows that the levels keep up with
/// the source.
fn check_levels(path: &Path) -> Result<(), Box<dyn Error>> {
    let lines: Vec<Line> = fs::read_to_string(path)?
        .lines()
        .map(serde_json::from_str)
        .collect::<Result<_, _>>()?;
    let first = lines.first().and_then(|line| line.peaks.first());
    let first = from_dbfs(*first.ok_or("the first line has no peaks")?);
    // The signal has each absolute value twice in a period.
    let wrong = [1.0 - first, 1.0 + first]
        .map(|position| find_wrong_level(&lines, position / 2.0))
        .into_iter()
        .collect::<Option<Vec<String>>>();
    if let Some(wrong) = wrong {
        return Err(wrong.join(", or ").into());
    }
    println!(
        "{} lines: each of the {CHANNELS} tracks has the level of its own channel",
        lines.len()
    );
    Ok(())
}

/// Finds the first level that isn't the one of its channel, when the first
/// channel starts at this part of the period.
fn find_wrong_level(lines: &[Line], start: f64) -> Option<String> {
    // The signal passes through this much of the full scale in 285 ms.
    // Neighbors differ by 0.11.
    const TOLERANCE: f64 = 0.03;
    let step = 0.05 * f64::from(SAMPLE_RATE) / PERIOD as f64;
    lines.iter().enumerate().find_map(|(index, line)| {
        if line.peaks.len() as u64 != CHANNELS {
            let got = line.peaks.len();
            return Some(format!("line {index}: got {got} peaks, want {CHANNELS}"));
        }
        line.peaks.iter().enumerate().find_map(|(channel, peak)| {
            let offset = channel as f64 / CHANNELS as f64;
            let position = (start + index as f64 * step + offset) % 1.0;
            let (got, want) = (from_dbfs(*peak), (position * 2.0 - 1.0).abs());
            ((got - want).abs() > TOLERANCE).then(|| {
                format!("line {index}, channel {channel}: got a peak of {got:.3}, want {want:.3}")
            })
        })
    })
}

fn from_dbfs(level: f64) -> f64 {
    10f64.powf(level / 20.0)
}

/// The parts of the recording between its gaps, as frames.
fn stretches(frames: u64, gaps: &[Gap]) -> Vec<(usize, usize)> {
    let mut from = 0;
    let mut stretches = Vec::new();
    for gap in gaps {
        stretches.push((from as usize, gap.offset as usize));
        from = gap.end();
    }
    stretches.push((from as usize, frames as usize));
    stretches
}

/// The samples of a mono 24-bit WAV file. This reads the file without the
/// recorder's own code, so a mistake in the header shows up here.
fn read_wav(bytes: &[u8]) -> Option<Vec<i32>> {
    if bytes.get(..4)? != b"RIFF" || bytes.get(8..12)? != b"WAVE" {
        return None;
    }
    let mut rest = &bytes[12..];
    loop {
        let size = u32::from_le_bytes(rest.get(4..8)?.try_into().ok()?) as usize;
        let body = rest.get(8..8 + size)?;
        match &rest[..4] {
            // PCM, 1 channel, and 24 bits.
            b"fmt " if body[..4] != [1, 0, 1, 0] || body[14..16] != [24, 0] => return None,
            b"data" => {
                let (samples, _) = body.as_chunks::<3>();
                let value = |b: &[u8; 3]| i32::from_le_bytes([0, b[0], b[1], b[2]]) >> 8;
                return Some(samples.iter().map(value).collect());
            }
            _ => rest = rest.get(8 + size + size % 2..)?,
        }
    }
}
