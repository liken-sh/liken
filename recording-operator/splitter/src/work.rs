//! The thread that splits the song, one step after another.

use std::convert::Infallible;
use std::time::{Duration, Instant};

use crate::desk::{Desk, Loading};
use crate::model::Model;
use crate::timing::Step;
use playback::resample::Resampler;

/// How long to wait before loading a model again after a failure. Nothing
/// says when the memory or the file that was missing is there.
const RETRY: Duration = Duration::from_secs(10);

/// How long a wait for more of the song lasts at most. The feeder ends it as
/// soon as there is enough, so this only bounds a wait without PipeWire.
const LIMIT: Duration = Duration::from_secs(60);

/// Something that splits a window of music into parts.
pub trait Splitter {
    /// `mix` has the left channel and then the right one, at the model's
    /// rate. `parts` gets the same for each part, one after another.
    fn split(&mut self, mix: &[f32], parts: &mut [f32]) -> Result<(), String>;
}

pub struct Worker<S> {
    desk: Desk,
    splitter: S,
    model_rate: u32,
    /// The samples of a channel in the model's window.
    model_window: usize,
    /// The rate of the song, and what converts it to the model's and back.
    converters: Option<(u32, Resampler, Resampler)>,
    window: Vec<f32>,
    mix: Vec<f32>,
    parts: Vec<f32>,
}

impl<S: Splitter> Worker<S> {
    pub fn new(desk: Desk, splitter: S, model: (u32, usize), parts: usize) -> Self {
        let (model_rate, model_window) = model;
        Self {
            desk,
            splitter,
            model_rate,
            model_window,
            converters: None,
            window: Vec::new(),
            mix: vec![0.0; 2 * model_window],
            parts: vec![0.0; parts * 2 * model_window],
        }
    }

    /// Splits noise, to find out how long a step takes. The first step also
    /// takes the memory that every step needs.
    pub fn warm_up(&mut self) -> Result<Duration, String> {
        let mut noise = 1u32;
        self.mix.fill_with(|| {
            noise = noise.wrapping_mul(1_664_525).wrapping_add(1_013_904_223);
            (noise >> 16) as f32 / 65_536.0 * 0.2 - 0.1
        });
        self.splitter.split(&self.mix, &mut self.parts)?;
        let started = Instant::now();
        self.splitter.split(&self.mix, &mut self.parts)?;
        Ok(started.elapsed())
    }

    /// Computes the parts of a step. `None` is silence.
    pub fn split(&mut self, step: &Step) -> Result<Option<Vec<f32>>, String> {
        if self.desk.is_silent(step) {
            return Ok(None);
        }
        let timing = step.timing;
        if self
            .converters
            .as_ref()
            .is_none_or(|(rate, ..)| *rate != timing.rate)
        {
            self.converters = Some((
                timing.rate,
                Resampler::new(timing.rate, self.model_rate),
                Resampler::new(self.model_rate, timing.rate),
            ));
        }
        let Some((_, to_model, from_model)) = &self.converters else {
            return Ok(None);
        };
        self.window.resize(2 * timing.window, 0.0);
        self.desk.window(step, &mut self.window);
        let channels = self.window.chunks_exact(timing.window);
        for (input, output) in channels.zip(self.mix.chunks_exact_mut(self.model_window)) {
            to_model.run(input, 0, output);
        }
        self.splitter.split(&self.mix, &mut self.parts)?;
        if !self.parts.iter().all(|sample| sample.is_finite()) {
            let error = "splitting the song: the model gave a sample that is not a number";
            return Err(error.into());
        }

        let channels = self.parts.len() / self.model_window;
        let mut frames = vec![0.0; step.frames() * channels];
        let mut channel_frames = vec![0.0; step.frames()];
        for (channel, part) in self.parts.chunks_exact(self.model_window).enumerate() {
            from_model.run(part, step.context(), &mut channel_frames);
            let samples = frames.iter_mut().skip(channel).step_by(channels);
            for (sample, value) in samples.zip(&channel_frames) {
                *sample = *value;
            }
        }
        Ok(Some(frames))
    }

    /// Takes one step, when there is one.
    fn turn(&mut self, limit: Duration) -> Result<(), String> {
        let Some(step) = self.desk.next_step(limit) else {
            return Ok(());
        };
        let started = Instant::now();
        let parts = self.split(&step)?;
        let took = parts.is_some().then(|| started.elapsed());
        self.desk.finish(&step, parts.as_deref(), took);
        Ok(())
    }
}

/// Loads the model and splits the song for as long as the process runs.
pub fn run<S: Splitter>(
    desk: &Desk,
    model: &Model,
    mut load: impl FnMut() -> Result<S, String>,
) -> Infallible {
    loop {
        let Err(error) = load_and_split(desk, model, &mut load);
        eprintln!("splitter: {error}");
        desk.set_model(Loading::Failed(error));
        std::thread::sleep(RETRY);
    }
}

/// Returns only when something failed.
fn load_and_split<S: Splitter>(
    desk: &Desk,
    model: &Model,
    load: &mut impl FnMut() -> Result<S, String>,
) -> Result<Infallible, String> {
    let started = Instant::now();
    let mut worker = Worker::new(
        desk.clone(),
        load()?,
        (model.sample_rate, model.window),
        model.parts.len(),
    );
    let step = worker.warm_up()?;
    eprintln!(
        "splitter: the model loaded in {:.1} seconds, and a step takes {:.2} seconds",
        started.elapsed().as_secs_f64(),
        step.as_secs_f64()
    );
    desk.loaded(step);
    loop {
        worker.turn(LIMIT)?;
    }
}

#[cfg(test)]
pub mod tests {
    use super::*;

    /// A model whose parts are fixed shares of the song.
    pub struct Shares {
        rate: u32,
        window: usize,
    }

    pub const SHARES: [f32; 2] = [0.5, 0.25];

    impl Shares {
        pub fn new(rate: u32, window: usize) -> Self {
            Self { rate, window }
        }
    }

    impl Splitter for Shares {
        fn split(&mut self, mix: &[f32], parts: &mut [f32]) -> Result<(), String> {
            if self.rate == 0 {
                return Err("splitting the song: no".into());
            }
            assert_eq!(mix.len(), 2 * self.window);
            for (part, share) in parts.chunks_exact_mut(mix.len()).zip(SHARES) {
                for (sample, mix) in part.iter_mut().zip(mix) {
                    *sample = mix * share;
                }
            }
            Ok(())
        }
    }

    #[test]
    fn a_part_lines_up_with_the_song_at_the_other_rate() {
        let desk = Desk::new(48_000, 7.8, 2, 1e-3);
        let mut worker = Worker::new(
            desk.clone(),
            Shares::new(44_100, 343_980),
            (44_100, 343_980),
            2,
        );
        desk.loaded(worker.warm_up().unwrap());
        let tone = |frame: usize| (frame as f32 * 0.05).sin() * 0.5;
        let song: Vec<f32> = (0..400_000).flat_map(|k| [tone(k), -tone(k)]).collect();
        desk.hear(&song);
        let step = desk.next_step(Duration::ZERO).unwrap();
        let parts = worker.split(&step).unwrap().unwrap();
        assert_eq!(parts.len(), step.frames() * 4);
        for (index, frame) in parts.as_chunks::<4>().0.iter().enumerate().skip(1_000) {
            let song = tone(step.from as usize + index);
            for (sample, want) in frame.iter().zip([0.5, -0.5, 0.25, -0.25]) {
                assert!((sample - want * song).abs() < 1e-4, "frame {index}");
            }
        }
    }

    #[test]
    fn a_turn_without_enough_music_does_nothing() {
        let desk = Desk::new(1_000, 7.8, 2, 1e-3);
        let mut worker = Worker::new(desk.clone(), Shares::new(1_000, 7_800), (1_000, 7_800), 2);
        desk.loaded(worker.warm_up().unwrap());
        worker.turn(Duration::ZERO).unwrap();
        desk.hear(&[0.5; 2 * 5_000]);
        worker.turn(Duration::ZERO).unwrap();
        assert_eq!(desk.next_step(Duration::ZERO), None);
    }

    #[test]
    fn a_failure_of_a_step_is_an_error() {
        let desk = Desk::new(1_000, 7.8, 2, 1e-3);
        let mut worker = Worker::new(desk, Shares::new(0, 7_800), (1_000, 7_800), 2);
        assert_eq!(worker.warm_up(), Err("splitting the song: no".into()));
    }

    struct Broken;

    impl Splitter for Broken {
        fn split(&mut self, _: &[f32], parts: &mut [f32]) -> Result<(), String> {
            parts.fill(0.1);
            parts[7_000] = f32::NAN;
            Ok(())
        }
    }

    #[test]
    fn a_part_that_is_not_a_number_is_an_error() {
        let desk = Desk::new(1_000, 7.8, 2, 1e-3);
        let mut worker = Worker::new(desk.clone(), Broken, (1_000, 7_800), 2);
        desk.loaded(Duration::ZERO);
        desk.hear(&[0.5; 9_000]);
        let step = desk.next_step(Duration::ZERO).unwrap();
        let error = worker.split(&step).unwrap_err();
        assert_eq!(
            error,
            "splitting the song: the model gave a sample that is not a number"
        );
    }
}
