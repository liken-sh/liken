use std::fs::{File, OpenOptions};

use rustix::fs::{OFlags, fcntl_getfl, fcntl_setfl};

use crate::{Cable, Ending, error_text, log::quoted};

/// What the claim of a Sequencer gives its container.
pub struct Devices {
    pub clock: Cable<File>,
    pub out: Cable<File>,
    /// From 1 to 16.
    pub channel: u8,
}

impl Devices {
    /// Opens the devices that the variables name.
    pub fn open(env: &dyn Fn(&str) -> String, ending: &Ending) -> Result<Self, String> {
        let channel = channel(&env("MIDI_CHANNEL_OUT")).ok_or_else(|| {
            format!(
                "MIDI_CHANNEL_OUT is {}, want a MIDI channel from 1 to 16",
                quoted(&env("MIDI_CHANNEL_OUT"))
            )
        })?;
        // The clock comes first, because the kernel drops what it sends to a
        // device that nobody has open. One virtual cable can carry both
        // directions, and the two names are then the same.
        let (from, to) = (env("MIDI_DEVICE_CLOCK"), env("MIDI_DEVICE_OUT"));
        let failed = |error| format!("opening the clock in MIDI_DEVICE_CLOCK: {error}");
        let clock = open(&from, OpenOptions::new().read(true).write(from == to)).map_err(failed)?;
        let out = if from == to {
            clock
                .try_clone()
                .map_err(|error| failed(error_text(&error)))?
        } else {
            open_output(&to)
                .map_err(|error| format!("opening the output in MIDI_DEVICE_OUT: {error}"))?
        };
        Ok(Self {
            clock: Cable::new(clock, &from, ending.try_clone()?),
            out: Cable::new(out, &to, ending.try_clone()?),
            channel,
        })
    }
}

/// Reads a MIDI channel from 1 to 16.
pub fn channel(text: &str) -> Option<u8> {
    text.parse()
        .ok()
        .filter(|channel| (1..=16).contains(channel))
}

/// Opens one more device to read.
pub fn open_input(path: &str) -> Result<File, String> {
    open(path, OpenOptions::new().read(true))
}

/// Opens one more device to send to.
pub fn open_output(path: &str) -> Result<File, String> {
    open(path, OpenOptions::new().write(true))
}

/// Opens a device, and makes its reads and writes return at once. The open itself
/// waits, as for a device that another program is about to close.
fn open(path: &str, how: &OpenOptions) -> Result<File, String> {
    let failed = |error| format!("open {path}: {}", error_text(&error));
    let device = how.open(path).map_err(failed)?;
    let flags = fcntl_getfl(&device).map_err(|error| failed(error.into()))?;
    fcntl_setfl(&device, flags | OFlags::NONBLOCK).map_err(|error| failed(error.into()))?;
    Ok(device)
}
