use std::f64::consts::PI;
use std::sync::Arc;

use super::*;

/// Reads the numbers of a file in testdata/net.
fn numbers(path: &str) -> Vec<f32> {
    let body = std::fs::read(format!("testdata/net/{path}")).unwrap();
    body.as_chunks()
        .0
        .iter()
        .map(|&bytes| f32::from_le_bytes(bytes))
        .collect()
}

/// Reads a small net of random weights.
fn small(directory: &str) -> Arc<Model> {
    let read = |name: &str, _| {
        std::fs::read(format!("testdata/net/{directory}/{name}")).map_err(|err| err.to_string())
    };
    Arc::new(Model::read(read).unwrap())
}

fn frames() -> Vec<[f32; BINS]> {
    numbers("frames.f32").as_chunks().0.to_vec()
}

/// Says where the answer begins, with all of its numbers.
fn answer_to(net: &mut Net, frames: &[[f32; BINS]]) -> (usize, Vec<f32>) {
    for frame in frames {
        net.hear_frame(frame);
    }
    net.answer();
    let first = (0..STEPS_KEPT)
        .find(|&step| net.chances(step).is_some())
        .unwrap();
    (
        first,
        (first..)
            .map_while(|step| net.chances(step))
            .flatten()
            .collect(),
    )
}

/// The files come from PyTorch, with made-up frames.
#[track_caller]
fn answers_as_pytorch(directory: &str, first: usize) {
    let mut net = Net::with(small(directory), 40, 60);
    let want = numbers(&format!("{directory}/answers.f32"));
    for _ in 0..2 {
        let (began, got) = answer_to(&mut net, &frames());
        assert_eq!((began, got.len()), (first, want.len()));
        for (i, (got, want)) in got.iter().zip(&want).enumerate() {
            // Below a millionth, a chance says nothing.
            assert!(
                (got - want).abs() <= 1e-3 * want.max(1e-6),
                "number {i} is {got}, want {want}"
            );
        }
        net.restart();
    }
}

#[test]
fn a_net_with_norms_in_its_layers_answers_as_pytorch_does() {
    answers_as_pytorch(".", 19);
}

#[test]
fn a_net_with_one_norm_answers_as_pytorch_does() {
    answers_as_pytorch("input", 38);
}

/// A file can have weights that are each fine and make no sense together.
#[test]
fn an_answer_that_is_no_number_is_none() {
    let mut net = Net::with(small("."), 40, 60);
    for _ in 0..41 {
        net.hear_frame(&frames()[0]);
    }
    net.last[0] = f32::NAN;
    net.remember();
    net.answer();
    let numbers = (0..30).filter_map(|step| net.chances(step)).flatten();
    assert!(numbers.into_iter().all(|chance| !chance.is_nan()));
    assert_eq!(net.chances(1000), None);
}

/// The tuning moves the bins as the ear moves its own.
#[test]
fn a_frame_moves_to_440_hertz() {
    let mut net = Net::with(small("."), 40, 60);
    let mut frame = [0.0; BINS];
    (frame[30], frame[BINS - 1]) = (1.0, 1.0);
    net.tune(-0.5); // one and a half thirds of a semitone too low
    net.hear_frame(&frame);
    let row = &net.layers[0].frames[0][1..];
    assert_eq!(
        (row[30], row[31], row[32], row[BINS - 1]),
        (0.0, 0.5, 0.5, 0.0)
    );
}

/// The file has every 13th frame of the same sound from the filters in NumPy.
#[test]
fn the_spectrum_is_the_one_that_the_net_learned_with() {
    let notes = [
        (41.2, 0.2, 0.0),
        (110.0, 0.1, 1.0),
        (261.63, 0.1, 2.0),
        (1318.5, 0.05, 3.0),
        (3520.0, 0.02, 4.0),
    ];
    // Five notes that fade, and a tone that rises from 200 to 3400 Hz.
    let sound = |i: u32| {
        let at = f64::from(i) / f64::from(RATE);
        let rising = 0.05 * (2.0 * PI * (200.0 * at + 400.0 * at * at)).sin();
        let fading = |(hertz, loud, phase): (f64, f64, f64)| {
            loud * (2.0 * PI * hertz * at + phase).sin() * (1.0 - 0.2 * at)
        };
        notes
            .into_iter()
            .map(fading)
            .fold(rising, |sum, value| sum + value) as f32
    };
    let want = numbers("spectrum.f32");
    let mut spectrum = Spectrum::new(512);
    for _ in 0..2 {
        let frames: Vec<_> = (0..4 * RATE)
            .filter_map(|i| spectrum.hear(sound(i)).copied())
            .collect();
        let got: Vec<f32> = frames.into_iter().take(130).step_by(13).flatten().collect();
        assert_eq!(got.len(), want.len());
        for (i, (got, want)) in got.iter().zip(&want).enumerate() {
            let off = (got - want).abs();
            assert!(
                off <= 1e-4 && (off <= 1e-3 * want || *want <= 1e-2),
                "number {i} is {got}, want {want}"
            );
        }
        spectrum.reset();
    }
}

#[test]
fn the_net_of_the_program_is_there() {
    let model = Model::own();
    assert_eq!(
        (&model.name[..], model.hop, model.norms),
        ("own-1", 1024, false)
    );
}
