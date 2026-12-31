//! What the claim of a Sequencer gives its container.

use clock::{Devices, Ending};
use rustix::fs::{CWD, Mode, mkfifoat};

fn open(clock: &str, out: &str, channel: &str) -> Result<u8, String> {
    let (ending, _told) = Ending::pair().unwrap();
    let env = |name: &str| match name {
        "MIDI_DEVICE_CLOCK" => clock.into(),
        "MIDI_DEVICE_OUT" => out.into(),
        _ => channel.to_owned(),
    };
    Devices::open(&env, &ending).map(|devices| devices.channel)
}

#[test]
fn the_devices_of_a_claim() {
    let directory = tempfile::tempdir().unwrap();
    let cable = directory.path().join("cable").display().to_string();
    mkfifoat(CWD, &cable, Mode::RWXU).unwrap();
    // To open a pipe twice would wait here.
    assert_eq!(open(&cable, &cable, "16"), Ok(16));
    assert_eq!(open("/dev/null", "/dev/zero", "1"), Ok(1));
    let missing = directory.path().join("missing").display().to_string();
    let no_file = format!("open {missing}: no such file or directory");
    for (clock, out, channel, want) in [
        (
            &cable[..],
            "",
            "",
            "MIDI_CHANNEL_OUT is \"\", want a MIDI channel from 1 to 16".into(),
        ),
        (
            &cable,
            "",
            "0",
            "MIDI_CHANNEL_OUT is \"0\", want a MIDI channel from 1 to 16".into(),
        ),
        (
            &missing,
            "",
            "1",
            format!("opening the clock in MIDI_DEVICE_CLOCK: {no_file}"),
        ),
        (
            "/dev/null",
            &missing,
            "1",
            format!("opening the output in MIDI_DEVICE_OUT: {no_file}"),
        ),
    ] {
        assert_eq!(open(clock, out, channel), Err(want));
    }
}
