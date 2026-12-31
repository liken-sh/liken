//! Sends the clock of a MidiClock with spec.internal. It runs in a pod of its own,
//! which claims the clock's Destination as any other sender does. So it runs on
//! when the operator restarts.

use crate::log::quoted;
use crate::{Output, TICKS_PER_QUARTER_NOTE, Time};

const TIMING_CLOCK: u8 = 0xF8;
const START: u8 = 0xFA;
const STOP: u8 = 0xFC;

/// The tempo and the meter of a clock.
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Beat {
    pub quarter_notes_per_minute: f64,
    pub beats: i64,
    pub unit: i64,
}

impl Beat {
    /// Reads the arguments of the program.
    pub fn read(arguments: &[String]) -> Result<Self, String> {
        let [tempo, beats, unit] = arguments else {
            return Err(format!(
                "send-clock has {} arguments, want a tempo, the beats of a bar, and the unit of a beat",
                arguments.len()
            ));
        };
        let failed = |kind: &str, text: &str| {
            format!("strconv.{kind}: parsing {}: invalid syntax", quoted(text))
        };
        let numbers = (
            match tempo.parse::<f64>() {
                Err(_) => Err(failed("ParseFloat", tempo)),
                Ok(number)
                    if number.is_infinite()
                        && tempo.contains(|each: char| each.is_ascii_digit()) =>
                {
                    Err(format!(
                        "strconv.ParseFloat: parsing {}: value out of range",
                        quoted(tempo)
                    ))
                }
                Ok(number) => Ok(number),
            },
            beats.parse::<i64>().map_err(|_| failed("Atoi", beats)),
            unit.parse::<i64>().map_err(|_| failed("Atoi", unit)),
        );
        let (tempo, beats, unit) = match numbers {
            (Ok(tempo), Ok(beats), Ok(unit)) => (tempo, beats, unit),
            (tempo, beats, unit) => {
                let errors: Vec<String> = [tempo.err(), beats.err(), unit.err()]
                    .into_iter()
                    .flatten()
                    .collect();
                return Err(format!(
                    "reading the arguments of send-clock: {}",
                    errors.join("\n")
                ));
            }
        };
        if tempo <= 0.0
            || !(1..=127).contains(&beats)
            || !(1..=64).contains(&unit)
            || unit & (unit - 1) != 0
        {
            return Err(format!(
                "the tempo is {tempo} in {beats}/{unit}, want a tempo over 0 and a unit such as 4 or 8"
            ));
        }
        Ok(Self {
            quarter_notes_per_minute: tempo,
            beats,
            unit,
        })
    }

    fn ticks(&self) -> i64 {
        (self.beats * 4 * TICKS_PER_QUARTER_NOTE / self.unit).max(1)
    }

    /// MIDI counts 8 thirty-seconds in a quarter note, and the metronome clicks once
    /// for each beat of the meter.
    fn time_signature(&self) -> [u8; 11] {
        let ticks_in_beat = 4 * TICKS_PER_QUARTER_NOTE / self.unit;
        let exponent = self.unit.trailing_zeros() as u8;
        [
            0xF0,
            0x7F,
            0x7F,
            3,
            2,
            4,
            self.beats as u8,
            exponent,
            ticks_in_beat as u8,
            8,
            0xF7,
        ]
    }

    /// Sends the clock until `wait_until` says that the program has to end. It gets
    /// a time since the beginning.
    ///
    /// Each message is a write of its own, because a program that reads them may
    /// take each read for one. The meter and the number of the bar come again right
    /// after the last tick of the bar before, so that a late follower joins at the
    /// next one.
    pub fn send(
        &self,
        out: &mut dyn Output,
        mut wait_until: impl FnMut(Time) -> bool,
    ) -> Result<(), String> {
        let mut send = |message: &[u8]| {
            out.write(message)
                .map_err(|error| format!("sending the clock: {error}"))
        };
        // Bar 1 has no tick before it.
        send(&self.time_signature())?;
        send(&bar_marker(1))?;
        send(&[START])?;
        for tick in 0_i64.. {
            // Count from the beginning, so that no delay adds up.
            let at =
                tick as f64 * 60e9 / self.quarter_notes_per_minute / TICKS_PER_QUARTER_NOTE as f64;
            if wait_until(at as Time) {
                break;
            }
            send(&[TIMING_CLOCK])?;
            let played = tick + 1;
            if played % self.ticks() == 0 {
                // A Bar Marker counts to 8191, and then the bars begin again.
                send(&self.time_signature())?;
                send(&bar_marker(played / self.ticks() % 8191 + 1))?;
            }
        }
        send(&[STOP])
    }
}

/// Has the number of the bar that begins at the next tick, in 14 bits with the low
/// ones first.
fn bar_marker(bar: i64) -> [u8; 8] {
    [
        0xF0,
        0x7F,
        0x7F,
        3,
        1,
        (bar & 0x7F) as u8,
        (bar >> 7 & 0x7F) as u8,
        0xF7,
    ]
}
