//! Adds up the layers and the click.
//!
//! Every gain here is a function of the frame, so the same frame can be
//! rendered again after a change of what follows it. A change begins at a
//! frame that the caller chooses, and never before an earlier one.

use std::collections::{BTreeMap, VecDeque};
use std::sync::Arc;

use crate::player::click::{Beats, Sounds};
use crate::player::contract::{Cause, Click, Mix};
use crate::player::curve::Curve;
use crate::player::piece::edge;
use crate::player::shelf::Strip;
use crate::player::tape::Frame;

/// How long a change of the mix takes, in seconds.
const RAMP_SECONDS: f64 = 0.01;

/// How loud a layer with the level 1 is. Several layers with normal headroom
/// then fit below [`KNEE`].
const LAYERS: f32 = 0.5;

/// Up to this level, everything goes out as it is. Above it, the sound gets
/// louder more and more slowly, and never reaches [`CEILING`]. The rest of full
/// scale is for a song that the splitter plays on the same Sink.
const KNEE: f32 = 0.5;
const CEILING: f32 = 0.75;

/// Presses a sample together. The curve has no corner, and each sample depends
/// on itself only, so nothing clicks and nothing comes later.
fn limit(sample: f32) -> f32 {
    let over = sample.abs() - KNEE;
    if over <= 0.0 {
        return sample;
    }
    let room = CEILING - KNEE;
    // A file with a sample that is no number is silent there.
    let level = KNEE + room * over / (room + over);
    if level.is_finite() {
        level.copysign(sample)
    } else {
        0.0
    }
}

/// The most frames that are rendered in one step.
const STEP: usize = 1_024;

/// Where a take belongs, and the layer that it plays again.
#[derive(Clone, Debug, PartialEq)]
pub struct Take {
    pub at: i64,
    pub silent: Option<String>,
}

/// Something that nobody heard.
#[derive(Clone, Debug, PartialEq)]
pub struct Lost {
    pub layer: String,
    pub from: i64,
    pub to: i64,
    pub cause: Cause,
}

/// A layer that is loaded, or one that fades out because it isn't anymore.
struct Voice {
    number: u64,
    strip: Arc<Strip>,
    loaded: Curve,
    /// The voices that this one replaces once its files are there, and the
    /// frame at which it stops waiting.
    replaces: Vec<u64>,
    patience: u64,
    is_waiting: bool,
}

/// Whether the files of a voice are there while a pass plays it.
struct Presence {
    voice: u64,
    there: Curve,
    planned: u64,
}

/// One click.
struct Onset {
    frame: u64,
    sound: usize,
    /// A count-in, which nobody can mute.
    is_counted: bool,
}

/// The song from one place on. A jump begins another pass while the one before
/// it fades out.
struct Pass {
    begin: u64,
    from: i64,
    beat_one: i64,
    take: Option<Take>,
    /// Goes to 0 when the pass ends.
    transport: Curve,
    /// Fades the layers in, but not the click.
    entry: Curve,
    presences: Vec<Presence>,
    clicks: VecDeque<Onset>,
    /// Up to which frame the clicks are planned, and before which there must
    /// not be another one.
    clicked: u64,
    quiet: u64,
}

impl Pass {
    fn place(&self, frame: u64) -> i64 {
        self.from + frame as i64 - self.begin as i64
    }

    fn is_over(&self, frame: u64) -> bool {
        self.transport.constant(frame, u64::MAX / 2) == Some(0.0)
    }

    fn plan_clicks(&mut self, click: Option<&Click>, rate: u32, to: u64) {
        if to <= self.clicked {
            return;
        }
        if let Some(click) = click {
            let beats = Beats::new(click, rate, self.beat_one);
            let mut number = beats.next(self.place(self.clicked));
            loop {
                let place = beats.place(number);
                let frame = self.begin + (place - self.from) as u64;
                if frame >= to {
                    break;
                }
                if frame >= self.quiet {
                    self.clicks.push_back(Onset {
                        frame,
                        sound: beats.sound(number),
                        is_counted: self.take.as_ref().is_some_and(|take| place < take.at),
                    });
                }
                number += 1;
            }
        }
        self.clicked = to;
    }

    /// Plans the clicks from a frame on again, for another tempo.
    fn change_clicks(&mut self, click: Option<&Click>, rate: u32, at: u64) {
        while self.clicks.back().is_some_and(|onset| onset.frame >= at) {
            self.clicks.pop_back();
        }
        self.clicked = self.clicked.min(at.max(self.begin));
        // Another tempo must not click twice at almost the same time.
        self.quiet = match (self.clicks.back(), click) {
            (Some(last), Some(click)) => {
                let beat = Beats::new(click, rate, self.beat_one).length;
                last.frame + (beat / 2.0) as u64
            }
            _ => 0,
        };
    }
}

pub struct Mixdown {
    sample_rate: u32,
    sounds: Sounds,
    /// The length of a fade between two sounds.
    edge: u32,
    ramp: u32,
    voices: Vec<Voice>,
    voices_made: u64,
    levels: BTreeMap<String, Curve>,
    mix: Mix,
    click_level: Curve,
    passes: Vec<Pass>,
}

impl Mixdown {
    pub fn new(sample_rate: u32) -> Self {
        Self {
            sample_rate,
            sounds: Sounds::new(sample_rate),
            edge: edge(sample_rate) as u32,
            ramp: (f64::from(sample_rate) * RAMP_SECONDS) as u32,
            voices: Vec::new(),
            voices_made: 0,
            levels: BTreeMap::new(),
            mix: Mix::default(),
            click_level: Curve::flat(0.0),
            passes: Vec::new(),
        }
    }

    /// Whether somebody hears something from a frame on.
    fn is_playing(&self, at: u64) -> bool {
        self.passes.iter().any(|pass| !pass.is_over(at))
    }

    /// Replaces the layers from a frame on. A layer that changed goes on as it
    /// was until the files of the new one are there, for at most `patience`
    /// frames.
    pub fn load(&mut self, at: u64, strips: &[Arc<Strip>], patience: u64) {
        let is_playing = self.is_playing(at);
        let is_kept = |voice: &Voice| strips.iter().any(|s| Arc::ptr_eq(s, &voice.strip));
        let mut gone: Vec<(String, u64)> = Vec::new();
        for voice in self.voices.iter().filter(|voice| !is_kept(voice)) {
            gone.push((voice.strip.layer.clone(), voice.number));
        }
        if !is_playing {
            self.voices.retain(is_kept);
        }
        for strip in strips {
            if self.voices.iter().any(|v| Arc::ptr_eq(&v.strip, strip)) {
                continue;
            }
            let replaces: Vec<u64> = gone
                .iter()
                .filter(|(layer, _)| is_playing && *layer == strip.layer)
                .map(|(_, number)| *number)
                .collect();
            self.voices_made += 1;
            self.voices.push(Voice {
                number: self.voices_made,
                strip: Arc::clone(strip),
                loaded: Curve::flat(if is_playing { 0.0 } else { 1.0 }),
                is_waiting: is_playing,
                replaces,
                patience: at + patience,
            });
        }
        let replaced: Vec<u64> = self
            .voices
            .iter()
            .flat_map(|v| v.replaces.clone())
            .collect();
        for voice in &mut self.voices {
            let is_gone = gone.iter().any(|(_, number)| *number == voice.number);
            if is_gone && !replaced.contains(&voice.number) {
                voice.loaded.turn(at, 0.0, self.edge);
            }
        }
        self.level(at, !is_playing);
    }

    /// Fades over to the layers whose files are there now, and returns whether
    /// there were any.
    pub fn swap(&mut self, at: u64) -> bool {
        let place = self.passes.last().map(|pass| pass.place(at));
        let enough = u64::from(self.edge) + 2 * STEP as u64;
        let mut gone = Vec::new();
        let mut is_changed = false;
        for voice in &mut self.voices {
            let is_there = place.is_none_or(|place| voice.strip.available(place) >= enough);
            if voice.is_waiting && (is_there || at >= voice.patience) {
                voice.is_waiting = false;
                is_changed = true;
                voice.loaded.turn(at, 1.0, self.edge);
                gone.append(&mut voice.replaces);
            }
        }
        for voice in self.voices.iter_mut().filter(|v| gone.contains(&v.number)) {
            voice.loaded.turn(at, 0.0, self.edge);
        }
        is_changed
    }

    /// Changes how loud everything is from a frame on.
    pub fn mix(&mut self, at: u64, mix: Mix) {
        let is_playing = self.is_playing(at);
        let tempo = |click: &Option<Click>| click.map(|c| (c.beats_per_minute, c.beats, c.unit));
        let changes_clicks = tempo(&self.mix.click) != tempo(&mix.click);
        self.mix = mix;
        if changes_clicks {
            let (click, rate) = (self.mix.click, self.sample_rate);
            for pass in &mut self.passes {
                pass.change_clicks(click.as_ref(), rate, at);
            }
        }
        self.level(at, !is_playing);
    }

    fn level(&mut self, at: u64, at_once: bool) {
        let heard = self.mix.click.is_some_and(|click| !click.muted);
        let to = |curve: &mut Curve, level: f32, ramp: u32| {
            if at_once {
                *curve = Curve::flat(level);
            } else {
                curve.turn(at, level, ramp);
            }
        };
        to(&mut self.click_level, f32::from(u8::from(heard)), self.ramp);
        for voice in &self.voices {
            let layer = &voice.strip.layer;
            let level = self.mix.layers.get(layer).copied().unwrap_or(0.0);
            let curve = self
                .levels
                .entry(layer.clone())
                .or_insert_with(|| Curve::flat(level));
            to(curve, level, self.ramp);
        }
        let voices = &self.voices;
        self.levels
            .retain(|layer, _| voices.iter().any(|voice| voice.strip.layer == *layer));
    }

    /// Begins to play at a frame. What played before fades out.
    pub fn start(&mut self, at: u64, from: i64, beat_one: i64, take: Option<Take>) {
        self.stop(at);
        let mut entry = Curve::flat(0.0);
        entry.turn(at, 1.0, self.edge);
        self.passes.push(Pass {
            begin: at,
            from,
            beat_one,
            take,
            transport: Curve::flat(1.0),
            entry,
            presences: Vec::new(),
            clicks: VecDeque::new(),
            clicked: at,
            quiet: 0,
        });
    }

    /// Fades everything out from a frame on.
    pub fn stop(&mut self, at: u64) {
        for pass in &mut self.passes {
            pass.transport.turn(at.max(pass.begin), 0.0, self.edge);
        }
    }

    /// Lets the newest pass end at a frame, or go on without an end.
    pub fn end_at(&mut self, now: u64, end: Option<u64>) {
        if let Some(pass) = self.passes.last_mut() {
            pass.transport.turn(now, 1.0, 0);
            if let Some(end) = end {
                pass.transport.turn(end.max(now), 0.0, self.edge);
            }
        }
    }

    /// Drops what nobody hears after a frame.
    pub fn forget(&mut self, taken: u64) {
        self.passes.retain(|pass| !pass.is_over(taken));
        let waiting: Vec<u64> = self
            .voices
            .iter()
            .flat_map(|v| v.replaces.clone())
            .collect();
        self.voices.retain(|voice| {
            voice.is_waiting
                || waiting.contains(&voice.number)
                || voice.loaded.constant(taken, u64::MAX / 2) != Some(0.0)
        });
        let length = self.sounds.frames();
        for pass in &mut self.passes {
            // The last one says when the next may come.
            while pass.clicks.len() > 1 && pass.clicks[0].frame + length < taken {
                pass.clicks.pop_front();
            }
        }
    }

    /// Looks which files are there for the frames up to `to`, and returns what
    /// isn't. `at` is the first frame that can still change.
    pub fn plan(&mut self, at: u64, to: u64) -> Vec<Lost> {
        let mut lost = Vec::new();
        for pass in &mut self.passes {
            pass.plan_clicks(self.mix.click.as_ref(), self.sample_rate, to);
            pass.presences
                .retain(|p| self.voices.iter().any(|voice| voice.number == p.voice));
            for voice in &self.voices {
                let begin = at.max(pass.begin);
                let known = pass.presences.iter().position(|p| p.voice == voice.number);
                let index = known.unwrap_or_else(|| {
                    let is_there = voice.strip.available(pass.place(begin)) > 0;
                    pass.presences.push(Presence {
                        voice: voice.number,
                        there: Curve::flat(f32::from(u8::from(is_there))),
                        planned: begin,
                    });
                    pass.presences.len() - 1
                });
                let from = pass.presences[index].planned;
                if from >= to {
                    continue;
                }
                let place = pass.place(from);
                let there = voice.strip.available(place);
                let presence = &mut pass.presences[index];
                let gap = presence.look(there, to, self.edge);
                let is_heard = voice.loaded.last() > 0.0
                    && pass.transport.at(from) > 0.0
                    && self
                        .levels
                        .get(&voice.strip.layer)
                        .is_some_and(|l| l.last() > 0.0);
                if !is_heard {
                    continue;
                }
                // The layer that somebody plays again isn't heard after the
                // place of the take.
                let until = pass
                    .take
                    .as_ref()
                    .filter(|take| take.silent.as_ref() == Some(&voice.strip.layer))
                    .map_or(i64::MAX, |take| take.at);
                let end = pass.place(to).min(until);
                let mut lose = |from: i64, to: i64, cause| {
                    if from < to {
                        let layer = voice.strip.layer.clone();
                        lost.push(Lost {
                            layer,
                            from,
                            to,
                            cause,
                        });
                    }
                };
                if let Some(gap) = gap {
                    lose(pass.place(gap), end, Cause::FileLate);
                }
                if place < end {
                    for (from, to) in voice.strip.missing(place, end) {
                        lose(from, to, Cause::FileMissing);
                    }
                }
            }
        }
        lost
    }

    /// Renders frames that are planned, over what is in `out`.
    pub fn render(&self, first: u64, out: &mut [Frame]) {
        out.fill([0.0; 2]);
        let mut gains = [0.0; STEP];
        for (step, out) in out.chunks_mut(STEP).enumerate() {
            let first = first + (step * STEP) as u64;
            for pass in &self.passes {
                self.render_pass(pass, first, out, &mut gains[..out.len()]);
            }
            for sample in out.iter_mut().flatten() {
                *sample = limit(*sample);
            }
        }
    }

    fn render_pass(&self, pass: &Pass, first: u64, out: &mut [Frame], gains: &mut [f32]) {
        // A pass begins in the middle of a step.
        let skipped = pass.begin.saturating_sub(first).min(out.len() as u64) as usize;
        let (first, out, gains) = (
            first + skipped as u64,
            &mut out[skipped..],
            &mut gains[skipped..],
        );
        let end = first + out.len() as u64;
        if out.is_empty() || pass.transport.constant(first, end) == Some(0.0) {
            return;
        }
        for voice in &self.voices {
            let presence = pass.presences.iter().find(|p| p.voice == voice.number);
            let level = self.levels.get(&voice.strip.layer);
            let (Some(presence), Some(level)) = (presence, level) else {
                continue;
            };
            let curves = [
                level,
                &voice.loaded,
                &presence.there,
                &pass.entry,
                &pass.transport,
            ];
            if curves.iter().any(|c| c.constant(first, end) == Some(0.0)) {
                continue;
            }
            gains.fill(LAYERS);
            for curve in curves {
                curve.apply(first, gains);
            }
            let place = pass.place(first);
            if let Some(take) = &pass.take
                && take.silent.as_ref() == Some(&voice.strip.layer)
            {
                for (index, gain) in gains.iter_mut().enumerate() {
                    let after = place + index as i64 - take.at;
                    *gain *= 1.0 - (after as f32 / self.edge as f32).clamp(0.0, 1.0);
                }
            }
            voice.strip.play(place, out.len(), |done, frames| {
                let out = out[done..].iter_mut().zip(&gains[done..]);
                for ((out, gain), frame) in out.zip(frames) {
                    out[0] += frame[0] * gain;
                    out[1] += frame[1] * gain;
                }
            });
        }
        for onset in &pass.clicks {
            let sound = self.sounds.get(onset.sound);
            if onset.frame >= end || onset.frame + sound.len() as u64 <= first {
                continue;
            }
            for (frame, out) in (first..end).zip(out.iter_mut()) {
                let Some(sample) = frame
                    .checked_sub(onset.frame)
                    .and_then(|done| sound.get(done as usize))
                else {
                    continue;
                };
                let level = if onset.is_counted {
                    1.0
                } else {
                    self.click_level.at(frame)
                };
                let sample = sample * level * pass.transport.at(frame);
                out[0] += sample;
                out[1] += sample;
            }
        }
    }
}

impl Presence {
    /// Plans the frames up to `to`, of which the next `there` ones have a
    /// sound. Returns the first frame that has none.
    fn look(&mut self, there: u64, to: u64, edge: u32) -> Option<u64> {
        let from = std::mem::replace(&mut self.planned, to);
        let enough = there >= to - from + u64::from(edge);
        if self.there.last() > 0.0 {
            if enough {
                return None;
            }
            // It fades out before the end of what is there.
            let fade = there.min(u64::from(edge));
            let at = from + (there - fade).min(to - from);
            self.there.turn(at, 0.0, fade as u32);
            (at < to).then_some(at)
        } else if enough {
            self.there.turn(from, 1.0, edge);
            None
        } else {
            Some(from)
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::player::contract::{Layer, Load, Piece};
    use crate::player::files::Store;
    use crate::player::files::tests::{Disk, disk};
    use crate::player::piece::tests::{piece, song};
    use crate::player::shelf::Shelf;
    use crate::player::tape::Bell;

    const SECOND: u64 = 48_000;

    /// A mixdown, and what went out so far.
    struct Rig {
        mixdown: Mixdown,
        shelf: Shelf,
        disk: Disk,
        out: Vec<Frame>,
    }

    fn layer(id: &str, pieces: Vec<Piece>) -> Layer {
        Layer {
            id: id.into(),
            pieces,
        }
    }

    /// A song whose files are half of full scale for a minute.
    fn load(layers: Vec<Layer>) -> Load {
        Load {
            layers,
            ..song(Vec::new(), 48_000, 60 * SECOND)
        }
    }

    fn rig(load: &Load) -> Rig {
        let disk = disk();
        let samples = vec![0.5; 60 * SECOND as usize];
        disk.track(Store::Outbox, "session", "guitar", 48_000, &samples);
        let shelf = Shelf::new(disk.files.clone(), Bell::new().unwrap());
        let mut rig = Rig {
            mixdown: Mixdown::new(48_000),
            shelf,
            disk,
            out: Vec::new(),
        };
        rig.load(load);
        rig.shelf.read_all();
        rig
    }

    impl Rig {
        fn now(&self) -> u64 {
            self.out.len() as u64
        }

        fn load(&mut self, load: &Load) {
            let strips = self.shelf.load(load, 0);
            self.mixdown.load(self.now(), &strips, 2 * SECOND);
        }

        fn mix(&mut self, mix: Mix) {
            self.mixdown.mix(self.now(), mix);
        }

        fn start(&mut self, from: i64, take: Option<Take>) {
            self.mixdown.start(self.now(), from, 0, take);
        }

        /// Plays some frames in steps of a cycle, and returns what was lost.
        fn play(&mut self, frames: u64) -> Vec<Lost> {
            let end = self.now() + frames;
            let mut lost = Vec::new();
            while self.now() < end {
                let count = (end - self.now()).min(700);
                self.mixdown.forget(self.now());
                self.mixdown.swap(self.now());
                lost.extend(self.mixdown.plan(self.now(), self.now() + count));
                let mut frames = vec![[0.0; 2]; count as usize];
                self.mixdown.render(self.now(), &mut frames);
                self.out.extend(frames);
            }
            lost
        }

        fn left(&self, at: u64) -> f32 {
            self.out[at as usize][0]
        }

        /// The largest step between two samples that follow each other.
        fn largest_step(&self) -> f32 {
            let steps = self
                .out
                .windows(2)
                .map(|pair| (pair[1][0] - pair[0][0]).abs());
            steps.fold(0.0, f32::max)
        }
    }

    fn heard(layers: &[(&str, f32)]) -> Mix {
        Mix {
            layers: layers
                .iter()
                .map(|(id, level)| ((*id).into(), *level))
                .collect(),
            click: None,
        }
    }

    fn clicking(beats_per_minute: f64, muted: bool) -> Mix {
        Mix {
            layers: BTreeMap::new(),
            click: Some(Click {
                beats_per_minute,
                beats: 4,
                unit: 4,
                muted,
            }),
        }
    }

    /// The frames at which a click begins. Its first sample is 0.
    fn clicks(out: &[Frame]) -> Vec<u64> {
        let mut found = Vec::new();
        let mut quiet = 1_000;
        for (frame, sample) in out.iter().enumerate() {
            if sample[0] == 0.0 {
                quiet += 1;
            } else {
                if quiet > 500 {
                    found.push(frame as u64 - 1);
                }
                quiet = 0;
            }
        }
        found
    }

    fn whole(id: &str) -> Layer {
        layer(id, vec![piece(0, 50 * SECOND, 0)])
    }

    #[test]
    fn the_layers_add_up_as_loud_as_the_mix_says() {
        let mut rig = rig(&load(vec![whole("l1"), whole("l2"), whole("l3")]));
        rig.mix(heard(&[("l1", 1.0), ("l2", 0.5)]));
        rig.start(SECOND as i64, None);
        rig.play(SECOND);
        // The file is louder on the left.
        assert_eq!(rig.out[10_000], [0.375, 0.1875]);
        assert_eq!(rig.left(0), 0.0);
    }

    #[test]
    fn a_change_of_the_mix_takes_ten_milliseconds() {
        let mut rig = rig(&load(vec![whole("l1")]));
        rig.mix(heard(&[("l1", 1.0)]));
        rig.start(SECOND as i64, None);
        rig.play(5_000);
        rig.mix(heard(&[("l1", 0.0)]));
        rig.play(5_000);
        assert_eq!((rig.left(5_000), rig.left(5_240)), (0.25, 0.125));
        assert_eq!(rig.left(5_480), 0.0);
        assert!(rig.largest_step() < 0.003, "{}", rig.largest_step());
    }

    #[test]
    fn a_frame_is_the_same_when_it_is_rendered_again() {
        let mut rig = rig(&load(vec![whole("l1")]));
        let mut mix = clicking(200.0, false);
        mix.layers.insert("l1".into(), 1.0);
        rig.mix(mix);
        rig.start(-10_000, None);
        rig.play(40_000);
        let mut again = vec![[0.0; 2]; 9_000];
        rig.mixdown.render(31_000, &mut again);
        assert_eq!(again, rig.out[31_000..]);
    }

    #[test]
    fn a_jump_a_stop_and_an_end_never_make_a_step() {
        let mut rig = rig(&load(vec![whole("l1")]));
        rig.mix(heard(&[("l1", 1.0)]));
        rig.start(SECOND as i64, None);
        rig.play(3_000);
        rig.start(3 * SECOND as i64, None);
        rig.play(3_000);
        // The two cross over.
        assert!((rig.left(3_120) - 0.25).abs() < 1e-6);
        rig.mixdown.end_at(6_000, Some(8_000));
        rig.play(3_000);
        assert_eq!((rig.left(8_000), rig.left(8_240)), (0.25, 0.0));
        rig.start(SECOND as i64, None);
        rig.play(1_000);
        rig.mixdown.stop(10_000);
        rig.play(1_000);
        assert_eq!(rig.left(10_240), 0.0);
        assert!(rig.largest_step() < 0.003, "{}", rig.largest_step());
        rig.mixdown.forget(rig.now());
        assert!(rig.mixdown.passes.is_empty());
    }

    #[test]
    fn the_layer_that_somebody_plays_again_is_heard_until_the_take() {
        let mut rig = rig(&load(vec![whole("l1"), whole("l2")]));
        rig.mix(heard(&[("l1", 1.0), ("l2", 0.5)]));
        let take = Take {
            at: 53_000,
            silent: Some("l1".into()),
        };
        rig.start(48_000, Some(take));
        rig.play(10_000);
        assert_eq!((rig.left(5_000), rig.left(5_240)), (0.375, 0.125));
        assert!(rig.largest_step() < 0.004);
    }

    #[test]
    fn each_click_is_on_its_beat_to_the_frame() {
        let mut rig = rig(&load(Vec::new()));
        rig.mix(clicking(97.0, false));
        rig.start(-1_000, None);
        rig.play(20 * SECOND);
        let beats = |n: f64| 1_000 + (n * 48_000.0 * 60.0 / 97.0).round_ties_even() as u64;
        let want: Vec<u64> = (0..=32).map(|n| beats(f64::from(n))).collect();
        assert_eq!(clicks(&rig.out), want);
        // The first beat of each bar has the high sound.
        let sounds = Sounds::new(48_000);
        for (number, frame) in want.iter().enumerate() {
            let sound = sounds.get(usize::from(number % 4 != 0));
            assert_eq!(rig.left(frame + 100), sound[100], "beat {number}");
        }
    }

    #[test]
    fn a_count_in_is_heard_and_the_click_after_it_can_be_muted() {
        let mut rig = rig(&load(Vec::new()));
        rig.mix(clicking(120.0, true));
        let take = Take {
            at: 0,
            silent: None,
        };
        rig.start(-96_000, Some(take));
        rig.play(200_000);
        assert_eq!(clicks(&rig.out), [0, 24_000, 48_000, 72_000]);
        rig.mix(clicking(120.0, false));
        rig.play(50_000);
        assert_eq!(clicks(&rig.out)[4..], [216_000, 240_000]);
    }

    #[test]
    fn another_tempo_moves_the_clicks_that_come_and_none_comes_twice() {
        let mut rig = rig(&load(Vec::new()));
        rig.mix(clicking(120.0, false));
        rig.start(0, None);
        rig.play(50_000);
        // Beat 3 of the new tempo is at 50,526, right after the old click at
        // 48,000.
        rig.mix(clicking(171.0, false));
        rig.play(50_000);
        let beat = |n: f64| (n * 48_000.0 * 60.0 / 171.0).round_ties_even() as u64;
        let want = [0, 24_000, 48_000, beat(4.0), beat(5.0)];
        assert_eq!(clicks(&rig.out), want);
    }

    #[test]
    fn a_layer_with_a_late_file_is_silent_and_comes_in_at_its_place() {
        let mut rig = rig(&load(vec![whole("l1")]));
        rig.mix(heard(&[("l1", 1.0)]));
        // The files are there for the first 10 seconds only.
        let there = rig.shelf.strip("l1").unwrap().available(0);
        rig.start(there as i64 - 5_000, None);
        let lost = rig.play(20_000);
        let first = there as i64 - 240;
        assert_eq!((lost[0].from, lost[0].cause), (first, Cause::FileLate));
        assert_eq!(lost.last().unwrap().to, there as i64 + 15_000);
        assert_eq!((rig.left(4_760), rig.left(5_000)), (0.25, 0.0));

        rig.shelf.look(there as i64, None);
        rig.shelf.read_all();
        assert_eq!(rig.play(5_000), []);
        assert_eq!(rig.left(24_000), 0.25);
        assert!(rig.largest_step() < 0.003);
    }

    #[test]
    fn a_layer_that_nobody_hears_loses_nothing() {
        let mut rig = rig(&load(vec![whole("l1")]));
        rig.start(20 * SECOND as i64, None);
        assert_eq!(rig.play(20_000), []);
    }

    #[test]
    fn a_missing_file_is_lost_from_the_start_of_its_piece() {
        let mut gone = whole("l1");
        gone.pieces[0].at = 2_000;
        gone.pieces[0].tracks[0].name = "vocal".into();
        let mut rig = rig(&load(vec![gone]));
        rig.mix(heard(&[("l1", 1.0)]));
        rig.start(0, None);
        let lost = rig.play(7_000);
        assert_eq!((lost[0].from, lost[0].cause), (2_000, Cause::FileMissing));
        assert_eq!(lost.last().unwrap().to, 7_000);
    }

    #[test]
    fn another_load_fades_over_to_what_changed_and_keeps_the_rest() {
        let mut rig = rig(&load(vec![whole("l1"), whole("l2")]));
        rig.mix(heard(&[("l1", 1.0), ("l2", 0.5), ("l3", 0.5)]));
        rig.start(SECOND as i64, None);
        rig.play(5_000);
        // l1 plays from another file, l2 goes on, and l3 is new.
        let samples = vec![0.25; 60 * SECOND as usize];
        rig.disk
            .track(Store::Outbox, "session", "vocal", 48_000, &samples);
        let mut changed = whole("l1");
        changed.pieces[0].tracks[0].name = "vocal".into();
        rig.load(&load(vec![changed, whole("l2")]));
        rig.play(5_000);
        // The files aren't there yet, so the old one goes on.
        assert_eq!(rig.left(9_999), 0.375);
        rig.shelf.read_all();
        rig.play(5_000);
        assert_eq!(rig.left(14_999), 0.25);
        rig.load(&load(vec![whole("l3")]));
        rig.shelf.read_all();
        rig.play(5_000);
        assert_eq!(rig.left(19_999), 0.125);
        assert!(rig.largest_step() < 0.005, "{}", rig.largest_step());
        assert_eq!(rig.mixdown.voices.len(), 1);
    }

    #[test]
    fn a_sample_that_is_no_number_is_silent() {
        let broken = [f32::NAN, f32::INFINITY, f32::NEG_INFINITY];
        assert_eq!(broken.map(limit), [0.0; 3]);
    }

    #[test]
    fn loud_layers_are_pressed_together_and_never_cut_off() {
        let ids = ["l1", "l2", "l3", "l4", "l5", "l6"];
        let mut before = 0.0;
        for count in 1..=ids.len() {
            let layers: Vec<Layer> = ids[..count].iter().map(|id| whole(id)).collect();
            let mut rig = rig(&load(layers));
            rig.mix(heard(&ids.map(|id| (id, 1.0))));
            rig.start(SECOND as i64, None);
            rig.play(2_000);
            let level = rig.left(1_500);
            // Two layers at -6 dBFS go through as they are.
            if count <= 2 {
                assert_eq!(level, 0.25 * count as f32);
            }
            // One more is always a little louder, and there is room above it.
            assert!(level > before && level < 0.75, "{count}: {level}");
            assert!(rig.largest_step() < 0.007, "{}", rig.largest_step());
            before = level;
        }
    }
}
