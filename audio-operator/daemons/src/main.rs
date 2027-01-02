//! Runs the sound daemons of the audio-operator pod.

use std::process::exit;
use std::time::Instant;

use audio_daemons::watch::RegistrationWatch;
use audio_daemons::{endpoints, pipewire, wireplumber};
use supervise::signals::Signals;

fn main() {
    let mut arguments = std::env::args_os().skip(1);
    let mode = arguments.next().unwrap_or_default();
    let bus = std::env::var("DBUS_SYSTEM_BUS_ADDRESS")
        .ok()
        .filter(|address| !address.is_empty());
    let status = match mode.to_str() {
        Some("pipewire") => {
            Signals::install().map(|signals| pipewire::run(&pipewire::Paths::default(), &signals))
        }
        Some("wireplumber") => Signals::install().map(|signals| {
            let watch = || {
                bus.as_deref()
                    .map(|address| RegistrationWatch::new(address, Instant::now()))
            };
            wireplumber::run(
                &wireplumber::Paths::default(),
                &arguments.collect::<Vec<_>>(),
                &signals,
                watch,
            )
        }),
        Some("endpoints-registered") => Ok(endpoints::check(bus.as_deref())),
        _ => {
            supervise::warn!(
                "usage: audio-daemons pipewire | wireplumber [ARGUMENT...] | endpoints-registered"
            );
            exit(2)
        }
    };
    exit(status.unwrap_or_else(|error| {
        supervise::warn!("installing the handlers of SIGTERM and SIGINT: {error}");
        1
    }));
}
