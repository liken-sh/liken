//! Sends a MIDI clock to the device in MIDI_DEVICE_CLOCK. The arguments are the
//! tempo and the meter, such as `send-clock 120 4 4`. The image of midi-operator has
//! this program, and the operator runs it in a pod for each MidiClock with
//! spec.internal.

use std::process::ExitCode;
use std::time::{Duration, Instant};

use clock::sender::Beat;
use clock::{Cable, Ending, open_output};

fn main() -> ExitCode {
    let arguments: Vec<String> = std::env::args().skip(1).collect();
    match run(
        &arguments,
        &std::env::var("MIDI_DEVICE_CLOCK").unwrap_or_default(),
    ) {
        Ok(()) => ExitCode::SUCCESS,
        Err(error) => {
            eprintln!("midi-operator: {error}");
            ExitCode::FAILURE
        }
    }
}

fn run(arguments: &[String], path: &str) -> Result<(), String> {
    let ending = Ending::on_signals()?;
    let beat = Beat::read(arguments)?;
    let device = open_output(path)
        .map_err(|error| format!("opening the clock in MIDI_DEVICE_CLOCK: {error}"))?;
    let mut out = Cable::new(device, path, ending.try_clone()?);
    let begun = Instant::now();
    beat.send(&mut out, |at| {
        ending.wait(Duration::from_nanos(at as u64).saturating_sub(begun.elapsed()))
    })
}
